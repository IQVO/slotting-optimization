package kafka

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	ce "github.com/cloudevents/sdk-go/v2/event"
	kafkago "github.com/segmentio/kafka-go"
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

func TestSkippedPayloadFailsTheSpanWithoutQuotingIt(t *testing.T) {
	rec := record(t)
	var logs bytes.Buffer
	type data struct {
		N int `json:"n"`
	}
	c := &Consumer{Name: "test consumer", Topic: "t", Logger: slog.New(slog.NewJSONHandler(&logs, nil)), Handlers: map[string]HandlerFunc{
		"x.y": func(_ context.Context, e ce.Event) error {
			_, err := decodeData[data](e)
			return err
		},
	}}
	loop := consumeLoop{}
	handle := loop.traced(func(ctx context.Context, msg kafkago.Message) error { return c.HandleMessage(ctx, msg.Value) })
	value := []byte(`{"specversion":"1.0","id":"1","source":"/s","type":"x.y","datacontenttype":"application/json","data":{"n":"SECRET"}}`)
	if err := handle(context.Background(), kafkago.Message{Topic: "t", Value: value}); err != nil {
		t.Fatal(err)
	}
	s := rec.Ended()[0]
	dump := fmt.Sprintf("%v %v", s.Status(), s.Events()) + logs.String()
	if strings.Contains(dump, "SECRET") || !strings.Contains(dump, "wrong JSON type for field n") {
		t.Fatalf("leaked or undescribed: %s", dump)
	}
	if !loop.span.IsValid() || loop.span.SpanID() != s.SpanContext().SpanID() {
		t.Fatal("the loop did not keep the span context for its own log lines")
	}
}
