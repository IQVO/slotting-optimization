// Package msgspan holds the Kafka messaging spans: one consumer span per
// handling attempt and one producer span per published message, with the W3C
// trace context carried in the message headers.
package msgspan

import (
	"context"
	"errors"

	kafkago "github.com/segmentio/kafka-go"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"
	"go.opentelemetry.io/otel/trace"
)

const (
	tracerName  = "github.com/claudioed/slotting-optimization/internal/adapters/kafka/msgspan"
	traceparent = "traceparent"
	tracestate  = "tracestate"
)

// Consume starts the "kafka.consume <topic>" span of msg; its remote parent is
// the producer context in the message headers.
func Consume(ctx context.Context, msg kafkago.Message) (context.Context, trace.Span) {
	return start(extract(ctx, msg.Headers), "kafka.consume ", msg.Topic, "process", trace.SpanKindConsumer)
}

// Publish starts the "kafka.publish <topic>" span of msg. Its parent is the
// span of ctx, else the context the headers carry. When the headers already
// carry a traceparent the returned copy names this span instead; headers
// without one are returned unchanged. headers is never modified.
func Publish(ctx context.Context, topic string, headers []kafkago.Header) (context.Context, trace.Span, []kafkago.Header) {
	if !trace.SpanContextFromContext(ctx).IsValid() {
		ctx = extract(ctx, headers)
	}
	ctx, span := start(ctx, "kafka.publish ", topic, "publish", trace.SpanKindProducer)
	carrier := propagation.MapCarrier{}
	otel.GetTextMapPropagator().Inject(ctx, carrier)
	if carrier[traceparent] == "" || !has(headers, traceparent) {
		return ctx, span, headers
	}
	out := make([]kafkago.Header, 0, len(headers))
	for _, h := range headers {
		if h.Key != traceparent && h.Key != tracestate {
			out = append(out, h)
		}
	}
	out = append(out, kafkago.Header{Key: traceparent, Value: []byte(carrier[traceparent])})
	if ts := carrier[tracestate]; ts != "" {
		out = append(out, kafkago.Header{Key: tracestate, Value: []byte(ts)})
	}
	return ctx, span, out
}

// Fail records description on span and marks it failed. description must
// already be safe: no payload bytes and no row values.
func Fail(span trace.Span, description string) {
	span.RecordError(errors.New(description))
	span.SetStatus(codes.Error, description)
}

func extract(ctx context.Context, headers []kafkago.Header) context.Context {
	carrier := propagation.MapCarrier{}
	for _, h := range headers {
		carrier[h.Key] = string(h.Value)
	}
	return otel.GetTextMapPropagator().Extract(ctx, carrier)
}

func start(ctx context.Context, prefix, topic, operation string, kind trace.SpanKind) (context.Context, trace.Span) {
	return otel.Tracer(tracerName).Start(ctx, prefix+topic,
		trace.WithSpanKind(kind),
		trace.WithAttributes(
			semconv.MessagingSystemKafka,
			semconv.MessagingDestinationName(topic),
			semconv.MessagingOperationName(operation),
		),
	)
}

func has(headers []kafkago.Header, key string) bool {
	for _, h := range headers {
		if h.Key == key {
			return true
		}
	}
	return false
}

// spanError carries the span context of the operation that failed, so the
// caller's log line about it can be joined to the trace.
type spanError struct {
	err error
	sc  trace.SpanContext
}

func (e spanError) Error() string { return e.err.Error() }

func (e spanError) Unwrap() error { return e.err }

// WithSpan attaches span's context to err (nil stays nil).
func WithSpan(err error, span trace.Span) error {
	if err == nil {
		return nil
	}
	return spanError{err: err, sc: span.SpanContext()}
}

// LogContext returns ctx carrying the span context attached to err, if any.
func LogContext(ctx context.Context, err error) context.Context {
	var se spanError
	if errors.As(err, &se) && se.sc.IsValid() {
		return trace.ContextWithSpanContext(ctx, se.sc)
	}
	return ctx
}
