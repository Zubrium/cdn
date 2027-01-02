//go:build full && configuration_acceptance && !devfixtures && !router

package composition

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/Zubrium/cdn/pkg/observability"
	"github.com/google/uuid"
)

// These profiles run only against the loopback listener created by the
// disposable HCL acceptance test. They exercise the published artifact and
// real durable Forms operations. No production endpoint is accepted.
type productLoadProfile struct {
	rate, seconds int
	gate          bool
}

func productLoadSettings(name string) (productLoadProfile, bool) {
	switch name {
	case "smoke":
		return productLoadProfile{20, 5, false}, true
	case "diagnostic":
		return productLoadProfile{600, 30, true}, true
	case "peak":
		return productLoadProfile{600, 900, true}, true
	case "endurance":
		return productLoadProfile{480, 7200, true}, true
	default:
		return productLoadProfile{}, false
	}
}

type productLoadStats struct {
	count, errors int64
	histogram     [30001]uint64
}

func (s *productLoadStats) add(elapsed time.Duration, ok bool) {
	s.count++
	if !ok {
		s.errors++
	}
	ms := int(math.Ceil(float64(elapsed) / float64(time.Millisecond)))
	if ms < 0 {
		ms = 0
	}
	if ms > 30000 {
		ms = 30000
	}
	s.histogram[ms]++
}
func (s *productLoadStats) percentile(p float64) int {
	if s.count == 0 {
		return 0
	}
	target := uint64(math.Ceil(float64(s.count) * p))
	var n uint64
	for ms, count := range s.histogram {
		n += count
		if n >= target {
			return ms
		}
	}
	return 30000
}
func (s *productLoadStats) report() map[string]any {
	return map[string]any{"count": s.count, "errors": s.errors, "p50_ms": s.percentile(.5), "p95_ms": s.percentile(.95), "p99_ms": s.percentile(.99)}
}

// loadRejectionSnapshot records bounded Core and ingress counters without
// exposing request data. Differences isolate rejections during the load.
func loadRejectionSnapshot(observer *observability.Observer) map[string]float64 {
	response := httptest.NewRecorder()
	observer.MetricsHandler().ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	result := make(map[string]float64)
	for _, line := range strings.Split(response.Body.String(), "\n") {
		if !strings.HasPrefix(line, "zubrium_core_resource_total{") &&
			!strings.HasPrefix(line, "zubrium_concurrency_rejected_total{") {
			continue
		}
		split := strings.LastIndexByte(line, ' ')
		if split < 0 {
			continue
		}
		value, err := strconv.ParseFloat(line[split+1:], 64)
		if err == nil {
			result[line[:split]] = value
		}
	}
	return result
}

func runHeadlessProductLoad(t *testing.T, ctx context.Context, base, profile string, observer *observability.Observer) {
	t.Helper()
	settings, ok := productLoadSettings(profile)
	u, err := url.Parse(base)
	if !ok || err != nil || u.Scheme != "http" || u.Path != "" || u.User != nil || u.RawQuery != "" {
		t.Fatal("invalid disposable product load configuration")
	}
	host, _, err := net.SplitHostPort(u.Host)
	if err != nil || host != "127.0.0.1" {
		t.Fatal("product load requires a loopback listener")
	}
	transport := &http.Transport{Proxy: nil, MaxIdleConns: 256, MaxIdleConnsPerHost: 128, MaxConnsPerHost: 128}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	var mu sync.Mutex
	stats := map[string]*productLoadStats{"page": {}, "session": {}, "submit": {}}
	var total productLoadStats
	failures := map[string]int64{}
	record := func(op string, elapsed time.Duration, failure string) {
		mu.Lock()
		defer mu.Unlock()
		stats[op].add(elapsed, failure == "")
		total.add(elapsed, failure == "")
		if failure != "" {
			failures[op+"/"+failure]++
		}
	}
	call := func(op, method, path, body string, cookies []*http.Cookie, key string, expected int, content string) []*http.Cookie {
		start := time.Now()
		req, err := http.NewRequestWithContext(ctx, method, base+path, strings.NewReader(body))
		if err != nil {
			record(op, time.Since(start), "request_error")
			return nil
		}
		if method == http.MethodPost {
			req.Header.Set("Origin", "http://127.0.0.1:8080")
		}
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		if key != "" {
			req.Header.Set("Idempotency-Key", key)
		}
		for _, cookie := range cookies {
			req.AddCookie(cookie)
		}
		resp, err := client.Do(req)
		if err != nil {
			record(op, time.Since(start), "transport_error")
			return nil
		}
		data, readErr := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
		resp.Body.Close()
		failure := ""
		switch {
		case readErr != nil:
			failure = "read_error"
		case resp.StatusCode != expected:
			failure = fmt.Sprintf("http_%d", resp.StatusCode)
		case content != "" && !strings.Contains(string(data), content):
			failure = "content_mismatch"
		}
		record(op, time.Since(start), failure)
		if failure != "" {
			return nil
		}
		return resp.Cookies()
	}
	cpu := func() float64 {
		var r syscall.Rusage
		if syscall.Getrusage(syscall.RUSAGE_SELF, &r) != nil {
			return 0
		}
		return float64(r.Utime.Sec+r.Stime.Sec) + float64(r.Utime.Usec+r.Stime.Usec)/1e6
	}
	beforeRejections := loadRejectionSnapshot(observer)
	cpuStart := cpu()
	start := time.Now().Add(100 * time.Millisecond)
	jobs := make(chan bool, 128)
	var workers sync.WaitGroup
	for i := 0; i < 128; i++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for form := range jobs {
				if !form {
					call("page", http.MethodGet, "/page/home", "", nil, "", http.StatusOK, "Fixture")
					continue
				}
				cookies := call("session", http.MethodPost, "/forms/contact/session", "", nil, "", http.StatusCreated, "")
				if len(cookies) == 0 {
					record("submit", 0, "session_failed")
					continue
				}
				call("submit", http.MethodPost, "/forms/contact/submit", `{"values":{"message":"load"}}`, cookies, uuid.NewString(), http.StatusCreated, "")
			}
		}()
	}
	// Every block schedules fourteen page requests and three session/submit
	// pairs, for twenty requests in total. The queue is bounded.
	offered, scheduled := 0, 0
	duration := time.Duration(settings.seconds) * time.Second
	for offered < settings.rate*settings.seconds {
		form := offered%20 >= 14
		size := 1
		if form {
			size = 2
		}
		due := start.Add(time.Duration(float64(offered) / float64(settings.rate) * float64(time.Second)))
		if wait := time.Until(due); wait > 0 {
			time.Sleep(wait)
		}
		op := "page"
		if form {
			op = "session"
		}
		if time.Since(due) > 100*time.Millisecond {
			record(op, 0, "queue_deadline")
			if form {
				record("submit", 0, "queue_deadline")
			}
		} else {
			select {
			case jobs <- form:
				scheduled += size
			default:
				record(op, 0, "queue_full")
				if form {
					record("submit", 0, "queue_full")
				}
			}
		}
		offered += size
	}
	close(jobs)
	workers.Wait()
	if remaining := time.Until(start.Add(duration)); remaining > 0 {
		time.Sleep(remaining)
	}
	elapsed := time.Since(start).Seconds()
	if elapsed < duration.Seconds() {
		t.Fatal("product load measurement ended early")
	}
	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)
	var usage syscall.Rusage
	_ = syscall.Getrusage(syscall.RUSAGE_SELF, &usage)
	rss := usage.Maxrss
	if runtime.GOOS != "darwin" {
		rss *= 1024
	}
	rejections := map[string]float64{}
	for key, value := range loadRejectionSnapshot(observer) {
		if delta := value - beforeRejections[key]; delta != 0 {
			rejections[key] = delta
		}
	}
	operations := map[string]any{}
	for name, s := range stats {
		operations[name] = s.report()
	}
	report := map[string]any{"profile": profile, "offered": offered, "scheduled": scheduled, "elapsed_seconds": elapsed,
		"successful_rps": float64(total.count-total.errors) / elapsed, "total": total.report(), "operations": operations, "failure_reasons": failures, "resource_counter_deltas": rejections,
		"process_cpu_seconds": cpu() - cpuStart, "heap_bytes": mem.HeapAlloc, "rss_bytes": rss, "scope": "disposable Router, published page, Forms sessions and submissions"}
	if shards := os.Getenv("TEST_CONFIGURATION_SHARDS"); shards != "" {
		report["shards_on_one_host"] = shards
		report["shard_backend"] = os.Getenv("TEST_CONFIGURATION_TOPOLOGY")
		if report["shard_backend"] == "" {
			report["shard_backend"] = "sqlite"
		}
	}
	encoded, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("HEADLESS_PRODUCT_LOAD %s", encoded)
	if total.count != int64(offered) || total.errors > 0 && !settings.gate ||
		settings.gate && (float64(total.errors)/float64(total.count) > .001 || total.percentile(.95) > 100 || total.percentile(.99) > 250 ||
			float64(total.count-total.errors)/elapsed < .95*float64(settings.rate)) {
		t.Fatalf("product load did not meet its declared gate: %s", encoded)
	}
}
