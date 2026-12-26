package a2a

import (
	"errors"
	"strings"
)

// logReplacer strips CR and LF from a request-derived value (an error's text,
// the method, a client-chosen id) before it is logged, so the value cannot
// start a forged log line (CWE-117, CodeQL go/log-injection).
var logReplacer = strings.NewReplacer("\r", "", "\n", "")

// describeErr is an error's text for the log: a database error quotes row
// values, so it is reduced to its SQLSTATE.
func describeErr(err error) string {
	var pg interface{ SQLState() string }
	if errors.As(err, &pg) {
		return "postgres error (SQLSTATE " + pg.SQLState() + ")"
	}
	return logReplacer.Replace(err.Error())
}
