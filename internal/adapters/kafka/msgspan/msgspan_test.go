package msgspan

import (
	"context"
	"errors"
	"strings"
	"testing"

	kafkago "github.com/segmentio/kafka-go"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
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

const stored = "00-0af7651916cd43dd8448eb211c80319c-b7ad6b7169203331-01"

func TestConsumeContinuesTheProducerTrace(t *testing.T) {
	rec := record(t)
	_, span := Consume(context.Background(), kafkago.Message{Topic: "t", Headers: []kafkago.Header{{Key: "traceparent", Value: []byte(stored)}}})
	span.End()
	s := rec.Ended()[0]
	if s.Name() != "kafka.consume t" || s.SpanKind() != trace.SpanKindConsumer || s.Parent().SpanID().String() != "b7ad6b7169203331" {
		t.Fatalf("unexpected span %s parent %s", s.Name(), s.Parent().SpanID())
	}
}

func TestPublishRenamesOnlyAStoredTraceparent(t *testing.T) {
	record(t)
	in := []kafkago.Header{{Key: "content-type"}, {Key: "traceparent", Value: []byte(stored)}}
	_, span, out := Publish(context.Background(), "t", in)
	got := string(out[1].Value)
	if len(out) != 2 || got == stored || !strings.Contains(got, span.SpanContext().SpanID().String()) || !strings.Contains(got, "0af7651916cd43dd") {
		t.Fatalf("headers = %v", out)
	}
	if string(in[1].Value) != stored {
		t.Fatal("input headers were modified")
	}
	_, _, bare := Publish(context.Background(), "t", in[:1])
	if len(bare) != 1 {
		t.Fatalf("untraced headers changed: %v", bare)
	}
}

func TestLogContextCarriesTheFailedSpan(t *testing.T) {
	record(t)
	_, span, _ := Publish(context.Background(), "t", nil)
	cause := errors.New("boom")
	err := WithSpan(cause, span)
	if !errors.Is(err, cause) || err.Error() != "boom" || WithSpan(nil, span) != nil {
		t.Fatal("WithSpan must be transparent")
	}
	if got := trace.SpanContextFromContext(LogContext(context.Background(), err)); got.SpanID() != span.SpanContext().SpanID() {
		t.Fatal("span context lost")
	}
}
