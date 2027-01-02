package composition

import (
	"context"
	"errors"
	"time"

	"github.com/Zubrium/cdn/pkg/observability"
	platform "github.com/Zubrium/core/v3/presentation/lib"
)

// coreTelemetry maps the bounded Core vocabulary to the deployment observer.
type coreTelemetry struct{ observer *observability.Observer }

var _ platform.TelemetryObserver = coreTelemetry{}

func coreOperationName(op platform.TelemetryOperation) string {
	switch op {
	case platform.TelemetryResourceCritical:
		return "resource_critical"
	case platform.TelemetryResourceInteractive:
		return "resource_interactive"
	case platform.TelemetryResourceBackground:
		return "resource_background"
	case platform.TelemetryResourcePinnedCritical:
		return "resource_pinned_critical"
	case platform.TelemetryResourcePinnedInteractive:
		return "resource_pinned_interactive"
	case platform.TelemetryResourcePinnedBackground:
		return "resource_pinned_background"
	case platform.TelemetryCoordinatorStart:
		return "coordinator_start"
	default:
		return "unknown"
	}
}
func coreOutcomeName(outcome platform.TelemetryOutcome) string {
	switch outcome {
	case platform.TelemetrySuccess:
		return "success"
	case platform.TelemetryOverloaded:
		return "overloaded"
	case platform.TelemetryCancelled:
		return "cancelled"
	default:
		return "failed"
	}
}
func (o coreTelemetry) Observe(ctx context.Context, op platform.TelemetryOperation, outcome platform.TelemetryOutcome, elapsed time.Duration) {
	labels := []observability.Attribute{observability.String("operation", coreOperationName(op)), observability.String("outcome", coreOutcomeName(outcome))}
	o.observer.IncCounterExact(ctx, "zubrium_core_resource_total", 1, labels...)
	o.observer.ObserveHistogramExact(ctx, "zubrium_core_resource_wait_seconds", elapsed.Seconds(), labels...)
}
func (o coreTelemetry) Emit(ctx context.Context, event platform.TelemetryEvent, outcome platform.TelemetryOutcome) {
	switch event {
	case platform.TelemetryCoordinatorFatal:
		o.observer.Log(ctx, observability.LevelError, "Core Coordinator fatal failure", observability.String("outcome", coreOutcomeName(outcome)))
	case platform.TelemetryCoordinatorAcknowledgementUnconfirmed:
		o.observer.Log(ctx, observability.LevelWarn, "Core Coordinator acknowledgement unconfirmed", observability.String("outcome", coreOutcomeName(outcome)))
	}
}

type coreSpan struct{ span observability.Span }

func (s coreSpan) End(outcome platform.TelemetryOutcome) {
	if outcome == platform.TelemetrySuccess {
		s.span.End(nil)
		return
	}
	s.span.End(errors.New(coreOutcomeName(outcome)))
}
func (o coreTelemetry) Start(ctx context.Context, op platform.TelemetryOperation) (context.Context, platform.TelemetrySpan) {
	ctx, span := o.observer.Start(ctx, "core."+coreOperationName(op))
	return ctx, coreSpan{span}
}
