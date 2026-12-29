package coordinatoradmin

import (
	"context"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strconv"

	"github.com/Zubrium/cdn/pkg/contracts"
	adminhttpauth "github.com/Zubrium/cdn/presentation/httpauth"
)

type ShardingControl interface {
	Execute(context.Context, contracts.ShardingAction, contracts.ShardingRequest) (contracts.ShardingResponse, error)
}

type ShardingHandler struct {
	control   ShardingControl
	transport *adminhttpauth.Transport
	maxBytes  int64
	mux       *http.ServeMux
}

func NewShardingHandler(control ShardingControl, origins []string, maxBytes int64) (*ShardingHandler, error) {
	if nilInterface(control) || maxBytes < 1 {
		return nil, contracts.ErrShardingInvalid
	}
	transport, err := adminhttpauth.New(origins)
	if err != nil {
		return nil, err
	}
	h := &ShardingHandler{control: control, transport: transport, maxBytes: maxBytes, mux: http.NewServeMux()}
	for path, action := range map[string]contracts.ShardingAction{
		"permissions": contracts.ShardingPermissions, "shards": contracts.ShardingShards,
		"placement": contracts.ShardingPlacement, "migrations/{id}": contracts.ShardingMigration,
		"balancing": contracts.ShardingBalancing, "resources": contracts.ShardingResources,
		"coordinator-pools": contracts.ShardingPools, "audit": contracts.ShardingAudit,
	} {
		action := action
		h.mux.HandleFunc("GET /api/coordinator/sharding/"+path, func(w http.ResponseWriter, r *http.Request) { h.serve(w, r, action) })
	}
	for path, action := range map[string]contracts.ShardingAction{
		"shards/{id}/register": contracts.ShardingRegister, "shards/{id}/drain": contracts.ShardingDrain,
		"shards/{id}/detach": contracts.ShardingDetach, "migrations": contracts.ShardingMigrate,
		"balancing": contracts.ShardingSetBalancing,
	} {
		action := action
		h.mux.HandleFunc("POST /api/coordinator/sharding/"+path, func(w http.ResponseWriter, r *http.Request) { h.serve(w, r, action) })
	}
	return h, nil
}

func (h *ShardingHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	h.mux.ServeHTTP(w, r)
}

func (h *ShardingHandler) serve(w http.ResponseWriter, r *http.Request, action contracts.ShardingAction) {
	credential, err := adminhttpauth.Resolve(r)
	if err != nil {
		writeAuthorizationError(w, err)
		return
	}
	var req contracts.ShardingRequest
	if credential.Session {
		if h.transport.ValidateSessionRequest(r) != nil {
			writeError(w, http.StatusForbidden, "forbidden")
			return
		}
		req.Subject.SessionToken = credential.Value
	} else {
		req.Subject.Credential = credential.Value
	}
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request")
		return
	}
	switch action {
	case contracts.ShardingPlacement:
		if len(q) != 2 || len(q["module"]) != 1 || len(q["namespace"]) != 1 {
			writeError(w, 400, "invalid_request")
			return
		}
		req.Module, req.Namespace = q.Get("module"), q.Get("namespace")
	case contracts.ShardingAudit:
		if len(q) < 1 || len(q) > 3 || len(q["limit"]) != 1 {
			writeError(w, 400, "invalid_request")
			return
		}
		req.Limit, err = strconv.Atoi(q.Get("limit"))
		if err != nil {
			writeError(w, 400, "invalid_request")
			return
		}
		if q.Has("before_at") || q.Has("before_id") {
			if len(q["before_at"]) != 1 || len(q["before_id"]) != 1 {
				writeError(w, 400, "invalid_request")
				return
			}
			req.BeforeAt, err = strconv.ParseInt(q.Get("before_at"), 10, 64)
			req.BeforeID = q.Get("before_id")
			if err != nil {
				writeError(w, 400, "invalid_request")
				return
			}
		} else if len(q) != 1 {
			writeError(w, 400, "invalid_request")
			return
		}
	default:
		if len(q) != 0 {
			writeError(w, 400, "invalid_request")
			return
		}
	}
	req.ID = r.PathValue("id")
	switch action {
	case contracts.ShardingMigrate:
		body, ok := readShardingBody[struct {
			Module     string  `json:"module"`
			Namespace  string  `json:"namespace"`
			Partition  *uint32 `json:"partition"`
			Generation int64   `json:"generation"`
			Source     string  `json:"source"`
			Target     string  `json:"target"`
		}](w, r, h.maxBytes)
		keys := r.Header.Values("Idempotency-Key")
		if !ok || body.Partition == nil || len(keys) != 1 {
			writeError(w, 400, "invalid_request")
			return
		}
		req.Module, req.Namespace, req.Partition, req.Generation, req.Source, req.Target, req.IdempotencyKey = body.Module, body.Namespace, *body.Partition, body.Generation, body.Source, body.Target, keys[0]
	case contracts.ShardingSetBalancing:
		body, ok := readShardingBody[struct {
			Enabled *bool `json:"enabled"`
		}](w, r, h.maxBytes)
		if !ok || body.Enabled == nil {
			writeError(w, 400, "invalid_request")
			return
		}
		req.Enabled = *body.Enabled
	case contracts.ShardingRegister, contracts.ShardingDrain, contracts.ShardingDetach:
		data, e := io.ReadAll(io.LimitReader(r.Body, 1))
		if e != nil || len(data) != 0 {
			writeError(w, 400, "invalid_request")
			return
		}
	}
	if contracts.ValidateShardingRequest(action, req) != nil {
		writeError(w, 400, "invalid_request")
		return
	}
	result, err := h.control.Execute(r.Context(), action, req)
	if err != nil {
		switch {
		case errors.Is(err, contracts.ErrAccessUnauthorized):
			writeError(w, 401, "unauthorized")
		case errors.Is(err, contracts.ErrAccessForbidden):
			writeError(w, 403, "forbidden")
		case errors.Is(err, contracts.ErrShardingInvalid):
			writeError(w, 400, "invalid_request")
		case errors.Is(err, contracts.ErrShardingConflict):
			writeError(w, 409, "conflict")
		default:
			writeError(w, 503, "unavailable")
		}
		return
	}
	switch action {
	case contracts.ShardingPermissions:
		writeJSON(w, 200, result.Permissions)
	case contracts.ShardingShards:
		writeJSON(w, 200, nonNil(result.Shards))
	case contracts.ShardingPlacement:
		writeJSON(w, 200, result.Placement)
	case contracts.ShardingMigrate:
		writeJSON(w, 202, result.Receipt)
	case contracts.ShardingMigration:
		writeJSON(w, 200, result.Migration)
	case contracts.ShardingBalancing, contracts.ShardingSetBalancing:
		writeJSON(w, 200, struct {
			Enabled *bool `json:"enabled"`
		}{result.Balancing})
	case contracts.ShardingResources:
		writeJSON(w, 200, nonNil(result.Resources))
	case contracts.ShardingPools:
		writeJSON(w, 200, nonNil(result.Pools))
	case contracts.ShardingAudit:
		writeJSON(w, 200, nonNil(result.Audit))
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

func nonNil[T any](items []T) []T {
	if items == nil {
		return []T{}
	}
	return items
}

func readShardingBody[T any](w http.ResponseWriter, r *http.Request, max int64) (T, bool) {
	var zero T
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "application/json" {
		return zero, false
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, max))
	if err != nil {
		return zero, false
	}
	value, err := contracts.DecodePayload[T](data)
	return value, err == nil
}
