package mcp

import (
	"context"
	"errors"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
)

const tracerName = "github.com/claudioed/slotting-optimization/internal/adapters/inbound/mcp"

// Fallbacks that keep span names and statuses bounded: the tool name is
// client-chosen and a tool error's text may quote client input.
const (
	unknownTool = "unknown"
	genericFail = "tool-error"
)

var toolNames = map[string]bool{
	"get_slot_plan": true, "list_slot_plans": true, "get_forward_slots": true, "get_sku_velocity": true,
}

// traceToolCalls opens one span per tools/call, including the calls the SDK
// itself refuses (unknown tool, arguments that fail the schema).
func traceToolCalls(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		params, ok := req.GetParams().(*mcp.CallToolParamsRaw)
		if !ok {
			return next(ctx, method, req)
		}
		name := params.Name
		if !toolNames[name] {
			name = unknownTool
		}
		ctx, span := otel.Tracer(tracerName).Start(ctx, "mcp.tool "+name)
		defer span.End()
		span.SetAttributes(attribute.String("mcp.tool", name))

		res, err := next(ctx, method, req)
		if reason := failureReason(res, err); reason != "" {
			span.RecordError(errors.New(reason))
			span.SetStatus(codes.Error, reason)
		}
		return res, err
	}
}

// failureReason is "" for success, else a slug of the error catalogue or
// genericFail: never the error text.
func failureReason(res mcp.Result, err error) string {
	if err != nil {
		return genericFail
	}
	r, ok := res.(*mcp.CallToolResult)
	if !ok || r == nil || !r.IsError {
		return ""
	}
	for _, c := range r.Content {
		if text, ok := c.(*mcp.TextContent); ok {
			slug, _, _ := strings.Cut(text.Text, ":")
			if knownSlug(slug) {
				return slug
			}
		}
	}
	return genericFail
}

func knownSlug(slug string) bool {
	for _, e := range errorCatalogue {
		if e.slug == slug {
			return true
		}
	}
	return slug == "internal-error"
}
