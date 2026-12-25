package kafka

import (
	"errors"
	"log/slog"
	"reflect"
	"strings"

	"github.com/claudioed/slotting-optimization/internal/adapters/kafka/cloudevents"
	"github.com/claudioed/slotting-optimization/internal/analytics/report"
	"github.com/claudioed/slotting-optimization/internal/application/errdesc"
	"github.com/claudioed/slotting-optimization/internal/application/usecases"
)

// Event-derived values (CloudEvent ids, types, subjects, payload fields, decode
// and use-case errors) are external input: strip CR and LF before they reach a
// log attribute so a crafted event cannot forge a log line.

// sanitizeLog strips CR and LF from s before it is logged.
func sanitizeLog(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "\r", ""), "\n", "")
}

// sanitizeErr is the description of an error for logs and spans ("" for nil).
// Decode, validation and database errors quote payload values, so they are
// reduced to their kind; the full cause still goes to x-dlq-error.
func sanitizeErr(err error) string {
	switch {
	case errors.Is(err, cloudevents.ErrNotCloudEvent):
		return "not a CloudEvents 1.0 message"
	case errors.Is(err, errBadPayload):
		// Built by decodeFailure: names a field and a kind only.
		return sanitizeLog(err.Error())
	case errors.Is(err, usecases.ErrInvalidEvent), errors.Is(err, report.ErrInvalidEvent):
		return "invalid event values"
	default:
		return errdesc.Describe(err)
	}
}

// sanitizeArgs returns slog key/value args with every string-kinded value, every
// string attr and every error passed through sanitizeLog.
func sanitizeArgs(args []any) []any {
	out := make([]any, len(args))
	for i, a := range args {
		switch v := a.(type) {
		case error:
			out[i] = sanitizeErr(v)
		case slog.Attr:
			if v.Value.Kind() == slog.KindString {
				v = slog.String(v.Key, sanitizeLog(v.Value.String()))
			}
			out[i] = v
		default:
			if rv := reflect.ValueOf(a); rv.Kind() == reflect.String {
				out[i] = sanitizeLog(rv.String())
			} else {
				out[i] = a
			}
		}
	}
	return out
}
