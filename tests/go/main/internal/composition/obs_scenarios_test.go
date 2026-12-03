//go:build full && !devfixtures && !router

package composition

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zubrium/cdn/main/internal/bus"
	"github.com/Zubrium/cdn/pkg/contracts"
	mediaprofile "github.com/Zubrium/cdn/pkg/contracts/media"
	"github.com/Zubrium/cdn/pkg/observability"
	mediaworker "github.com/Zubrium/cdn/workers/media"
)

type obsDispatcherResponse struct {
	Value string
}

func obsDispatcherTraceID(t *testing.T) string {
	t.Helper()
	var value [16]byte
	if _, err := rand.Read(value[:]); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(value[:])
}

func obsDispatcherOpenObserveSearch(t *testing.T, searchURL, auth, traceID string) []byte {
	t.Helper()
	client := &http.Client{Timeout: 10 * time.Second}
	start := time.Now().Add(-2 * time.Hour).UnixMicro()
	end := time.Now().Add(time.Minute).UnixMicro()
	var latest []byte
	for attempt := 0; attempt < 20; attempt++ {
		payload, err := json.Marshal(map[string]any{
			"query": map[string]any{
				"sql":        fmt.Sprintf("SELECT * FROM %q WHERE trace_id = '%s'", "default", traceID),
				"start_time": start,
				"end_time":   end,
				"size":       50,
			},
			"search_type": "ui",
		})
		if err != nil {
			t.Fatal(err)
		}
		request, err := http.NewRequest(http.MethodPost, strings.TrimSuffix(searchURL, "/")+"?type=traces", strings.NewReader(string(payload)))
		if err != nil {
			t.Fatal(err)
		}
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("Authorization", "Basic "+auth)
		response, err := client.Do(request)
		if err != nil {
			t.Fatalf("OpenObserve search: %v", err)
		}
		latest, err = io.ReadAll(response.Body)
		_ = response.Body.Close()
		if err != nil {
			t.Fatalf("read OpenObserve search: %v", err)
		}
		if response.StatusCode == http.StatusBadRequest && bytes.Contains(latest, []byte("Search stream not found")) {
			time.Sleep(time.Second)
			continue
		}
		if response.StatusCode != http.StatusOK {
			t.Fatalf("OpenObserve search status %d: %.512s", response.StatusCode, latest)
		}
		if strings.Contains(string(latest), traceID) && strings.Contains(string(latest), "http.server") &&
			strings.Contains(string(latest), "bus.dispatch") && strings.Contains(string(latest), "worker.task") {
			return latest
		}
		time.Sleep(time.Second)
	}
	return latest
}

func obsDispatcherBindings(observer *observability.Observer) (contracts.Operation[contracts.OperationTask, contracts.OperationOutcome], map[contracts.Key]TaskOperationBinding) {
	key := contracts.Key{ID: mediaworker.OperationID, Version: mediaprofile.WorkContractVersion}
	operation := contracts.Operation[contracts.OperationTask, contracts.OperationOutcome]{Key: key}
	worker := observedTaskOperation(observer, mediaworker.DataModuleID, key,
		func(context.Context, contracts.OperationTask) (contracts.OperationOutcome, error) {
			return contracts.OperationOutcome{Result: json.RawMessage(`{"Value":"business-ok"}`)}, nil
		})
	return operation, map[contracts.Key]TaskOperationBinding{
		key: {TaskClass: mediaworker.DataModuleID, Handler: worker},
	}
}

func obsDispatcherLocalBoundary(t *testing.T) {
	t.Helper()
	directory := t.TempDir()
	observer, err := observability.New(observability.Config{
		Mode: observability.ModeFile, Directory: directory, MaxFileBytes: 1 << 20, MaxFiles: 2,
		MinLevel: observability.LevelDebug, ServiceName: "zubrium", ServiceVersion: "1.2.3",
		InstanceID: "obs-local-instance", Profile: "full",
	})
	if err != nil {
		t.Fatalf("create file-mode observer: %v", err)
	}
	operation, bindings := obsDispatcherBindings(observer)
	dispatcher, err := newWorkerTaskDispatcher(bus.ConcurrencyLimits{MaxInFlight: 2}, bindings, observer)
	if err != nil {
		_ = observer.Close(context.Background())
		t.Fatalf("create production worker dispatcher: %v", err)
	}
	closed := false
	t.Cleanup(func() {
		if closed {
			return
		}
		closeCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = dispatcher.Close(closeCtx)
		_ = observer.Close(closeCtx)
	})

	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/obs/ping", func(w http.ResponseWriter, r *http.Request) {
		response, callErr := contracts.Call(r.Context(), dispatcher, operation, contracts.OperationTask{TaskID: "obs-local-task"})
		if callErr != nil {
			http.Error(w, "dispatch failed", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(response.Result)
	})
	traceID := obsDispatcherTraceID(t)
	request := httptest.NewRequest(http.MethodGet, "/api/obs/ping", nil)
	request.Header.Set("traceparent", "00-"+traceID+"-abcdef0123456789-01")
	recorder := httptest.NewRecorder()
	identity := observability.Identity{
		ModuleKind: observability.ModuleKindPresentation, ModuleID: "admin",
		ComponentID: "http-server", OperationID: "presentation.http/get/v1",
	}
	observer.HTTP(identity, mux).ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("local boundary returned status %d: %s", recorder.Code, recorder.Body.String())
	}
	var response obsDispatcherResponse
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode local boundary response: %v", err)
	}
	if response.Value != "business-ok" {
		t.Fatalf("local boundary changed business result: %#v", response)
	}

	closeCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := dispatcher.Close(closeCtx); err != nil {
		t.Fatalf("close local dispatcher: %v", err)
	}
	if err := observer.Close(closeCtx); err != nil {
		t.Fatalf("close local observer: %v", err)
	}
	closed = true

	body, err := os.ReadFile(filepath.Join(directory, "spans.jsonl"))
	if err != nil {
		t.Fatalf("read local spans: %v", err)
	}
	want := map[string]string{
		"http.server":  "presentation",
		"bus.dispatch": "bus",
		"worker.task":  "worker",
	}
	seen := make(map[string]bool, len(want))
	for _, line := range strings.Split(strings.TrimSpace(string(body)), "\n") {
		var span map[string]any
		if err := json.Unmarshal([]byte(line), &span); err != nil {
			t.Fatalf("decode local span record: %v", err)
		}
		name, _ := span["name"].(string)
		moduleKind, _ := span["module.kind"].(string)
		if expectedKind, required := want[name]; required {
			if moduleKind != expectedKind {
				t.Fatalf("span %q has module.kind %q, want %q", name, moduleKind, expectedKind)
			}
			gotTraceID, _ := span["trace_id"].(string)
			if gotTraceID != traceID {
				t.Fatalf("span %q has trace_id %q, want %q", name, gotTraceID, traceID)
			}
			if seen[name] {
				t.Fatalf("local boundary emitted duplicate %q spans", name)
			}
			seen[name] = true
		}
	}
	for name := range want {
		if !seen[name] {
			t.Fatalf("local boundary did not emit %q on trace %s", name, traceID)
		}
	}
}

func TestObsDispatcherScenario(t *testing.T) {
	t.Run("OBS-008", func(t *testing.T) {
		obsDispatcherLocalBoundary(t)
		t.Log("local boundary passed: HTTP -> typed contracts.Call -> allowlisted Dispatcher -> production worker wrapper; three same-trace spans recorded")

		live := strings.TrimSpace(os.Getenv("OBS_TEST_OTEL_ENDPOINT"))
		failed := strings.TrimSpace(os.Getenv("OBS_TEST_OTEL_FAILURE_ENDPOINT"))
		searchURL := strings.TrimSpace(os.Getenv("OBS_TEST_OQ_SEARCH_URL"))
		auth := strings.TrimSpace(os.Getenv("OBS_TEST_OQ_AUTH"))
		if live == "" || failed == "" || searchURL == "" || auth == "" {
			t.Skip("blocked: OBS-008 requires the disposable OTLP failure/recovery and OpenObserve endpoints")
		}

		run := func(endpoint, traceID string) (status int, value string, closeErr error, requestTime, totalTime time.Duration) {
			started := time.Now()
			observer, err := observability.New(observability.Config{
				Mode: observability.ModeOTLP, Endpoint: endpoint, Insecure: true, Timeout: 5 * time.Second,
				MetricFlush: time.Hour, ServiceName: "zubrium", ServiceVersion: "1.2.3",
				InstanceID: "obs-instance-1", Profile: "full",
			})
			if err != nil {
				t.Fatalf("create OTLP observer: %v", err)
			}
			closed := false
			defer func() {
				if !closed {
					_ = observer.Close(context.Background())
				}
			}()

			operation, bindings := obsDispatcherBindings(observer)
			dispatcher, err := newWorkerTaskDispatcher(bus.ConcurrencyLimits{MaxInFlight: 2}, bindings, observer)
			if err != nil {
				t.Fatalf("create production worker dispatcher: %v", err)
			}

			mux := http.NewServeMux()
			mux.HandleFunc("GET /api/obs/ping", func(w http.ResponseWriter, r *http.Request) {
				response, callErr := contracts.Call(r.Context(), dispatcher, operation, contracts.OperationTask{TaskID: "obs-task"})
				if callErr != nil {
					http.Error(w, "dispatch failed", http.StatusInternalServerError)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write(response.Result)
			})
			identity := observability.Identity{
				ModuleKind: observability.ModuleKindPresentation, ModuleID: "admin",
				ComponentID: "http-server", OperationID: "presentation.http/get/v1",
			}
			request := httptest.NewRequest(http.MethodGet, "/api/obs/ping", nil)
			request.Header.Set("traceparent", "00-"+traceID+"-abcdef0123456789-01")
			requestStarted := time.Now()
			recorder := httptest.NewRecorder()
			observer.HTTP(identity, mux).ServeHTTP(recorder, request)
			requestTime = time.Since(requestStarted)
			status = recorder.Code
			var result obsDispatcherResponse
			if err := json.Unmarshal(recorder.Body.Bytes(), &result); err == nil {
				value = result.Value
			}

			closeCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			closeErr = dispatcher.Close(closeCtx)
			if closeErr == nil {
				closeErr = observer.Close(closeCtx)
			}
			closed = true
			totalTime = time.Since(started)
			return status, value, closeErr, requestTime, totalTime
		}

		outageTrace := obsDispatcherTraceID(t)
		status, value, _, requestTime, totalTime := run(failed, outageTrace)
		if status != http.StatusOK || value != "business-ok" {
			t.Fatalf("Collector outage changed business result: status=%d value=%q", status, value)
		}
		if requestTime > 3*time.Second || totalTime > 11*time.Second {
			t.Fatalf("unreachable Collector exceeded bounds: request=%s total=%s", requestTime, totalTime)
		}

		recoveryTrace := obsDispatcherTraceID(t)
		status, value, closeErr, requestTime, totalTime := run(live, recoveryTrace)
		if status != http.StatusOK || value != "business-ok" || closeErr != nil || requestTime > 3*time.Second || totalTime > 11*time.Second {
			t.Fatalf("recovery run failed: status=%d value=%q close=%v request=%s total=%s", status, value, closeErr, requestTime, totalTime)
		}
		body := obsDispatcherOpenObserveSearch(t, searchURL, auth, recoveryTrace)
		text := string(body)
		for _, marker := range []string{recoveryTrace, "http.server", "bus.dispatch", "worker.task"} {
			if !strings.Contains(text, marker) {
				t.Fatalf("recovered trace is missing %q: %.1024s", marker, text)
			}
		}
	})
}
