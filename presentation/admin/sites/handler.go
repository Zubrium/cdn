// Package sitesapi adapts the typed Website contract to flat Admin HTTP routes.
package sitesapi

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Zubrium/cdn/pkg/contracts"
	website "github.com/Zubrium/cdn/pkg/contracts"
	"github.com/Zubrium/cdn/pkg/contracts/documentshell"
	"github.com/Zubrium/cdn/pkg/contracts/featuretree"
	mediaprofile "github.com/Zubrium/cdn/pkg/contracts/media"
	httpjson "github.com/Zubrium/cdn/pkg/json"
	adminhttpauth "github.com/Zubrium/cdn/presentation/httpauth"
)

const importPath = "/api/admin/feature-imports"
const apiPrefix = "/api/admin"

// PageRetirementAPI is the narrow process-local ingress to the trusted
// retirement workflow. The identity is taken from the URL; routes remain in
// server-owned composition state.
type PageRetirementAPI interface {
	RetirePage(context.Context, contracts.RetirePageRequest) (contracts.PageRetirement, error)
	GetPageRetirement(context.Context, contracts.PageRetirementQuery) (contracts.PageRetirement, error)
}

type SnapshotForkWorkflowStarter interface {
	Start(context.Context, contracts.WorkflowStartInput) (contracts.WorkflowStartReceipt, error)
}

type DocumentShellPublicationAPI interface {
	Publish(context.Context, contracts.DocumentShellPublicationRequest) (contracts.DocumentShellPublicationResponse, error)
	Status(context.Context, contracts.DocumentShellPublicationStatusRequest) (contracts.DocumentShellPublicationResponse, error)
	Retry(context.Context, contracts.DocumentShellPublicationRetryRequest) (contracts.DocumentShellPublicationRun, error)
}

type Config struct {
	MaxJSONBytes             int64
	DefaultPageSize          int
	MaxPageSize              int
	AllowedOrigins           []string
	Retirement               PageRetirementAPI
	SnapshotForkWorkflow     SnapshotForkWorkflowStarter
	DocumentShellPublication DocumentShellPublicationAPI
}

type Handler struct {
	website                  website.AdminWebsiteAPI
	retirement               PageRetirementAPI
	documentShellPublication DocumentShellPublicationAPI
	cfg                      Config
	auth                     *adminhttpauth.Transport
	mux                      *http.ServeMux
}

func NewHandler(api website.AdminWebsiteAPI, cfg Config) (*Handler, error) {
	if nilInterface(api) || cfg.MaxJSONBytes <= 0 || cfg.MaxJSONBytes > 16<<20 ||
		cfg.DefaultPageSize < 1 || cfg.MaxPageSize < cfg.DefaultPageSize || cfg.MaxPageSize > 500 {
		return nil, errors.New("invalid Website API configuration")
	}
	auth, err := adminhttpauth.New(cfg.AllowedOrigins)
	if err != nil {
		return nil, err
	}
	h := &Handler{website: api, retirement: cfg.Retirement, documentShellPublication: cfg.DocumentShellPublication, cfg: cfg, auth: auth, mux: http.NewServeMux()}
	h.mux.HandleFunc("POST "+importPath, h.beginImport)
	h.mux.HandleFunc("GET "+importPath+"/{id}", h.getImport)
	h.mux.HandleFunc("GET "+apiPrefix+"/features", h.listFeatureCatalog)
	h.mux.HandleFunc("GET "+apiPrefix+"/features/{featureID}/versions", h.listFeatureVersions)
	h.mux.HandleFunc("GET "+apiPrefix+"/features/{featureID}/versions/{version}", h.getFeatureVersion)
	h.mux.HandleFunc("GET "+apiPrefix+"/model", h.getContentModel)
	h.mux.HandleFunc("PUT "+apiPrefix+"/model", h.saveContentModel)
	h.mux.HandleFunc("GET "+apiPrefix+"/pages/{pageID}/snapshots/{snapshotID}/content-projection", h.getPagePlacementProjection)
	h.mux.HandleFunc("GET "+apiPrefix+"/pages", h.listPages)
	h.mux.HandleFunc("POST "+apiPrefix+"/pages", h.createPage)
	h.mux.HandleFunc("GET "+apiPrefix+"/site/document-shell", h.getDocumentShell)
	h.mux.HandleFunc("PUT "+apiPrefix+"/site/document-shell", h.saveDocumentShell)
	h.mux.HandleFunc("POST "+apiPrefix+"/site/document-shell/publications", h.publishDocumentShell)
	h.mux.HandleFunc("GET "+apiPrefix+"/site/document-shell/publications/{revision}", h.getDocumentShellPublication)
	h.mux.HandleFunc("POST "+apiPrefix+"/site/document-shell/publications/{revision}/runs/{runID}/retry", h.retryDocumentShellPublication)
	h.mux.HandleFunc("GET "+apiPrefix+"/pages/{pageID}", h.getPage)
	h.mux.HandleFunc("DELETE "+apiPrefix+"/pages/{pageID}", h.retirePage)
	h.mux.HandleFunc("GET "+apiPrefix+"/pages/{pageID}/retirement/{jobID}", h.getPageRetirement)
	h.mux.HandleFunc("GET "+apiPrefix+"/templates", h.listPageTemplates)
	h.mux.HandleFunc("POST "+apiPrefix+"/templates", h.createPageTemplate)
	h.mux.HandleFunc("GET "+apiPrefix+"/templates/{templateID}", h.getPageTemplate)
	h.mux.HandleFunc("PUT "+apiPrefix+"/templates/{templateID}", h.updatePageTemplate)
	h.mux.HandleFunc("POST "+apiPrefix+"/templates/{templateID}/shell-migrations", h.migratePageTemplateShell)
	h.mux.HandleFunc("DELETE "+apiPrefix+"/templates/{templateID}", h.deletePageTemplate)
	h.mux.HandleFunc("POST "+apiPrefix+"/pages/{pageID}/template-applications", h.applyPageTemplate)
	h.mux.HandleFunc("GET "+apiPrefix+"/snapshots", h.listSnapshots)
	h.mux.HandleFunc("POST "+apiPrefix+"/snapshots", h.createSnapshot)
	h.mux.HandleFunc("GET "+apiPrefix+"/snapshots/{snapshotID}", h.getSnapshot)
	h.mux.HandleFunc("GET "+apiPrefix+"/snapshots/{snapshotID}/design-system", h.getSnapshotDesignSystem)
	h.mux.HandleFunc("POST "+apiPrefix+"/snapshots/{snapshotID}/design-system", h.saveSnapshotDesignSystem)
	h.mux.HandleFunc("DELETE "+apiPrefix+"/snapshots/{snapshotID}", h.deleteSnapshot)
	h.mux.HandleFunc("POST "+apiPrefix+"/builds", h.buildSnapshot)
	h.mux.HandleFunc("GET "+apiPrefix+"/builds/{jobID}", h.getBuild)
	h.mux.HandleFunc("POST "+apiPrefix+"/media/derivatives", h.createMediaDerivative)
	h.mux.HandleFunc("GET "+apiPrefix+"/media/jobs/{jobID}", h.getMediaJob)
	return h, nil
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	h.mux.ServeHTTP(w, r)
}

func (h *Handler) beginImport(w http.ResponseWriter, r *http.Request) {
	ctx, ok := h.authenticate(w, r)
	if !ok {
		return
	}
	key, valid := readIdempotencyKey(r)
	if !valid {
		writeError(w, http.StatusBadRequest, "invalid_request")
		return
	}
	var request struct {
		SourceFileID   string `json:"source_file_id"`
		ExpectedSHA256 string `json:"expected_sha256,omitempty"`
	}
	if err := decodeJSON(w, r, h.cfg.MaxJSONBytes, &request); err != nil {
		writeDecodeError(w, err)
		return
	}
	request.SourceFileID = strings.TrimSpace(request.SourceFileID)
	if !validUUID(request.SourceFileID) || (request.ExpectedSHA256 != "" && !sha256Pattern.MatchString(request.ExpectedSHA256)) {
		writeError(w, http.StatusBadRequest, "invalid_request")
		return
	}
	job, err := h.website.BeginFeatureImport(ctx, website.AdminWebsiteImportFeatureRequest{
		SourceFileID: request.SourceFileID, ExpectedSHA256: strings.ToLower(request.ExpectedSHA256), IdempotencyKey: key,
	})
	if err != nil {
		writeEngineError(w, err)
		return
	}
	if !validID(job.ID) {
		writeError(w, http.StatusBadGateway, "unavailable")
		return
	}
	w.Header().Set("Location", importPath+"/"+job.ID)
	writeJSON(w, http.StatusAccepted, job)
}

func (h *Handler) getImport(w http.ResponseWriter, r *http.Request) {
	ctx, ok := h.authenticate(w, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	if !validID(id) {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	job, err := h.website.GetFeatureImport(ctx, id)
	if err != nil {
		writeEngineError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, job)
}

func (h *Handler) listFeatureCatalog(w http.ResponseWriter, r *http.Request) {
	ctx, ok := h.authenticate(w, r)
	if !ok {
		return
	}
	query, valid := readQuery(r, "cursor", "limit")
	if !valid || len(query["cursor"]) > 1024 {
		writeError(w, http.StatusBadRequest, "invalid_query")
		return
	}
	limit, valid := parseLimit(query["limit"], h.cfg)
	if !valid {
		writeError(w, http.StatusBadRequest, "invalid_query")
		return
	}
	page, err := h.website.ListFeatureCatalog(ctx, query["cursor"], limit)
	if err != nil {
		writeEngineError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, page)
}

func (h *Handler) listFeatureVersions(w http.ResponseWriter, r *http.Request) {
	ctx, ok := h.authenticate(w, r)
	if !ok {
		return
	}
	query, valid := readQuery(r, "cursor", "limit")
	featureID := r.PathValue("featureID")
	if !valid || !validID(featureID) || len(query["cursor"]) > 1024 {
		writeError(w, http.StatusBadRequest, "invalid_query")
		return
	}
	limit, valid := parseLimit(query["limit"], h.cfg)
	if !valid {
		writeError(w, http.StatusBadRequest, "invalid_query")
		return
	}
	page, err := h.website.ListFeatureVersions(ctx, featureID, query["cursor"], limit)
	if err != nil {
		writeEngineError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, page)
}

func (h *Handler) getFeatureVersion(w http.ResponseWriter, r *http.Request) {
	ctx, ok := h.authenticate(w, r)
	if !ok {
		return
	}
	featureID, version := r.PathValue("featureID"), r.PathValue("version")
	if !validID(featureID) || !validVersion(version) {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	value, err := h.website.GetFeatureVersion(ctx, featureID, version)
	if err != nil {
		writeEngineError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, value)
}

func (h *Handler) listPages(w http.ResponseWriter, r *http.Request) {
	ctx, ok := h.authenticate(w, r)
	if !ok {
		return
	}
	query, valid := readQuery(r, "cursor", "limit")
	if !valid || len(query["cursor"]) > 1024 {
		writeError(w, http.StatusBadRequest, "invalid_query")
		return
	}
	limit, valid := parseLimit(query["limit"], h.cfg)
	if !valid {
		writeError(w, http.StatusBadRequest, "invalid_query")
		return
	}
	page, err := h.website.ListPages(ctx, query["cursor"], limit)
	if err != nil {
		writeEngineError(w, err)
		return
	}
	if len(page.Items) > limit || len(page.NextCursor) > 1024 {
		writeError(w, http.StatusBadGateway, "unavailable")
		return
	}
	for _, value := range page.Items {
		if !validUUID(value.ID) || !validSnapshotName(value.Name) || !validUUID(value.LatestSnapshotID) || !validSnapshotState(value.LatestSnapshotState) || value.LatestSnapshotState != "ready" {
			writeError(w, http.StatusBadGateway, "unavailable")
			return
		}
	}
	writeJSON(w, http.StatusOK, page)
}

func (h *Handler) getPage(w http.ResponseWriter, r *http.Request) {
	ctx, ok := h.authenticate(w, r)
	if !ok {
		return
	}
	pageID := r.PathValue("pageID")
	if !validUUID(pageID) {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	value, err := h.website.GetPage(ctx, pageID)
	if err != nil {
		writeEngineError(w, err)
		return
	}
	if !validPageResponse(value, pageID) {
		writeError(w, http.StatusBadGateway, "unavailable")
		return
	}
	setSnapshotETag(w, value.Revision)
	writeJSON(w, http.StatusOK, value)
}

func (h *Handler) createPage(w http.ResponseWriter, r *http.Request) {
	ctx, ok := h.authenticate(w, r)
	if !ok {
		return
	}
	key, valid := readIdempotencyKey(r)
	if !valid {
		writeError(w, http.StatusBadRequest, "invalid_request")
		return
	}
	var input struct {
		Name             string                  `json:"name"`
		TemplateEnabled  bool                    `json:"template_enabled"`
		FeatureConfig    *featuretree.PageConfig `json:"feature_config,omitempty"`
		TemplateID       string                  `json:"template_id,omitempty"`
		TemplateRevision int64                   `json:"template_revision,omitempty"`
	}
	if err := decodeJSON(w, r, h.cfg.MaxJSONBytes, &input); err != nil {
		writeDecodeError(w, err)
		return
	}
	if !validSnapshotName(input.Name) || (input.TemplateID == "" && input.TemplateRevision != 0) ||
		(input.TemplateID != "" && (!validUUID(input.TemplateID) || input.TemplateRevision < 1)) {
		writeError(w, http.StatusBadRequest, "invalid_request")
		return
	}
	value, err := h.website.CreatePage(ctx, website.AdminWebsiteCreatePageRequest{
		Name: input.Name, TemplateID: input.TemplateID, TemplateEnabled: input.TemplateEnabled, FeatureConfig: input.FeatureConfig,
		TemplateRevision: input.TemplateRevision, IdempotencyKey: key,
	})
	if err != nil {
		writeEngineError(w, err)
		return
	}
	if !validPageResponse(value, value.ID) || value.LatestSnapshotState != "ready" {
		writeError(w, http.StatusBadGateway, "unavailable")
		return
	}
	w.Header().Set("Location", apiPrefix+"/pages/"+value.ID)
	writeJSON(w, http.StatusCreated, value)
}

func (h *Handler) retirePage(w http.ResponseWriter, r *http.Request) {
	ctx, ok := h.authenticate(w, r)
	if !ok {
		return
	}
	if h.retirement == nil {
		writeError(w, http.StatusServiceUnavailable, "unavailable")
		return
	}
	pageID := r.PathValue("pageID")
	if !validUUID(pageID) {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	ifMatch, ok := readIfMatch(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_request")
		return
	}
	key, ok := readIdempotencyKey(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_request")
		return
	}
	job, err := h.retirement.RetirePage(ctx, contracts.RetirePageRequest{
		PageID: pageID, IfMatch: ifMatch, IdempotencyKey: key,
	})
	if err != nil {
		writeRetirementError(w, err)
		return
	}
	if !validPageRetirement(job, pageID, "") {
		writeError(w, http.StatusBadGateway, "unavailable")
		return
	}
	w.Header().Set("Location", apiPrefix+"/pages/"+pageID+"/retirement/"+job.ID)
	writeJSON(w, http.StatusAccepted, job)
}

func (h *Handler) getPageRetirement(w http.ResponseWriter, r *http.Request) {
	ctx, ok := h.authenticate(w, r)
	if !ok {
		return
	}
	if h.retirement == nil {
		writeError(w, http.StatusServiceUnavailable, "unavailable")
		return
	}
	pageID, jobID := r.PathValue("pageID"), r.PathValue("jobID")
	if !validUUID(pageID) || !validUUID(jobID) {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	if _, ok := readQuery(r); !ok {
		writeError(w, http.StatusBadRequest, "invalid_request")
		return
	}
	job, err := h.retirement.GetPageRetirement(ctx, contracts.PageRetirementQuery{PageID: pageID, JobID: jobID})
	if err != nil {
		writeRetirementError(w, err)
		return
	}
	if !validPageRetirement(job, pageID, jobID) {
		writeError(w, http.StatusBadGateway, "unavailable")
		return
	}
	writeJSON(w, http.StatusOK, job)
}

func validPageResponse(value website.AdminWebsitePage, pageID string) bool {
	return validUUID(value.ID) && value.ID == pageID && validSnapshotName(value.Name) &&
		value.Revision >= 1 && (value.LifecycleState == "active" || value.LifecycleState == "retiring" || value.LifecycleState == "retired") &&
		(value.RetirementJobID == "" || validUUID(value.RetirementJobID)) &&
		validUUID(value.LatestSnapshotID) && validSnapshotState(value.LatestSnapshotState)
}

func validPageRetirement(value contracts.PageRetirement, pageID, jobID string) bool {
	if !validUUID(value.ID) || (jobID != "" && value.ID != jobID) || !validUUID(value.PageID) || value.PageID != pageID ||
		len(value.Routes) == 0 || len(value.Routes) > 64 {
		return false
	}
	switch value.State {
	case "queued", "running", "succeeded", "retryable_failed":
	default:
		return false
	}
	seen := make(map[string]struct{}, len(value.Routes))
	for _, route := range value.Routes {
		if !validUUID(route.RouteID) {
			return false
		}
		if _, duplicate := seen[route.RouteID]; duplicate {
			return false
		}
		seen[route.RouteID] = struct{}{}
		switch route.State {
		case "pending", "removed", "retryable_failed":
		default:
			return false
		}
	}
	return true
}

func readIfMatch(r *http.Request) (string, bool) {
	if r == nil {
		return "", false
	}
	value := strings.TrimSpace(r.Header.Get("If-Match"))
	if !ifMatchPattern.MatchString(value) {
		return "", false
	}
	return value, true
}

func writeRetirementError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, contracts.ErrInvalidRetirementRequest):
		writeError(w, http.StatusBadRequest, "invalid_request")
	case errors.Is(err, contracts.ErrRetirementNotFound):
		writeError(w, http.StatusNotFound, "not_found")
	case errors.Is(err, contracts.ErrRetirementConflict):
		writeError(w, http.StatusConflict, "conflict")
	default:
		writeError(w, http.StatusServiceUnavailable, "unavailable")
	}
}

func (h *Handler) listPageTemplates(w http.ResponseWriter, r *http.Request) {
	ctx, ok := h.authenticate(w, r)
	if !ok {
		return
	}
	query, valid := readQuery(r, "cursor", "limit")
	if !valid || len(query["cursor"]) > 1024 {
		writeError(w, http.StatusBadRequest, "invalid_query")
		return
	}
	limit, valid := parseLimit(query["limit"], h.cfg)
	if !valid {
		writeError(w, http.StatusBadRequest, "invalid_query")
		return
	}
	page, err := h.website.ListPageTemplates(ctx, query["cursor"], limit)
	if err != nil {
		writeEngineError(w, err)
		return
	}
	if len(page.Items) > limit || len(page.NextCursor) > 1024 {
		writeError(w, http.StatusBadGateway, "unavailable")
		return
	}
	for _, value := range page.Items {
		if !validPageTemplate(value, value.ID) {
			writeError(w, http.StatusBadGateway, "unavailable")
			return
		}
	}
	writeJSON(w, http.StatusOK, page)
}

func (h *Handler) getPageTemplate(w http.ResponseWriter, r *http.Request) {
	ctx, ok := h.authenticate(w, r)
	if !ok {
		return
	}
	templateID := r.PathValue("templateID")
	if !validUUID(templateID) {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	value, err := h.website.GetPageTemplate(ctx, templateID)
	if err != nil {
		writeEngineError(w, err)
		return
	}
	if !validPageTemplate(value, templateID) {
		writeError(w, http.StatusBadGateway, "unavailable")
		return
	}
	setSnapshotETag(w, value.Revision)
	writeJSON(w, http.StatusOK, value)
}

func (h *Handler) createPageTemplate(w http.ResponseWriter, r *http.Request) {
	ctx, ok := h.authenticate(w, r)
	if !ok {
		return
	}
	key, valid := readIdempotencyKey(r)
	if !valid {
		writeError(w, http.StatusBadRequest, "invalid_request")
		return
	}
	var input struct {
		Name          string                                        `json:"name"`
		Description   string                                        `json:"description"`
		Configuration website.AdminWebsitePageTemplateConfiguration `json:"configuration"`
	}
	if err := decodeJSON(w, r, h.cfg.MaxJSONBytes, &input); err != nil {
		writeDecodeError(w, err)
		return
	}
	if !validSnapshotName(input.Name) || len(input.Description) > 1000 || !validPageTemplateConfiguration(input.Configuration) {
		writeError(w, http.StatusBadRequest, "invalid_request")
		return
	}
	value, err := h.website.CreatePageTemplate(ctx, website.AdminWebsiteCreatePageTemplateRequest{
		Name: input.Name, Description: input.Description,
		Configuration: input.Configuration, IdempotencyKey: key,
	})
	if err != nil {
		writeEngineError(w, err)
		return
	}
	if !validPageTemplate(value, value.ID) || value.Revision != 1 {
		writeError(w, http.StatusBadGateway, "unavailable")
		return
	}
	w.Header().Set("Location", apiPrefix+"/templates/"+value.ID)
	setSnapshotETag(w, value.Revision)
	writeJSON(w, http.StatusCreated, value)
}

func (h *Handler) updatePageTemplate(w http.ResponseWriter, r *http.Request) {
	ctx, ok := h.authenticate(w, r)
	if !ok {
		return
	}
	templateID := r.PathValue("templateID")
	if !validUUID(templateID) {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	revision, status := parseIfMatchRevision(r.Header.Values("If-Match"))
	if status != 0 {
		writeError(w, status, "invalid_revision")
		return
	}
	var input struct {
		Name          string                                        `json:"name"`
		Description   string                                        `json:"description"`
		Configuration website.AdminWebsitePageTemplateConfiguration `json:"configuration"`
	}
	if err := decodeJSON(w, r, h.cfg.MaxJSONBytes, &input); err != nil {
		writeDecodeError(w, err)
		return
	}
	if !validSnapshotName(input.Name) || len(input.Description) > 1000 || !validPageTemplateConfiguration(input.Configuration) {
		writeError(w, http.StatusBadRequest, "invalid_request")
		return
	}
	value, err := h.website.UpdatePageTemplate(ctx, website.AdminWebsiteUpdatePageTemplateRequest{
		TemplateID: templateID, ExpectedRevision: revision,
		Name: input.Name, Description: input.Description, Configuration: input.Configuration,
	})
	if err != nil {
		writeEngineError(w, err)
		return
	}
	if !validPageTemplate(value, templateID) || value.Revision <= revision {
		writeError(w, http.StatusBadGateway, "unavailable")
		return
	}
	setSnapshotETag(w, value.Revision)
	writeJSON(w, http.StatusOK, value)
}

func (h *Handler) migratePageTemplateShell(w http.ResponseWriter, r *http.Request) {
	ctx, ok := h.authenticate(w, r)
	if !ok {
		return
	}
	templateID := r.PathValue("templateID")
	if !validUUID(templateID) {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	revision, status := parseIfMatchRevision(r.Header.Values("If-Match"))
	if status != 0 {
		writeError(w, status, "invalid_revision")
		return
	}
	var body struct {
		ExpectedShellDraftRevision *int64 `json:"expected_shell_draft_revision"`
		ExpectedShellDraftDigest   string `json:"expected_shell_draft_digest"`
	}
	if err := decodeJSON(w, r, h.cfg.MaxJSONBytes, &body); err != nil {
		writeDecodeError(w, err)
		return
	}
	if body.ExpectedShellDraftRevision == nil || *body.ExpectedShellDraftRevision < 0 || !sha256Pattern.MatchString(body.ExpectedShellDraftDigest) {
		writeError(w, http.StatusBadRequest, "invalid_request")
		return
	}
	input := website.AdminWebsiteMigratePageTemplateShellRequest{
		TemplateID: templateID, ExpectedRevision: revision,
		ExpectedShellDraftRevision: *body.ExpectedShellDraftRevision,
		ExpectedShellDraftDigest:   body.ExpectedShellDraftDigest,
	}
	value, err := h.website.MigratePageTemplateShell(ctx, input)
	if err != nil {
		writeEngineError(w, err)
		return
	}
	if !validPageTemplate(value, templateID) || value.Revision != revision+1 || value.Configuration.SchemaVersion != 3 || value.Configuration.DocumentShell == nil {
		writeError(w, http.StatusBadGateway, "unavailable")
		return
	}
	setSnapshotETag(w, value.Revision)
	writeJSON(w, http.StatusOK, value)
}

func (h *Handler) deletePageTemplate(w http.ResponseWriter, r *http.Request) {
	ctx, ok := h.authenticate(w, r)
	if !ok {
		return
	}
	templateID := r.PathValue("templateID")
	if !validUUID(templateID) {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	revision, status := parseIfMatchRevision(r.Header.Values("If-Match"))
	if status != 0 {
		writeError(w, status, "invalid_revision")
		return
	}
	if err := h.website.DeletePageTemplate(ctx, website.AdminWebsiteDeletePageTemplateRequest{TemplateID: templateID, ExpectedRevision: revision}); err != nil {
		writeEngineError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) applyPageTemplate(w http.ResponseWriter, r *http.Request) {
	ctx, ok := h.authenticate(w, r)
	if !ok {
		return
	}
	key, valid := readIdempotencyKey(r)
	if !valid {
		writeError(w, http.StatusBadRequest, "invalid_request")
		return
	}
	pageID := r.PathValue("pageID")
	if !validUUID(pageID) {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	var input website.AdminWebsiteApplyPageTemplateRequest
	if err := decodeJSON(w, r, h.cfg.MaxJSONBytes, &input); err != nil {
		writeDecodeError(w, err)
		return
	}
	if !validUUID(input.TemplateID) || input.TemplateRevision < 1 || !validUUID(input.ExpectedSnapshotID) ||
		input.ExpectedSnapshotRevision < 1 || !input.Confirmed {
		writeError(w, http.StatusBadRequest, "invalid_request")
		return
	}
	input.PageID, input.IdempotencyKey = pageID, key
	snapshot, err := h.website.ApplyPageTemplate(ctx, input)
	if err != nil {
		writeEngineError(w, err)
		return
	}
	if snapshot.PageID != pageID || !validUUID(snapshot.ID) || snapshot.ParentID != input.ExpectedSnapshotID || snapshot.Revision < 1 || snapshot.State != "provisioning" || snapshot.Payload == nil || !validSnapshotPayload(*snapshot.Payload) {
		writeError(w, http.StatusBadGateway, "unavailable")
		return
	}
	if nilInterface(h.cfg.SnapshotForkWorkflow) {
		writeError(w, http.StatusServiceUnavailable, "unavailable")
		return
	}
	payload, marshalErr := json.Marshal(website.AdminWebsiteSnapshotForkWorkflowPayload{
		SourceSnapshotID: input.ExpectedSnapshotID, TargetSnapshotID: snapshot.ID,
		TargetSnapshotRevision: snapshot.Revision,
	})
	if marshalErr != nil {
		writeError(w, http.StatusServiceUnavailable, "unavailable")
		return
	}
	_, err = h.cfg.SnapshotForkWorkflow.Start(r.Context(), contracts.WorkflowStartInput{
		OperationID: "snapshot.fork.start", ContractVersion: 1,
		IdempotencyKey: "snapshot-template-apply:" + digestText(key), Payload: payload,
	})
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "unavailable")
		return
	}
	w.Header().Set("Location", apiPrefix+"/snapshots/"+snapshot.ID)
	setSnapshotETag(w, snapshot.Revision)
	writeJSON(w, http.StatusAccepted, snapshot)
}

func validPageTemplate(value website.AdminWebsitePageTemplate, templateID string) bool {
	return validUUID(value.ID) && value.ID == templateID && validSnapshotName(value.Name) &&
		utf8.ValidString(value.Description) && len(value.Description) <= 1000 && value.Revision >= 1 &&
		sha256Pattern.MatchString(value.Digest) && validStoredPageTemplateConfiguration(value.Configuration)
}

func validPageTemplateConfiguration(value website.AdminWebsitePageTemplateConfiguration) bool {
	if value.SchemaVersion != 3 || value.DocumentShell == nil || documentshell.Validate(*value.DocumentShell) != nil {
		return false
	}
	return validPageTemplateConfigurationFields(value)
}

func validStoredPageTemplateConfiguration(value website.AdminWebsitePageTemplateConfiguration) bool {
	if value.SchemaVersion == 2 {
		return value.DocumentShell == nil && value.CustomFields != nil && validPageTemplateConfigurationFields(value)
	}
	return validPageTemplateConfiguration(value)
}

func validPageTemplateConfigurationFields(value website.AdminWebsitePageTemplateConfiguration) bool {
	if value.FeaturePins == nil || value.CustomFields == nil || value.Payload.DesignSystem != nil || !validSnapshotPayload(value.Payload) {
		return false
	}
	for key, version := range value.FeaturePins {
		if !validID(key) || !validVersion(version) {
			return false
		}
	}
	for _, slot := range value.PlacementSlots {
		if !validText(slot.ID, 128) || !validText(slot.Label, 120) {
			return false
		}
	}
	return true
}

func validText(value string, max int) bool {
	return utf8.ValidString(value) && strings.TrimSpace(value) == value && utf8.RuneCountInString(value) > 0 && utf8.RuneCountInString(value) <= max
}

func (h *Handler) getContentModel(w http.ResponseWriter, r *http.Request) {
	ctx, ok := h.authenticate(w, r)
	if !ok {
		return
	}
	schema, err := h.website.GetContentModel(ctx)
	if err != nil {
		writeEngineError(w, err)
		return
	}
	if !schema.VerifyDigest() || !validUniqueJSONObject(schema.DataModel, 1<<20) {
		writeError(w, http.StatusBadGateway, "unavailable")
		return
	}
	w.Header().Set("ETag", `"`+strconv.FormatInt(schema.ModelRevision, 10)+`"`)
	writeJSON(w, http.StatusOK, schema)
}

func (h *Handler) saveContentModel(w http.ResponseWriter, r *http.Request) {
	ctx, ok := h.authenticate(w, r)
	if !ok {
		return
	}
	var request website.AdminWebsiteSaveContentModelRequest
	if err := decodeJSON(w, r, h.cfg.MaxJSONBytes, &request); err != nil {
		writeDecodeError(w, err)
		return
	}
	if request.ExpectedRevision < 0 || !validUniqueJSONObject(request.DataModel, 1<<20) {
		writeError(w, http.StatusBadRequest, "invalid_request")
		return
	}
	schema, err := h.website.SaveContentModel(ctx, request)
	if err != nil {
		writeEngineError(w, err)
		return
	}
	if !schema.VerifyDigest() || schema.ModelRevision != request.ExpectedRevision+1 || !validUniqueJSONObject(schema.DataModel, 1<<20) {
		writeError(w, http.StatusBadGateway, "unavailable")
		return
	}
	w.Header().Set("ETag", `"`+strconv.FormatInt(schema.ModelRevision, 10)+`"`)
	writeJSON(w, http.StatusOK, schema)
}

func (h *Handler) getPagePlacementProjection(w http.ResponseWriter, r *http.Request) {
	ctx, ok := h.authenticate(w, r)
	if !ok {
		return
	}
	pageID, snapshotID := r.PathValue("pageID"), r.PathValue("snapshotID")
	if !validPageID(pageID) || !validUUID(snapshotID) {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	projection, err := h.website.GetPagePlacementProjection(ctx, pageID, snapshotID)
	if err != nil {
		writeEngineError(w, err)
		return
	}
	if projection.PageID != pageID || projection.PageSnapshotID != snapshotID || !projection.VerifyDigest() {
		writeError(w, http.StatusBadGateway, "unavailable")
		return
	}
	writeJSON(w, http.StatusOK, projection)
}

func (h *Handler) getSnapshot(w http.ResponseWriter, r *http.Request) {
	ctx, ok := h.authenticate(w, r)
	if !ok {
		return
	}
	snapshotID := r.PathValue("snapshotID")
	if !validID(snapshotID) {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	value, err := h.website.GetSnapshot(ctx, snapshotID)
	if err != nil {
		writeEngineError(w, err)
		return
	}
	if value.ID != snapshotID || !validPageID(value.PageID) || !validSnapshotName(value.Name) || value.Sequence < 1 || value.Revision < 1 || !validSnapshotState(value.State) ||
		value.Payload == nil || !validSnapshotPayload(*value.Payload) {
		writeError(w, http.StatusBadGateway, "unavailable")
		return
	}
	setSnapshotETag(w, value.Revision)
	writeJSON(w, http.StatusOK, value)
}

func (h *Handler) listSnapshots(w http.ResponseWriter, r *http.Request) {
	ctx, ok := h.authenticate(w, r)
	if !ok {
		return
	}
	query, valid := readQuery(r, "page_id", "cursor", "limit")
	if !valid || (query["page_id"] != "" && !validPageID(query["page_id"])) || len(query["cursor"]) > 1024 {
		writeError(w, http.StatusBadRequest, "invalid_query")
		return
	}
	limit, valid := parseLimit(query["limit"], h.cfg)
	if !valid {
		writeError(w, http.StatusBadRequest, "invalid_query")
		return
	}
	page, err := h.website.ListSnapshots(ctx, query["page_id"], query["cursor"], limit)
	if err != nil {
		writeEngineError(w, err)
		return
	}
	if len(page.Items) > limit || len(page.NextCursor) > 1024 {
		writeError(w, http.StatusBadGateway, "unavailable")
		return
	}
	for _, snapshot := range page.Items {
		if !validID(snapshot.ID) || !validPageID(snapshot.PageID) ||
			(query["page_id"] != "" && snapshot.PageID != query["page_id"]) ||
			!validSnapshotName(snapshot.Name) || snapshot.Sequence < 1 || snapshot.Revision < 1 || !validSnapshotState(snapshot.State) {
			writeError(w, http.StatusBadGateway, "unavailable")
			return
		}
	}
	writeJSON(w, http.StatusOK, page)
}

func (h *Handler) createSnapshot(w http.ResponseWriter, r *http.Request) {
	ctx, ok := h.authenticate(w, r)
	if !ok {
		return
	}
	key, valid := readIdempotencyKey(r)
	if !valid {
		writeError(w, http.StatusBadRequest, "invalid_request")
		return
	}
	var input website.AdminWebsiteCreateSnapshotRequest
	if err := decodeJSON(w, r, h.cfg.MaxJSONBytes, &input); err != nil {
		writeDecodeError(w, err)
		return
	}
	if !validPageID(input.PageID) || (input.ParentID != "" && !validUUID(input.ParentID)) ||
		(input.ParentID == "" && input.ExpectedRevision != 0) ||
		(input.ParentID != "" && input.ExpectedRevision < 1) ||
		!validSnapshotName(input.Name) || !validSnapshotPayload(input.Payload) {
		writeError(w, http.StatusBadRequest, "invalid_request")
		return
	}
	input.IdempotencyKey = key
	h.writeCreatedSnapshot(w, r, ctx, input)
}

func (h *Handler) writeCreatedSnapshot(w http.ResponseWriter, r *http.Request, ctx context.Context, input website.AdminWebsiteCreateSnapshotRequest) {
	if input.ParentID != "" && nilInterface(h.cfg.SnapshotForkWorkflow) {
		writeError(w, http.StatusServiceUnavailable, "unavailable")
		return
	}
	value, err := h.website.CreateSnapshot(ctx, input)
	if err != nil {
		writeEngineError(w, err)
		return
	}
	expectedState := "ready"
	if input.ParentID != "" {
		expectedState = "provisioning"
	}
	if !validUUID(value.ID) || value.PageID != input.PageID || value.ParentID != input.ParentID || value.Name != input.Name || value.Sequence < 1 || value.Revision < 1 || (value.State != expectedState && value.State != "ready") ||
		value.Payload == nil || !validSnapshotPayload(*value.Payload) {
		writeError(w, http.StatusBadGateway, "unavailable")
		return
	}
	status := http.StatusCreated
	if value.State == "provisioning" {
		payload, marshalErr := json.Marshal(website.AdminWebsiteSnapshotForkWorkflowPayload{
			SourceSnapshotID: input.ParentID, TargetSnapshotID: value.ID,
			TargetSnapshotRevision: value.Revision,
		})
		if marshalErr != nil {
			writeError(w, http.StatusServiceUnavailable, "unavailable")
			return
		}
		_, err := h.cfg.SnapshotForkWorkflow.Start(r.Context(), contracts.WorkflowStartInput{
			OperationID: "snapshot.fork.start", ContractVersion: 1,
			IdempotencyKey: "snapshot-fork:" + digestText(input.IdempotencyKey), Payload: payload,
		})
		if err != nil {
			writeError(w, http.StatusServiceUnavailable, "unavailable")
			return
		}
		status = http.StatusAccepted
	}
	w.Header().Set("Location", apiPrefix+"/snapshots/"+value.ID)
	setSnapshotETag(w, value.Revision)
	writeJSON(w, status, value)
}

func digestText(value string) string {
	digest := sha256.Sum256([]byte(value))
	return hex.EncodeToString(digest[:])
}

func (h *Handler) deleteSnapshot(w http.ResponseWriter, r *http.Request) {
	ctx, ok := h.authenticate(w, r)
	if !ok {
		return
	}
	snapshotID := r.PathValue("snapshotID")
	if !validID(snapshotID) {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	revision, status := parseIfMatchRevision(r.Header.Values("If-Match"))
	if status != 0 {
		writeError(w, status, "invalid_revision")
		return
	}
	if err := h.website.DeleteSnapshot(ctx, website.AdminWebsiteDeleteSnapshotRequest{SnapshotID: snapshotID, ExpectedRevision: revision}); err != nil {
		writeEngineError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func validSnapshotName(value string) bool {
	if !utf8.ValidString(value) || strings.TrimSpace(value) != value || utf8.RuneCountInString(value) < 1 || utf8.RuneCountInString(value) > 120 {
		return false
	}
	for _, char := range value {
		if unicode.IsControl(char) {
			return false
		}
	}
	return true
}

func validSnapshotState(value string) bool {
	return value == "provisioning" || value == "ready" || value == "failed"
}

func validPageID(value string) bool {
	return validUUID(value)
}

func validSnapshotPayload(payload website.AdminWebsiteSnapshotPayload) bool {
	return validUniqueJSONObject(payload.Config, 8<<20) && validUniqueJSONObject(payload.Metadata, 1<<20)
}

func validUniqueJSONObject(raw []byte, maxBytes int) bool {
	return httpjson.ValidObject(raw, maxBytes)
}

func parseIfMatchRevision(values []string) (int64, int) {
	if len(values) == 0 {
		return 0, http.StatusPreconditionRequired
	}
	if len(values) != 1 {
		return 0, http.StatusBadRequest
	}
	value := values[0]
	if len(value) < 3 || value[0] != '"' || value[len(value)-1] != '"' {
		return 0, http.StatusBadRequest
	}
	raw := value[1 : len(value)-1]
	if raw == "" || raw[0] == '0' {
		return 0, http.StatusBadRequest
	}
	revision, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || revision < 1 || strconv.FormatInt(revision, 10) != raw {
		return 0, http.StatusBadRequest
	}
	return revision, 0
}

func setSnapshotETag(w http.ResponseWriter, revision int64) {
	w.Header().Set("ETag", `"`+strconv.FormatInt(revision, 10)+`"`)
}

func (h *Handler) buildSnapshot(w http.ResponseWriter, r *http.Request) {
	ctx, ok := h.authenticate(w, r)
	if !ok {
		return
	}
	key, valid := readIdempotencyKey(r)
	if !valid {
		writeError(w, http.StatusBadRequest, "invalid_request")
		return
	}
	var input struct {
		SnapshotID               string `json:"snapshot_id"`
		ExpectedSnapshotRevision int64  `json:"expected_snapshot_revision"`
		RouteID                  string `json:"route_id"`
		Locale                   string `json:"locale"`
	}
	if err := decodeJSON(w, r, h.cfg.MaxJSONBytes, &input); err != nil {
		writeDecodeError(w, err)
		return
	}
	if !validID(input.SnapshotID) || input.ExpectedSnapshotRevision < 1 || !validID(input.RouteID) || !validBuildLocale(input.Locale) {
		writeError(w, http.StatusBadRequest, "invalid_request")
		return
	}
	job, err := h.website.BuildSnapshot(ctx, website.AdminWebsiteBuildSnapshotRequest{
		SnapshotID: input.SnapshotID, ExpectedSnapshotRevision: input.ExpectedSnapshotRevision,
		RouteID: input.RouteID, Locale: input.Locale, IdempotencyKey: key,
	})
	if err != nil {
		writeEngineError(w, err)
		return
	}
	if !validID(job.ID) {
		writeError(w, http.StatusBadGateway, "unavailable")
		return
	}
	w.Header().Set("Location", apiPrefix+"/builds/"+job.ID)
	writeJSON(w, http.StatusAccepted, job)
}

func (h *Handler) getBuild(w http.ResponseWriter, r *http.Request) {
	ctx, ok := h.authenticate(w, r)
	if !ok {
		return
	}
	jobID := r.PathValue("jobID")
	if !validID(jobID) {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	job, err := h.website.GetBuild(ctx, jobID)
	if err != nil {
		writeEngineError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, job)
}

func (h *Handler) createMediaDerivative(w http.ResponseWriter, r *http.Request) {
	ctx, ok := h.authenticate(w, r)
	if !ok {
		return
	}
	key, valid := readIdempotencyKey(r)
	if !valid {
		writeError(w, http.StatusBadRequest, "invalid_request")
		return
	}
	var input website.AdminWebsiteCreateDerivativeRequest
	if err := decodeJSON(w, r, h.cfg.MaxJSONBytes, &input); err != nil {
		writeDecodeError(w, err)
		return
	}
	if !mediaprofile.ValidPreparationTarget(input.SnapshotID, input.PlacementID, input.FeatureKey, input.FeatureVersion) ||
		(input.SchemaKind != "arguments" && input.SchemaKind != "dataInputs") || !validFieldPath(input.FieldPath) || !validUUID(input.SourceFileID) {
		writeError(w, http.StatusBadRequest, "invalid_request")
		return
	}
	input.IdempotencyKey = key
	job, err := h.website.CreateMediaDerivative(ctx, input)
	if err != nil {
		writeEngineError(w, err)
		return
	}
	if !validID(job.ID) {
		writeError(w, http.StatusBadGateway, "unavailable")
		return
	}
	w.Header().Set("Location", apiPrefix+"/media/jobs/"+job.ID)
	writeJSON(w, http.StatusAccepted, job)
}

func (h *Handler) getMediaJob(w http.ResponseWriter, r *http.Request) {
	ctx, ok := h.authenticate(w, r)
	if !ok {
		return
	}
	jobID := r.PathValue("jobID")
	if !validID(jobID) {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	job, err := h.website.GetMediaJob(ctx, jobID)
	if err != nil {
		writeEngineError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, job)
}

func (h *Handler) authenticate(w http.ResponseWriter, r *http.Request) (context.Context, bool) {
	credential, err := adminhttpauth.Resolve(r)
	if err != nil {
		if errors.Is(err, adminhttpauth.ErrAmbiguous) {
			writeError(w, http.StatusBadRequest, "ambiguous_authentication")
		} else {
			writeError(w, http.StatusUnauthorized, "unauthorized")
		}
		return nil, false
	}
	var ctx context.Context
	if credential.Session {
		if err := h.auth.ValidateSessionRequest(r); err != nil {
			writeError(w, http.StatusForbidden, "csrf_forbidden")
			return nil, false
		}
		ctx, err = h.website.AuthenticateSession(r.Context(), credential.Value)
	} else {
		ctx, err = h.website.Authenticate(r.Context(), credential.Value)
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

var sha256Pattern = regexp.MustCompile(`^[a-fA-F0-9]{64}$`)

func validIdempotencyKey(value string) bool {
	if len(value) < 16 || len(value) > 128 {
		return false
	}
	for _, char := range value {
		if (char >= 'a' && char <= 'z') || (char >= 'A' && char <= 'Z') || (char >= '0' && char <= '9') || strings.ContainsRune("-_.:", char) {
			continue
		}
		return false
	}
	return true
}

func readIdempotencyKey(r *http.Request) (string, bool) {
	if r == nil {
		return "", false
	}
	values := r.Header.Values("Idempotency-Key")
	if len(values) != 1 || !validIdempotencyKey(values[0]) {
		return "", false
	}
	return values[0], true
}

func validBuildLocale(locale string) bool {
	if len(locale) < 2 || len(locale) > 64 {
		return false
	}
	for _, char := range locale {
		if unicode.IsSpace(char) || unicode.IsControl(char) {
			return false
		}
	}
	return true
}

func decodeJSON(w http.ResponseWriter, r *http.Request, maxBytes int64, target any) error {
	err := httpjson.DecodeRequest(w, r, maxBytes, target)
	switch {
	case errors.Is(err, httpjson.ErrTooLarge):
		return website.ErrAdminWebsiteTooLarge
	case errors.Is(err, httpjson.ErrInvalid):
		return website.ErrAdminWebsiteInvalid
	default:
		return err
	}
}

func writeEngineError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, website.ErrAdminWebsiteUnauthorized):
		writeError(w, http.StatusUnauthorized, "unauthorized")
	case errors.Is(err, website.ErrAdminWebsiteForbidden):
		writeError(w, http.StatusForbidden, "forbidden")
	case errors.Is(err, website.ErrAdminWebsiteNotFound):
		writeError(w, http.StatusNotFound, "not_found")
	case errors.Is(err, website.ErrAdminWebsiteConflict):
		writeError(w, http.StatusConflict, "conflict")
	case errors.Is(err, website.ErrAdminWebsiteTooLarge):
		writeError(w, http.StatusRequestEntityTooLarge, "too_large")
	case errors.Is(err, website.ErrAdminWebsiteInvalid):
		writeError(w, http.StatusBadRequest, "invalid_request")
	default:
		writeError(w, http.StatusServiceUnavailable, "unavailable")
	}
}

func writeDecodeError(w http.ResponseWriter, err error) {
	if errors.Is(err, website.ErrAdminWebsiteTooLarge) {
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

func readQuery(r *http.Request, allowed ...string) (map[string]string, bool) {
	allow := make(map[string]struct{}, len(allowed))
	for _, key := range allowed {
		allow[key] = struct{}{}
	}
	values := r.URL.Query()
	for key, items := range values {
		if _, ok := allow[key]; !ok || len(items) != 1 {
			return nil, false
		}
	}
	result := make(map[string]string, len(allowed))
	for _, key := range allowed {
		value := values.Get(key)
		if value != strings.TrimSpace(value) {
			return nil, false
		}
		result[key] = value
	}
	return result, true
}

func parseLimit(value string, config Config) (int, bool) {
	if value == "" {
		return config.DefaultPageSize, true
	}
	limit, err := strconv.Atoi(value)
	return limit, err == nil && limit > 0 && limit <= config.MaxPageSize
}

func validID(value string) bool {
	if value == "" || len(value) > 128 {
		return false
	}
	for _, char := range value {
		if (char >= 'a' && char <= 'z') || (char >= 'A' && char <= 'Z') || (char >= '0' && char <= '9') || strings.ContainsRune("_-.", char) {
			continue
		}
		return false
	}
	return true
}

func validUUID(value string) bool {
	return uuidPattern.MatchString(value)
}

func validFieldPath(value string) bool {
	if value == "" || len(value) > 512 || value[0] != '/' || strings.Contains(value, "//") ||
		strings.ContainsAny(value, "\x00\r\n\\") {
		return false
	}
	segments := strings.Split(strings.TrimPrefix(value, "/"), "/")
	if len(segments) == 0 || len(segments) > 128 {
		return false
	}
	for _, segment := range segments {
		if segment == "" || len(segment) > 128 {
			return false
		}
	}
	return true
}

var uuidPattern = regexp.MustCompile(`(?i)^[0-9a-f]{8}-[0-9a-f]{4}-[1-8][0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)
var ifMatchPattern = regexp.MustCompile(`^"[1-9][0-9]*"$`)

func validVersion(value string) bool {
	return value != "" && len(value) <= 128 && versionPattern.MatchString(value)
}

var versionPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.+_-]*$`)

func nilInterface(value any) bool {
	if value == nil {
		return true
	}
	reflected := reflect.ValueOf(value)
	switch reflected.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Ptr, reflect.Slice:
		return reflected.IsNil()
	default:
		return false
	}
}
