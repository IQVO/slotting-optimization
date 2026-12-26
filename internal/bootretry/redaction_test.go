package bootretry_test

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/claudioed/slotting-optimization/internal/bootretry"
)

type redactDBError struct{}

func (redactDBError) Error() string    { return "duplicate key value (sku)=(secret)" }
func (redactDBError) SQLState() string { return "23505" }

// redactLogs routes the default logger to a buffer for the rest of the test.
func redactLogs(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return &buf
}

func redactCheck(t *testing.T, sink string, buf *bytes.Buffer) {
	t.Helper()
	if got := buf.String(); strings.Contains(got, "secret") || !strings.Contains(got, "23505") {
		t.Errorf("%s logged %q", sink, got)
	}
}

func TestStartupRetryLogDropsDatabaseValues(t *testing.T) {
	buf := redactLogs(t)
	_ = bootretry.RetryWithDelay(context.Background(), nil, "migrate", time.Microsecond, func() error {
		return fmt.Errorf("apply: %w", redactDBError{})
	})
	redactCheck(t, "startup retry", buf)
}
