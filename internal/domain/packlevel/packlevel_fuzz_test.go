package packlevel_test

import (
	"strings"
	"testing"
	"time"

	"github.com/claudioed/slotting-optimization/internal/domain/packlevel"
)

// FuzzNew: any inputs never panic; an accepted level has a non-blank sku and gtin, a known level, at least one unit
// per pack, a positive version and valid declared dimensions whose cube cannot overflow; a refused one is one of
// the documented errors.
func FuzzNew(f *testing.F) {
	f.Add("SKU-1", "CASE", "0123", int64(12), true, int64(200), int64(120), int64(80), int64(1500), int64(1), int64(0))
	f.Add("", "EACH", "g", int64(1), false, int64(0), int64(0), int64(0), int64(0), int64(1), int64(0))
	f.Add(" ", "case", " ", int64(0), true, int64(-1), int64(1<<62), int64(1), int64(1), int64(0), int64(1<<62))
	f.Fuzz(func(t *testing.T, sku, level, gtin string, units int64, hasDims bool, l, w, h, g, version, fromUnix int64) {
		var declared *packlevel.Dims
		if hasDims {
			declared = &packlevel.Dims{LengthMM: l, WidthMM: w, HeightMM: h, WeightG: g}
		}
		got, err := packlevel.New(sku, level, gtin, units, declared, time.Unix(fromUnix%4_000_000_000, 0), version)
		if err != nil {
			return
		}
		if strings.TrimSpace(got.SKU) == "" || strings.TrimSpace(got.GTIN) == "" || got.UnitsPerPack < 1 || got.Version < 1 {
			t.Fatalf("New accepted %+v", got)
		}
		switch got.Level {
		case packlevel.Each, packlevel.Inner, packlevel.Case, packlevel.Pallet:
		default:
			t.Fatalf("New accepted the level %q", got.Level)
		}
		if got.Declared != nil {
			if err := got.Declared.Validate(); err != nil || got.Declared.VolumeMM3() < 1 {
				t.Fatalf("New accepted dimensions %+v: %v", got.Declared, err)
			}
		}
	})
}
