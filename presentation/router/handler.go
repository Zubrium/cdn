// Package router adapts Router's typed settings and delivery contracts to HTTP.
package router

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Zubrium/cdn/pkg/contracts"
	httpjson "github.com/Zubrium/cdn/pkg/json"
	httpauth "github.com/Zubrium/cdn/presentation/httpauth"
	"github.com/google/uuid"
)

const (
	routesPath           = "/api/admin/router/routes"
	operationsPath       = "/api/admin/router/operations"
	localePreferencePath = "/api/locale-preference"
)

// CompressionConfig is explicit: enabling compression requires every bound.
// No algorithm, threshold, media type or buffer limit is inferred at runtime.
type CompressionConfig struct {
	Enabled              bool
	Algorithms           []string
	MinBytes             int64
	MaxUncompressedBytes int64
	MaxCompressedBytes   int64
	MediaTypes           []string
}

// LocalePreferenceConfig is explicit: no cookie lifetime or transport policy
// is inferred at runtime. Both values come from the startup configuration.
type LocalePreferenceConfig struct {
	Enabled bool
	Secure  bool
	MaxAge  time.Duration
}

type Config struct {
	MaxJSONBytes            int64
	DefaultPageSize         int
	MaxPageSize             int
	AllowedOrigins          []string
	PublicOperations        contracts.PublicOperationCatalog
	FormSessionCookieSecure bool
	LocalePreference        LocalePreferenceConfig
	LocaleResolver          RouteResolver
	Compression             CompressionConfig
	// UploadStreams creates a per-request scoped stream set for anonymous
	// uploads. The HTTP boundary alone registers r.Body; no visitor payload can
	// choose a stream target. It is unset on the Admin listener.
	UploadStreams func() contracts.PublicUploadStreams
}

type publicUploadBody struct {
	io.Reader
	reference contracts.StreamRef
}

func (body publicUploadBody) StreamReference() contracts.StreamRef { return body.reference }

type Handler struct {
	api       API
	cfg       Config
	auth      *httpauth.Transport
	adminMux  *http.ServeMux
	publicMux *http.ServeMux
}

type API interface {
	contracts.SettingsAPI
	contracts.DeliveryAPI
}

func NewHandler(api API, cfg Config) (*Handler, error) {
	if isNilAPI(api) || cfg.MaxJSONBytes <= 0 || cfg.MaxJSONBytes > 1<<20 ||
		cfg.DefaultPageSize < 1 || cfg.MaxPageSize < cfg.DefaultPageSize || cfg.MaxPageSize > 100 {
		return nil, errors.New("invalid Router HTTP configuration")
	}
	if !validCompressionConfig(cfg.Compression) {
		return nil, errors.New("invalid Router HTTP compression configuration")
	}
	if cfg.LocalePreference.Enabled && (cfg.LocalePreference.MaxAge <= 0 || cfg.LocalePreference.MaxAge%time.Second != 0 || isNilAPI(cfg.LocaleResolver)) {
		return nil, errors.New("invalid Router locale preference configuration")
	}
	var auth *httpauth.Transport
	if len(cfg.AllowedOrigins) > 0 {
		var err error
		auth, err = httpauth.New(cfg.AllowedOrigins)
		if err != nil {
			return nil, err
		}
	}
	h := &Handler{api: api, cfg: cfg, auth: auth, adminMux: http.NewServeMux(), publicMux: http.NewServeMux()}
	h.adminMux.HandleFunc("GET "+operationsPath, h.listOperations)
	h.adminMux.HandleFunc("GET "+routesPath, h.listRoutes)
	h.adminMux.HandleFunc("GET "+routesPath+"/clear-preview", h.previewRouteCleanup)
	h.adminMux.HandleFunc("POST "+routesPath, h.createRoute)
	h.adminMux.HandleFunc("POST "+routesPath+"/clear", h.clearRoutes)
	h.adminMux.HandleFunc("GET "+routesPath+"/{id}", h.getRoute)
	h.adminMux.HandleFunc("PUT "+routesPath+"/{id}/target", h.replaceTarget)
	h.adminMux.HandleFunc("DELETE "+routesPath+"/{id}", h.deleteRoute)
	h.adminMux.HandleFunc("/api/admin/router/{path...}", h.adminNotFound)
	h.publicMux.HandleFunc("POST "+localePreferencePath, h.setLocalePreference)
	h.publicMux.HandleFunc("/{$}", h.deliver)
	h.publicMux.HandleFunc("/{path...}", h.deliver)
	return h, nil
}

// setLocalePreference implements the explicitly compiled public.locale-preference
// operation. It only sets a host-only preference cookie after checking that the
// requested locale is configured on the route resolved from return_path.
func (h *Handler) setLocalePreference(w http.ResponseWriter, r *http.Request) {
	if !h.cfg.LocalePreference.Enabled {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	var request struct {
		Locale     string `json:"locale"`
		ReturnPath string `json:"return_path"`
	}
	if err := decodeJSON(w, r, h.cfg.MaxJSONBytes, &request); err != nil {
		writeDecodeError(w, err)
		return
	}
	locale, err := contracts.CanonicalLocale(request.Locale)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_locale")
		return
	}
	path, err := contracts.NormalizePath(request.ReturnPath)
	if err != nil || path != request.ReturnPath {
		writeError(w, http.StatusBadRequest, "invalid_return_path")
		return
	}
	route, err := h.cfg.LocaleResolver.ResolveRoute(r.Context(), path)
	if err != nil {
		writeEngineError(w, err)
		return
	}
	if route.State != contracts.RouteStateActive {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	if _, supported := route.Target.LocaleTarget(locale); !supported && route.Target.DefaultLocale != locale {
		writeError(w, http.StatusBadRequest, "unsupported_locale")
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     "zubrium_locale",
		Value:    locale,
		Path:     "/",
		MaxAge:   int(h.cfg.LocalePreference.MaxAge / time.Second),
		HttpOnly: true,
		Secure:   h.cfg.LocalePreference.Secure,
		SameSite: http.SameSiteLaxMode,
	})
	w.Header().Set("Location", path)
	w.WriteHeader(http.StatusSeeOther)
}

func (h *Handler) listOperations(w http.ResponseWriter, r *http.Request) {
	ctx, ok := h.authenticate(w, r)
	if !ok {
		return
	}
	items := []contracts.PublicOperationDescriptor{}
	if h.cfg.PublicOperations != nil {
		var err error
		items, err = h.cfg.PublicOperations.ListPublicOperations(ctx)
		if err != nil {
			writeEngineError(w, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, struct {
		Items []contracts.PublicOperationDescriptor `json:"items"`
	}{Items: items})
}

func isNilAPI(value any) bool {
	if value == nil {
		return true
	}
	reflected := reflect.ValueOf(value)
	switch reflected.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
		return reflected.IsNil()
	default:
		return false
	}
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.PublicHTTPHandler().ServeHTTP(w, r)
}

// AdminHTTPHandler is mounted only on the authenticated Admin API listener.
func (h *Handler) AdminHTTPHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		secureResponseHeaders(w)
		h.adminMux.ServeHTTP(w, r)
	})
}

// PublicHTTPHandler contains anonymous route delivery. Deployment must keep
// its listener behind an external proxy; this application does not configure
// the proxy or implement request-rate limiting.
func (h *Handler) PublicHTTPHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		secureResponseHeaders(w)
		h.publicMux.ServeHTTP(w, r)
	})
}

func secureResponseHeaders(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
}

func (h *Handler) adminNotFound(w http.ResponseWriter, _ *http.Request) {
	writeError(w, http.StatusNotFound, "not_found")
}

func reservedAdminPath(path string) bool {
	return path == "/api/admin" || strings.HasPrefix(path, "/api/admin/") ||
		path == "/api/v2/admin" || strings.HasPrefix(path, "/api/v2/admin/")
}

type adminRoute struct {
	ID        string                `json:"id"`
	Path      string                `json:"path"`
	Match     string                `json:"match"`
	Target    contracts.RouteTarget `json:"target"`
	State     string                `json:"state"`
	Revision  int64                 `json:"revision"`
	CreatedAt time.Time             `json:"created_at"`
	UpdatedAt time.Time             `json:"updated_at"`
}

func routeForAdmin(route contracts.Route) adminRoute {
	return adminRoute{
		ID: route.ID, Path: route.Path, Match: route.Match, Target: route.Target,
		State: route.State, Revision: route.Revision, CreatedAt: route.CreatedAt, UpdatedAt: route.UpdatedAt,
	}
}

func (h *Handler) listRoutes(w http.ResponseWriter, r *http.Request) {
	ctx, ok := h.authenticate(w, r)
	if !ok {
		return
	}
	query := r.URL.Query()
	for key, values := range query {
		if (key != "limit" && key != "cursor") || len(values) != 1 || strings.TrimSpace(values[0]) != values[0] {
			writeError(w, http.StatusBadRequest, "invalid_request")
			return
		}
	}
	limit := h.cfg.DefaultPageSize
	if raw := query.Get("limit"); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 1 || parsed > h.cfg.MaxPageSize {
			writeError(w, http.StatusBadRequest, "invalid_request")
			return
		}
		limit = parsed
	}
	if len(query.Get("cursor")) > 1024 {
		writeError(w, http.StatusBadRequest, "invalid_request")
		return
	}
	page, err := h.api.ListRoutes(ctx, contracts.ListRoutesRequest{Cursor: query.Get("cursor"), Limit: limit})
	if err != nil {
		writeEngineError(w, err)
		return
	}
	items := make([]adminRoute, 0, len(page.Items))
	for _, route := range page.Items {
		items = append(items, routeForAdmin(route))
	}
	writeJSON(w, http.StatusOK, struct {
		Items      []adminRoute `json:"items"`
		NextCursor string       `json:"next_cursor,omitempty"`
	}{Items: items, NextCursor: page.NextCursor})
}

func (h *Handler) previewRouteCleanup(w http.ResponseWriter, r *http.Request) {
	ctx, ok := h.authenticate(w, r)
	if !ok {
		return
	}
	preview, err := h.api.PreviewRouteCleanup(ctx)
	if err != nil {
		writeEngineError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, preview)
}

func (h *Handler) clearRoutes(w http.ResponseWriter, r *http.Request) {
	ctx, ok := h.authenticate(w, r)
	if !ok {
		return
	}
	var input contracts.RouteCleanupRequest
	if err := decodeJSON(w, r, h.cfg.MaxJSONBytes, &input); err != nil {
		writeDecodeError(w, err)
		return
	}
	result, err := h.api.ClearRoutes(ctx, input)
	if err != nil {
		writeEngineError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (h *Handler) createRoute(w http.ResponseWriter, r *http.Request) {
	ctx, ok := h.authenticate(w, r)
	if !ok {
		return
	}
	key := r.Header.Get("Idempotency-Key")
	if len(r.Header.Values("Idempotency-Key")) != 1 || !validIdempotencyKey(key) {
		writeError(w, http.StatusBadRequest, "invalid_request")
		return
	}
	var input contracts.CreateRouteRequest
	if err := decodeJSON(w, r, h.cfg.MaxJSONBytes, &input); err != nil {
		writeDecodeError(w, err)
		return
	}
	if !validTargetMatch(input.Match, input.Target.Kind) {
		writeError(w, http.StatusBadRequest, "invalid_request")
		return
	}
	if err := h.validateTarget(ctx, input.Target); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request")
		return
	}
	input.IdempotencyKey = key
	route, err := h.api.CreateRoute(ctx, input)
	if err != nil {
		writeEngineError(w, err)
		return
	}
	if route.ID == "" {
		writeError(w, http.StatusBadGateway, "unavailable")
		return
	}
	w.Header().Set("Location", routesPath+"/"+route.ID)
	setRouteETag(w, route.Revision)
	writeJSON(w, http.StatusCreated, routeForAdmin(route))
}

func (h *Handler) getRoute(w http.ResponseWriter, r *http.Request) {
	ctx, ok := h.authenticate(w, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	if !validID(id) {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	route, err := h.api.GetRoute(ctx, id)
	if err != nil {
		writeEngineError(w, err)
		return
	}
	if route.ID == "" {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	setRouteETag(w, route.Revision)
	writeJSON(w, http.StatusOK, routeForAdmin(route))
}

func (h *Handler) replaceTarget(w http.ResponseWriter, r *http.Request) {
	ctx, ok := h.authenticate(w, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	if !validID(id) {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	expectedRevision, ok := expectedRevision(w, r)
	if !ok {
		return
	}
	var input struct {
		Target contracts.RouteTarget `json:"target"`
	}
	if err := decodeJSON(w, r, h.cfg.MaxJSONBytes, &input); err != nil {
		writeDecodeError(w, err)
		return
	}
	if err := h.validateTarget(ctx, input.Target); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request")
		return
	}
	current, err := h.api.GetRoute(ctx, id)
	if err != nil {
		writeEngineError(w, err)
		return
	}
	if current.ID == "" {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	if current.Revision != expectedRevision {
		writeError(w, http.StatusConflict, "revision_conflict")
		return
	}
	if !validTargetMatch(current.Match, input.Target.Kind) {
		writeError(w, http.StatusBadRequest, "invalid_request")
		return
	}
	route, err := h.api.ReplaceRouteTarget(ctx, contracts.ReplaceRouteTargetRequest{RouteID: id, Target: input.Target, ExpectedRevision: expectedRevision})
	if err != nil {
		writeEngineError(w, err)
		return
	}
	if route.ID == "" {
		writeError(w, http.StatusBadGateway, "unavailable")
		return
	}
	setRouteETag(w, route.Revision)
	writeJSON(w, http.StatusOK, routeForAdmin(route))
}

func validTargetMatch(match, targetKind string) bool {
	if match != "exact" && match != "prefix" {
		return false
	}
	return (targetKind != contracts.TargetCoreFile && targetKind != contracts.TargetRegisteredOperation) || match == "exact"
}

func (h *Handler) validateTarget(ctx context.Context, target contracts.RouteTarget) error {
	if err := target.Validate(); err != nil {
		return err
	}
	if target.Kind != contracts.TargetRegisteredOperation {
		return nil
	}
	if h.cfg.PublicOperations == nil {
		return contracts.ErrPublicOperationNotRegistered
	}
	return h.cfg.PublicOperations.ValidatePublicOperationTarget(ctx, target)
}

func (h *Handler) deleteRoute(w http.ResponseWriter, r *http.Request) {
	ctx, ok := h.authenticate(w, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	if !validID(id) {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	expected, ok := expectedRevision(w, r)
	if !ok {
		return
	}
	if err := h.api.DeleteRoute(ctx, contracts.DeleteRouteRequest{RouteID: id, ExpectedRevision: expected}); err != nil {
		writeEngineError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) deliver(w http.ResponseWriter, r *http.Request) {
	if reservedAdminPath(r.URL.Path) {
		h.adminNotFound(w, r)
		return
	}
	switch r.Method {
	case http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
	default:
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed")
		return
	}
	if len(r.Header.Values("Content-Type")) > 1 || len(r.Header.Values("Idempotency-Key")) > 1 ||
		len(r.Header.Values("If-None-Match")) > 1 || len(r.Header.Values("If-Modified-Since")) > 1 ||
		len(r.Header.Values("Range")) > 1 || len(r.Header.Values("If-Range")) > 1 {
		writeError(w, http.StatusBadRequest, "invalid_request")
		return
	}
	formTokens, cookieErr := h.formSessionTokens(r)
	if cookieErr != nil {
		writeError(w, http.StatusBadRequest, "invalid_form_session_cookie")
		return
	}
	if (r.Method == http.MethodGet || r.Method == http.MethodHead) && (r.ContentLength > 0 || len(r.TransferEncoding) > 0) {
		writeError(w, http.StatusBadRequest, "invalid_request")
		return
	}
	var body io.Reader = r.Body
	var streams contracts.PublicUploadStreams
	if h.cfg.UploadStreams != nil && r.Body != nil {
		streams = h.cfg.UploadStreams()
		reference, err := streams.AddReader(r.Body)
		if err != nil {
			writeError(w, http.StatusBadGateway, "unavailable")
			return
		}
		body = publicUploadBody{Reader: r.Body, reference: reference}
	}
	defer func() {
		if streams != nil {
			_ = streams.Close()
		}
	}()
	request := contracts.DeliveryRequest{
		Method:      r.Method,
		EscapedPath: r.URL.EscapedPath(), Query: r.URL.RawQuery,
		ContentType: r.Header.Get("Content-Type"), ContentLength: r.ContentLength,
		IdempotencyKey: r.Header.Get("Idempotency-Key"), Body: body,
		IfNoneMatch: r.Header.Get("If-None-Match"), IfModifiedSince: r.Header.Get("If-Modified-Since"),
		Range: r.Header.Get("Range"), IfRange: r.Header.Get("If-Range"),
		LocalePreference: localePreferenceCookie(r), AcceptLanguage: r.Header.Get("Accept-Language"),
		FormSessionTokens: formTokens,
	}
	if streams != nil {
		request.Streams = streams
	}
	response, err := h.api.Deliver(r.Context(), request)
	if err != nil {
		writeEngineError(w, err)
		return
	}
	if response.Body != nil {
		defer response.Body.Close()
	}
	if !validDeliveryResponse(response) {
		writeError(w, http.StatusBadGateway, "unavailable")
		return
	}
	if change := response.FormSessionCookie; change != nil {
		h.setFormSessionCookie(w, *change)
	}
	cacheControl := response.CacheControl
	if cacheControl == "" {
		cacheControl = "no-store"
	}
	w.Header().Set("Cache-Control", cacheControl)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if response.ContentType != "" {
		mediaType, parameters, parseErr := mime.ParseMediaType(response.ContentType)
		if parseErr != nil {
			writeError(w, http.StatusBadGateway, "unavailable")
			return
		}
		w.Header().Set("Content-Type", mime.FormatMediaType(mediaType, parameters))
	}
	if response.ETag != "" {
		w.Header().Set("ETag", response.ETag)
	}
	if response.LastModified != "" {
		modified, parseErr := http.ParseTime(response.LastModified)
		if parseErr != nil {
			writeError(w, http.StatusBadGateway, "unavailable")
			return
		}
		w.Header().Set("Last-Modified", modified.UTC().Format(http.TimeFormat))
	}
	if response.ContentDisposition != "" {
		value, parseErr := canonicalDisposition(response.ContentDisposition)
		if parseErr != nil {
			writeError(w, http.StatusBadGateway, "unavailable")
			return
		}
		w.Header().Set("Content-Disposition", value)
	}
	if response.AcceptRanges == "bytes" {
		w.Header().Set("Accept-Ranges", "bytes")
	}
	vary := append([]string(nil), response.Vary...)
	encodingNegotiated := h.canNegotiateCompression(r, response)
	if cacheControl != "no-store" && (encodingNegotiated || h.cfg.Compression.Enabled && response.StatusCode == http.StatusNotModified) {
		vary = append(vary, "Accept-Encoding")
	}
	var bufferedBody []byte
	var encoded, buffered bool
	if encodingNegotiated && r.Method != http.MethodHead && response.Body != nil && acceptsGzip(r.Header.Get("Accept-Encoding")) {
		config := h.cfg.Compression
		var raw bytes.Buffer
		if _, err := io.Copy(&raw, io.LimitReader(response.Body, config.MaxUncompressedBytes+1)); err != nil {
			writeError(w, http.StatusBadGateway, "unavailable")
			return
		}
		if int64(raw.Len()) > config.MaxUncompressedBytes {
			writeError(w, http.StatusBadGateway, "unavailable")
			return
		}
		var buffer bytes.Buffer
		writer := gzip.NewWriter(&buffer)
		if _, err := writer.Write(raw.Bytes()); err != nil {
			_ = writer.Close()
			writeError(w, http.StatusBadGateway, "unavailable")
			return
		}
		if err := writer.Close(); err != nil {
			writeError(w, http.StatusBadGateway, "unavailable")
			return
		}
		buffered = true
		bufferedBody = raw.Bytes()
		if int64(buffer.Len()) <= config.MaxCompressedBytes {
			bufferedBody = buffer.Bytes()
			encoded = true
			vary = append(vary, "Accept-Encoding")
		}
	}
	if values := dedupeVary(vary); len(values) > 0 {
		w.Header().Set("Vary", strings.Join(values, ", "))
	}
	if encoded {
		w.Header().Set("Content-Encoding", "gzip")
	}
	if buffered {
		w.Header().Set("Content-Length", strconv.Itoa(len(bufferedBody)))
	} else if response.ContentLength >= 0 {
		w.Header().Set("Content-Length", strconv.FormatInt(response.ContentLength, 10))
	}
	w.WriteHeader(response.StatusCode)
	if r.Method == http.MethodHead || response.StatusCode == http.StatusNoContent || response.StatusCode == http.StatusNotModified || response.Body == nil {
		return
	}
	if buffered {
		_, _ = io.Copy(w, bytes.NewReader(bufferedBody))
		return
	}
	_, _ = io.Copy(w, response.Body)
}

func (h *Handler) canNegotiateCompression(r *http.Request, response contracts.DeliveryResponse) bool {
	config := h.cfg.Compression
	if !config.Enabled || response.StatusCode != http.StatusOK ||
		r.Header.Get("Range") != "" || response.ContentLength < config.MinBytes {
		return false
	}
	mediaType, _, err := mime.ParseMediaType(response.ContentType)
	if err != nil {
		return false
	}
	for _, allowed := range config.MediaTypes {
		parsed, _, parseErr := mime.ParseMediaType(allowed)
		if parseErr == nil && parsed == mediaType {
			return true
		}
	}
	return false
}

func acceptsGzip(header string) bool {
	for _, part := range strings.Split(header, ",") {
		fields := strings.Split(part, ";")
		encoding := strings.ToLower(strings.TrimSpace(fields[0]))
		if encoding != "gzip" {
			continue
		}
		accepted := true
		for _, parameter := range fields[1:] {
			name, value, found := strings.Cut(strings.TrimSpace(parameter), "=")
			if found && strings.EqualFold(strings.TrimSpace(name), "q") {
				quality, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
				if err != nil || quality <= 0 {
					accepted = false
				}
			}
		}
		if accepted {
			return true
		}
	}
	return false
}

func dedupeVary(values []string) []string {
	seen := make(map[string]struct{}, len(values))
	result := make([]string, 0, len(values))
	for _, value := range values {
		if _, duplicate := seen[value]; duplicate {
			continue
		}
		seen[value] = struct{}{}
		result = append(result, value)
	}
	return result
}

func (h *Handler) formSessionTokens(r *http.Request) (map[string]string, error) {
	if len(r.Header.Values("Cookie")) > 1 {
		return nil, errors.New("multiple Cookie headers")
	}
	prefix := "zubrium_form_"
	if h.cfg.FormSessionCookieSecure {
		prefix = "__Host-zubrium-form-"
	}
	tokens := make(map[string]string)
	for _, cookie := range r.Cookies() {
		if !strings.HasPrefix(cookie.Name, prefix) {
			continue
		}
		formID := strings.TrimPrefix(cookie.Name, prefix)
		if !validID(formID) || !validFormSessionToken(cookie.Value) || len(tokens) >= 32 {
			return nil, errors.New("invalid form session cookie")
		}
		if _, duplicate := tokens[formID]; duplicate {
			return nil, errors.New("duplicate form session cookie")
		}
		tokens[formID] = cookie.Value
	}
	return tokens, nil
}

func localePreferenceCookie(r *http.Request) string {
	if r == nil || len(r.Header.Values("Cookie")) > 1 {
		return ""
	}
	for _, cookie := range r.Cookies() {
		if cookie.Name == "zubrium_locale" {
			return cookie.Value
		}
	}
	return ""
}

func validFormSessionToken(value string) bool {
	if len(value) != 43 {
		return false
	}
	decoded, err := base64.RawURLEncoding.DecodeString(value)
	return err == nil && len(decoded) == 32
}

func (h *Handler) setFormSessionCookie(w http.ResponseWriter, change contracts.FormSessionCookieChange) {
	name := "zubrium_form_" + change.FormID
	if h.cfg.FormSessionCookieSecure {
		name = "__Host-zubrium-form-" + change.FormID
	}
	cookie := &http.Cookie{Name: name, Path: "/", HttpOnly: true, Secure: h.cfg.FormSessionCookieSecure, SameSite: http.SameSiteStrictMode}
	if change.Clear {
		cookie.MaxAge = -1
		cookie.Expires = time.Unix(1, 0).UTC()
	} else {
		cookie.Value = change.Token
		cookie.Expires = change.ExpiresAt.UTC()
		cookie.MaxAge = max(1, int(time.Until(change.ExpiresAt).Seconds()))
	}
	http.SetCookie(w, cookie)
}

func (h *Handler) authenticate(w http.ResponseWriter, r *http.Request) (context.Context, bool) {
	credential, err := httpauth.Resolve(r)
	if err != nil {
		if errors.Is(err, httpauth.ErrAmbiguous) {
			writeError(w, http.StatusBadRequest, "ambiguous_authentication")
		} else {
			writeError(w, http.StatusUnauthorized, "unauthorized")
		}
		return nil, false
	}
	var ctx context.Context
	if credential.Session {
		if h.auth == nil {
			writeError(w, http.StatusServiceUnavailable, "unavailable")
			return nil, false
		}
		if err := h.auth.ValidateSessionRequest(r); err != nil {
			writeError(w, http.StatusForbidden, "csrf_forbidden")
			return nil, false
		}
		ctx, err = h.api.AuthenticateSession(r.Context(), credential.Value)
	} else {
		ctx, err = h.api.Authenticate(r.Context(), credential.Value)
	}
	if err != nil {
		writeEngineError(w, err)
		return nil, false
	}
	if ctx == nil {
		writeError(w, http.StatusServiceUnavailable, "unavailable")
		return nil, false
	}
	return ctx, true
}

func decodeJSON(w http.ResponseWriter, r *http.Request, maxBytes int64, target any) error {
	err := httpjson.DecodeRequest(w, r, maxBytes, target)
	switch {
	case errors.Is(err, httpjson.ErrTooLarge):
		return contracts.ErrPublicTooLarge
	case errors.Is(err, httpjson.ErrInvalid):
		return contracts.ErrPublicInvalid
	default:
		return err
	}
}

func expectedRevision(w http.ResponseWriter, r *http.Request) (int64, bool) {
	values := r.Header.Values("If-Match")
	if len(values) == 0 {
		writeError(w, http.StatusPreconditionRequired, "revision_required")
		return 0, false
	}
	if len(values) != 1 {
		writeError(w, http.StatusBadRequest, "invalid_request")
		return 0, false
	}
	value := values[0]
	if len(value) < 3 || value[0] != '"' || value[len(value)-1] != '"' {
		writeError(w, http.StatusBadRequest, "invalid_request")
		return 0, false
	}
	raw := value[1 : len(value)-1]
	revision, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || revision <= 0 || strconv.FormatInt(revision, 10) != raw {
		writeError(w, http.StatusBadRequest, "invalid_request")
		return 0, false
	}
	return revision, true
}

func validID(value string) bool {
	id, err := uuid.Parse(value)
	return err == nil && id != uuid.Nil
}

func validIdempotencyKey(value string) bool {
	if len(value) < 16 || len(value) > 128 || !utf8.ValidString(value) {
		return false
	}
	for _, r := range value {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || strings.ContainsRune("-_.:", r) {
			continue
		}
		return false
	}
	return true
}

func validDeliveryResponse(response contracts.DeliveryResponse) bool {
	if response.StatusCode < 200 || response.StatusCode > 599 || response.StatusCode == http.StatusSwitchingProtocols || response.ContentLength < -1 {
		return false
	}
	if change := response.FormSessionCookie; change != nil {
		if !validID(change.FormID) {
			return false
		}
		if change.Clear {
			if change.Token != "" {
				return false
			}
		} else if !validFormSessionToken(change.Token) || change.ExpiresAt.IsZero() || !change.ExpiresAt.After(time.Now()) || change.ExpiresAt.After(time.Now().Add(24*time.Hour)) {
			return false
		}
	}
	if response.CacheControl == "" {
		response.CacheControl = "no-store"
	}
	if strings.ContainsAny(response.CacheControl, "\r\n") || len(response.CacheControl) > 128 || !validCacheControl(response.CacheControl) {
		return false
	}
	for _, value := range response.Vary {
		if value != "Accept-Language" && value != "Accept-Encoding" {
			return false
		}
	}
	return response.ETag == "" || validETag(response.ETag)
}

func validCompressionConfig(config CompressionConfig) bool {
	if !config.Enabled {
		return true
	}
	if len(config.Algorithms) == 0 || config.MinBytes <= 0 || config.MaxUncompressedBytes <= 0 ||
		config.MaxCompressedBytes <= 0 || len(config.MediaTypes) == 0 {
		return false
	}
	for _, algorithm := range config.Algorithms {
		if algorithm != "gzip" {
			return false
		}
	}
	for _, mediaType := range config.MediaTypes {
		parsed, _, err := mime.ParseMediaType(mediaType)
		if err != nil || strings.Contains(parsed, "*") {
			return false
		}
	}
	return true
}

func validCacheControl(value string) bool {
	if value == "no-store" {
		return true
	}
	if !strings.HasPrefix(value, "public, max-age=") {
		return false
	}
	parts := strings.Split(value, ", ")
	if len(parts) < 2 || len(parts) > 3 || (len(parts) == 3 && parts[2] != "immutable") {
		return false
	}
	seconds := strings.TrimPrefix(parts[1], "max-age=")
	n, err := strconv.ParseUint(seconds, 10, 32)
	return err == nil && n > 0
}

func validETag(value string) bool {
	if strings.ContainsAny(value, "\r\n") || len(value) < 2 || len(value) > 128 {
		return false
	}
	if strings.HasPrefix(value, "W/") {
		value = strings.TrimPrefix(value, "W/")
	}
	return strings.HasPrefix(value, "\"") && strings.HasSuffix(value, "\"") && !strings.ContainsAny(value[1:len(value)-1], "\"")
}

func canonicalDisposition(value string) (string, error) {
	if strings.ContainsAny(value, "\r\n") {
		return "", errors.New("invalid content disposition")
	}
	kind, rawParameters, found := strings.Cut(value, ";")
	kind = strings.TrimSpace(kind)
	if kind != "inline" && kind != "attachment" {
		return "", errors.New("invalid content disposition")
	}
	parameterized := "application/octet-stream"
	if found {
		parameterized += ";" + rawParameters
	}
	_, parameters, err := mime.ParseMediaType(parameterized)
	if err != nil {
		return "", errors.New("invalid content disposition")
	}
	formatted := mime.FormatMediaType("application/octet-stream", parameters)
	if formatted == "" {
		return "", errors.New("invalid content disposition")
	}
	return kind + strings.TrimPrefix(formatted, "application/octet-stream"), nil
}

func setRouteETag(w http.ResponseWriter, revision int64) {
	if revision > 0 {
		w.Header().Set("ETag", fmt.Sprintf("\"%d\"", revision))
	}
}

func writeEngineError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, contracts.ErrPublicUnauthorized):
		writeError(w, http.StatusUnauthorized, "unauthorized")
	case errors.Is(err, contracts.ErrPublicForbidden):
		writeError(w, http.StatusForbidden, "forbidden")
	case errors.Is(err, contracts.ErrPublicNotFound):
		writeError(w, http.StatusNotFound, "not_found")
	case errors.Is(err, contracts.ErrPublicConflict):
		writeError(w, http.StatusConflict, "conflict")
	case errors.Is(err, contracts.ErrPublicTooLarge):
		writeError(w, http.StatusRequestEntityTooLarge, "too_large")
	case errors.Is(err, contracts.ErrPublicInvalid), errors.Is(err, contracts.ErrInvalidTarget):
		writeError(w, http.StatusBadRequest, "invalid_request")
	default:
		writeError(w, http.StatusServiceUnavailable, "unavailable")
	}
}

func writeDecodeError(w http.ResponseWriter, err error) {
	if errors.Is(err, contracts.ErrPublicTooLarge) {
		writeError(w, http.StatusRequestEntityTooLarge, "too_large")
		return
	}
	writeError(w, http.StatusBadRequest, "invalid_request")
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func writeError(w http.ResponseWriter, status int, code string) {
	writeJSON(w, status, map[string]string{"error": code})
}

var _ http.Handler = (*Handler)(nil)
