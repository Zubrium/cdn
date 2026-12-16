package prerender

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"

	"github.com/Zubrium/cdn/pkg/contracts"
	wire "github.com/Zubrium/cdn/pkg/contracts/prerender"
	"github.com/Zubrium/cdn/pkg/render"
)

// ArtifactWriter is the Core-only storage capability used by the renderer.
// It receives no path, bucket, DSN, or arbitrary URL from a task.
type ArtifactWriter interface {
	WriteArtifact(ctx context.Context, requestKey, path, contentType string, size int64, checksum string, body io.Reader) (string, error)
}

// DockerWorker validates the complete trusted plan, renders it inside the
// verified sandbox, and persists every byte only through Core.
type DockerWorker struct {
	sandbox *DockerSandbox
	limits  Limits
	files   ArtifactWriter
	inputs  contracts.CoreFileReader
}

// Config is trusted startup configuration; no field is task-controlled.
type Config struct {
	Sandbox DockerSandboxConfig
	Limits  Limits
	Files   ArtifactWriter
	Inputs  contracts.CoreFileReader
}

func NewDockerWorker(ctx context.Context, config Config) (*DockerWorker, error) {
	if !validInterface(config.Files) || !validInterface(config.Inputs) || config.Limits.Validate() != nil {
		return nil, ErrRenderUnavailable
	}
	sandbox, err := NewDockerSandbox(ctx, config.Sandbox)
	if err != nil {
		return nil, err
	}
	return &DockerWorker{sandbox: sandbox, limits: config.Limits, files: config.Files, inputs: config.Inputs}, nil
}

func (w *DockerWorker) Isolated() bool { return w != nil && w.sandbox.Isolated() }

func (w *DockerWorker) SandboxState() SandboxState {
	if w == nil {
		return SandboxState{}
	}
	return w.sandbox.SandboxState()
}

func (w *DockerWorker) Render(ctx context.Context, request Request) (Result, error) {
	if w == nil || !w.Isolated() || ctx == nil {
		return Result{}, ErrRenderUnavailable
	}
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	inputs, err := LoadPlanInputs(ctx, request, w.limits, w.inputs)
	if err != nil {
		return Result{}, err
	}
	var plan wire.Plan
	if err := json.Unmarshal(request.Plan, &plan); err != nil {
		return Result{}, ErrInvalidPlan
	}
	input, view, err := prepareRender(plan, inputs, w.sandbox.config)
	if err != nil {
		return Result{}, err
	}
	if len(input.Files)+2 > w.limits.MaxArtifacts {
		return Result{}, invalidResultAt("input_artifact_count")
	}
	payload, err := json.Marshal(input)
	if err != nil {
		return Result{}, ErrInvalidPlan
	}
	output, err := w.sandbox.execute(ctx, "render", payload, input.Files)
	if err != nil {
		return Result{}, err
	}
	if input.TreeVersion == 1 {
		if len(output.Fragments) != 0 || !validTreeDocument(output.Document, input) ||
			int64(len(output.Document)) > w.sandbox.config.MaxDocumentBytes {
			return Result{}, invalidResultAt("document_render")
		}
		files := append(input.Files, renderFile{path: "index.html", MediaType: wire.HTMLMediaType, body: []byte(output.Document)})
		return w.persistArtifact(ctx, request, plan.Input.Locale, output.State, files)
	}
	if len(output.Fragments) != len(view.Placements) {
		return Result{}, invalidResultAt("fragment_count")
	}
	for i, html := range output.Fragments {
		view.Placements[i].HTML, err = render.NewReadyHTML([]byte(html))
		if err != nil {
			return Result{}, invalidResultAt("fragment_validation")
		}
	}
	document, err := render.RenderPage(view)
	if err != nil || int64(len(document)) > w.sandbox.config.MaxDocumentBytes {
		return Result{}, invalidResultAt("document_render")
	}
	files := append(input.Files, renderFile{path: "index.html", MediaType: wire.HTMLMediaType, body: document})
	return w.persistArtifact(ctx, request, plan.Input.Locale, output.State, files)
}

// WorkerHandler exposes only the statically registered render-page/v3 identity.
// Task.ID and the Core-issued idempotency key are authoritative; client fields
// cannot select an artifact, operation, route, or storage location.
func (w *DockerWorker) WorkerHandler(ctx context.Context, task contracts.OperationTask) (contracts.OperationOutcome, error) {
	if w == nil || ctx == nil || task.TaskID == "" || len(task.Payload) == 0 || len(task.Payload) > 16<<20 {
		return contracts.OperationOutcome{}, ErrInvalidPlan
	}
	decoder := json.NewDecoder(bytes.NewReader(task.Payload))
	decoder.DisallowUnknownFields()
	var request Request
	if err := decoder.Decode(&request); err != nil {
		return contracts.OperationOutcome{}, ErrInvalidPlan
	}
	var trailing any
	// Core puts the workflow idempotency key on Task.IdempotencyKey, while the
	// per-render identity is the child task's emission key. Binding to the
	// emission key keeps retries stable and rejects payload substitution.
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) ||
		(request.TaskID != "" && request.TaskID != task.TaskID) ||
		task.EmissionKey == "" || task.EmissionKey != request.IdempotencyKey {
		return contracts.OperationOutcome{}, ErrInvalidPlan
	}
	request.TaskID = task.TaskID
	result, err := w.Render(ctx, request)
	if err != nil {
		return contracts.OperationOutcome{}, err
	}
	encoded, err := json.Marshal(result)
	if err != nil || len(encoded) > 1<<20 {
		return contracts.OperationOutcome{}, invalidResultAt("worker_result_encoding")
	}
	return contracts.OperationOutcome{Result: encoded}, nil
}

func validInterface(value any) bool {
	return value != nil
}
