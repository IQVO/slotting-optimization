package pgtracing

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"go.opentelemetry.io/otel"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace/noop"
)

func TestQueryErrorsReachSpansWithoutTheirText(t *testing.T) {
	rec := tracetest.NewSpanRecorder()
	otel.SetTracerProvider(sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec)))
	t.Cleanup(func() { otel.SetTracerProvider(noop.NewTracerProvider()) })

	tr := NewTracer()
	for _, err := range []error{
		&pgconn.PgError{Code: "23505", Message: "SECRET", Detail: "Key (k)=(SECRET)"},
		errors.New("failed to connect to user=SECRET"),
	} {
		ctx, parent := otel.Tracer("test").Start(context.Background(), "parent")
		qctx := tr.TraceQueryStart(ctx, nil, pgx.TraceQueryStartData{SQL: "SELECT 1"})
		tr.TraceQueryEnd(qctx, nil, pgx.TraceQueryEndData{Err: err})
		parent.End()
	}
	var failed int
	for _, s := range rec.Ended() {
		dump := fmt.Sprintf("%v %v %v", s.Status(), s.Events(), s.Attributes())
		if strings.Contains(dump, "SECRET") {
			t.Errorf("span %q leaks the error text: %s", s.Name(), dump)
		}
		if len(s.Events()) > 0 {
			failed++
		}
	}
	if failed != 2 {
		t.Fatalf("failed spans = %d, want 2", failed)
	}
}

func TestRedactKeepsNoRows(t *testing.T) {
	if !errors.Is(redact(pgx.ErrNoRows), pgx.ErrNoRows) {
		t.Fatal("no-rows must stay recognisable")
	}
}
