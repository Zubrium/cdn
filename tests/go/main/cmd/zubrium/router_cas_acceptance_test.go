//go:build website_acceptance

package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	routerengine "github.com/Zubrium/cdn/engines/router"
	routermodel "github.com/Zubrium/cdn/engines/router/features/routes/model"
	routesrepo "github.com/Zubrium/cdn/engines/router/features/routes/repository"
	"github.com/Zubrium/cdn/pkg/contracts"
	core "github.com/Zubrium/core/v3/presentation/lib"
	"github.com/google/uuid"
)

// TestRouterCASAcceptance verifies that a committed Router CAS remains
// replayable after its caller loses the storage acknowledgement, including
// when a newer target wins before the original request is retried.
func TestRouterCASAcceptance(t *testing.T) {
	t.Run("ROUTER-CAS-001", func(t *testing.T) {
		env := websitePersistenceEnvironment(t)
		websiteProxyPrivateS3Checks(t, &env)
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()

		bootstrap := websiteRunBootstrapSecret(env.runID)
		runtime, _, err := core.Start(ctx, websiteRuntimeConfig(env, bootstrap))
		if err != nil {
			t.Fatalf("start disposable Core: %v", err)
		}
		t.Cleanup(func() {
			closeCtx, closeCancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer closeCancel()
			if err := runtime.CloseContext(closeCtx); err != nil {
				t.Errorf("close disposable Core: %v", err)
			}
		})

		moduleID := routerengine.RecordDescriptor().OwnerID
		if err := runtime.Registry().Register(moduleID); err != nil {
			t.Fatalf("register Router module: %v", err)
		}
		store, err := websiteAcceptanceRecordStore(t, runtime, routerengine.RecordDescriptor())
		if err != nil {
			t.Fatalf("register Router module data: %v", err)
		}
		owned := &websiteOwnedKeys{store: store}
		t.Cleanup(func() { owned.deleteAll(t) })

		ambiguous := &routerCASLostAckStore{
			RecordDataStore: store,
			committed:       make(chan struct{}),
			release:         make(chan struct{}),
		}
		t.Cleanup(ambiguous.unblock)
		repository, err := routesrepo.NewModuleDataRepository(ambiguous)
		if err != nil {
			t.Fatalf("construct Router repository: %v", err)
		}
		path := "/router-cas-" + uuid.NewString()
		routeID := uuid.NewString()
		initialManifest, firstManifest, newerManifest := uuid.NewString(), uuid.NewString(), uuid.NewString()
		target, err := routermodel.NewStaticArtifactTarget("en-US", []routermodel.LocaleArtifactTarget{{
			Locale: "en-US", Revision: 1, ArtifactManifestFileID: initialManifest,
		}})
		if err != nil {
			t.Fatalf("construct initial target: %v", err)
		}
		route, err := routermodel.NewRoute(routeID, path, routermodel.MatchExact, target, time.Now().UTC())
		if err != nil {
			t.Fatalf("construct test route: %v", err)
		}
		createKey := "router-cas-create-" + uuid.NewString()
		if _, err := repository.Create(ctx, route, createKey, "router-cas-create-fingerprint"); err != nil {
			t.Fatalf("create disposable route: %v", err)
		}
		owned.add(
			routerCASRouteKey(path), routerCASIdempotencyKey(createKey),
			contracts.RecordKey{Namespace: "router/routes", ScopeType: "global", ScopeID: "global", RecordKey: "state:route-set"},
		)

		original := routesrepo.LocaleTargetUpdate{
			Locale: "en-US", ArtifactManifestFileID: firstManifest,
			ExpectedRouteRevision: route.Revision, ExpectedRevision: 1,
			IdempotencyKey: "router-cas-first-" + uuid.NewString(),
		}
		competitor := routesrepo.LocaleTargetUpdate{
			Locale: "en-US", ArtifactManifestFileID: newerManifest,
			ExpectedRouteRevision: route.Revision, ExpectedRevision: 2,
			IdempotencyKey: "router-cas-newer-" + uuid.NewString(),
		}
		owned.add(routerCASIdempotencyKey(original.IdempotencyKey), routerCASIdempotencyKey(competitor.IdempotencyKey))
		ambiguous.arm()

		type result struct {
			route routermodel.Route
			err   error
		}
		firstResult := make(chan result, 1)
		go func() {
			updated, updateErr := repository.ReplaceLocaleTarget(ctx, route.ID, original, time.Now().UTC())
			firstResult <- result{route: updated, err: updateErr}
		}()
		select {
		case <-ambiguous.committed:
		case <-ctx.Done():
			t.Fatalf("Router CAS did not reach committed state: %v", ctx.Err())
		}

		// The first storage mutation is committed but its response is still
		// withheld. A separate request advances the same locale target.
		newer, err := repository.ReplaceLocaleTarget(ctx, route.ID, competitor, time.Now().UTC())
		if err != nil {
			t.Fatalf("advance competing Router target: %v", err)
		}
		ambiguous.unblock()
		select {
		case first := <-firstResult:
			if !errors.Is(first.err, routesrepo.ErrUnavailable) {
				t.Fatalf("first CAS acknowledgement = %v, want unavailable after commit", first.err)
			}
		case <-ctx.Done():
			t.Fatalf("lost acknowledgement did not return: %v", ctx.Err())
		}

		// Reconstructing the repository models process loss: the retry must
		// recover from the durable idempotency receipt, not repeat the stale CAS.
		restarted, err := routesrepo.NewModuleDataRepository(store)
		if err != nil {
			t.Fatalf("reconstruct Router repository: %v", err)
		}
		replayed, err := restarted.ReplaceLocaleTarget(ctx, route.ID, original, time.Now().UTC())
		if err != nil {
			t.Fatalf("replay original CAS after restart: %v", err)
		}
		slot, ok := replayed.Target.LocaleTarget("en-US")
		newerSlot, newerOK := newer.Target.LocaleTarget("en-US")
		if !ok || !newerOK || slot.Revision != 3 || slot.ArtifactManifestFileID != newerManifest ||
			newerSlot.Revision != slot.Revision || newerSlot.ArtifactManifestFileID != slot.ArtifactManifestFileID {
			t.Fatalf("replayed stale request displaced latest target: replay=%+v concurrent=%+v", slot, newerSlot)
		}
	})
}

type routerCASLostAckStore struct {
	contracts.RecordDataStore
	mu        sync.Mutex
	armed     bool
	committed chan struct{}
	release   chan struct{}
	releaseMu sync.Once
}

func (store *routerCASLostAckStore) arm() {
	store.mu.Lock()
	defer store.mu.Unlock()
	store.armed = true
}

func (store *routerCASLostAckStore) unblock() {
	store.releaseMu.Do(func() { close(store.release) })
}

func (store *routerCASLostAckStore) Batch(ctx context.Context, mutations []contracts.RecordMutation) error {
	store.mu.Lock()
	injectLostAck := store.armed
	store.armed = false
	store.mu.Unlock()
	if err := store.RecordDataStore.Batch(ctx, mutations); err != nil {
		return err
	}
	if !injectLostAck {
		return nil
	}
	close(store.committed)
	select {
	case <-store.release:
		return fmt.Errorf("simulated lost acknowledgement after committed Router batch")
	case <-ctx.Done():
		return ctx.Err()
	}
}

func routerCASRouteKey(path string) contracts.RecordKey {
	digest := sha256.Sum256([]byte(path))
	return contracts.RecordKey{Namespace: "router/routes", ScopeType: "global", ScopeID: "global", RecordKey: "route:" + hex.EncodeToString(digest[:])}
}

func routerCASIdempotencyKey(value string) contracts.RecordKey {
	digest := sha256.Sum256([]byte(value))
	return contracts.RecordKey{Namespace: "router/routes", ScopeType: "global", ScopeID: "global", RecordKey: "idem:" + hex.EncodeToString(digest[:])}
}
