package slotplan_test

import (
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	"github.com/claudioed/slotting-optimization/internal/domain/slotplan"
)

// FuzzTokenConstructors: any string never panics a constructor; an accepted one is returned unchanged and is
// 1..64 runes without '/', whitespace or control characters; a refused one breaks one of those rules (or, for a
// plan id, the "plan-" prefix).
func FuzzTokenConstructors(f *testing.F) {
	for _, s := range []string{"", "SKU-1", "plan-1", "plan-", "a b", "a/b", "a\x00b", strings.Repeat("x", 64), strings.Repeat("x", 65), "é世", "\u00a0"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		wellFormed := s != "" && utf8.RuneCountInString(s) <= 64 && !strings.ContainsFunc(s, func(r rune) bool {
			return r == '/' || unicode.IsSpace(r) || unicode.IsControl(r)
		})
		for _, c := range propConstructors() {
			got, err := c.make(s)
			want := wellFormed && strings.HasPrefix(s, c.prefix) && len(s) > len(c.prefix)
			if (err == nil) != want {
				t.Fatalf("%s(%q): err = %v, want accepted = %v", c.name, s, err, want)
			}
			if err == nil && got != s {
				t.Fatalf("%s(%q) changed the value to %q", c.name, s, got)
			}
		}
	})
}

// FuzzParseMoveRef: any string never panics; an accepted ref names a valid plan, has a non-negative sequence
// and renders to a string that parses back to the same ref (leading zeros normalise, so the input itself need
// not be reproduced).
func FuzzParseMoveRef(f *testing.F) {
	for _, s := range []string{"", ":", "plan-1:0", "plan-1:007", "plan-1:-1", "plan-1:", "plan-1:1:2", "x:1", "plan-1: 1", "plan-1:99999999999999999999"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		ref, ok := slotplan.ParseMoveRef(s)
		if !ok {
			return
		}
		if _, err := slotplan.NewPlanID(string(ref.Plan)); err != nil || ref.Seq < 0 {
			t.Fatalf("ParseMoveRef(%q) = %+v accepted an invalid plan or negative sequence", s, ref)
		}
		back, ok := slotplan.ParseMoveRef(ref.String())
		if !ok || back != ref {
			t.Fatalf("ParseMoveRef(%q) = %+v, but %q parses to %+v, %v", s, ref, ref.String(), back, ok)
		}
	})
}
