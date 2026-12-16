// Package shopapi exposes the Shop administrative contract.
package shopapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/Zubrium/cdn/pkg/contracts"
	"github.com/Zubrium/cdn/pkg/contracts/featuretree"
	shop "github.com/Zubrium/cdn/pkg/contracts/shop"
	httpjson "github.com/Zubrium/cdn/pkg/json"
	httpauth "github.com/Zubrium/cdn/presentation/httpauth"
)

type API interface {
	Authenticate(context.Context, string, bool) (context.Context, error)
	Register(context.Context, shop.SourceInput, string) (shop.Source, error)
	List(context.Context, string, string, string, int) (shop.ListResult, error)
	SetEnabled(context.Context, string, int64, bool) (shop.Source, error)
	SetPolicy(context.Context, shop.Policy, int64) (shop.Policy, error)
	Transfer(context.Context, shop.TransferRequest) error
	Draft(context.Context, shop.ProposalDraftRequest) (shop.ProposalDraftResult, error)
	Start(context.Context, shop.StartRequest) (shop.StartResult, error)
}
type Config struct {
	MaxJSONBytes                 int64
	DefaultPageSize, MaxPageSize int
	AllowedOrigins               []string
}
type Handler struct {
	api  API
	cfg  Config
	auth *httpauth.Transport
	mux  *http.ServeMux
}

func NewHandler(api API, c Config) (*Handler, error) {
	if api == nil || c.MaxJSONBytes < 1 || c.MaxJSONBytes > 1<<20 || c.DefaultPageSize < 1 || c.MaxPageSize < c.DefaultPageSize || c.MaxPageSize > 1000 {
		return nil, shop.ErrInvalid
	}
	auth, e := httpauth.New(c.AllowedOrigins)
	if e != nil {
		return nil, e
	}
	h := &Handler{api: api, cfg: c, auth: auth, mux: http.NewServeMux()}
	h.mux.HandleFunc("GET /api/admin/shop/{kind}", h.list)
	h.mux.HandleFunc("GET /api/admin/shop/sources/{id}/releases", h.releases)
	h.mux.HandleFunc("POST /api/admin/shop/sources", h.register)
	h.mux.HandleFunc("PATCH /api/admin/shop/sources/{id}", h.enable)
	h.mux.HandleFunc("POST /api/admin/shop/sources/{id}/check", h.check)
	h.mux.HandleFunc("POST /api/admin/shop/sources/{id}/imports", h.startImport)
	h.mux.HandleFunc("PUT /api/admin/shop/policies/{key}", h.policy)
	h.mux.HandleFunc("POST /api/admin/shop/ownership/transfer", h.transfer)
	h.mux.HandleFunc("POST /api/admin/shop/proposals/{id}/draft", h.draft)
	h.mux.HandleFunc("POST /api/admin/shop/proposals/apply", h.apply)
	return h, nil
}
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	h.mux.ServeHTTP(w, r)
}
func write(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
func failure(w http.ResponseWriter, e error) {
	status, code := http.StatusServiceUnavailable, "unavailable"
	switch {
	case errors.Is(e, contracts.ErrAccessUnauthorized):
		status, code = 401, "unauthorized"
	case errors.Is(e, contracts.ErrAccessForbidden):
		status, code = 403, "forbidden"
	case errors.Is(e, shop.ErrInvalid), errors.Is(e, httpjson.ErrInvalid), errors.Is(e, contracts.ErrInvalidOperation):
		status, code = 400, "invalid_request"
	case errors.Is(e, httpjson.ErrTooLarge):
		status, code = 413, "too_large"
	case errors.Is(e, shop.ErrNotFound):
		status, code = 404, "not_found"
	case errors.Is(e, shop.ErrConflict), errors.Is(e, contracts.ErrWorkflowConflict):
		status, code = 409, "conflict"
	}
	write(w, status, map[string]string{"error": code})
}
func (h *Handler) authenticate(w http.ResponseWriter, r *http.Request) (context.Context, bool) {
	c, e := httpauth.Resolve(r)
	if e != nil {
		write(w, 401, map[string]string{"error": "unauthorized"})
		return nil, false
	}
	if c.Session && h.auth.ValidateSessionRequest(r) != nil {
		write(w, 403, map[string]string{"error": "csrf_forbidden"})
		return nil, false
	}
	ctx, e := h.api.Authenticate(r.Context(), c.Value, c.Session)
	if e != nil || ctx == nil {
		failure(w, e)
		return nil, false
	}
	return ctx, true
}
func (h *Handler) page(r *http.Request) (string, string, int, bool) {
	q := r.URL.Query()
	for k, v := range q {
		if (k != "cursor" && k != "limit" && k != "source_id") || len(v) != 1 {
			return "", "", 0, false
		}
	}
	cursor, source := q.Get("cursor"), q.Get("source_id")
	if len(cursor) > 1024 || len(source) > 128 {
		return "", "", 0, false
	}
	limit := h.cfg.DefaultPageSize
	if q.Get("limit") != "" {
		n, e := strconv.Atoi(q.Get("limit"))
		if e != nil || n < 1 || n > h.cfg.MaxPageSize {
			return "", "", 0, false
		}
		limit = n
	}
	return source, cursor, limit, true
}
func (h *Handler) list(w http.ResponseWriter, r *http.Request) {
	ctx, ok := h.authenticate(w, r)
	if !ok {
		return
	}
	kind := map[string]string{"sources": "source", "policies": "policy", "owners": "owner", "versions": "version", "imports": "import", "proposals": "proposal"}[r.PathValue("kind")]
	source, cursor, limit, ok := h.page(r)
	if !ok || kind == "" {
		failure(w, shop.ErrInvalid)
		return
	}
	result, e := h.api.List(ctx, kind, source, cursor, limit)
	if e != nil {
		failure(w, e)
		return
	}
	write(w, 200, result)
}
func (h *Handler) releases(w http.ResponseWriter, r *http.Request) {
	ctx, ok := h.authenticate(w, r)
	if !ok {
		return
	}
	source, cursor, limit, ok := h.page(r)
	if !ok || source != "" {
		failure(w, shop.ErrInvalid)
		return
	}
	result, e := h.api.List(ctx, "release", r.PathValue("id"), cursor, limit)
	if e != nil {
		failure(w, e)
		return
	}
	write(w, 200, result)
}
func idem(r *http.Request) string {
	v := r.Header.Values("Idempotency-Key")
	if len(v) != 1 || len(v[0]) < 1 || len(v[0]) > 128 || strings.TrimSpace(v[0]) != v[0] {
		return ""
	}
	return v[0]
}
func (h *Handler) register(w http.ResponseWriter, r *http.Request) {
	ctx, ok := h.authenticate(w, r)
	if !ok {
		return
	}
	key := idem(r)
	if key == "" {
		failure(w, shop.ErrInvalid)
		return
	}
	var in shop.SourceInput
	if e := httpjson.DecodeRequest(w, r, h.cfg.MaxJSONBytes, &in); e != nil {
		failure(w, e)
		return
	}
	out, e := h.api.Register(ctx, in, key)
	if e != nil {
		failure(w, e)
		return
	}
	write(w, 201, out)
}
func (h *Handler) enable(w http.ResponseWriter, r *http.Request) {
	ctx, ok := h.authenticate(w, r)
	if !ok {
		return
	}
	var in struct {
		Revision int64 `json:"revision"`
		Enabled  *bool `json:"enabled"`
	}
	if e := httpjson.DecodeRequest(w, r, h.cfg.MaxJSONBytes, &in); e != nil {
		failure(w, e)
		return
	}
	if in.Revision <= 0 || in.Enabled == nil {
		failure(w, shop.ErrInvalid)
		return
	}
	out, e := h.api.SetEnabled(ctx, r.PathValue("id"), in.Revision, *in.Enabled)
	if e != nil {
		failure(w, e)
		return
	}
	write(w, 200, out)
}
func (h *Handler) check(w http.ResponseWriter, r *http.Request) {
	ctx, ok := h.authenticate(w, r)
	if !ok {
		return
	}
	key := idem(r)
	if key == "" {
		failure(w, shop.ErrInvalid)
		return
	}
	out, e := h.api.Start(ctx, shop.StartRequest{Action: "check", SourceID: r.PathValue("id"), IdempotencyKey: key})
	if e != nil {
		failure(w, e)
		return
	}
	write(w, 202, out)
}
func (h *Handler) startImport(w http.ResponseWriter, r *http.Request) {
	ctx, ok := h.authenticate(w, r)
	if !ok {
		return
	}
	key := idem(r)
	if key == "" {
		failure(w, shop.ErrInvalid)
		return
	}
	var in struct {
		ReleaseID int64  `json:"release_id"`
		Key       string `json:"key"`
		Version   string `json:"version"`
		Preview   *bool  `json:"preview"`
	}
	if e := httpjson.DecodeRequest(w, r, h.cfg.MaxJSONBytes, &in); e != nil {
		failure(w, e)
		return
	}
	if in.Preview == nil {
		failure(w, shop.ErrInvalid)
		return
	}
	out, e := h.api.Start(ctx, shop.StartRequest{Action: "import", SourceID: r.PathValue("id"), ReleaseID: in.ReleaseID, Key: in.Key, Version: in.Version, Preview: *in.Preview, IdempotencyKey: key})
	if e != nil {
		failure(w, e)
		return
	}
	write(w, 202, out)
}
func (h *Handler) policy(w http.ResponseWriter, r *http.Request) {
	ctx, ok := h.authenticate(w, r)
	if !ok {
		return
	}
	var in struct {
		Policy struct {
			Key          string `json:"key"`
			Enabled      *bool  `json:"enabled"`
			Channel      string `json:"channel"`
			MinInclusive string `json:"min_inclusive"`
			MaxExclusive string `json:"max_exclusive"`
			Revision     int64  `json:"revision"`
		} `json:"policy"`
		Revision *int64 `json:"revision"`
	}
	if e := httpjson.DecodeRequest(w, r, h.cfg.MaxJSONBytes, &in); e != nil {
		failure(w, e)
		return
	}
	if in.Policy.Key != r.PathValue("key") || in.Policy.Enabled == nil || in.Revision == nil || *in.Revision < 0 {
		failure(w, shop.ErrInvalid)
		return
	}
	policy := shop.Policy{Key: in.Policy.Key, Enabled: *in.Policy.Enabled, Channel: in.Policy.Channel,
		MinInclusive: in.Policy.MinInclusive, MaxExclusive: in.Policy.MaxExclusive, Revision: in.Policy.Revision}
	out, e := h.api.SetPolicy(ctx, policy, *in.Revision)
	if e != nil {
		failure(w, e)
		return
	}
	write(w, 200, out)
}
func (h *Handler) transfer(w http.ResponseWriter, r *http.Request) {
	ctx, ok := h.authenticate(w, r)
	if !ok {
		return
	}
	var in struct {
		Key      string `json:"key"`
		From     string `json:"from"`
		To       string `json:"to"`
		Revision int64  `json:"revision"`
	}
	if e := httpjson.DecodeRequest(w, r, h.cfg.MaxJSONBytes, &in); e != nil {
		failure(w, e)
		return
	}
	if e := h.api.Transfer(ctx, shop.TransferRequest{Key: in.Key, From: in.From, To: in.To, Revision: in.Revision}); e != nil {
		failure(w, e)
		return
	}
	write(w, 200, struct{}{})
}

func (h *Handler) draft(w http.ResponseWriter, r *http.Request) {
	ctx, ok := h.authenticate(w, r)
	if !ok {
		return
	}
	key := idem(r)
	if key == "" {
		failure(w, shop.ErrInvalid)
		return
	}
	var in struct {
		Revision  int64                   `json:"revision"`
		Candidate *featuretree.PageConfig `json:"candidate"`
	}
	if e := httpjson.DecodeRequest(w, r, h.cfg.MaxJSONBytes, &in); e != nil {
		failure(w, e)
		return
	}
	if in.Revision < 1 || in.Candidate == nil || in.Candidate.FormatVersion != featuretree.PageFormatVersion {
		failure(w, shop.ErrInvalid)
		return
	}
	out, e := h.api.Draft(ctx, shop.ProposalDraftRequest{ID: r.PathValue("id"), Revision: in.Revision, Candidate: *in.Candidate, IdempotencyKey: key})
	if e != nil {
		failure(w, e)
		return
	}
	write(w, 202, out)
}
func (h *Handler) apply(w http.ResponseWriter, r *http.Request) {
	ctx, ok := h.authenticate(w, r)
	if !ok {
		return
	}
	key := idem(r)
	if key == "" {
		failure(w, shop.ErrInvalid)
		return
	}
	var in struct {
		IDs []string `json:"ids"`
	}
	if e := httpjson.DecodeRequest(w, r, h.cfg.MaxJSONBytes, &in); e != nil {
		failure(w, e)
		return
	}
	out, e := h.api.Start(ctx, shop.StartRequest{Action: "apply", ProposalIDs: in.IDs, IdempotencyKey: key})
	if e != nil {
		failure(w, e)
		return
	}
	write(w, 202, out)
}
