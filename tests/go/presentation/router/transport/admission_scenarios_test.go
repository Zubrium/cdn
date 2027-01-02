package transport

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Zubrium/cdn/pkg/observability"
)

func scenarioServerConfig() ServerConfig {
	return ServerConfig{MaxInFlight: 2, RequestTimeout: time.Second, ShutdownTimeout: 2 * time.Second}
}

func scenarioObserver(t *testing.T) *observability.Observer {
	t.Helper()
	o, err := observability.New(observability.Config{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = o.Close(context.Background()) })
	return o
}

func scenarioRejection(t *testing.T, o *observability.Observer, reason string) {
	t.Helper()
	w := httptest.NewRecorder()
	o.MetricsHandler().ServeHTTP(w, httptest.NewRequest("GET", "/metrics", nil))
	for _, line := range strings.Split(w.Body.String(), "\n") {
		if strings.HasPrefix(line, "zubrium_concurrency_rejected_total{") &&
			strings.Contains(line, "scope=\"HTTP\"") && strings.Contains(line, "reason=\""+reason+"\"") &&
			strings.HasSuffix(line, " 1") {
			return
		}
	}
	t.Fatalf("missing single HTTP/%s rejection", reason)
}

func scenarioBlocking(t *testing.T) (http.Handler, <-chan struct{}, func()) {
	t.Helper()
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	t.Cleanup(unblock)
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/hold" {
			close(entered)
			<-release
		}
		w.WriteHeader(http.StatusNoContent)
	})
	return handler, entered, unblock
}

func scenarioRequest(h http.Handler, path string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	r := httptest.NewRequest("GET", path, nil)
	r.Header.Set("X-Route-ID", "other")
	h.ServeHTTP(w, r)
	return w
}

func scenarioStart(h http.Handler) <-chan int {
	done := make(chan int, 1)
	go func() { done <- scenarioRequest(h, "/hold").Code }()
	return done
}

func TestConcurrencyAdmissionScenario(t *testing.T) {
	t.Run("CONC-001", func(t *testing.T) {
		bad := scenarioServerConfig()
		bad.ShutdownTimeout = time.Millisecond
		if _, err := newIngressLimiter(bad, nil, "public-router"); !errors.Is(err, ErrInvalidIngressConcurrency) {
			t.Fatalf("invalid timeout: %v", err)
		}
		o := scenarioObserver(t)
		cfg := scenarioServerConfig()
		cfg.MaxInFlight = 1
		limiter, err := newIngressLimiter(cfg, o, "public-router")
		if err != nil {
			t.Fatal(err)
		}
		next, entered, release := scenarioBlocking(t)
		h := limiter.Wrap(next)
		done := scenarioStart(h)
		<-entered
		rejected := scenarioRequest(h, "/other")
		if rejected.Code != 503 || rejected.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("overload status=%d cache=%q", rejected.Code, rejected.Header().Get("Cache-Control"))
		}
		for _, path := range []string{"/healthz", "/readyz"} {
			if w := scenarioRequest(h, path); w.Code != 204 {
				t.Fatalf("%s status=%d", path, w.Code)
			}
		}
		scenarioRejection(t, o, "GLOBAL")
		release()
		if code := <-done; code != 204 {
			t.Fatalf("admitted status=%d", code)
		}
		if err := limiter.Close(context.Background()); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("CONC-011", func(t *testing.T) {
		limiter, err := newIngressLimiter(scenarioServerConfig(), nil, "public-router")
		if err != nil {
			t.Fatal(err)
		}
		next, entered, release := scenarioBlocking(t)
		h := limiter.Wrap(next)
		done := scenarioStart(h)
		<-entered
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
		defer cancel()
		if err := limiter.Close(ctx); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("close while active=%v", err)
		}
		if w := scenarioRequest(h, "/other"); w.Code != 503 {
			t.Fatalf("closed admission status=%d", w.Code)
		}
		release()
		if code := <-done; code != 204 {
			t.Fatalf("admitted status=%d", code)
		}
		for i := 0; i < 2; i++ {
			if err := limiter.Close(context.Background()); err != nil {
				t.Fatalf("drained close=%v", err)
			}
		}
	})
}

func TestConcurrencyLimitsScenario(t *testing.T) {
	t.Run("CONC-002", func(t *testing.T) {
		for _, setting := range []PerRouteAdmission{
			{Enabled: true, DefaultMaxInFlight: 3},
			{Enabled: true, DefaultMaxInFlight: 2, Overrides: []RouteAdmissionOverride{{ID: "x", Path: "/hold", MaxInFlight: 3}}},
			{Enabled: true, DefaultMaxInFlight: 2, Overrides: []RouteAdmissionOverride{{ID: "x", Path: "/hold", MaxInFlight: 1}, {ID: "y", Path: "/hold", MaxInFlight: 1}}},
			{Enabled: true, DefaultMaxInFlight: 2, Overrides: []RouteAdmissionOverride{{ID: "x", Path: "/hold", MaxInFlight: 1}, {ID: "x", Path: "/other", MaxInFlight: 1}}},
		} {
			if _, err := buildRouteAdmission(setting, 2); !errors.Is(err, ErrInvalidRouteAdmission) {
				t.Fatalf("invalid setting: %v", err)
			}
		}
		routes, err := buildRouteAdmission(PerRouteAdmission{Enabled: true, DefaultMaxInFlight: 2,
			Overrides: []RouteAdmissionOverride{{ID: "hold", Path: "/hold", MaxInFlight: 1}}}, 2)
		if err != nil {
			t.Fatal(err)
		}
		o := scenarioObserver(t)
		limiter, err := newIngressLimiterWithRoutes(scenarioServerConfig(), o, "public-router", routes)
		if err != nil {
			t.Fatal(err)
		}
		next, entered, release := scenarioBlocking(t)
		h := limiter.Wrap(next)
		done := scenarioStart(h)
		<-entered
		if w := scenarioRequest(h, "/hold?route=other"); w.Code != 503 {
			t.Fatalf("same path status=%d", w.Code)
		}
		if w := scenarioRequest(h, "/other?route=hold"); w.Code != 204 {
			t.Fatalf("other path status=%d", w.Code)
		}
		scenarioRejection(t, o, "PER_ROUTE")
		release()
		if code := <-done; code != 204 {
			t.Fatalf("admitted status=%d", code)
		}
		if err := limiter.Close(context.Background()); err != nil {
			t.Fatal(err)
		}
	})
}
