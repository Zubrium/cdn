package productconfig

import (
	"context"
	"encoding/json"
	"errors"
	content "github.com/Zubrium/cdn/engines/content/domain"
	"github.com/Zubrium/cdn/pkg/contracts"
	core "github.com/Zubrium/core/v3/presentation/lib"
	"github.com/google/uuid"
	"math"
	"sort"
	"strings"
)

type Content struct {
	Bus   contracts.Dispatcher
	Model interface {
		GetContentModel(context.Context) (contracts.AdminWebsiteContentModel, error)
	}
	Locales ContentAPI
}

func (h *Content) read(ctx context.Context, s contracts.ConfigurationContentScope) (contracts.AdminContentWorkspace, bool, error) {
	if h == nil || h.Bus == nil {
		return contracts.AdminContentWorkspace{}, false, contracts.ErrAdminContentUnavailable
	}
	if h.Model == nil || h.Locales == nil {
		return contracts.AdminContentWorkspace{}, false, contracts.ErrAdminContentUnavailable
	}
	if _, err := h.Model.GetContentModel(ctx); errors.Is(err, contracts.ErrAdminWebsiteNotFound) {
		return contracts.AdminContentWorkspace{}, false, nil
	} else if err != nil {
		return contracts.AdminContentWorkspace{}, false, err
	}
	locales, err := h.Locales.GetLocaleConfig(ctx)
	if errors.Is(err, contracts.ErrAdminContentNotFound) {
		return contracts.AdminContentWorkspace{}, false, nil
	}
	if err != nil {
		return contracts.AdminContentWorkspace{}, false, err
	}
	configured := false
	for _, locale := range locales.Locales {
		if locale == s.Locale {
			configured = true
			break
		}
	}
	if !configured {
		return contracts.AdminContentWorkspace{}, false, nil
	}
	w, err := contracts.Call(ctx, h.Bus, contracts.ConfigurationContentReadOperation(), s)
	if errors.Is(err, contracts.ErrAdminContentNotFound) {
		return contracts.AdminContentWorkspace{}, false, nil
	}
	return w, err == nil, err
}
func localeName(locale string) string {
	return "locale_" + strings.ToLower(strings.ReplaceAll(locale, "-", "_"))
}
func nameLocale(name string) (string, bool) {
	if !strings.HasPrefix(name, "locale_") {
		return "", false
	}
	l, err := content.CanonicalLocale(strings.ReplaceAll(strings.TrimPrefix(name, "locale_"), "_", "-"))
	return l, err == nil && localeName(l) == name
}
func validLocale(l string) bool { v, e := content.CanonicalLocale(l); return e == nil && v == l }
func validUUID(s string) bool   { v, e := uuid.Parse(s); return e == nil && v.String() == s }
func intValue(v any) (int64, bool) {
	n, ok := v.(float64)
	if !ok || n < 0 || n > 1<<53-1 || n != math.Trunc(n) {
		return 0, false
	}
	return int64(n), true
}
func RecordsDescriptor() (core.ConfigurationDescriptor, error) {
	row := object(map[string]core.ConfigurationField{"translation_id": scalar("string", true), "entity_id": scalar("string", true), "sort_order": scalar("number", true), "values_json": scalar("string", true)}, false)
	d, e := descriptor("content_records", "content", map[string]core.ConfigurationField{"records": list(row, false)}, map[string]core.ConfigurationField{"revision": scalar("number", true), "published_revision": scalar("number", true)})
	d.Operations = []string{"create", "update", "adopt"}
	return d, e
}
func recordsInput(v map[string]any) ([]contracts.AdminContentRecordInput, bool) {
	list, ok := v["records"].([]any)
	if !ok {
		return nil, false
	}
	out := make([]contracts.AdminContentRecordInput, 0, len(list))
	prev := ""
	for _, item := range list {
		m, ok := item.(map[string]any)
		if !ok {
			return nil, false
		}
		tr, a := m["translation_id"].(string)
		entity, b := m["entity_id"].(string)
		order, c := intValue(m["sort_order"])
		raw, d := m["values_json"].(string)
		var values map[string]any
		if !(a && b && c && d) || !validUUID(tr) || !validUUID(entity) || tr <= prev || order > math.MaxInt32 || !strictJSON(raw, &values, 4<<20) || values == nil {
			return nil, false
		}
		prev = tr
		out = append(out, contracts.AdminContentRecordInput{TranslationID: tr, EntityID: entity, SortOrder: int(order), Values: values})
	}
	return out, true
}
func recordActual(w contracts.AdminContentWorkspace) (core.ConfigurationActual, error) {
	rows := append([]contracts.PublishedContentRecord(nil), w.Records...)
	sort.Slice(rows, func(i, j int) bool { return rows[i].TranslationID < rows[j].TranslationID })
	out := make([]any, 0, len(rows))
	for _, r := range rows {
		raw, e := json.Marshal(r.Values)
		if e != nil {
			return core.ConfigurationActual{}, e
		}
		v, e := canonicalJSON(raw)
		if e != nil {
			return core.ConfigurationActual{}, e
		}
		out = append(out, map[string]any{"translation_id": r.TranslationID, "entity_id": r.EntityID, "sort_order": float64(r.SortOrder), "values_json": v})
	}
	return core.ConfigurationActual{Exists: true, Value: map[string]any{"records": out}, Outputs: map[string]any{"revision": float64(w.Revision), "published_revision": float64(w.PublishedRevision)}}, nil
}
func (h *Content) Read(ctx context.Context, _ string, address string) (core.ConfigurationActual, error) {
	name, ok := addressName(address, "content_records")
	l, valid := nameLocale(name)
	if !ok || !valid {
		return core.ConfigurationActual{}, core.ErrConfigurationRejected
	}
	w, found, e := h.read(ctx, contracts.ConfigurationContentScope{Locale: l})
	if e != nil || !found {
		return core.ConfigurationActual{}, e
	}
	return recordActual(w)
}
func (h *Content) Validate(_ context.Context, _ string, address string, v map[string]any) []core.ConfigurationDiagnostic {
	name, ok := addressName(address, "content_records")
	_, valid := nameLocale(name)
	if !ok || !valid {
		return diagnostic("INVALID_ADDRESS", "")
	}
	if _, ok := recordsInput(v); !ok {
		return diagnostic("INVALID_CONTENT_RECORDS", "records")
	}
	return nil
}
func (h *Content) Apply(ctx context.Context, c core.ConfigurationChange) (map[string]any, error) {
	name, ok := addressName(c.Address, "content_records")
	l, valid := nameLocale(name)
	rows, good := recordsInput(c.Desired)
	if !ok || !valid || !good {
		return nil, core.ErrConfigurationRejected
	}
	scope := contracts.ConfigurationContentScope{Locale: l}
	w, found, e := h.read(ctx, scope)
	if e != nil {
		return nil, e
	}
	if (c.Action == "create" && found) || (c.Action == "update" && (!found || !c.Actual.Exists)) || (c.Action != "create" && c.Action != "update") {
		return nil, core.ErrConfigurationRejected
	}
	if found {
		rev, ok := intValue(c.Actual.Outputs["revision"])
		if !ok || rev != w.Revision {
			return nil, core.ErrConfigurationRejected
		}
	}
	old := map[string]string{}
	for _, r := range w.Records {
		old[r.TranslationID] = r.ID
	}
	for i := range rows {
		rows[i].ID = old[rows[i].TranslationID]
		if rows[i].ID == "" {
			rows[i].ClientKey = rows[i].TranslationID
		}
	}
	saved, e := contracts.Call(ctx, h.Bus, contracts.ConfigurationContentRecordsOperation(), contracts.ConfigurationContentRecords{Scope: scope, OperationID: c.OperationID, Request: contracts.AdminContentSaveWorkspaceDraftRequest{ExpectedRevision: w.Revision, Records: rows, Selections: []contracts.PublishedContentSelection{}}})
	if errors.Is(e, contracts.ErrAdminContentConflict) {
		return nil, core.ErrConfigurationRejected
	}
	if e != nil {
		return nil, e
	}
	actual, e := recordActual(saved)
	return actual.Outputs, e
}

type Selections struct{ Content *Content }

func SelectionsDescriptor() (core.ConfigurationDescriptor, error) {
	row := object(map[string]core.ConfigurationField{"placement_id": scalar("string", true), "input_key": scalar("string", true), "mode": scalar("string", true), "translation_ids": list(scalar("string", true), false)}, false)
	d, e := descriptor("content_selections", "content", map[string]core.ConfigurationField{"page_id": scalar("string", true), "locale": scalar("string", true), "selections": list(row, false)}, map[string]core.ConfigurationField{"revision": scalar("number", true), "selection_revision": scalar("number", true), "snapshot_id": scalar("string", true)})
	d.Operations = []string{"create", "update"}
	return d, e
}
func selectionInput(v map[string]any) (contracts.ConfigurationContentScope, []contracts.PublishedContentSelection, bool) {
	page, a := v["page_id"].(string)
	locale, b := v["locale"].(string)
	rows, c := v["selections"].([]any)
	if !(a && b && c) || !validUUID(page) || !validLocale(locale) {
		return contracts.ConfigurationContentScope{}, nil, false
	}
	out := make([]contracts.PublishedContentSelection, 0, len(rows))
	last := ""
	for _, item := range rows {
		m, ok := item.(map[string]any)
		if !ok {
			return contracts.ConfigurationContentScope{}, nil, false
		}
		p, a := m["placement_id"].(string)
		k, b := m["input_key"].(string)
		mode, c := m["mode"].(string)
		ids, d := m["translation_ids"].([]any)
		key := p + "\x00" + k
		if !(a && b && c && d) || p == "" || k == "" || key <= last {
			return contracts.ConfigurationContentScope{}, nil, false
		}
		last = key
		s := contracts.PublishedContentSelection{PageID: page, PlacementID: p, InputKey: k, Mode: mode, RecordIDs: []string{}}
		for _, id := range ids {
			x, ok := id.(string)
			if !ok || !validUUID(x) {
				return contracts.ConfigurationContentScope{}, nil, false
			}
			s.RecordIDs = append(s.RecordIDs, x)
		}
		out = append(out, s)
	}
	return contracts.ConfigurationContentScope{PageID: page, Locale: locale}, out, true
}
func selectionActual(pageID string, w contracts.AdminContentWorkspace) (core.ConfigurationActual, error) {
	toTranslation := map[string]string{}
	for _, r := range w.Records {
		toTranslation[r.ID] = r.TranslationID
	}
	rows := append([]contracts.PublishedContentSelection(nil), w.Selections...)
	sort.Slice(rows, func(i, j int) bool {
		a, b := rows[i], rows[j]
		return a.PlacementID+"\x00"+a.InputKey < b.PlacementID+"\x00"+b.InputKey
	})
	out := make([]any, 0, len(rows))
	for _, s := range rows {
		ids := make([]any, 0, len(s.RecordIDs))
		for _, id := range s.RecordIDs {
			tr, ok := toTranslation[id]
			if !ok {
				return core.ConfigurationActual{}, contracts.ErrRecordUnavailable
			}
			ids = append(ids, tr)
		}
		out = append(out, map[string]any{"placement_id": s.PlacementID, "input_key": s.InputKey, "mode": s.Mode, "translation_ids": ids})
	}
	return core.ConfigurationActual{Exists: true, Value: map[string]any{"page_id": pageID, "locale": w.Locale, "selections": out}, Outputs: map[string]any{"revision": float64(w.Revision), "selection_revision": float64(w.SelectionRevision), "snapshot_id": w.PageSnapshotID}}, nil
}
func (h *Selections) ReadID(ctx context.Context, id string) (core.ConfigurationActual, error) {
	page, l, ok := strings.Cut(id, "/")
	if !ok || !validUUID(page) || !validLocale(l) {
		return core.ConfigurationActual{}, core.ErrConfigurationRejected
	}
	w, found, e := h.Content.read(ctx, contracts.ConfigurationContentScope{PageID: page, Locale: l})
	if e != nil {
		return core.ConfigurationActual{}, e
	}
	if !found || w.SelectionRevision == 0 {
		return core.ConfigurationActual{}, contracts.ErrRecordUnavailable
	}
	return selectionActual(page, w)
}
func (h *Selections) Validate(_ context.Context, _ string, address string, v map[string]any) []core.ConfigurationDiagnostic {
	if _, ok := addressName(address, "content_selections"); !ok {
		return diagnostic("INVALID_ADDRESS", "")
	}
	if _, _, ok := selectionInput(v); !ok {
		return diagnostic("INVALID_CONTENT_SELECTIONS", "selections")
	}
	return nil
}
func (h *Selections) save(ctx context.Context, id string, c core.ConfigurationChange, create bool) (string, map[string]any, error) {
	scope, rows, ok := selectionInput(c.Desired)
	if !ok || h == nil || h.Content == nil {
		return "", nil, core.ErrConfigurationRejected
	}
	key := scope.PageID + "/" + scope.Locale
	if !create && id != key {
		return "", nil, core.ErrConfigurationRejected
	}
	w, found, e := h.Content.read(ctx, scope)
	if e != nil {
		return "", nil, e
	}
	if create && w.SelectionRevision != 0 || !create && !found {
		return "", nil, core.ErrConfigurationRejected
	}
	if !create {
		rev, a := intValue(c.Actual.Outputs["revision"])
		sel, b := intValue(c.Actual.Outputs["selection_revision"])
		snap, d := c.Actual.Outputs["snapshot_id"].(string)
		if !(a && b && d) || rev != w.Revision || sel != w.SelectionRevision || snap != w.PageSnapshotID {
			return "", nil, core.ErrConfigurationRejected
		}
	}
	byTranslation := map[string]string{}
	for _, r := range w.Records {
		byTranslation[r.TranslationID] = r.ID
	}
	for i := range rows {
		for j, tr := range rows[i].RecordIDs {
			native, ok := byTranslation[tr]
			if !ok {
				return "", nil, core.ErrConfigurationRejected
			}
			rows[i].RecordIDs[j] = native
		}
	}
	saved, e := contracts.Call(ctx, h.Content.Bus, contracts.ConfigurationContentSelectionsOperation(), contracts.ConfigurationContentSelections{Scope: scope, OperationID: c.OperationID, Request: contracts.AdminContentSavePageSelectionsRequest{ExpectedRevision: w.Revision, ExpectedSelectionRevision: w.SelectionRevision, Selections: rows}})
	if errors.Is(e, contracts.ErrAdminContentConflict) {
		return "", nil, core.ErrConfigurationRejected
	}
	if e != nil {
		return "", nil, e
	}
	actual, e := selectionActual(scope.PageID, saved)
	return key, actual.Outputs, e
}

// PrepareCreate captures native revisions and record IDs before the write. A
// retry must send the identical request so the native receipt can prove it.
func (h *Selections) PrepareCreate(ctx context.Context, c core.ConfigurationChange) (json.RawMessage, error) {
	scope, rows, ok := selectionInput(c.Desired)
	if !ok || h == nil || h.Content == nil || c.OperationID == "" {
		return nil, core.ErrConfigurationRejected
	}
	w, found, err := h.Content.read(ctx, scope)
	if err != nil {
		return nil, err
	}
	if !found || w.SelectionRevision != 0 {
		return nil, core.ErrConfigurationRejected
	}
	ids := map[string]string{}
	for _, r := range w.Records {
		ids[r.TranslationID] = r.ID
	}
	for i := range rows {
		for j, tr := range rows[i].RecordIDs {
			id, ok := ids[tr]
			if !ok {
				return nil, core.ErrConfigurationRejected
			}
			rows[i].RecordIDs[j] = id
		}
	}
	return json.Marshal(contracts.ConfigurationContentSelections{Scope: scope, OperationID: c.OperationID,
		Request: contracts.AdminContentSavePageSelectionsRequest{ExpectedRevision: w.Revision, ExpectedSelectionRevision: w.SelectionRevision, Selections: rows}})
}
func (h *Selections) CreatePrepared(ctx context.Context, c core.ConfigurationChange, raw json.RawMessage) (string, map[string]any, error) {
	var req contracts.ConfigurationContentSelections
	if h == nil || h.Content == nil || json.Unmarshal(raw, &req) != nil || req.OperationID != c.OperationID || c.OperationID == "" {
		return "", nil, core.ErrConfigurationRejected
	}
	scope, _, ok := selectionInput(c.Desired)
	if !ok || scope != req.Scope {
		return "", nil, core.ErrConfigurationRejected
	}
	saved, err := contracts.Call(ctx, h.Content.Bus, contracts.ConfigurationContentSelectionsOperation(), req)
	if errors.Is(err, contracts.ErrAdminContentConflict) {
		return "", nil, core.ErrConfigurationRejected
	}
	if err != nil {
		return "", nil, err
	}
	actual, err := selectionActual(scope.PageID, saved)
	return scope.PageID + "/" + scope.Locale, actual.Outputs, err
}
func (h *Selections) Create(ctx context.Context, c core.ConfigurationChange) (string, map[string]any, error) {
	raw, err := h.PrepareCreate(ctx, c)
	if err != nil {
		return "", nil, err
	}
	return h.CreatePrepared(ctx, c, raw)
}
func (h *Selections) Update(ctx context.Context, id string, c core.ConfigurationChange) (map[string]any, error) {
	_, o, e := h.save(ctx, id, c, false)
	return o, e
}

var _ BoundDriver = (*Selections)(nil)

// ContentPublication is an explicit locale-wide publication of one draft revision.
type ContentPublication struct{ Content *Content }

func ContentPublicationDescriptor() (core.ConfigurationDescriptor, error) {
	return descriptor("content_publish", "content", map[string]core.ConfigurationField{"draft_revision": scalar("number", true)}, map[string]core.ConfigurationField{"content_revision": scalar("number", true), "revision": scalar("number", true)})
}
func (h *ContentPublication) Read(ctx context.Context, _ string, address string) (core.ConfigurationActual, error) {
	name, ok := addressName(address, "content_publish")
	locale, valid := nameLocale(name)
	if !ok || !valid || h == nil || h.Content == nil {
		return core.ConfigurationActual{}, core.ErrConfigurationRejected
	}
	scope := contracts.ConfigurationContentScope{Locale: locale}
	w, found, e := h.Content.read(ctx, scope)
	if e != nil || !found || w.PublishedRevision == 0 {
		return core.ConfigurationActual{}, e
	}
	history, e := contracts.Call(ctx, h.Content.Bus, contracts.ConfigurationContentHistoryOperation(), scope)
	if e != nil {
		return core.ConfigurationActual{}, e
	}
	if len(history.Items) != 1 || history.Items[0].ContentRevision != w.PublishedRevision {
		return core.ConfigurationActual{}, contracts.ErrRecordUnavailable
	}
	item := history.Items[0]
	return core.ConfigurationActual{Exists: true, Value: map[string]any{"draft_revision": float64(item.DraftRevision)}, Outputs: map[string]any{"content_revision": float64(item.ContentRevision), "revision": float64(w.Revision)}}, nil
}
func (h *ContentPublication) Validate(_ context.Context, _ string, address string, v map[string]any) []core.ConfigurationDiagnostic {
	name, ok := addressName(address, "content_publish")
	_, valid := nameLocale(name)
	_, revision := intValue(v["draft_revision"])
	if !ok || !valid || !revision {
		return diagnostic("INVALID_CONTENT_PUBLICATION", "draft_revision")
	}
	return nil
}
func (h *ContentPublication) Apply(ctx context.Context, c core.ConfigurationChange) (map[string]any, error) {
	name, ok := addressName(c.Address, "content_publish")
	locale, valid := nameLocale(name)
	rev, good := intValue(c.Desired["draft_revision"])
	if !ok || !valid || !good || h == nil || h.Content == nil || (c.Action != "create" && c.Action != "update") {
		return nil, core.ErrConfigurationRejected
	}
	scope := contracts.ConfigurationContentScope{Locale: locale}
	w, found, e := h.Content.read(ctx, scope)
	if e != nil {
		return nil, e
	}
	if !found || w.Revision != rev {
		return nil, core.ErrConfigurationRejected
	}
	saved, e := contracts.Call(ctx, h.Content.Bus, contracts.ConfigurationContentPublishOperation(), contracts.ConfigurationContentPublish{Scope: scope, OperationID: c.OperationID, Request: contracts.AdminContentPublishWorkspaceRequest{ExpectedRevision: rev}})
	if errors.Is(e, contracts.ErrAdminContentConflict) {
		return nil, core.ErrConfigurationRejected
	}
	if e != nil {
		return nil, e
	}
	return map[string]any{"content_revision": float64(saved.PublishedRevision), "revision": float64(saved.Revision)}, nil
}
