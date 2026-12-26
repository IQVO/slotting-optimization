package a2a

import (
	"testing"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace/noop"
)

func record(t *testing.T) *tracetest.SpanRecorder {
	t.Helper()
	rec := tracetest.NewSpanRecorder()
	otel.SetTracerProvider(sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec)))
	otel.SetTextMapPropagator(propagation.TraceContext{})
	t.Cleanup(func() {
		otel.SetTracerProvider(noop.NewTracerProvider())
		otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator())
	})
	return rec
}

func TestSkillSpanNameAndStatusAreBounded(t *testing.T) {
	rec := record(t)
	_, span := otel.Tracer("test").Start(t.Context(), "a2a.skill "+spanSkillName("SECRET"))
	failSpan(span, problemUnknownSkill("SECRET"))
	span.End()
	s := rec.Ended()[0]
	if s.Name() != "a2a.skill unknown" || s.Status().Description != "Unknown skill" {
		t.Fatalf("span %q status %q", s.Name(), s.Status().Description)
	}
}
