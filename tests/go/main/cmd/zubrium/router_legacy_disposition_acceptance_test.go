//go:build website_acceptance

package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	core "github.com/Zubrium/cdn/core/presentation"
	routerengine "github.com/Zubrium/cdn/engines/router"
	routesapp "github.com/Zubrium/cdn/engines/router/features/routes/application"
	routesrepo "github.com/Zubrium/cdn/engines/router/features/routes/repository"
	routerapi "github.com/Zubrium/cdn/engines/router/presentation"
	"github.com/Zubrium/cdn/main/internal/composition"
	"github.com/Zubrium/cdn/pkg/contracts"
	routerpresent "github.com/Zubrium/cdn/presentation/router"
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
			if err := runtime.Registry.Register(descriptor.OwnerID); err != nil {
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
		fileID, err := runtime.Files().CreateFile(ctx, session, uuid.NewString(), []string{"router_routes"},
			nil, "image/png", 7, strings.NewReader("fixture"))
		if err != nil {
			t.Fatal(err)
		}

		seed := func(path, disposition string) (contracts.Route, contracts.RecordKey, contracts.Record) {
			t.Helper()
			route, err := contracts.NewRoute(uuid.NewString(), host, path, contracts.MatchExact,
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

		request(handler.PublicHTTPHandler(), http.MethodGet, "/legacy", "", "", http.StatusNotFound)
		res := request(handler.PublicHTTPHandler(), http.MethodGet, "/valid", "", "", http.StatusOK)
		if res.Header().Get("Content-Disposition") != "inline" || res.Body.String() != "fixture" {
			t.Fatalf("valid inline file changed: %v", res.Header())
		}
		admin := handler.AdminHTTPHandler()
		deletePath := "/api/admin/router/routes/" + legacy.ID
		request(admin, http.MethodGet, deletePath, credential, "", http.StatusNotFound)
		request(admin, http.MethodDelete, deletePath, "", `"1"`, http.StatusUnauthorized)
		request(admin, http.MethodDelete, deletePath, credential, `"2"`, http.StatusConflict)
		if persisted, err := store.Get(ctx, legacyKey); err != nil || persisted.Revision != previous.Revision {
			t.Fatalf("rejected cleanup changed record: revision %d, error %v", persisted.Revision, err)
		}
		request(admin, http.MethodDelete, deletePath, credential, `"1"`, http.StatusNoContent)
		if _, err := store.Get(ctx, legacyKey); !errors.Is(err, contracts.ErrRecordNotFound) {
			t.Fatalf("deleted route is still present: %v", err)
		}
		if persisted, err := store.Get(ctx, currentKey); err != nil || persisted.Revision != current.Revision {
			t.Fatalf("cleanup changed a valid route: revision %d, error %v", persisted.Revision, err)
		}
		request(handler.PublicHTTPHandler(), http.MethodGet, "/valid", "", "", http.StatusOK)
	})
}
