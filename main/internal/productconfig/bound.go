package productconfig

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"

	"github.com/Zubrium/cdn/pkg/contracts"
	core "github.com/Zubrium/core/v3/presentation/lib"
)

// BoundDriver operates on native IDs. Create must be idempotent for the
// supplied operation ID. Update must use the revision in Change.Actual.
type BoundDriver interface {
	ReadID(context.Context, string) (core.ConfigurationActual, error)
	Create(context.Context, core.ConfigurationChange) (string, map[string]any, error)
	Update(context.Context, string, core.ConfigurationChange) (map[string]any, error)
}

// PreparedCreateDriver persists the exact native CAS request before the effect.
// This is needed when a create depends on a mutable product revision.
type PreparedCreateDriver interface {
	PrepareCreate(context.Context, core.ConfigurationChange) (json.RawMessage, error)
	CreatePrepared(context.Context, core.ConfigurationChange, json.RawMessage) (string, map[string]any, error)
}
type Bound struct {
	Store      contracts.RecordDataStore
	Driver     BoundDriver
	Definition core.ConfigurationDescriptor
}
type binding struct {
	ID            string                    `json:"id"`
	LastOperation string                    `json:"last_operation"`
	Outputs       map[string]any            `json:"outputs"`
	Prepared      json.RawMessage           `json:"prepared,omitempty"`
	Pending       *core.ConfigurationChange `json:"pending,omitempty"`
}

func bindingKey(address string) contracts.RecordKey {
	sum := sha256.Sum256([]byte(address))
	return contracts.RecordKey{Namespace: "configuration/bindings", ScopeType: "global", ScopeID: "global", RecordKey: hex.EncodeToString(sum[:])}
}
func (h *Bound) Descriptor() (core.ConfigurationDescriptor, error) {
	if h == nil || h.Store == nil || h.Driver == nil {
		return core.ConfigurationDescriptor{}, core.ErrConfigurationRejected
	}
	return h.Definition, nil
}
func (h *Bound) load(ctx context.Context, address string) (binding, int64, error) {
	var b binding
	row, err := h.Store.Get(ctx, bindingKey(address))
	if errors.Is(err, contracts.ErrRecordNotFound) {
		return b, 0, nil
	}
	if err != nil {
		return b, 0, err
	}
	if row.PayloadVersion != 1 || json.Unmarshal(row.Payload, &b) != nil || (b.ID == "" && b.Pending == nil) {
		return b, 0, contracts.ErrRecordUnavailable
	}
	return b, row.Revision, nil
}
func (h *Bound) put(ctx context.Context, address string, b binding, revision int64) (int64, error) {
	raw, err := json.Marshal(b)
	if err != nil {
		return 0, err
	}
	row, err := h.Store.Put(ctx, bindingKey(address), contracts.RecordValue{Payload: raw, PayloadVersion: 1, IndexData: json.RawMessage("{}")}, revision)
	return row.Revision, err
}
func (h *Bound) Read(ctx context.Context, _ string, address string) (core.ConfigurationActual, error) {
	if h == nil || h.Store == nil || h.Driver == nil {
		return core.ConfigurationActual{}, contracts.ErrRecordUnavailable
	}
	b, rev, err := h.load(ctx, address)
	if err != nil || rev == 0 {
		return core.ConfigurationActual{}, err
	}
	if b.Pending != nil || b.ID == "" {
		return core.ConfigurationActual{}, contracts.ErrRecordUnavailable
	}
	actual, err := h.Driver.ReadID(ctx, b.ID)
	if err == nil && !actual.Exists {
		return core.ConfigurationActual{}, contracts.ErrRecordUnavailable
	}
	return actual, err
}
func (h *Bound) Validate(ctx context.Context, actor, address string, desired map[string]any) []core.ConfigurationDiagnostic {
	if v, ok := h.Driver.(interface {
		Validate(context.Context, string, string, map[string]any) []core.ConfigurationDiagnostic
	}); ok {
		return v.Validate(ctx, actor, address, desired)
	}
	return diagnostic("INVALID_RESOURCE", "")
}
func (h *Bound) Apply(ctx context.Context, c core.ConfigurationChange) (map[string]any, error) {
	if h == nil || h.Store == nil || h.Driver == nil || (c.Action != "create" && c.Action != "update") {
		return nil, core.ErrConfigurationRejected
	}
	old, rev, err := h.load(ctx, c.Address)
	if err != nil {
		return nil, err
	}
	if old.Pending != nil || (c.Action == "create" && (rev != 0 || c.Actual.Exists)) ||
		(c.Action == "update" && (rev == 0 || !c.Actual.Exists)) {
		return nil, core.ErrConfigurationRejected
	}
	pending := old
	if c.Action == "create" {
		if driver, ok := h.Driver.(PreparedCreateDriver); ok {
			pending.Prepared, err = driver.PrepareCreate(ctx, c)
			if err != nil {
				return nil, err
			}
		}
	}
	pending.Pending = &c
	pendingRev, err := h.put(ctx, c.Address, pending, rev)
	if errors.Is(err, contracts.ErrRecordConflict) {
		return nil, core.ErrConfigurationRejected
	}
	if err != nil {
		return nil, err
	}
	var id string
	var outputs map[string]any
	if c.Action == "create" {
		if driver, ok := h.Driver.(PreparedCreateDriver); ok {
			id, outputs, err = driver.CreatePrepared(ctx, c, pending.Prepared)
		} else {
			id, outputs, err = h.Driver.Create(ctx, c)
		}
	} else {
		id = old.ID
		outputs, err = h.Driver.Update(ctx, id, c)
	}
	if errors.Is(err, core.ErrConfigurationRejected) {
		if rev == 0 {
			if e := h.Store.Delete(ctx, bindingKey(c.Address), pendingRev); e != nil {
				return nil, e
			}
		} else if _, e := h.put(ctx, c.Address, old, pendingRev); e != nil {
			return nil, e
		}
		return nil, err
	}
	if err != nil || id == "" {
		if err == nil {
			err = contracts.ErrRecordUnavailable
		}
		return nil, err
	}
	if _, err = h.put(ctx, c.Address, binding{ID: id, LastOperation: c.OperationID, Outputs: outputs}, pendingRev); err != nil {
		return nil, err
	}
	return outputs, nil
}
func (h *Bound) Reconcile(ctx context.Context, _ string, address, operation string) (core.ConfigurationReconciliation, error) {
	b, rev, err := h.load(ctx, address)
	if err != nil {
		return core.ConfigurationReconciliation{}, err
	}
	if rev == 0 {
		return core.ConfigurationReconciliation{Status: "unknown"}, nil
	}
	if b.Pending == nil {
		if b.LastOperation == operation && b.ID != "" {
			return core.ConfigurationReconciliation{Status: "succeeded", Outputs: b.Outputs}, nil
		}
		return core.ConfigurationReconciliation{Status: "unknown"}, nil
	}
	c := *b.Pending
	if c.OperationID != operation || c.Address != address || c.Action != "create" {
		return core.ConfigurationReconciliation{Status: "unknown"}, nil
	}
	var id string
	var outputs map[string]any
	if driver, ok := h.Driver.(PreparedCreateDriver); ok {
		if len(b.Prepared) == 0 {
			return core.ConfigurationReconciliation{Status: "unknown"}, nil
		}
		id, outputs, err = driver.CreatePrepared(ctx, c, b.Prepared)
	} else {
		id, outputs, err = h.Driver.Create(ctx, c)
	}
	if err != nil || id == "" {
		return core.ConfigurationReconciliation{Status: "unknown"}, err
	}
	if _, err = h.put(ctx, address, binding{ID: id, LastOperation: operation, Outputs: outputs}, rev); err != nil {
		return core.ConfigurationReconciliation{}, err
	}
	return core.ConfigurationReconciliation{Status: "succeeded", Outputs: outputs}, nil
}

var _ core.ConfigurationHandler = (*Bound)(nil)
var _ core.ConfigurationReconciler = (*Bound)(nil)
