package packlevel_test

import (
	"errors"
	"reflect"
	"testing"
	"time"

	"pgregory.net/rapid"

	"github.com/claudioed/slotting-optimization/internal/domain/packlevel"
)

// The pack-level view model: one stored level (SKU-1, CASE) driven through the chain the consumers run
// (ADR 0012): a declaration is New, then Supersedes against the stored level, then Carry; a measurement and a
// retirement apply Measure and Retire to the stored level. The model keeps its own copies of everything it was
// told and never reads its expectations back from a PackLevel.

var (
	plFrom  = time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	plZones = []*time.Location{time.UTC, time.FixedZone("BRT", -3*3600), time.FixedZone("JST", 9*3600)}
)

type plModel struct {
	found              bool
	gtin               string
	units, version     int64
	declared, measured *packlevel.Dims
	from               time.Time
	to                 *time.Time
}

type plHarness struct {
	cur  packlevel.PackLevel // what the view stores
	m    plModel
	last int64 // the highest version ever stored: versions never go back
	cov  *modelCoverage
}

func plCopy(d *packlevel.Dims) *packlevel.Dims {
	if d == nil {
		return nil
	}
	c := *d
	return &c
}

func (h *plHarness) outcome(label string) {
	if h.cov != nil {
		h.cov.states[label]++
	}
}

// expected is the stored level the model predicts (the zero PackLevel while nothing is stored).
func (h *plHarness) expected() packlevel.PackLevel {
	if !h.m.found {
		return packlevel.PackLevel{}
	}
	return packlevel.PackLevel{
		SKU: "SKU-1", Level: packlevel.Case, GTIN: h.m.gtin, UnitsPerPack: h.m.units,
		Declared: plCopy(h.m.declared), Measured: plCopy(h.m.measured), EffectiveFrom: h.m.from, EffectiveTo: h.m.to,
		Version: h.m.version,
	}
}

// plVersion draws a message version around the stored one: replays, late and newer messages, and gaps.
func (h *plHarness) plVersion(t *rapid.T) int64 {
	v := h.m.version
	return rapid.SampledFrom([]int64{v - 1, v, v + 1, v + 1, v + 2, v + 7}).Draw(t, "version")
}

func plValidDims(t *rapid.T) packlevel.Dims {
	side := rapid.SampledFrom([]int64{1, 20, 350, packlevel.MaxDimMM})
	return packlevel.Dims{
		LengthMM: side.Draw(t, "l"), WidthMM: side.Draw(t, "w"), HeightMM: side.Draw(t, "h"),
		WeightG: rapid.SampledFrom([]int64{1, 900, packlevel.MaxWeightG}).Draw(t, "g"),
	}
}

// plBreakDims makes one side or the weight leave its bounds.
func plBreakDims(t *rapid.T, d packlevel.Dims) packlevel.Dims {
	bad := rapid.SampledFrom([]int64{-1, 0, packlevel.MaxDimMM + 1}).Draw(t, "bad side")
	switch rapid.IntRange(0, 3).Draw(t, "which") {
	case 0:
		d.LengthMM = bad
	case 1:
		d.WidthMM = bad
	case 2:
		d.HeightMM = bad
	default:
		d.WeightG = rapid.SampledFrom([]int64{-1, 0, packlevel.MaxWeightG + 1}).Draw(t, "bad weight")
	}
	return d
}

// plDecl is one ProductPackLevelDeclared as the consumer decodes it.
type plDecl struct {
	sku, level, gtin string
	units, version   int64
	dims             *packlevel.Dims
	from             time.Time
}

// drawDecl draws the next valid declaration, then in half the draws breaks exactly one field.
func (h *plHarness) drawDecl(t *rapid.T) (plDecl, string, error) {
	d := plDecl{
		sku: "SKU-1", level: "CASE", gtin: rapid.SampledFrom([]string{"G1", "G1", "G2"}).Draw(t, "gtin"),
		units: rapid.SampledFrom([]int64{1, 6, 12}).Draw(t, "units"), version: h.plVersion(t),
		from: plFrom.Add(time.Duration(rapid.IntRange(0, 48).Draw(t, "from h")) * time.Hour).In(rapid.SampledFrom(plZones).Draw(t, "from zone")),
	}
	if d.version < 1 {
		d.version = 1
	}
	if rapid.Bool().Draw(t, "has dims") {
		v := plValidDims(t)
		d.dims = &v
	}
	switch rapid.IntRange(0, 11).Draw(t, "fault") {
	case 0:
		d.sku = rapid.SampledFrom([]string{"", " ", "\t\n"}).Draw(t, "blank sku")
		return d, "sku", packlevel.ErrBlankSKU
	case 1:
		d.level = rapid.SampledFrom([]string{"case", "", "PALLETS", "Case"}).Draw(t, "bad level")
		return d, "level", packlevel.ErrInvalidLevel
	case 2:
		d.gtin = rapid.SampledFrom([]string{"", " ", "\t"}).Draw(t, "blank gtin")
		return d, "gtin", packlevel.ErrBlankGTIN
	case 3:
		d.units = rapid.SampledFrom([]int64{0, -1}).Draw(t, "bad units")
		return d, "units", packlevel.ErrInvalidUnits
	case 4:
		d.version = rapid.SampledFrom([]int64{0, -1}).Draw(t, "bad version")
		return d, "version", packlevel.ErrInvalidVersion
	case 5:
		bad := plBreakDims(t, plValidDims(t))
		d.dims = &bad
		return d, "dims", packlevel.ErrInvalidDims
	}
	return d, "", nil
}

func (h *plHarness) declare(t *rapid.T) {
	d, label, want := h.drawDecl(t)
	before := h.cur
	incoming, err := packlevel.New(d.sku, d.level, d.gtin, d.units, d.dims, d.from, d.version)
	if want != nil {
		if !errors.Is(err, want) || !reflect.DeepEqual(incoming, packlevel.PackLevel{}) {
			t.Fatalf("New(%+v) = %+v, %v; want %v", d, incoming, err, want)
		}
		h.outcome("refused:declare:" + label)
		return
	}
	if err != nil {
		t.Fatalf("New(%+v): %v", d, err)
	}
	fresh := d.version > h.m.version
	if got := incoming.Supersedes(h.cur); got != fresh {
		t.Fatalf("Supersedes: v%d over stored v%d = %v", d.version, h.m.version, got)
	}
	if !fresh {
		h.outcome("stale:declare")
		return
	}
	h.cur = incoming.Carry(h.cur)
	h.mustNotChange(t, "the stored level after Carry", before)
	keep := h.m.found && h.m.gtin == d.gtin && h.m.measured != nil
	h.outcome(plDeclLabel(h.m.found, keep))
	measured := h.m.measured
	if !keep {
		measured = nil
	}
	h.m = plModel{found: true, gtin: d.gtin, units: d.units, version: d.version, declared: plCopy(d.dims), measured: plCopy(measured), from: d.from.UTC()}
	if d.dims != nil {
		d.dims.LengthMM++ // the caller's dims are the caller's: the level holds a copy
	}
}

func plDeclLabel(found, keep bool) string {
	switch {
	case !found:
		return "ok:declare:first"
	case keep:
		return "ok:declare:carry"
	}
	return "ok:declare:replace"
}

// mustNotChange: a PackLevel is a value; a command on it returns a new one and leaves the old one as it was.
func (h *plHarness) mustNotChange(t *rapid.T, what string, before packlevel.PackLevel) {
	t.Helper()
	if got := h.expected(); !reflect.DeepEqual(before, got) {
		t.Fatalf("%s changed the value it was called on:\nbefore %+v\nmodel  %+v", what, before, got)
	}
}

// plApplies is the documented guard of Measure and Retire: the stored GTIN and a strictly greater version.
func (h *plHarness) plApplies(gtin string, version int64) (bool, string) {
	if gtin != h.m.gtin {
		return false, "ignored"
	}
	if version <= h.m.version {
		return false, "stale"
	}
	return true, "ok"
}

func (h *plHarness) measure(t *rapid.T) {
	if !h.m.found {
		t.Skip("the consumer answers ignored before Measure when nothing is stored")
	}
	gtin := rapid.SampledFrom([]string{h.m.gtin, h.m.gtin, h.m.gtin, "G1", "G2"}).Draw(t, "gtin")
	version := h.plVersion(t)
	dims := plValidDims(t)
	valid := rapid.IntRange(0, 4).Draw(t, "dims fault") > 0
	if !valid {
		dims = plBreakDims(t, dims)
	}
	applies, label := h.plApplies(gtin, version)
	if !valid {
		applies, label = false, "dims"
	}
	before := h.cur
	got, ok := h.cur.Measure(gtin, dims, version)
	h.mustNotChange(t, "Measure", before)
	h.outcome(label + ":measure")
	if ok != applies {
		t.Fatalf("Measure(%s, %+v, v%d) on %s v%d = %v, model %v", gtin, dims, version, h.m.gtin, h.m.version, ok, applies)
	}
	if !applies {
		if !reflect.DeepEqual(got, before) {
			t.Fatalf("a refused Measure returned a changed level %+v", got)
		}
		return
	}
	h.cur = got
	h.m.measured, h.m.version = plCopy(&dims), version
}

func (h *plHarness) retire(t *rapid.T) {
	if !h.m.found {
		t.Skip("the consumer answers ignored before Retire when nothing is stored")
	}
	gtin := rapid.SampledFrom([]string{h.m.gtin, h.m.gtin, h.m.gtin, "G1", "G2"}).Draw(t, "gtin")
	version := h.plVersion(t)
	end := h.m.from.Add(time.Duration(rapid.IntRange(-2, 72).Draw(t, "end h")) * time.Hour).In(rapid.SampledFrom(plZones).Draw(t, "end zone"))
	applies, label := h.plApplies(gtin, version)
	before := h.cur
	got, ok := h.cur.Retire(gtin, end, version)
	h.mustNotChange(t, "Retire", before)
	h.outcome(label + ":retire")
	if ok != applies {
		t.Fatalf("Retire(%s, v%d) on %s v%d = %v, model %v", gtin, version, h.m.gtin, h.m.version, ok, applies)
	}
	if !applies {
		if !reflect.DeepEqual(got, before) {
			t.Fatalf("a refused Retire returned a changed level %+v", got)
		}
		return
	}
	h.cur = got
	utc := end.UTC()
	h.m.to, h.m.version = &utc, version
}

// observe: ActiveAt is the half-open window [from, to) and Effective the measurement, else the declaration.
func (h *plHarness) observe(t *rapid.T) {
	if !h.m.found {
		t.Skip("the view answers not found; there is no level to ask")
	}
	at := h.m.from
	if h.m.to != nil && rapid.Bool().Draw(t, "near end") {
		at = *h.m.to
	}
	at = at.Add(rapid.SampledFrom([]time.Duration{-time.Nanosecond, 0, time.Nanosecond, time.Hour, -time.Hour}).Draw(t, "offset"))
	at = at.In(rapid.SampledFrom(plZones).Draw(t, "at zone"))
	want := !at.Before(h.m.from) && (h.m.to == nil || at.Before(*h.m.to))
	if got := h.cur.ActiveAt(at); got != want {
		t.Fatalf("ActiveAt(%v) on [%v, %v) = %v, model %v", at, h.m.from, h.m.to, got, want)
	}
	wantDims, wantOK := packlevel.Dims{}, false
	switch {
	case h.m.measured != nil:
		wantDims, wantOK = *h.m.measured, true
	case h.m.declared != nil:
		wantDims, wantOK = *h.m.declared, true
	}
	if got, ok := h.cur.Effective(); got != wantDims || ok != wantOK {
		t.Fatalf("Effective() = %+v, %v; model %+v, %v", got, ok, wantDims, wantOK)
	}
}

func (h *plHarness) check(t *rapid.T) {
	if want := h.expected(); !reflect.DeepEqual(h.cur, want) {
		t.Fatalf("stored level differs from the model:\ngot  %+v\nwant %+v", h.cur, want)
	}
	if h.cur.Version < h.last {
		t.Fatalf("version went back from %d to %d", h.last, h.cur.Version)
	}
	h.last = h.cur.Version
	if h.m.found && (h.cur.EffectiveFrom.Location() != time.UTC || (h.cur.EffectiveTo != nil && h.cur.EffectiveTo.Location() != time.UTC)) {
		t.Fatalf("instants are not stored in UTC: %+v", h.cur)
	}
}

func (h *plHarness) states() []string {
	switch {
	case !h.m.found:
		return []string{"absent"}
	case h.m.to != nil && h.m.measured != nil:
		return []string{"retired+measured"}
	case h.m.to != nil:
		return []string{"retired"}
	case h.m.measured != nil:
		return []string{"measured"}
	}
	return []string{"declared"}
}

func plRun(t *testing.T, cov *modelCoverage) {
	rapid.Check(t, func(t *rapid.T) {
		h := &plHarness{cov: cov}
		h.check(t)
		cov.repeat(t, map[string]func(*rapid.T){
			"declare": h.declare,
			"measure": h.measure,
			"retire":  h.retire,
			"observe": h.observe,
		}, h.check, h.states)
	})
}

// TestPackLevelViewModelProp drives one stored pack level through arbitrary declarations, measurements and
// retirements (legal, invalid, stale and for a superseded GTIN) against the model of the view.
func TestPackLevelViewModelProp(t *testing.T) { plRun(t, nil) }

// TestPackLevelViewModelPropCoverage: the generator reaches every state and every outcome of every command at
// rapid's default 100 checks.
func TestPackLevelViewModelPropCoverage(t *testing.T) {
	cov := newModelCoverage()
	plRun(t, cov)
	cov.require(t, "declared", "measured", "retired", "retired+measured",
		"ok:declare:first", "ok:declare:carry", "ok:declare:replace", "stale:declare",
		"refused:declare:sku", "refused:declare:level", "refused:declare:gtin", "refused:declare:units",
		"refused:declare:version", "refused:declare:dims",
		"ok:measure", "stale:measure", "ignored:measure", "dims:measure",
		"ok:retire", "stale:retire", "ignored:retire",
	)
}
