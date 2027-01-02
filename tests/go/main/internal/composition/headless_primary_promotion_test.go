//go:build full && configuration_acceptance && !devfixtures && !router

package composition

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	appconfig "github.com/Zubrium/cdn/main/internal/config"
	core "github.com/Zubrium/core/v3/presentation/lib"
	"github.com/google/uuid"
)

// This resolver is only used by the hosted disposable test. The controller
// fences the old primary and promotes a caught-up standby before publishing
// the marker. Production uses the separately verified signed authority.
type qaPromotionResolver struct {
	primary, promoted, marker string
}

func (r qaPromotionResolver) ResolvePrimary(_ context.Context, resource core.PrimaryResource) (core.PrimaryLease, error) {
	endpoint, generation := r.primary, uint64(1)
	validity := 500 * time.Millisecond
	if _, err := os.Stat(r.marker); err == nil {
		endpoint, generation, validity = r.promoted, 2, 5*time.Second
	}
	return core.PrimaryLease{Resource: resource, Endpoint: endpoint, Generation: generation, ValidUntil: time.Now().Add(validity), WriteFenced: true}, nil
}

func configureHeadlessPrimaryPromotion(t *testing.T, cfg *appconfig.Resolved) {
	t.Helper()
	run := os.Getenv("TEST_CONFIGURATION_FAILOVER_RUN_ID")
	if run == "" {
		return
	}
	if os.Getenv("GITHUB_ACTIONS") != "true" || os.Getenv("RUNNER_ENVIRONMENT") != "github-hosted" ||
		!regexp.MustCompile(`^[0-9]+-[0-9]+$`).MatchString(run) {
		t.Fatal("requires hosted disposable promotion controller")
	}
	root := os.Getenv("TEST_CONFIGURATION_FAILOVER_ROOT")
	expected := filepath.Join(os.Getenv("RUNNER_TEMP"), "zubrium-cdn-failover-"+run)
	owner, err := os.ReadFile(filepath.Join(root, ".run"))
	if !filepath.IsAbs(root) || root != expected || err != nil || string(owner) != run {
		t.Fatal("invalid promotion ownership marker")
	}
	primary, promoted := os.Getenv("QA_DB_URL"), os.Getenv("TEST_CONFIGURATION_PROMOTED_URL")
	for i, dsn := range []string{primary, promoted, os.Getenv("QA_MIGRATION_URL")} {
		u, err := url.Parse(dsn)
		port := "15432"
		if i == 1 {
			port = "15433"
		}
		if err != nil || u.Scheme != "postgres" || u.Hostname() != "127.0.0.1" || u.Port() != port ||
			u.Path != "/zubrium_qa_"+strings.ReplaceAll(run, "-", "_")+"_failover" || u.User == nil {
			t.Fatal("promotion database is not owned by this run")
		}
	}
	if cfg.Core.Database.Type != core.DatabaseTypePostgres {
		t.Fatal("promotion requires PostgreSQL")
	}
	cfg.Core.Database.PrimaryMode = core.DynamicPrimary
	cfg.Core.Database.PrimaryResolver = qaPromotionResolver{primary, promoted, filepath.Join(root, "promoted")}
}

func checkHeadlessPrimaryPromotion(t *testing.T, ctx context.Context, base string, original *http.Client, key string, first []byte) {
	t.Helper()
	root := os.Getenv("TEST_CONFIGURATION_FAILOVER_ROOT")
	var okCount, failCount atomic.Int64
	stop := make(chan struct{})
	var workers sync.WaitGroup
	// Independent real HTTP session and submission requests continue across the
	// fence. A failure is counted, never silently retried by this load generator.
	client := &http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{Proxy: nil, MaxIdleConnsPerHost: 8}}
	defer client.CloseIdleConnections()
	post := func(path, body, id string, cookies []*http.Cookie, expected int) ([]byte, []*http.Cookie, bool) {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+path, strings.NewReader(body))
		if err != nil {
			return nil, nil, false
		}
		req.Header.Set("Origin", "http://127.0.0.1:8080")
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		if id != "" {
			req.Header.Set("Idempotency-Key", id)
		}
		for _, cookie := range cookies {
			req.AddCookie(cookie)
		}
		resp, err := client.Do(req)
		if err != nil {
			return nil, nil, false
		}
		raw, readErr := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		resp.Body.Close()
		return raw, resp.Cookies(), readErr == nil && resp.StatusCode == expected
	}
	for i := 0; i < 4; i++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for {
				select {
				case <-stop:
					return
				case <-ctx.Done():
					return
				default:
				}
				_, cookies, ok := post("/forms/contact/session", "", "", nil, http.StatusCreated)
				if ok && len(cookies) > 0 {
					_, _, ok = post("/forms/contact/submit", `{"values":{"message":"promotion load"}}`, uuid.NewString(), cookies, http.StatusCreated)
				} else {
					ok = false
				}
				if ok {
					okCount.Add(1)
				} else {
					failCount.Add(1)
				}
				time.Sleep(50 * time.Millisecond)
			}
		}()
	}
	defer func() { close(stop); workers.Wait() }()
	deadline := time.Now().Add(2 * time.Minute)
	for okCount.Load() < 10 && time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(50 * time.Millisecond):
		}
	}
	if okCount.Load() < 10 {
		t.Fatal("pre-fence traffic did not succeed")
	}
	if err := os.WriteFile(filepath.Join(root, "ready"), []byte("ready"), 0600); err != nil {
		t.Fatal(err)
	}
	var promotedAt int64
	for time.Now().Before(deadline) {
		raw, err := os.ReadFile(filepath.Join(root, "promoted"))
		if err == nil {
			promotedAt, err = strconv.ParseInt(strings.TrimSpace(string(raw)), 10, 64)
			if err != nil {
				t.Fatal("invalid promotion timestamp")
			}
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(50 * time.Millisecond):
		}
	}
	if promotedAt == 0 {
		t.Fatal("controller did not promote the standby")
	}
	before := okCount.Load()
	// Replay the originally acknowledged submission with its original cookie
	// and idempotency key. A temporary outage is visible as a counted retry.
	retries := 0
	for time.Now().Before(deadline) {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/forms/contact/submit", strings.NewReader(`{"values":{"message":"fixture"}}`))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Origin", "http://127.0.0.1:8080")
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Idempotency-Key", key)
		resp, err := original.Do(req)
		if err == nil {
			raw, readErr := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
			resp.Body.Close()
			if resp.StatusCode == http.StatusCreated && readErr == nil {
				if !bytes.Equal(first, raw) {
					t.Fatal("acknowledged submission changed after promotion")
				}
				elapsed := time.Since(time.Unix(0, promotedAt))
				for okCount.Load() < before+10 && time.Now().Before(deadline) {
					time.Sleep(50 * time.Millisecond)
				}
				if okCount.Load() < before+10 {
					t.Fatal("traffic did not recover after promotion")
				}
				t.Logf("HEADLESS_PRIMARY_PROMOTION result=PASS acknowledged_replay=1/1 recovery_ms=%d load_success=%d load_failures=%d replay_retries=%d", elapsed.Milliseconds(), okCount.Load(), failCount.Load(), retries)
				return
			}
		}
		retries++
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal(fmt.Sprintf("promotion replay failed after %d retries", retries))
}
