package router

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"path"
	"regexp"
	"strings"
	"testing"
	"time"
)

func testDisposableCachingProxy(t *testing.T) {
	t.Helper()
	if os.Getenv("CACHE_ROUTER_TEST_DISPOSABLE") != "1" {
		t.Skip("run the isolated Website E2E harness with a caching proxy")
	}
	required := func(name string) string {
		t.Helper()
		if value := os.Getenv(name); value != "" {
			return value
		}
		t.Fatalf("%s is required", name)
		return ""
	}
	localOrigin := func(name string) string {
		t.Helper()
		value := required(name)
		origin, err := url.Parse(value)
		if err != nil || origin.Scheme != "http" || origin.Hostname() != "127.0.0.1" ||
			origin.Port() == "" || origin.User != nil || origin.Path != "" || origin.RawQuery != "" || origin.Fragment != "" {
			t.Fatalf("%s must be an explicit loopback origin", name)
		}
		return value
	}
	base := localOrigin("CACHE_ROUTER_TEST_PROXY_BASE_URL")
	adminOrigin := localOrigin("CACHE_ROUTER_TEST_ADMIN_ORIGIN")
	pagePath := required("CACHE_ROUTER_TEST_PAGE_PATH")
	formPath := required("CACHE_ROUTER_TEST_FORM_PATH")
	credential := required("CACHE_ROUTER_TEST_ADMIN_CREDENTIAL")
	timeout, err := time.ParseDuration(required("CACHE_ROUTER_TEST_TIMEOUT"))
	if err != nil || timeout <= 0 {
		t.Fatal("invalid proxy acceptance timeout")
	}
	for _, path := range []string{pagePath, formPath} {
		if !strings.HasPrefix(path, "/") || strings.HasPrefix(path, "//") || strings.ContainsAny(path, "?#") {
			t.Fatalf("invalid fixture path: %q", path)
		}
	}
	transport := &http.Transport{DisableCompression: true}
	t.Cleanup(transport.CloseIdleConnections)
	newClient := func() *http.Client {
		jar, err := cookiejar.New(nil)
		if err != nil {
			t.Fatal(err)
		}
		return &http.Client{Timeout: timeout, Transport: transport, Jar: jar,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	}
	do := func(client *http.Client, method, path string, body []byte, headers map[string]string) *http.Response {
		t.Helper()
		request, err := http.NewRequest(method, base+path, bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		for key, value := range headers {
			request.Header.Set(key, value)
		}
		response, err := client.Do(request)
		if err != nil {
			t.Fatalf("%s %s: %v", method, path, err)
		}
		t.Cleanup(func() { _ = response.Body.Close() })
		return response
	}
	check := func(response *http.Response, status int, cacheControl, cacheStatus string) {
		t.Helper()
		if response.StatusCode != status || response.Header.Get("Cache-Control") != cacheControl ||
			response.Header.Get("X-QA-Cache-Status") != cacheStatus {
			t.Fatalf("%s %s: status=%d cache-control=%q cache-status=%q, want %d/%q/%q",
				response.Request.Method, response.Request.URL.Path, response.StatusCode,
				response.Header.Get("Cache-Control"), response.Header.Get("X-QA-Cache-Status"), status, cacheControl, cacheStatus)
		}
	}
	read := func(response *http.Response) []byte {
		t.Helper()
		defer response.Body.Close()
		body, err := io.ReadAll(io.LimitReader(response.Body, 1<<20))
		if err != nil {
			t.Fatal(err)
		}
		return body
	}

	anonymous := newClient()
	var page []byte
	for range 2 {
		response := do(anonymous, http.MethodGet, pagePath, nil, nil)
		check(response, http.StatusOK, "no-store", "MISS")
		page = read(response)
		if !bytes.Contains(page, []byte(`lang="en-US"`)) {
			t.Fatal("default production document is missing")
		}
	}
	hydration := regexp.MustCompile(`src="(/[^"]*/assets/hydrate\.[a-f0-9]{64}\.mjs)"`).FindSubmatch(page)
	if len(hydration) != 2 {
		t.Fatal("production document lacks a content-addressed hydration asset")
	}
	hydrationResponse := do(anonymous, http.MethodGet, string(hydration[1]), nil, nil)
	check(hydrationResponse, http.StatusOK, "public, max-age=31536000, immutable", "MISS")
	runtimeAsset := regexp.MustCompile(`"\./(runtime\.[a-f0-9]{64}\.mjs)"`).FindSubmatch(read(hydrationResponse))
	if len(runtimeAsset) != 2 {
		t.Fatal("hydration asset lacks a content-addressed runtime import")
	}
	runtimePath := path.Join(path.Dir(string(hydration[1])), string(runtimeAsset[1]))
	const immutable = "public, max-age=31536000, immutable"
	identity := do(anonymous, http.MethodGet, runtimePath, nil, nil)
	check(identity, http.StatusOK, immutable, "MISS")
	identityBody := read(identity)
	vary := identity.Header.Get("Vary")
	if !strings.Contains(vary, "Accept-Encoding") || !strings.Contains(vary, "Accept-Language") || identity.Header.Get("Content-Encoding") != "" {
		t.Fatalf("identity representation has invalid encoding negotiation: %q", vary)
	}
	for _, headers := range []map[string]string{
		{"Accept-Encoding": "gzip"},
		{"Accept-Encoding": "gzip", "Accept-Language": "de-DE"},
	} {
		for _, cacheStatus := range []string{"MISS", "HIT"} {
			response := do(anonymous, http.MethodGet, runtimePath, nil, headers)
			check(response, http.StatusOK, immutable, cacheStatus)
			if response.Header.Get("Content-Encoding") != "gzip" || response.Header.Get("ETag") != identity.Header.Get("ETag") {
				t.Fatal("cached gzip variant lost encoding or ETag")
			}
			reader, err := gzip.NewReader(bytes.NewReader(read(response)))
			if err != nil {
				t.Fatal(err)
			}
			decoded, err := io.ReadAll(io.LimitReader(reader, 1<<20))
			reader.Close()
			if err != nil || !bytes.Equal(decoded, identityBody) {
				t.Fatal("cached gzip variant changed runtime bytes")
			}
		}
	}
	cookieLocale := do(anonymous, http.MethodGet, runtimePath, nil, map[string]string{"Cookie": "zubrium_locale=de-DE"})
	check(cookieLocale, http.StatusOK, "no-store", "BYPASS")
	if !bytes.Equal(read(cookieLocale), identityBody) {
		t.Fatal("locale cookie changed a shared runtime asset")
	}

	visitor := newClient()
	created := do(visitor, http.MethodPost, formPath, nil, nil)
	check(created, http.StatusCreated, "no-store", "")
	var session struct{ ID string }
	if json.Unmarshal(read(created), &session) != nil || session.ID == "" {
		t.Fatal("form session creation did not issue an ID")
	}
	for range 2 {
		resumed := do(visitor, http.MethodGet, formPath, nil, nil)
		check(resumed, http.StatusOK, "no-store", "MISS")
		var current struct{ ID string }
		if json.Unmarshal(read(resumed), &current) != nil || current.ID != session.ID {
			t.Fatal("form session changed on a repeat read")
		}
	}
	foreign := do(anonymous, http.MethodGet, formPath, nil, nil)
	check(foreign, http.StatusNotFound, "no-store", "MISS")
	_ = read(foreign)

	admin := newClient()
	adminHeaders := map[string]string{"Origin": adminOrigin, "Content-Type": "application/json"}
	body, _ := json.Marshal(map[string]string{"credential": credential})
	login := do(admin, http.MethodPost, "/api/admin/session", body, adminHeaders)
	check(login, http.StatusCreated, "no-store", "")
	_ = read(login)
	for range 2 {
		session := do(admin, http.MethodGet, "/api/admin/session", nil, adminHeaders)
		check(session, http.StatusOK, "no-store", "MISS")
		var payload struct{ Principal struct{ ID string } }
		if json.Unmarshal(read(session), &payload) != nil || payload.Principal.ID == "" {
			t.Fatal("Admin session did not return the authenticated principal")
		}
	}
	for _, path := range []string{"/api/admin/session", "/api/admin/notifications"} {
		rejected := do(anonymous, http.MethodGet, path, nil, nil)
		check(rejected, http.StatusUnauthorized, "no-store", "MISS")
		_ = read(rejected)
	}
	stream := do(admin, http.MethodGet, "/api/admin/notifications", nil, adminHeaders)
	check(stream, http.StatusOK, "no-store", "MISS")
	if !strings.HasPrefix(stream.Header.Get("Content-Type"), "text/event-stream") {
		t.Fatal("notifications endpoint did not return an SSE stream")
	}
	if line, err := bufio.NewReader(stream.Body).ReadString('\n'); err != nil || line != ": heartbeat\n" {
		t.Fatalf("SSE heartbeat through caching proxy: %q, %v", line, err)
	}
	_ = stream.Body.Close()
}
