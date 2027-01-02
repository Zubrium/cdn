#!/usr/bin/env python3
"""Build a test-only Go overlay for bounded Loader upload timing diagnostics."""
import json
from pathlib import Path
import sys

overlay_path, work = map(Path, sys.argv[1:])
root = Path(__file__).resolve().parents[2]
mapping = json.loads(overlay_path.read_text())["Replace"]
work.mkdir(exist_ok=True)


def replace_once(text, old, new):
    if text.count(old) != 1:
        raise SystemExit("diagnostic overlay anchor mismatch: " + old[:80])
    return text.replace(old, new, 1)


def overlay_source(relative, transform):
    target = root / relative
    original = Path(mapping.get(str(target), str(target)))
    output = work / (target.parent.name + "-" + target.name)
    output.write_text(transform(original.read_text()))
    mapping[str(target)] = str(output)


def loader(text):
    return replace_once(text, "service := &Service{identity: identity, files: files, data: data, cfg: cfg,",
                        "service := &Service{identity: identity, files: diagnosticFiles{files}, data: diagnosticData{data}, cfg: cfg,")


def uploads(text):
    for signature, index in (
        ("func (s *Service) BeginUpload(ctx context.Context, input api.BeginUploadInput) (api.UploadSession, error) {", 0),
        ("func (s *Service) PutUploadPart(ctx context.Context, id string, number int, size int64, checksum string, body io.Reader) (api.UploadSession, error) {", 1),
        ("func (s *Service) CommitUpload(ctx context.Context, id string) (api.File, error) {", 2),
    ):
        text = replace_once(text, signature, signature + f"\n\tdefer uploadDiagnosticObserve({index})()")
    return text


def router_upload(text):
    old = '''select {
    case operation.slots <- struct{}{}:
        defer func() { <-operation.slots }()
    case <-ctx.Done():
        return contracts.DeliveryResponse{}, ctx.Err()
    }'''
    # Match the formatted source exactly; record waiting separately from work.
    old = old.replace("    ", "\t")
    new = '''wait := diagnosticObserve(0)
    select {
    case operation.slots <- struct{}{}:
        wait()
        defer diagnosticObserve(1)()
        defer func() { <-operation.slots }()
    case <-ctx.Done():
        wait()
        return contracts.DeliveryResponse{}, ctx.Err()
    }'''.replace("    ", "\t")
    text = replace_once(text, old, new)
    signature = "func (operation *Operation) authorizeRoute(ctx context.Context, config routeConfig) error {"
    return replace_once(text, signature, signature + "\n\tdefer diagnosticObserve(2)()")


def session(text):
    signature = "func (s *Service) commitReader(ctx context.Context, request authenticated, upload storedUpload, parts []storedPart) (io.Reader, func(), error) {"
    return replace_once(text, signature, signature + "\n\tdefer uploadDiagnosticObserve(3)()")


def load_test(text):
    text = replace_once(text, '"github.com/Zubrium/cdn/pkg/observability"',
                        '"github.com/Zubrium/cdn/pkg/observability"\n\tloaderdiag "github.com/Zubrium/cdn/engines/loader/features/files/application"\n\trouterdiag "github.com/Zubrium/cdn/presentation/router/publicupload"')
    text = replace_once(text, "measuring.Store(true)", "loaderdiag.UploadDiagnosticReset()\n\trouterdiag.DiagnosticReset()\n\tmeasuring.Store(true)")
    return replace_once(text, 't.Logf("HEADLESS_PRODUCT_LOAD %s", encoded)',
                        't.Logf("HEADLESS_PRODUCT_LOAD %s", encoded)\n\tt.Logf("HEADLESS_UPLOAD_BOUNDARIES %s", loaderdiag.UploadDiagnosticReport())\n\tt.Logf("HEADLESS_ROUTER_UPLOAD_BOUNDARIES %s", routerdiag.DiagnosticReport())')


overlay_source("presentation/router/publicupload/upload.go", router_upload)
overlay_source("engines/loader/features/files/application/loader.go", loader)
overlay_source("engines/loader/features/files/application/uploads.go", uploads)
overlay_source("engines/loader/features/files/application/session_state.go", session)
overlay_source("main/internal/composition/headless_load_acceptance_test.go", load_test)

target = root / "engines/loader/features/files/application/upload_diagnostic_overlay.go"
if target.exists():
    raise SystemExit("diagnostic overlay target already exists")
source = work / "upload_diagnostic_overlay.go"
source.write_text(r'''
package application

import (
    "context"
    "encoding/json"
    "io"
    "sync/atomic"
    "time"
    "github.com/Zubrium/cdn/pkg/contracts"
)

var uploadDiagnosticNames = [...]string{
    "begin", "put_part", "commit", "commit_reader",
    "data_get", "data_batch", "data_list", "stage_put",
    "stage_read_open", "file_create", "file_stat",
}
type uploadDiagnosticStats struct {
    count, nanos, max atomic.Uint64
    bins [18]atomic.Uint64
}
var uploadDiagnosticStatsAll [len(uploadDiagnosticNames)]uploadDiagnosticStats

func uploadDiagnosticObserve(index int) func() {
    start := time.Now()
    return func() {
        n := uint64(time.Since(start))
        stat := &uploadDiagnosticStatsAll[index]
        stat.count.Add(1)
        stat.nanos.Add(n)
        for old := stat.max.Load(); n > old && !stat.max.CompareAndSwap(old, n); old = stat.max.Load() {}
        bin, bound := 0, uint64(time.Millisecond)
        for n > bound && bin < len(stat.bins)-1 { bin++; bound *= 2 }
        stat.bins[bin].Add(1)
    }
}
func UploadDiagnosticReset() {
    for i := range uploadDiagnosticStatsAll {
        s := &uploadDiagnosticStatsAll[i]
        s.count.Store(0); s.nanos.Store(0); s.max.Store(0)
        for j := range s.bins { s.bins[j].Store(0) }
    }
}
func UploadDiagnosticReport() string {
    out := map[string]any{}
    for i, name := range uploadDiagnosticNames {
        s := &uploadDiagnosticStatsAll[i]
        count := s.count.Load()
        if count == 0 { continue }
        quantile := func(percent uint64) uint64 {
            target := (count*percent+99)/100
            var seen uint64
            for j := range s.bins {
                seen += s.bins[j].Load()
                if seen >= target { return uint64(1)<<j }
            }
            return 0
        }
        out[name] = map[string]any{"count":count, "mean_ms":float64(s.nanos.Load())/float64(count)/1e6,
            "max_ms":float64(s.max.Load())/1e6, "p95_upper_ms":quantile(95), "p99_upper_ms":quantile(99)}
    }
    data, _ := json.Marshal(out)
    return string(data)
}
type diagnosticData struct { ModuleData }
func (d diagnosticData) Get(ctx context.Context, key contracts.RecordKey) (contracts.Record,error) {
    defer uploadDiagnosticObserve(4)()
    return d.ModuleData.Get(ctx,key)
}
func (d diagnosticData) Batch(ctx context.Context, mutations []contracts.RecordMutation) error {
    defer uploadDiagnosticObserve(5)()
    return d.ModuleData.Batch(ctx,mutations)
}
func (d diagnosticData) List(ctx context.Context, ns, st, id, cursor string, selectors []contracts.RecordSelector, limit int) ([]contracts.RecordKey, []contracts.Record, string, error) {
    defer uploadDiagnosticObserve(6)()
    return d.ModuleData.List(ctx,ns,st,id,cursor,selectors,limit)
}
type diagnosticFiles struct { Files }
func (f diagnosticFiles) PutStagedObject(ctx context.Context, subject contracts.AuthorizationSubject, id string, groups []string, size int64, sha string, body io.Reader) error {
    defer uploadDiagnosticObserve(7)()
    return f.Files.PutStagedObject(ctx,subject,id,groups,size,sha,body)
}
func (f diagnosticFiles) ReadStagedObject(ctx context.Context, subject contracts.AuthorizationSubject, id string) (io.ReadCloser,int64,string,error) {
    defer uploadDiagnosticObserve(8)()
    return f.Files.ReadStagedObject(ctx,subject,id)
}
func (f diagnosticFiles) CreateFileVerified(ctx context.Context, subject contracts.AuthorizationSubject, id string, groups []string, metadata map[string]string, contentType string, size int64, sha string, body io.Reader) (string,error) {
    defer uploadDiagnosticObserve(9)()
    return f.Files.CreateFileVerified(ctx,subject,id,groups,metadata,contentType,size,sha,body)
}
func (f diagnosticFiles) StatFile(ctx context.Context, subject contracts.AuthorizationSubject, id string) (contracts.File,error) {
    defer uploadDiagnosticObserve(10)()
    return f.Files.StatFile(ctx,subject,id)
}
''')
mapping[str(target)] = str(source)
router_target = root / "presentation/router/publicupload/upload_diagnostic_overlay.go"
if router_target.exists():
    raise SystemExit("router diagnostic overlay target already exists")
router_source = work / "router-upload-diagnostic.go"
router_source.write_text(r'''
package publicupload

import (
    "encoding/json"
    "sync/atomic"
    "time"
)

var diagnosticNames = [...]string{"slot_wait", "slot_hold", "authorize"}
type diagnosticStats struct {
    count, nanos, max atomic.Uint64
    bins [18]atomic.Uint64
}
var diagnosticAll [len(diagnosticNames)]diagnosticStats

func diagnosticObserve(index int) func() {
    start := time.Now()
    return func() {
        n := uint64(time.Since(start))
        stat := &diagnosticAll[index]
        stat.count.Add(1); stat.nanos.Add(n)
        for old := stat.max.Load(); n > old && !stat.max.CompareAndSwap(old, n); old = stat.max.Load() {}
        bin, bound := 0, uint64(time.Millisecond)
        for n > bound && bin < len(stat.bins)-1 { bin++; bound *= 2 }
        stat.bins[bin].Add(1)
    }
}
func DiagnosticReset() {
    for i := range diagnosticAll {
        s := &diagnosticAll[i]
        s.count.Store(0); s.nanos.Store(0); s.max.Store(0)
        for j := range s.bins { s.bins[j].Store(0) }
    }
}
func DiagnosticReport() string {
    out := map[string]any{}
    for i, name := range diagnosticNames {
        s := &diagnosticAll[i]; count := s.count.Load()
        if count == 0 { continue }
        quantile := func(percent uint64) uint64 {
            target := (count*percent+99)/100
            var seen uint64
            for j := range s.bins {
                seen += s.bins[j].Load()
                if seen >= target { return uint64(1)<<j }
            }
            return 0
        }
        out[name] = map[string]any{"count":count, "mean_ms":float64(s.nanos.Load())/float64(count)/1e6,
            "max_ms":float64(s.max.Load())/1e6, "p95_upper_ms":quantile(95), "p99_upper_ms":quantile(99)}
    }
    data, _ := json.Marshal(out)
    return string(data)
}
''')
mapping[str(router_target)] = str(router_source)
overlay_path.write_text(json.dumps({"Replace": mapping}, sort_keys=True))
