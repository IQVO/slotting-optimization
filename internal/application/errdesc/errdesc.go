// Package errdesc turns an error into a description that is safe for logs and
// spans: decode and database errors quote payload bytes or row values, so
// they are reduced to their kind.
package errdesc

import (
	"encoding/json"
	"errors"
	"strings"
	"time"
)

var crlf = strings.NewReplacer("\r", "", "\n", "")

// Describe returns "" for nil. Postgres errors become their SQLSTATE, JSON
// and time errors name the field and kind only; any other error keeps its text
// with CR and LF removed.
func Describe(err error) string {
	if err == nil {
		return ""
	}
	var (
		pg     interface{ SQLState() string }
		syntax *json.SyntaxError
		typ    *json.UnmarshalTypeError
		clock  *time.ParseError
	)
	switch {
	case errors.As(err, &pg):
		return "postgres error (SQLSTATE " + pg.SQLState() + ")"
	case errors.As(err, &syntax):
		return "invalid JSON"
	case errors.As(err, &typ):
		return crlf.Replace("wrong JSON type for field " + typ.Field)
	case errors.As(err, &clock):
		return "invalid time value"
	default:
		return crlf.Replace(scrub(err.Error(), err))
	}
}
