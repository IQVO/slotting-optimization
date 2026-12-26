package kafka

import (
	"context"
	"errors"
	"testing"

	segmentio "github.com/segmentio/kafka-go"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace/noop"

	"github.com/claudioed/slotting-optimization/internal/application/outbox"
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

type failingWriter struct{}

func (failingWriter) WriteMessages(context.Context, ...segmentio.Message) error {
	return errors.New("broker down")
}

func TestRelaySinkOpensOneProducerSpanPerMessage(t *testing.T) {
	rec := record(t)
	err := NewRelaySinkWithWriter(failingWriter{}).Send(context.Background(),
		outbox.Message{Topic: "t"}, outbox.Message{Topic: "t"})
	if err == nil {
		t.Fatal("want the write error")
	}
	spans := rec.Ended()
	if len(spans) != 2 || spans[0].Name() != "kafka.publish t" || spans[0].Status().Code != codes.Error {
		t.Fatalf("spans = %v", spans)
	}
}
