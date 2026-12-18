package packlevel_test

import (
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"pgregory.net/rapid"

	"github.com/claudioed/slotting-optimization/internal/domain/packlevel"
)

var propLevels = []string{"EACH", "INNER", "CASE", "PALLET"}

func propDims() *rapid.Generator[packlevel.Dims] {
	return rapid.Custom(func(t *rapid.T) packlevel.Dims {
		side := rapid.OneOf(rapid.Int64Range(1, 2000), rapid.SampledFrom([]int64{-1, 0, 1, packlevel.MaxDimMM, packlevel.MaxDimMM + 1}))
		return packlevel.Dims{
			LengthMM: side.Draw(t, "l"), WidthMM: side.Draw(t, "w"), HeightMM: side.Draw(t, "h"),
			WeightG: rapid.OneOf(rapid.Int64Range(1, 50_000), rapid.SampledFrom([]int64{-1, 0, 1, packlevel.MaxWeightG, packlevel.MaxWeightG + 1})).Draw(t, "g"),
		}
	})
}

// TestDimsValidateAcceptsExactlyTheBoundedPositiveSetProp: every side in 1..MaxDimMM and weight in 1..MaxWeightG; for an
// accepted set the cube is the plain product and cannot overflow int64.
func TestDimsValidateAcceptsExactlyTheBoundedPositiveSetProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		d := propDims().Draw(t, "dims")
		in := func(v, hi int64) bool { return v >= 1 && v <= hi }
		want := in(d.LengthMM, packlevel.MaxDimMM) && in(d.WidthMM, packlevel.MaxDimMM) && in(d.HeightMM, packlevel.MaxDimMM) && in(d.WeightG, packlevel.MaxWeightG)
		err := d.Validate()
		if (err == nil) != want {
			t.Fatalf("Validate(%+v) = %v, want accepted = %v", d, err, want)
		}
		if err == nil {
			if v := d.VolumeMM3(); v < 1 || v != d.LengthMM*d.WidthMM*d.HeightMM || v > 1_000_000_000_000_000_000 {
				t.Fatalf("VolumeMM3(%+v) = %d overflowed or is not the product", d, v)
			}
		}
	})
}

type propNewArgs struct {
	sku, level, gtin string
	units, version   int64
	declared         *packlevel.Dims
	from             time.Time
}

func propDrawNewArgs(t *rapid.T) propNewArgs {
	a := propNewArgs{
		sku:     rapid.SampledFrom([]string{"SKU-1", " SKU-2 ", "", " ", "\t\n"}).Draw(t, "sku"),
		gtin:    rapid.SampledFrom([]string{"0123", "", "  "}).Draw(t, "gtin"),
		level:   rapid.SampledFrom(append(slices.Clone(propLevels), "case", "", "PALLETS")).Draw(t, "level"),
		units:   rapid.Int64Range(-1, 24).Draw(t, "units"),
		version: rapid.Int64Range(-1, 5).Draw(t, "version"),
		from:    time.Date(2026, 10, 6, 20, 0, 0, 0, time.FixedZone("z", 7200)),
	}
	if rapid.Bool().Draw(t, "has dims") {
		d := propDims().Draw(t, "dims")
		a.declared = &d
	}
	return a
}

// want restates the documented rules: a non-blank sku and gtin, a known level, at least one unit per pack, a
// version of at least 1 and, when declared, bounded dimensions.
func (a propNewArgs) want() bool {
	return strings.TrimSpace(a.sku) != "" && slices.Contains(propLevels, a.level) && strings.TrimSpace(a.gtin) != "" &&
		a.units >= 1 && a.version >= 1 && (a.declared == nil || a.declared.Validate() == nil)
}

// TestNewAcceptsExactlyWellFormedLevelsProp: blank sku or gtin (whitespace included), an unknown level, fewer than one
// unit per pack, a version below 1 and unbounded dimensions are refused; an accepted level carries its inputs, its
// start in UTC and a copy of the declared dimensions.
func TestNewAcceptsExactlyWellFormedLevelsProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		a := propDrawNewArgs(t)
		got, err := packlevel.New(a.sku, a.level, a.gtin, a.units, a.declared, a.from, a.version)
		if (err == nil) != a.want() {
			t.Fatalf("New(%+v) = %v, want accepted = %v", a, err, a.want())
		}
		if err != nil {
			return
		}
		if got.SKU != a.sku || string(got.Level) != a.level || got.GTIN != a.gtin || got.UnitsPerPack != a.units || got.Version != a.version ||
			got.EffectiveFrom.Location() != time.UTC || !got.EffectiveFrom.Equal(a.from) || got.Measured != nil || got.EffectiveTo != nil {
			t.Fatalf("New returned %+v", got)
		}
		if a.declared != nil {
			orig := *a.declared
			a.declared.LengthMM++
			if !reflect.DeepEqual(*got.Declared, orig) {
				t.Fatalf("the level shares memory with the caller's dimensions: %+v", got.Declared)
			}
		}
	})
}

// propLevel draws a valid level with a GTIN from a tiny alphabet, so measurements and retirements hit and miss.
func propLevel(t *rapid.T, version int64) packlevel.PackLevel {
	d := packlevel.Dims{LengthMM: 100, WidthMM: 50, HeightMM: 20, WeightG: 700}
	l, err := packlevel.New("SKU-1", "CASE", rapid.SampledFrom([]string{"G1", "G2"}).Draw(t, "gtin"),
		int64(rapid.IntRange(1, 12).Draw(t, "units")), &d, time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC), version)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

// propStaleMessage draws the level a message meets and the GTIN and version it carries; fresh says whether the
// message may apply (the same GTIN and a strictly greater version).
func propStaleMessage(t *rapid.T) (cur packlevel.PackLevel, gtin string, version int64, fresh bool) {
	cur = propLevel(t, int64(rapid.IntRange(1, 6).Draw(t, "current")))
	gtin = rapid.SampledFrom([]string{"G1", "G2"}).Draw(t, "msg gtin")
	version = int64(rapid.IntRange(0, 8).Draw(t, "msg version"))
	return cur, gtin, version, gtin == cur.GTIN && version > cur.Version
}

// TestMeasureAppliesOnlyToItsGTINANewerVersionAndValidDimsProp: a stale version, another GTIN or invalid dimensions
// leave the level exactly as it was and report false; otherwise the version moves to the message's and the
// measurement is recorded as a copy, nothing else changes.
func TestMeasureAppliesOnlyToItsGTINANewerVersionAndValidDimsProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		cur, gtin, version, fresh := propStaleMessage(t)
		dims := propDims().Draw(t, "dims")
		got, ok := cur.Measure(gtin, dims, version)
		if ok != (fresh && dims.Validate() == nil) {
			t.Fatalf("Measure(%q, %+v, v%d) on %s v%d = %v", gtin, dims, version, cur.GTIN, cur.Version, ok)
		}
		if !ok {
			if !reflect.DeepEqual(got, cur) {
				t.Fatalf("a refused Measure changed the level: %+v -> %+v", cur, got)
			}
			return
		}
		want := cur
		want.Measured, want.Version = &dims, version
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("Measure = %+v, want %+v", got, want)
		}
		dims.LengthMM++
		if got.Measured.LengthMM == dims.LengthMM {
			t.Fatal("the level shares memory with the caller's measurement")
		}
	})
}

// TestRetireAppliesOnlyToItsGTINAndANewerVersionProp: a stale version or another GTIN leaves the level exactly as it
// was and reports false; otherwise the end date is recorded in UTC and the version moves to the message's.
func TestRetireAppliesOnlyToItsGTINAndANewerVersionProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		cur, gtin, version, fresh := propStaleMessage(t)
		end := time.Date(2026, 11, 1, 5, 0, 0, 0, time.FixedZone("z", -3*3600))
		got, ok := cur.Retire(gtin, end, version)
		if ok != fresh {
			t.Fatalf("Retire(%q, v%d) on %s v%d = %v", gtin, version, cur.GTIN, cur.Version, ok)
		}
		if !ok {
			if !reflect.DeepEqual(got, cur) {
				t.Fatalf("a refused Retire changed the level: %+v -> %+v", cur, got)
			}
			return
		}
		if got.EffectiveTo == nil || !got.EffectiveTo.Equal(end) || got.EffectiveTo.Location() != time.UTC || got.Version != version || got.Measured != cur.Measured {
			t.Fatalf("Retire = %+v", got)
		}
	})
}

// TestActiveAtIsAHalfOpenWindowProp: active from EffectiveFrom (inclusive) until EffectiveTo (exclusive); never
// before the start; open-ended without an end date.
func TestActiveAtIsAHalfOpenWindowProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		cur := propLevel(t, 1)
		probe := cur.EffectiveFrom.Add(time.Duration(rapid.IntRange(-3, 10).Draw(t, "probe")) * time.Hour)
		if rapid.Bool().Draw(t, "retired") {
			cur, _ = cur.Retire(cur.GTIN, cur.EffectiveFrom.Add(time.Duration(rapid.IntRange(0, 8).Draw(t, "end"))*time.Hour), 2)
		}
		want := !probe.Before(cur.EffectiveFrom) && (cur.EffectiveTo == nil || probe.Before(*cur.EffectiveTo))
		if got := cur.ActiveAt(probe); got != want {
			t.Fatalf("ActiveAt(%v) = %v for %v..%v, want %v", probe, got, cur.EffectiveFrom, cur.EffectiveTo, want)
		}
	})
}

// TestReplayInAnyOrderConvergesOnTheNewestVersionProp: applying a set of declarations through Supersedes (and Carry)
// in any order, with duplicates, ends on the one with the greatest version; applying them again changes nothing.
func TestReplayInAnyOrderConvergesOnTheNewestVersionProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		n := rapid.IntRange(1, 6).Draw(t, "n")
		var msgs []packlevel.PackLevel
		for v := 1; v <= n; v++ {
			msgs = append(msgs, propLevel(t, int64(v)))
		}
		order := rapid.SliceOfN(rapid.IntRange(0, n-1), 1, 14).Draw(t, "order")
		var cur packlevel.PackLevel
		apply := func(m packlevel.PackLevel) {
			if m.Supersedes(cur) {
				cur = m.Carry(cur)
			}
		}
		newest := int64(0)
		for _, i := range order {
			apply(msgs[i])
			newest = max(newest, msgs[i].Version)
		}
		if cur.Version != newest {
			t.Fatalf("after %v the view is at v%d, want v%d", order, cur.Version, newest)
		}
		before := cur
		for _, i := range order {
			apply(msgs[i])
		}
		if !reflect.DeepEqual(cur, before) {
			t.Fatalf("replaying the same messages changed the view: %+v -> %+v", before, cur)
		}
	})
}

// TestCarryKeepsAMeasurementOnlyForTheSameGTINProp: a re-declaration of the same GTIN keeps the measurement (as a
// copy); a new GTIN starts unmeasured. Effective is the measurement when there is one, else the declaration.
func TestCarryKeepsAMeasurementOnlyForTheSameGTINProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		old := propLevel(t, 1)
		m := packlevel.Dims{LengthMM: 101, WidthMM: 51, HeightMM: 21, WeightG: 701}
		old, _ = old.Measure(old.GTIN, m, 2)
		next := propLevel(t, 3)
		carried := next.Carry(old)
		if next.GTIN == old.GTIN {
			if carried.Measured == nil || *carried.Measured != m || carried.Measured == old.Measured {
				t.Fatalf("a re-declaration lost or aliased the measurement: %+v", carried.Measured)
			}
			if eff, ok := carried.Effective(); !ok || eff != m {
				t.Fatalf("Effective = %+v, %v, want the measurement", eff, ok)
			}
			return
		}
		if carried.Measured != nil {
			t.Fatalf("a new GTIN kept the old measurement: %+v", carried.Measured)
		}
		if eff, ok := carried.Effective(); !ok || eff != *next.Declared {
			t.Fatalf("Effective = %+v, %v, want the declaration", eff, ok)
		}
	})
}
