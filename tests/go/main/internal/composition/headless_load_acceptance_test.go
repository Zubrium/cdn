//go:build full && configuration_acceptance && !devfixtures && !router

package composition

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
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
	"sync/atomic"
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
	case "calibration", "peak", "endurance":
		rate, err := strconv.Atoi(os.Getenv("TEST_CONFIGURATION_LOAD_RATE"))
		if err != nil || rate < 1 || rate > 1200 {
			return productLoadProfile{}, false
		}
		seconds := map[string]int{"calibration": 60, "peak": 900, "endurance": 7200}[name]
		return productLoadProfile{rate, seconds, true}, true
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

// Uploads include synchronous storage staging and commit. All other HTTP
// operations retain the normal latency objective.
func productLatencyLimits(operation string) (int, int) {
	if operation == "upload" {
		return 1000, 2000
	}
	return 100, 250
}

func (s *productLoadStats) meetsObjective(operation string) bool {
	p95, p99 := productLatencyLimits(operation)
	return s.count > 0 && float64(s.errors)/float64(s.count) <= .001 &&
		s.percentile(.95) <= p95 && s.percentile(.99) <= p99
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

func runHeadlessProductLoad(t *testing.T, ctx context.Context, base, rpcURL, ca, cert, keyFile, token, profile string, observer *observability.Observer) {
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
	caPEM, err := os.ReadFile(ca)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(caPEM) {
		t.Fatal("invalid disposable RPC CA")
	}
	clientCert, err := tls.LoadX509KeyPair(cert, keyFile)
	if err != nil {
		t.Fatal(err)
	}
	rpcEndpoint, err := url.Parse(rpcURL)
	if err != nil || rpcEndpoint.Scheme != "https" || rpcEndpoint.Hostname() != "127.0.0.1" || rpcEndpoint.User != nil {
		t.Fatal("configuration load requires the disposable loopback RPC")
	}
	rpcEndpoint.Path = "/rpc"
	rpcTransport := &http.Transport{Proxy: nil, MaxIdleConnsPerHost: 128, MaxConnsPerHost: 128,
		TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS13, RootCAs: roots, Certificates: []tls.Certificate{clientCert}}}
	defer rpcTransport.CloseIdleConnections()
	rpcClient := &http.Client{Transport: rpcTransport, Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	png, err := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+aXioAAAAASUVORK5CYII=")
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var measuring atomic.Bool
	stats := map[string]*productLoadStats{"page": {}, "configuration": {}, "content": {}, "website": {}, "session": {}, "submit": {}, "upload": {}, "other": {}}
	var total productLoadStats
	failures := map[string]int64{}
	record := func(op string, elapsed time.Duration, failure string) {
		if !measuring.Load() {
			return
		}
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
			contentType := "application/json"
			if op == "upload" {
				contentType = "image/png"
			}
			req.Header.Set("Content-Type", contentType)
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
	rpcRead := func(op, source, address string) {
		start := time.Now()
		body, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": "load", "method": "read",
			"params": map[string]any{"system_id": "qa", "read": map[string]string{"source": source, "address": address}}})
		if err != nil {
			record(op, time.Since(start), "request_error")
			return
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, rpcEndpoint.String(), strings.NewReader(string(body)))
		if err != nil {
			record(op, time.Since(start), "request_error")
			return
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := rpcClient.Do(req)
		if err != nil {
			record(op, time.Since(start), "transport_error")
			return
		}
		raw, readErr := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
		resp.Body.Close()
		var reply struct {
			Result map[string]json.RawMessage
			Error  json.RawMessage
		}
		failure := ""
		if readErr != nil || resp.StatusCode != http.StatusOK || json.Unmarshal(raw, &reply) != nil || len(reply.Error) != 0 || reply.Result[source] == nil {
			failure = "rpc_error"
		}
		record(op, time.Since(start), failure)
	}
	cpu := func() float64 {
		var r syscall.Rusage
		if syscall.Getrusage(syscall.RUSAGE_SELF, &r) != nil {
			return 0
		}
		return float64(r.Utime.Sec+r.Stime.Sec) + float64(r.Utime.Usec+r.Stime.Usec)/1e6
	}
	runStage := func(seconds int) (int, int, float64) {
		start := time.Now().Add(100 * time.Millisecond)
		jobs := make(chan int, 128)
		var workers sync.WaitGroup
		for i := 0; i < 128; i++ {
			workers.Add(1)
			go func() {
				defer workers.Done()
				for kind := range jobs {
					switch kind {
					case 0:
						call("page", http.MethodGet, "/page/home", "", nil, "", http.StatusOK, "Fixture")
					case 1:
						rpcRead("configuration", "configuration", "page.home")
					case 2:
						rpcRead("content", "actual", "content_locales.global")
					case 3:
						rpcRead("website", "actual", "page.home")
					case 4:
						cookies := call("session", http.MethodPost, "/forms/contact/session", "", nil, "", http.StatusCreated, "")
						if len(cookies) == 0 {
							record("submit", 0, "session_failed")
							continue
						}
						call("submit", http.MethodPost, "/forms/contact/submit", "{\"values\":{\"message\":\"load\"}}", cookies, uuid.NewString(), http.StatusCreated, "")
					case 5:
						call("upload", http.MethodPost, "/load/upload", string(png), nil, uuid.NewString(), http.StatusCreated, "")
					case 6:
						rpcRead("other", "configuration", "forms_schema.contact")
					}
				}
			}()
		}
		// Twenty requests: 10 public, 4 configuration, 2 product reads, one
		// session/submit pair, one upload and one other configuration read.
		offered, scheduled := 0, 0
		duration := time.Duration(seconds) * time.Second
		for offered < settings.rate*seconds {
			position := offered % 20
			kind, size, op := 0, 1, "page"
			switch {
			case position < 10:
			case position < 14:
				kind, op = 1, "configuration"
			case position == 14:
				kind, op = 2, "content"
			case position == 15:
				kind, op = 3, "website"
			case position == 16:
				kind, size, op = 4, 2, "session"
			case position == 18:
				kind, op = 5, "upload"
			case position == 19:
				kind, op = 6, "other"
			default:
				t.Fatal("invalid workload position")
			}
			due := start.Add(time.Duration(float64(offered) / float64(settings.rate) * float64(time.Second)))
			if wait := time.Until(due); wait > 0 {
				time.Sleep(wait)
			}
			failure := ""
			if time.Since(due) > 100*time.Millisecond {
				failure = "queue_deadline"
			} else {
				select {
				case jobs <- kind:
					scheduled += size
				default:
					failure = "queue_full"
				}
			}
			if failure != "" {
				record(op, 0, failure)
				if size == 2 {
					record("submit", 0, failure)
				}
			}
			offered += size
		}
		close(jobs)
		workers.Wait()
		if remaining := time.Until(start.Add(duration)); remaining > 0 {
			time.Sleep(remaining)
		}
		drain := time.Since(start.Add(duration)).Seconds()
		return offered, scheduled, drain
	}
	warmup := 5
	if settings.gate {
		warmup = 30
	}
	runStage(warmup)
	beforeRejections := loadRejectionSnapshot(observer)
	cpuStart := cpu()
	measuring.Store(true)
	offered, scheduled, drain := runStage(settings.seconds)
	elapsed := float64(settings.seconds)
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
	report := map[string]any{"profile": profile, "target_rps": settings.rate, "offered": offered, "scheduled": scheduled, "elapsed_seconds": elapsed, "warmup_seconds": warmup, "drain_seconds": drain,
		"successful_rps": float64(total.count-total.errors) / elapsed, "total": total.report(), "operations": operations, "failure_reasons": failures, "resource_counter_deltas": rejections,
		"process_cpu_seconds": cpu() - cpuStart, "heap_bytes": mem.HeapAlloc, "rss_bytes": rss, "scope": "50% public, 20% HCL configuration, 10% Content/Website, 10% Forms, 5% upload, 5% other HCL; PNG 68 bytes"}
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
	if settings.gate {
		for name, operation := range stats {
			if !operation.meetsObjective(name) {
				t.Errorf("operation %s did not meet its declared SLO: %v", name, operation.report())
			}
		}
	}
	if total.count != int64(offered) || total.errors > 0 && !settings.gate ||
		settings.gate && (float64(total.errors)/float64(total.count) > .001 ||
			float64(total.count-total.errors)/elapsed < .95*float64(settings.rate)) {
		t.Fatalf("product load did not meet its declared gate: %s", encoded)
	}
}

func TestProductLoadSettings(t *testing.T) {
	for _, tc := range []struct {
		profile, rate     string
		wantRate, seconds int
		valid             bool
	}{
		{"smoke", "", 20, 5, true},
		{"diagnostic", "", 600, 30, true},
		{"calibration", "100", 100, 60, true},
		{"peak", "200", 200, 900, true},
		{"endurance", "160", 160, 7200, true},
		{"peak", "", 0, 0, false},
		{"calibration", "1201", 0, 0, false},
		{"endurance", "-1", 0, 0, false},
	} {
		t.Run(tc.profile+"_"+tc.rate, func(t *testing.T) {
			t.Setenv("TEST_CONFIGURATION_LOAD_RATE", tc.rate)
			got, ok := productLoadSettings(tc.profile)
			if ok != tc.valid || ok && (got.rate != tc.wantRate || got.seconds != tc.seconds) {
				t.Fatalf("settings=%+v valid=%t", got, ok)
			}
		})
	}
}

func TestProductOperationObjectives(t *testing.T) {
	for _, tc := range []struct {
		name    string
		latency time.Duration
		want    bool
	}{
		{"page", 100 * time.Millisecond, true},
		{"page", 101 * time.Millisecond, false},
		{"upload", time.Second, true},
		{"upload", 1001 * time.Millisecond, false},
	} {
		var stats productLoadStats
		stats.add(tc.latency, true)
		if got := stats.meetsObjective(tc.name); got != tc.want {
			t.Errorf("%s at %s: got %t, want %t", tc.name, tc.latency, got, tc.want)
		}
	}
}
