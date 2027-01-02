//go:build website_acceptance

package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	routerengine "github.com/Zubrium/cdn/engines/router"
	routesapp "github.com/Zubrium/cdn/engines/router/features/routes/application"
	routesrepo "github.com/Zubrium/cdn/engines/router/features/routes/repository"
	routerapi "github.com/Zubrium/cdn/engines/router/presentation"
	"github.com/Zubrium/cdn/main/internal/composition"
	"github.com/Zubrium/cdn/pkg/contracts"
	routerpresent "github.com/Zubrium/cdn/presentation/router"
	core "github.com/Zubrium/core/v3/presentation/lib"
	"github.com/google/uuid"
)

func TestRouterLegacyDispositionAcceptance(t *testing.T) {
	t.Run("ROUTER-DISP-005", func(t *testing.T) {
		env := websitePersistenceEnvironment(t)
		websiteProxyPrivateS3Checks(t, &env)
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		credential := websiteRunBootstrapSecret(env.runID)
		cfg := websiteRuntimeConfig(env, credential)
		cfg.AccessGroups["router_routes"] = core.AccessLevelWrite
		host := "router-disp-" + uuid.NewString() + ".example"
		start := func() (*core.Runtime, contracts.RecordDataStore) {
			t.Helper()
			runtime, _, err := core.Start(ctx, cfg)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				closeCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
				defer cancel()
				if err := runtime.CloseContext(closeCtx); err != nil {
					t.Error(err)
				}
			})
			descriptor := routerengine.RecordDescriptor()
			if err := runtime.Registry().Register(descriptor.OwnerID); err != nil {
				t.Fatal(err)
			}
			data, err := websiteAcceptanceRecordStore(t, runtime, descriptor)
			if err != nil {
				t.Fatal(err)
			}
			return runtime, data
		}
		runtime, store := start()
		session, _, err := runtime.Identity().Authenticate(ctx, credential)
		if err != nil {
			t.Fatal(err)
		}
		fileID, err := runtime.Files().CreateFile(ctx, core.FileCritical, session, uuid.NewString(), []string{"router_routes"},
			nil, "image/png", 7, strings.NewReader("fixture"))
		if err != nil {
			t.Fatal(err)
		}

		seed := func(path, disposition string) (contracts.Route, contracts.RecordKey, contracts.Record) {
			t.Helper()
			route, err := contracts.NewRoute(uuid.NewString(), path, contracts.MatchExact,
				contracts.Target{Kind: contracts.TargetCoreFile, FileID: fileID, Disposition: contracts.DispositionInline}, time.Now().UTC())
			if err != nil {
				t.Fatal(err)
			}
			route.Target.Disposition = disposition
			digest := sha256.Sum256([]byte(host + "\x00" + path))
			key := contracts.RecordKey{Namespace: "router/routes", ScopeType: "global", ScopeID: "global", RecordKey: "route:" + hex.EncodeToString(digest[:])}
			payload, err := json.Marshal(map[string]any{"kind": "route", "route": route})
			if err != nil {
				t.Fatal(err)
			}
			index, err := json.Marshal(map[string]any{"record_type": "route", "route_id": route.ID, "host": host, "path": path, "state": route.State, "locale_revisions": ""})
			if err != nil {
				t.Fatal(err)
			}
			record, err := store.Put(ctx, key, contracts.RecordValue{Payload: payload, PayloadVersion: 1, IndexData: index}, 0)
			if err != nil {
				t.Fatal(err)
			}
			return route, key, record
		}
		legacy, legacyKey, previous := seed("/legacy", "")
		_, currentKey, current := seed("/valid", contracts.DispositionInline)
		if err := runtime.CloseContext(ctx); err != nil {
			t.Fatal(err)
		}
		runtime, store = start()
		if persisted, err := store.Get(ctx, legacyKey); err != nil || persisted.Revision != previous.Revision {
			t.Fatalf("startup changed the legacy record: revision %d, error %v", persisted.Revision, err)
		}
		session, _, err = runtime.Identity().Authenticate(ctx, credential)
		if err != nil {
			t.Fatal(err)
		}
		files := testCoreFilesAdapter{files: runtime.Files(), session: session}
		validator, err := routerpresent.NewCoreTargetValidator(files, nil)
		if err != nil {
			t.Fatal(err)
		}
		repo, err := routesrepo.NewModuleDataRepository(store)
		if err != nil {
			t.Fatal(err)
		}
		access, err := composition.NewCoreAccess(runtime, credential, []string{"router_routes"})
		if err != nil {
			t.Fatal(err)
		}
		service, err := routesapp.New(repo, access, access, validator,
			routesapp.Config{AccessGroup: "router_routes", DefaultPageSize: 50, MaxPageSize: 100})
		if err != nil {
			t.Fatal(err)
		}
		receiptRoute, err := contracts.NewRoute(uuid.NewString(), "/receipt", contracts.MatchExact,
			contracts.RouteTarget{Kind: contracts.TargetCoreFile, FileID: fileID, Disposition: contracts.DispositionInline}, time.Now().UTC())
		if err != nil {
			t.Fatal(err)
		}
		if _, err := repo.Create(ctx, receiptRoute, "router-cleanup-receipt-0001", "cleanup-fingerprint-1"); err != nil {
			t.Fatal(err)
		}
		delivery, err := routerpresent.NewCoreDelivery(files, service, nil)
		if err != nil {
			t.Fatal(err)
		}
		api, err := routerapi.NewAPIAdapter(service, delivery)
		if err != nil {
			t.Fatal(err)
		}
		handler, err := routerpresent.NewHandler(api, routerpresent.Config{MaxJSONBytes: 4096, DefaultPageSize: 50, MaxPageSize: 100})
		if err != nil {
			t.Fatal(err)
		}
		request := func(handler http.Handler, method, path, token, ifMatch string, want int) *httptest.ResponseRecorder {
			t.Helper()
			req := httptest.NewRequest(method, "http://"+host+path, nil)
			if token != "" {
				req.Header.Set("Authorization", "Bearer "+token)
			}
			if ifMatch != "" {
				req.Header.Set("If-Match", ifMatch)
			}
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, req)
			if response.Code != want {
				t.Fatalf("%s %s: status %d, want %d, body %s", method, path, response.Code, want, response.Body)
			}
			return response
		}
		requestJSON := func(handler http.Handler, method, path, token, body, idempotencyKey string, want int) *httptest.ResponseRecorder {
			t.Helper()
			req := httptest.NewRequest(method, "http://"+host+path, strings.NewReader(body))
			req.Header.Set("Authorization", "Bearer "+token)
			req.Header.Set("Content-Type", "application/json")
			if idempotencyKey != "" {
				req.Header.Set("Idempotency-Key", idempotencyKey)
			}
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, req)
			if response.Code != want {
				t.Fatalf("%s %s: status %d, want %d, body %s", method, path, response.Code, want, response.Body)
			}
			return response
		}

		request(handler.PublicHTTPHandler(), http.MethodGet, "/legacy", "", "", http.StatusNotFound)
		request(handler.PublicHTTPHandler(), http.MethodGet, "/valid", "", "", http.StatusNotFound)
		res := request(handler.PublicHTTPHandler(), http.MethodGet, "/receipt", "", "", http.StatusOK)
		if res.Header().Get("Content-Disposition") != "inline" || res.Body.String() != "fixture" {
			t.Fatalf("valid inline file changed: %v", res.Header())
		}
		admin := handler.AdminHTTPHandler()
		deletePath := "/api/admin/router/routes/" + legacy.ID
		request(admin, http.MethodGet, deletePath, credential, "", http.StatusNotFound)
		request(admin, http.MethodDelete, deletePath, "", `"1"`, http.StatusUnauthorized)
		request(admin, http.MethodDelete, deletePath, credential, `"2"`, http.StatusConflict)
		previewResponse := request(admin, http.MethodGet, "/api/admin/router/routes/clear-preview", credential, "", http.StatusOK)
		var preview contracts.RouteCleanupPreview
		if err := json.Unmarshal(previewResponse.Body.Bytes(), &preview); err != nil {
			t.Fatal(err)
		}
		if preview.RouteCount != 3 || preview.IdempotencyReceiptCount != 1 || !preview.CanClear {
			t.Fatalf("legacy cleanup preview = %+v", preview)
		}
		concurrentRoute, err := contracts.NewRoute(uuid.NewString(), "/concurrent", contracts.MatchExact,
			contracts.RouteTarget{Kind: contracts.TargetCoreFile, FileID: fileID, Disposition: contracts.DispositionInline}, time.Now().UTC())
		if err != nil {
			t.Fatal(err)
		}
		if _, err := repo.Create(ctx, concurrentRoute, "router-cleanup-receipt-0002", "cleanup-fingerprint-2"); err != nil {
			t.Fatal(err)
		}
		clearPath := "/api/admin/router/routes/clear"
		staleBody, _ := json.Marshal(contracts.RouteCleanupRequest{ExpectedInventory: preview.Token, Confirmation: contracts.RouteCleanupConfirmationPhrase})
		requestJSON(admin, http.MethodPost, clearPath, credential, string(staleBody), "", http.StatusConflict)
		if persisted, err := store.Get(ctx, legacyKey); err != nil || persisted.Revision != previous.Revision {
			t.Fatalf("stale cleanup changed the legacy record: revision %d, error %v", persisted.Revision, err)
		}
		if persisted, err := store.Get(ctx, currentKey); err != nil || persisted.Revision != current.Revision {
			t.Fatalf("stale cleanup changed the current route: revision %d, error %v", persisted.Revision, err)
		}
		previewResponse = request(admin, http.MethodGet, "/api/admin/router/routes/clear-preview", credential, "", http.StatusOK)
		if err := json.Unmarshal(previewResponse.Body.Bytes(), &preview); err != nil {
			t.Fatal(err)
		}
		if preview.RouteCount != 4 || preview.IdempotencyReceiptCount != 2 || !preview.CanClear {
			t.Fatalf("refreshed cleanup preview = %+v", preview)
		}
		invalidBody, _ := json.Marshal(contracts.RouteCleanupRequest{ExpectedInventory: preview.Token, Confirmation: "clear"})
		requestJSON(admin, http.MethodPost, clearPath, credential, string(invalidBody), "", http.StatusBadRequest)
		if persisted, err := store.Get(ctx, legacyKey); err != nil || persisted.Revision != previous.Revision {
			t.Fatalf("invalid confirmation changed the legacy record: revision %d, error %v", persisted.Revision, err)
		}
		clearBody, _ := json.Marshal(contracts.RouteCleanupRequest{ExpectedInventory: preview.Token, Confirmation: contracts.RouteCleanupConfirmationPhrase})
		cleared := requestJSON(admin, http.MethodPost, clearPath, credential, string(clearBody), "", http.StatusOK)
		var result contracts.RouteCleanupResponse
		if err := json.Unmarshal(cleared.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		if result.RouteCount != 4 || result.IdempotencyReceiptCount != 2 {
			t.Fatalf("clear result = %+v", result)
		}
		for _, key := range []contracts.RecordKey{legacyKey, currentKey} {
			if _, err := store.Get(ctx, key); !errors.Is(err, contracts.ErrRecordNotFound) {
				t.Fatalf("route record survived cleanup (%s): %v", key.RecordKey, err)
			}
		}
		for _, recordType := range []string{"route", "idempotency"} {
			keys, _, _, err := store.List(ctx, "router/routes", "global", "global", "", []contracts.RecordSelector{{
				Field: "record_type", Operator: contracts.RecordSelectorEqual, Values: []any{recordType},
			}}, 100)
			if err != nil || len(keys) != 0 {
				t.Fatalf("%s records after cleanup = %d, error %v", recordType, len(keys), err)
			}
		}
		request(handler.PublicHTTPHandler(), http.MethodGet, "/valid", "", "", http.StatusNotFound)
		createBody, err := json.Marshal(map[string]any{"path": "/valid", "match": "exact", "target": contracts.RouteTarget{
			Kind: contracts.TargetCoreFile, FileID: fileID, Disposition: contracts.DispositionInline,
		}})
		if err != nil {
			t.Fatal(err)
		}
		requestJSON(admin, http.MethodPost, "/api/admin/router/routes", credential, string(createBody), "router-recreated-route-0001", http.StatusCreated)
		request(handler.PublicHTTPHandler(), http.MethodGet, "/valid", "", "", http.StatusOK)
		requestJSON(admin, http.MethodPost, "/api/admin/router/routes", credential, string(createBody), "router-recreated-route-0002", http.StatusConflict)

		const contenders = 2
		gate := make(chan struct{})
		results := make(chan error, contenders)
		var wait sync.WaitGroup
		for index := 0; index < contenders; index++ {
			route, err := contracts.NewRoute(uuid.NewString(), "/contended", contracts.MatchExact,
				contracts.RouteTarget{Kind: contracts.TargetCoreFile, FileID: fileID, Disposition: contracts.DispositionInline}, time.Now().UTC())
			if err != nil {
				t.Fatal(err)
			}
			wait.Add(1)
			go func(index int, route contracts.Route) {
				defer wait.Done()
				<-gate
				_, createErr := repo.Create(ctx, route, fmt.Sprintf("router-same-path-%04d", index), fmt.Sprintf("same-path-%d", index))
				results <- createErr
			}(index, route)
		}
		close(gate)
		wait.Wait()
		close(results)
		successes, conflicts := 0, 0
		for createErr := range results {
			switch {
			case createErr == nil:
				successes++
			case errors.Is(createErr, routesrepo.ErrConflict):
				conflicts++
			default:
				t.Fatalf("concurrent same-path create = %v, want one success and one conflict", createErr)
			}
		}
		if successes != 1 || conflicts != 1 {
			t.Fatalf("concurrent same-path results = %d success, %d conflicts; want 1 each", successes, conflicts)
		}
		listed, _, err := repo.List(ctx, "", 100)
		if err != nil {
			t.Fatal(err)
		}
		contended := 0
		for _, route := range listed {
			if route.Path == "/contended" {
				contended++
			}
		}
		if contended != 1 {
			t.Fatalf("persisted routes at contended path = %d, want exactly one", contended)
		}
	})
}
