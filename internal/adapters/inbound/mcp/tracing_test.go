package mcp

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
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

func TestToolCallsGetOneBoundedSpanWithoutErrorText(t *testing.T) {
	rec := record(t)
	for _, tc := range []struct {
		tool, text, span, status string
		isError                  bool
	}{
		{"get_slot_plan", "plan-not-found: SECRET", "mcp.tool get_slot_plan", "plan-not-found", true},
		{"SECRET", "SECRET", "mcp.tool unknown", "tool-error", true},
		{"list_slot_plans", "", "mcp.tool list_slot_plans", "", false},
	} {
		next := func(context.Context, string, mcp.Request) (mcp.Result, error) {
			return &mcp.CallToolResult{IsError: tc.isError, Content: []mcp.Content{&mcp.TextContent{Text: tc.text}}}, nil
		}
		req := &mcp.ServerRequest[*mcp.CallToolParamsRaw]{Params: &mcp.CallToolParamsRaw{Name: tc.tool}}
		if _, err := traceToolCalls(next)(context.Background(), "tools/call", req); err != nil {
			t.Fatal(err)
		}
		s := rec.Ended()[len(rec.Ended())-1]
		if s.Name() != tc.span || s.Status().Description != tc.status {
			t.Errorf("span %q status %q, want %q %q", s.Name(), s.Status().Description, tc.span, tc.status)
		}
		if strings.Contains(fmt.Sprintf("%v %v %v", s.Status(), s.Events(), s.Attributes()), "SECRET") {
			t.Errorf("span leaks: %v", s.Events())
		}
	}
}
