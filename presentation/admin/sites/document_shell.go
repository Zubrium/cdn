package sitesapi

import (
	"net/http"
	"regexp"
	"strconv"
	"strings"

	website "github.com/Zubrium/cdn/pkg/contracts"
	"github.com/Zubrium/cdn/pkg/contracts/documentshell"
)

var documentShellPublicationStatePattern = regexp.MustCompile(`^(starting|pending|running|built|success|failed)$`)

func (h *Handler) getDocumentShell(w http.ResponseWriter, r *http.Request) {
	ctx, ok := h.authenticate(w, r)
	if !ok {
		return
	}
	shell, err := h.website.GetDocumentShell(ctx)
	if err != nil {
		writeEngineError(w, err)
		return
	}
	if !validDocumentShellResponse(shell) {
		writeError(w, http.StatusBadGateway, "unavailable")
		return
	}
	setSnapshotETag(w, shell.DraftRevision)
	writeJSON(w, http.StatusOK, shell)
}

func (h *Handler) saveDocumentShell(w http.ResponseWriter, r *http.Request) {
	ctx, ok := h.authenticate(w, r)
	if !ok {
		return
	}
	idempotencyKey, valid := readIdempotencyKey(r)
	if !valid {
		writeError(w, http.StatusBadRequest, "invalid_request")
		return
	}
	revision, status := parseIfMatchDocumentShellRevision(r.Header.Values("If-Match"))
	if status != 0 {
		writeError(w, status, "invalid_revision")
		return
	}
	var body struct {
		Configuration documentshell.DocumentShell `json:"configuration"`
	}
	if err := decodeJSON(w, r, h.cfg.MaxJSONBytes, &body); err != nil {
		writeDecodeError(w, err)
		return
	}
	if err := documentshell.Validate(body.Configuration); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request")
		return
	}
	shell, err := h.website.SaveDocumentShell(ctx, website.AdminWebsiteSaveDocumentShellRequest{
		ExpectedRevision: revision, Configuration: body.Configuration, IdempotencyKey: idempotencyKey,
	})
	if err != nil {
		writeEngineError(w, err)
		return
	}
	if !validDocumentShellResponse(shell) || shell.DraftRevision <= revision {
		writeError(w, http.StatusBadGateway, "unavailable")
		return
	}
	setSnapshotETag(w, shell.DraftRevision)
	writeJSON(w, http.StatusOK, shell)
}

func (h *Handler) publishDocumentShell(w http.ResponseWriter, r *http.Request) {
	ctx, ok := h.authenticate(w, r)
	if !ok {
		return
	}
	if nilInterface(h.documentShellPublication) {
		writeError(w, http.StatusServiceUnavailable, "unavailable")
		return
	}
	idempotencyKey, valid := readIdempotencyKey(r)
	if !valid {
		writeError(w, http.StatusBadRequest, "invalid_request")
		return
	}
	draftRevision, status := parseIfMatchDocumentShellRevision(r.Header.Values("If-Match"))
	if status != 0 {
		writeError(w, status, "invalid_revision")
		return
	}
	var body struct {
		ExpectedPublishedRevision int64 `json:"expected_published_revision"`
	}
	if err := decodeJSON(w, r, h.cfg.MaxJSONBytes, &body); err != nil {
		writeDecodeError(w, err)
		return
	}
	if body.ExpectedPublishedRevision < 0 {
		writeError(w, http.StatusBadRequest, "invalid_request")
		return
	}
	shell, err := h.website.PublishDocumentShell(ctx, website.AdminWebsitePublishDocumentShellRequest{
		ExpectedDraftRevision: draftRevision, ExpectedPublishedRevision: body.ExpectedPublishedRevision, IdempotencyKey: idempotencyKey,
	})
	if err != nil {
		writeEngineError(w, err)
		return
	}
	if !validDocumentShellResponse(shell) || shell.PublishedRevision != draftRevision {
		writeError(w, http.StatusBadGateway, "unavailable")
		return
	}
	publication, err := h.documentShellPublication.Publish(ctx, website.DocumentShellPublicationRequest{
		Revision: shell.PublishedRevision, Digest: shell.PublishedDigest, IdempotencyKey: idempotencyKey,
	})
	if err != nil {
		writeEngineError(w, err)
		return
	}
	if !validDocumentShellPublication(publication, shell.PublishedRevision, shell.PublishedDigest) {
		writeError(w, http.StatusBadGateway, "unavailable")
		return
	}
	w.Header().Set("ETag", `"`+strconv.FormatInt(shell.DraftRevision, 10)+`"`)
	writeJSON(w, http.StatusAccepted, struct {
		Shell       website.AdminWebsiteDocumentShell        `json:"shell"`
		Publication website.DocumentShellPublicationResponse `json:"publication"`
	}{shell, publication})
}

func (h *Handler) getDocumentShellPublication(w http.ResponseWriter, r *http.Request) {
	ctx, ok := h.authenticate(w, r)
	if !ok {
		return
	}
	revision, valid := parseDocumentShellPublicationRevision(r.PathValue("revision"))
	if !valid {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	shell, err := h.website.GetDocumentShell(ctx)
	if err != nil {
		writeEngineError(w, err)
		return
	}
	if revision != shell.PublishedRevision {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	if nilInterface(h.documentShellPublication) {
		writeError(w, http.StatusServiceUnavailable, "unavailable")
		return
	}
	publication, err := h.documentShellPublication.Status(ctx, website.DocumentShellPublicationStatusRequest{Revision: revision, Digest: shell.PublishedDigest})
	if err != nil {
		writeEngineError(w, err)
		return
	}
	if !validDocumentShellPublication(publication, revision, shell.PublishedDigest) {
		writeError(w, http.StatusBadGateway, "unavailable")
		return
	}
	writeJSON(w, http.StatusOK, publication)
}

func (h *Handler) retryDocumentShellPublication(w http.ResponseWriter, r *http.Request) {
	ctx, ok := h.authenticate(w, r)
	if !ok {
		return
	}
	if nilInterface(h.documentShellPublication) {
		writeError(w, http.StatusServiceUnavailable, "unavailable")
		return
	}
	key, valid := readIdempotencyKey(r)
	if !valid {
		writeError(w, http.StatusBadRequest, "invalid_request")
		return
	}
	revision, valid := parseDocumentShellPublicationRevision(r.PathValue("revision"))
	if !valid || !validUUID(r.PathValue("runID")) {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	expectedDraftRevision, status := parseIfMatchDocumentShellRevision(r.Header.Values("If-Match"))
	if status != 0 {
		writeError(w, status, "invalid_revision")
		return
	}
	shell, err := h.website.AuthorizeDocumentShellRetry(ctx, revision, expectedDraftRevision)
	if err != nil {
		writeEngineError(w, err)
		return
	}
	result, err := h.documentShellPublication.Retry(ctx, website.DocumentShellPublicationRetryRequest{
		Revision: revision, Digest: shell.PublishedDigest, RunID: r.PathValue("runID"), IdempotencyKey: key,
	})
	if err != nil {
		writeEngineError(w, err)
		return
	}
	if !validDocumentShellPublicationRun(result) || result.Revision != revision || result.Digest != shell.PublishedDigest || result.RunID != r.PathValue("runID") {
		writeError(w, http.StatusBadGateway, "unavailable")
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func parseDocumentShellPublicationRevision(value string) (int64, bool) {
	revision, err := strconv.ParseInt(value, 10, 64)
	return revision, err == nil && revision > 0 && strconv.FormatInt(revision, 10) == value
}

func validDocumentShellPublication(value website.DocumentShellPublicationResponse, revision int64, digest string) bool {
	if value.Revision != revision || !sha256Pattern.MatchString(value.Digest) || digest != "" && value.Digest != digest || value.Runs == nil || len(value.Runs) > 256 {
		return false
	}
	for _, run := range value.Runs {
		if !validDocumentShellPublicationRun(run) || run.Revision != revision || run.Digest != value.Digest {
			return false
		}
	}
	return true
}

func validDocumentShellPublicationRun(value website.DocumentShellPublicationRun) bool {
	if value.Revision < 1 || !sha256Pattern.MatchString(value.Digest) || value.Locale == "" || len(value.Locale) > 64 ||
		!documentShellPublicationStatePattern.MatchString(value.State) || value.Targets == nil || len(value.Targets) > 256 ||
		value.RunID != "" && !validUUID(value.RunID) || value.WorkflowStarted && value.RunID == "" {
		return false
	}
	for _, target := range value.Targets {
		if !validUUID(target.RouteID) || target.Locale != value.Locale || !documentShellPublicationStatePattern.MatchString(target.State) ||
			target.BuildID != "" && !validUUID(target.BuildID) || target.ArtifactManifestFileID != "" && !validUUID(target.ArtifactManifestFileID) ||
			target.ErrorCode != "" && (len(target.ErrorCode) > 64 || strings.ContainsAny(target.ErrorCode, " \t\r\n")) {
			return false
		}
	}
	return true
}

func parseIfMatchDocumentShellRevision(values []string) (int64, int) {
	if len(values) == 0 {
		return 0, http.StatusPreconditionRequired
	}
	if len(values) != 1 || len(values[0]) < 3 || values[0][0] != '"' || values[0][len(values[0])-1] != '"' {
		return 0, http.StatusBadRequest
	}
	raw := values[0][1 : len(values[0])-1]
	revision, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || revision < 0 || strconv.FormatInt(revision, 10) != raw {
		return 0, http.StatusBadRequest
	}
	return revision, 0
}

func validDocumentShellResponse(shell website.AdminWebsiteDocumentShell) bool {
	if shell.DraftRevision < 0 || shell.PublishedRevision < 0 || shell.PublishedRevision > shell.DraftRevision ||
		!sha256Pattern.MatchString(shell.DraftDigest) || !sha256Pattern.MatchString(shell.PublishedDigest) ||
		documentshell.Validate(shell.Configuration) != nil {
		return false
	}
	digest, err := documentshell.Digest(shell.Configuration)
	if err != nil || digest != shell.DraftDigest {
		return false
	}
	if shell.DraftRevision == 0 {
		baseline, err := documentshell.Digest(documentshell.Standard())
		return err == nil && shell.PublishedRevision == 0 && shell.DraftDigest == baseline && shell.PublishedDigest == baseline
	}
	if shell.PublishedRevision == 0 {
		baseline, err := documentshell.Digest(documentshell.Standard())
		if err != nil || shell.PublishedDigest != baseline {
			return false
		}
	}
	return !shell.UpdatedAt.IsZero()
}
