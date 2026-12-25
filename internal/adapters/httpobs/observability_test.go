package httpobs

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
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

func TestChainSpansRequestsButNotProbes(t *testing.T) {
	rec := record(t)
	var logs bytes.Buffer
	r := chi.NewRouter()
	UseObservability(r, r, "svc", slog.New(slog.NewJSONHandler(&logs, nil)))
	ok := func(http.ResponseWriter, *http.Request) {}
	r.Get("/healthz", ok)
	r.Get("/readyz", ok)
	r.Get("/slot-plans/{planId}", ok)

	for _, path := range []string{"/healthz", "/readyz", "/slot-plans/plan-1", "/nope/SECRET"} {
		r.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, path, nil))
	}

	out := logs.String()
	if strings.Count(out, "\n") != 2 || strings.Contains(out, "healthz") || strings.Contains(out, "SECRET") {
		t.Fatalf("unexpected request log: %s", out)
	}
	if !strings.Contains(out, `"route":"/slot-plans/{planId}"`) || !strings.Contains(out, `"route":"unmatched"`) {
		t.Fatalf("missing route fields: %s", out)
	}
	if n := len(rec.Ended()); n != 2 {
		t.Fatalf("spans = %d, want 2", n)
	}
}
