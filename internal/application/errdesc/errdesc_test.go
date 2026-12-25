package errdesc

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

type pgError struct{}

func (pgError) Error() string    { return "duplicate key SECRET" }
func (pgError) SQLState() string { return "23505" }

func TestDescribeNeverQuotesValues(t *testing.T) {
	var v struct {
		N  int       `json:"n"`
		At time.Time `json:"at"`
	}
	for want, err := range map[string]error{
		"postgres error (SQLSTATE 23505)": fmt.Errorf("enqueue: %w", pgError{}),
		"invalid JSON":                    json.Unmarshal([]byte(`{"n":SECRET`), &v),
		"wrong JSON type for field n":     json.Unmarshal([]byte(`{"n":"SECRET"}`), &v),
		"invalid time value":              json.Unmarshal([]byte(`{"at":"SECRET"}`), &v),
		"plain text":                      errors.New("plain\r\n text"),
		"":                                nil,
	} {
		if got := Describe(err); got != want || strings.Contains(got, "SECRET") {
			t.Errorf("Describe(%v) = %q, want %q", err, got, want)
		}
	}
}
