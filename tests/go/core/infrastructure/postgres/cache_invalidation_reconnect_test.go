package postgres

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestDisposableCacheInvalidationReconnect(t *testing.T) {
	t.Run("CACHE-015", func(t *testing.T) {
		pool := openDisposablePool(t, "TEST_CACHE_INVALIDATION_RECONNECT_DATABASE_URL")
		ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
		defer cancel()
		reconnected := make(chan struct{}, 4)
		received := make(chan string, 4)
		done := make(chan struct{})
		go func() {
			defer close(done)
			WatchCacheInvalidations(ctx, rawDisposablePool(pool),
				func() { reconnected <- struct{}{} },
				func(payload string) { received <- payload },
				nil,
			)
		}()
		t.Cleanup(func() {
			cancel()
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Error("cache listener did not stop after cancellation")
			}
		})
		waitForListener := func() {
			t.Helper()
			select {
			case <-reconnected:
			case <-ctx.Done():
				t.Fatal("cache listener did not subscribe")
			}
		}
		sendAndVerify := func() {
			t.Helper()
			payload := uuid.NewString()
			if _, err := pool.Exec(ctx, "SELECT pg_notify('core_cache_invalidation', $1)", payload); err != nil {
				t.Fatal(err)
			}
			select {
			case observed := <-received:
				if observed != payload {
					t.Fatalf("got %q, want %q", observed, payload)
				}
			case <-ctx.Done():
				t.Fatal("did not receive PostgreSQL notification")
			}
		}
		waitForListener()
		sendAndVerify()

		// The guarded helper requires a fresh QA database with no other sessions.
		// Terminate only the connection subscribed to this test's channel.
		var terminated bool
		err := pool.QueryRow(ctx, `
		SELECT pg_terminate_backend(pid)
		FROM pg_stat_activity
		WHERE datname = current_database() AND usename = current_user
		  AND pid <> pg_backend_pid() AND query = 'LISTEN core_cache_invalidation'
	`).Scan(&terminated)
		if err != nil || !terminated {
			t.Fatalf("could not terminate this test's listener connection: %v", err)
		}

		waitForListener()
		sendAndVerify()
	})
}
