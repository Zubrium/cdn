package sitesapi

import (
	"net/http"

	"github.com/Zubrium/cdn/pkg/contracts"
	"github.com/Zubrium/cdn/pkg/contracts/designtokens"
)

func (h *Handler) getSnapshotDesignSystem(w http.ResponseWriter, r *http.Request) {
	ctx, ok := h.authenticate(w, r)
	if !ok {
		return
	}
	id := r.PathValue("snapshotID")
	if !validUUID(id) {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	workspace, err := h.website.GetSnapshotDesignSystem(ctx, id)
	if err != nil {
		writeEngineError(w, err)
		return
	}
	snapshot := workspace.Snapshot
	if snapshot.ID != id || !validPageID(snapshot.PageID) || !validSnapshotName(snapshot.Name) ||
		snapshot.Revision < 1 || !validSnapshotState(snapshot.State) || snapshot.Payload == nil ||
		!validSnapshotPayload(*snapshot.Payload) || workspace.DesignSystem.FormatVersion != 2 || workspace.FeatureTokens == nil {
		writeError(w, http.StatusBadGateway, "unavailable")
		return
	}
	setSnapshotETag(w, snapshot.Revision)
	writeJSON(w, http.StatusOK, workspace)
}

func (h *Handler) saveSnapshotDesignSystem(w http.ResponseWriter, r *http.Request) {
	ctx, ok := h.authenticate(w, r)
	if !ok {
		return
	}
	id := r.PathValue("snapshotID")
	if !validUUID(id) {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	key, valid := readIdempotencyKey(r)
	if !valid {
		writeError(w, http.StatusBadRequest, "invalid_request")
		return
	}
	revision, status := parseIfMatchRevision(r.Header.Values("If-Match"))
	if status != 0 {
		writeError(w, status, "invalid_revision")
		return
	}
	var body struct {
		Name         string              `json:"name"`
		DesignSystem *designtokens.Theme `json:"designSystem"`
	}
	if err := decodeJSON(w, r, h.cfg.MaxJSONBytes, &body); err != nil {
		writeDecodeError(w, err)
		return
	}
	if !validSnapshotName(body.Name) || body.DesignSystem == nil {
		writeError(w, http.StatusBadRequest, "invalid_request")
		return
	}
	workspace, err := h.website.GetSnapshotDesignSystem(ctx, id)
	if err != nil {
		writeEngineError(w, err)
		return
	}
	parent := workspace.Snapshot
	if parent.ID != id || !validPageID(parent.PageID) || parent.Payload == nil || !validSnapshotPayload(*parent.Payload) {
		writeError(w, http.StatusBadGateway, "unavailable")
		return
	}
	payload := *parent.Payload
	payload.DesignSystem = body.DesignSystem
	h.writeCreatedSnapshot(w, r, ctx, contracts.AdminWebsiteCreateSnapshotRequest{
		PageID: parent.PageID, ParentID: parent.ID, Name: body.Name,
		ExpectedRevision: revision, Payload: payload, IdempotencyKey: key,
	})
}
