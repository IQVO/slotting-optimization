package http

import (
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"pgregory.net/rapid"

	"github.com/claudioed/slotting-optimization/internal/domain/planning"
	"github.com/claudioed/slotting-optimization/internal/domain/slotplan"
)

// TestVelocityCursorRoundTripProp: the cursor built after a row decodes to that same row, for every non-negative
// picks and units and every non-empty SKU.
func TestVelocityCursorRoundTripProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		v := planning.SkuVelocity{
			SKU:   slotplan.SKU(rapid.StringN(1, -1, -1).Draw(t, "sku")),
			Picks: rapid.Int64Range(0, 1<<62).Draw(t, "picks"), Units: rapid.Int64Range(0, 1<<62).Draw(t, "units"),
		}
		r := httptest.NewRequest("GET", "/sku-velocity", nil)
		r.URL.RawQuery = url.Values{"cursor": {velocityCursor(v)}}.Encode()
		got, err := velocityAfterParam(r)
		if err != nil || got == nil || *got != v {
			t.Fatalf("velocityAfterParam(velocityCursor(%+v)) = %+v, %v", v, got, err)
		}
	})
}

// FuzzVelocityAfterParam: any cursor string never panics; an accepted cursor names a non-empty SKU with non-negative
// picks and units, and the cursor built from that row decodes to the same row.
func FuzzVelocityAfterParam(f *testing.F) {
	f.Add("")
	f.Add("e30")
	f.Add(velocityCursor(planning.SkuVelocity{SKU: "SKU-1", Picks: 3, Units: 9}))
	f.Add(velocityCursor(planning.SkuVelocity{SKU: "", Picks: 3, Units: 9}))
	f.Add("eyJzIjoiLTE6MiIsImkiOiJhIn0")
	f.Fuzz(func(t *testing.T, cursor string) {
		r := httptest.NewRequest("GET", "/sku-velocity", nil)
		r.URL.RawQuery = url.Values{"cursor": {cursor}}.Encode()
		got, err := velocityAfterParam(r)
		if err != nil || got == nil {
			return
		}
		if got.SKU == "" || got.Picks < 0 || got.Units < 0 {
			t.Fatalf("velocityAfterParam(%q) accepted %+v", cursor, *got)
		}
		again := httptest.NewRequest("GET", "/sku-velocity", nil)
		again.URL.RawQuery = url.Values{"cursor": {velocityCursor(*got)}}.Encode()
		back, err := velocityAfterParam(again)
		if err != nil || back == nil || *back != *got {
			t.Fatalf("re-encoding %+v gave %+v, %v", *got, back, err)
		}
	})
}

// FuzzValidIdempotencyKey: a key is valid exactly when it is 1..128 bytes of printable ASCII (0x20..0x7e).
func FuzzValidIdempotencyKey(f *testing.F) {
	for _, s := range []string{"", "k", "key 1", "a\tb", "a\x7fb", "é", strings.Repeat("k", 128), strings.Repeat("k", 129)} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, key string) {
		want := len(key) >= 1 && len(key) <= 128 && strings.IndexFunc(key, func(r rune) bool { return r < 0x20 || r > 0x7e }) < 0
		if got := validIdempotencyKey(key); got != want {
			t.Fatalf("validIdempotencyKey(%q) = %v, want %v", key, got, want)
		}
	})
}
