package planning_test

import (
	"cmp"
	"errors"
	"math"
	"reflect"
	"slices"
	"strconv"
	"testing"
	"time"

	"pgregory.net/rapid"

	"github.com/claudioed/slotting-optimization/internal/domain/planning"
	"github.com/claudioed/slotting-optimization/internal/domain/slotplan"
)

var propTemps = []planning.TemperatureClass{"", planning.Ambient, planning.Chilled, planning.Frozen}

func propSKUName(i int) slotplan.SKU { return slotplan.SKU("SKU-" + strconv.Itoa(i)) }

func propSlotCode(i int) slotplan.SlotCode { return slotplan.SlotCode("L" + strconv.Itoa(i)) }

// propBenign draws whether this input is mostly compatible (ambient, no hazmat, sizes that fit), so that
// stickiness, contested slots and class boundaries are reached often; the rest explores the incompatible space.
func propBenign(t *rapid.T) bool { return rapid.IntRange(0, 3).Draw(t, "benign") != 0 }

func propDrawSlot(t *rapid.T, i int, benign bool) planning.Slot {
	s := planning.Slot{
		Code:        propSlotCode(i),
		ZoneCode:    "Z",
		MaxWeightKg: float64(rapid.IntRange(0, 60).Draw(t, "slot kg")),
		MaxVolumeM3: float64(rapid.IntRange(0, 40).Draw(t, "slot dm3")) / 100,
		PickUnit:    rapid.SampledFrom([]slotplan.PickUnit{"", slotplan.PickEach, slotplan.PickCase}).Draw(t, "slot unit"),
	}
	if benign {
		s.MaxWeightKg, s.MaxVolumeM3 = float64(rapid.IntRange(20, 60).Draw(t, "slot kg")), float64(rapid.IntRange(10, 40).Draw(t, "slot dm3"))/100
		s.PickUnit = rapid.SampledFrom([]slotplan.PickUnit{"", slotplan.PickEach}).Draw(t, "slot unit")
		return s
	}
	s.TemperatureClass = rapid.SampledFrom(propTemps).Draw(t, "slot temp")
	s.Hazmat = rapid.IntRange(0, 4).Draw(t, "slot hazmat") == 0
	return s
}

func propDrawProfile(t *rapid.T, benign bool) (planning.Profile, bool) {
	if !benign && rapid.IntRange(0, 5).Draw(t, "profile known") == 0 {
		return planning.Profile{}, false
	}
	p := planning.Profile{}
	if !benign {
		p.TemperatureClass = rapid.SampledFrom(propTemps).Draw(t, "temp")
		if rapid.IntRange(0, 4).Draw(t, "hazmat") == 0 {
			p.HandlingTags = []string{planning.TagHazmat}
		}
	}
	if benign || rapid.IntRange(0, 6).Draw(t, "unit known") != 0 {
		p.Unit = &planning.UnitSize{VolumeMM3: int64(rapid.IntRange(1, 300).Draw(t, "unit cm3")) * 1_000_000 / 10, WeightG: int64(rapid.IntRange(1, 40).Draw(t, "unit g")) * 500}
	}
	if !benign && rapid.Bool().Draw(t, "case known") {
		p.Case = &planning.CaseSize{
			VolumeMM3:    int64(rapid.IntRange(1, 300).Draw(t, "case cm3")) * 1_000_000,
			WeightG:      int64(rapid.IntRange(1, 40).Draw(t, "case g")) * 1000,
			UnitsPerPack: int64(rapid.SampledFrom([]int{1, 2, 6, 12}).Draw(t, "per pack")),
		}
	}
	return p, true
}

// propDrawInput draws an input the planner accepts: distinct SKUs and slot codes, thresholds 1 <= A <= B <= 100
// (often on values that make class boundaries hit exactly), some SKUs without demand, some without a profile,
// previous slots that may be gone or already contested.
func propDrawInput(t *rapid.T) planning.Input {
	benign := propBenign(t)
	in := planning.Input{
		Profiles: map[slotplan.SKU]planning.Profile{}, Previous: map[slotplan.SKU]slotplan.SlotCode{},
		LineUnitsGCD: map[slotplan.SKU]int64{},
	}
	a := rapid.SampledFrom([]int{1, 10, 25, 50, 80, 100}).Draw(t, "A")
	in.Params = planning.Parameters{ClassAPercent: a, ClassBPercent: rapid.SampledFrom([]int{a, 50, 75, 95, 100}).Draw(t, "B")}
	if in.Params.ClassBPercent < a {
		in.Params.ClassBPercent = a
	}
	for i, n := 0, rapid.IntRange(0, 7).Draw(t, "slots"); i < n; i++ {
		in.Slots = append(in.Slots, propDrawSlot(t, i, benign))
	}
	for i, n := 0, rapid.IntRange(0, 9).Draw(t, "skus"); i < n; i++ {
		sku := propSKUName(i)
		in.Velocities = append(in.Velocities, planning.SkuVelocity{
			SKU: sku, Picks: int64(rapid.IntRange(0, 6).Draw(t, "picks")), Units: int64(rapid.IntRange(0, 300).Draw(t, "units")),
		})
		if p, ok := propDrawProfile(t, benign); ok {
			in.Profiles[sku] = p
		}
		if g := rapid.SampledFrom([]int64{0, 1, 2, 6, 12, 24}).Draw(t, "gcd"); g > 0 {
			in.LineUnitsGCD[sku] = g
		}
		if rapid.IntRange(0, 2).Draw(t, "has previous") == 0 {
			in.Previous[sku] = propSlotCode(rapid.IntRange(0, 8).Draw(t, "previous"))
		}
	}
	// A SKU that left the demand list but still holds a slot gets vacated.
	if rapid.Bool().Draw(t, "ghost") {
		in.Previous["SKU-ghost"] = propSlotCode(rapid.IntRange(0, 8).Draw(t, "ghost slot"))
	}
	return in
}

func propPlanner(t testing.TB) *planning.Planner {
	t.Helper()
	pl, err := planning.NewPlanner(planning.LexicalRanking{})
	if err != nil {
		t.Fatal(err)
	}
	return pl
}

func propPlan(t *rapid.T, pl *planning.Planner, in planning.Input) planning.Result {
	t.Helper()
	res, err := pl.Plan(in)
	if err != nil {
		t.Fatalf("Plan of a valid input: %v\ninput %+v", err, in)
	}
	return res
}

// TestPlanResultIsAValidSlotPlanProp: whatever valid input, the proposal is one the SlotPlan aggregate accepts
// (distinct slots and SKUs, moves and unassigned entries consistent with the assignments).
func TestPlanResultIsAValidSlotPlanProp(t *testing.T) {
	pl := propPlanner(t)
	w, err := slotplan.NewWindow(time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	rapid.Check(t, func(t *rapid.T) {
		in := propDrawInput(t)
		res := propPlan(t, pl, in)
		_, _, err := slotplan.Generate(slotplan.NewPlan{
			ID: "plan-1", Site: "S", Window: w, Policy: pl.Policy(),
			Assignments: res.Assignments, Moves: res.Moves, Unassigned: res.Unassigned,
		}, w.To)
		if err != nil {
			t.Fatalf("SlotPlan refused the planner's own proposal: %v\nresult %+v", err, res)
		}
	})
}

// propCandidates are the SKUs with demand, in the documented rank order: picks desc, units desc, SKU asc.
func propCandidates(vs []planning.SkuVelocity) []planning.SkuVelocity {
	var out []planning.SkuVelocity
	for _, v := range vs {
		if v.Picks > 0 {
			out = append(out, v)
		}
	}
	slices.SortFunc(out, func(a, b planning.SkuVelocity) int {
		return cmp.Or(cmp.Compare(b.Picks, a.Picks), cmp.Compare(b.Units, a.Units), cmp.Compare(a.SKU, b.SKU))
	})
	return out
}

// TestPlanPlacesEachCandidateExactlyOnceInRankOrderProp: every SKU with picks is assigned or unassigned (never
// both, never twice), SKUs without picks appear nowhere, and both lists keep the candidate rank order.
func TestPlanPlacesEachCandidateExactlyOnceInRankOrderProp(t *testing.T) {
	pl := propPlanner(t)
	rapid.Check(t, func(t *rapid.T) {
		in := propDrawInput(t)
		res := propPlan(t, pl, in)
		cands := propCandidates(in.Velocities)
		var got []slotplan.SKU
		ai, ui := 0, 0
		for _, c := range cands {
			switch {
			case ai < len(res.Assignments) && res.Assignments[ai].SKU == c.SKU:
				a := res.Assignments[ai]
				if a.Picks != c.Picks || a.Units != c.Units {
					t.Fatalf("assignment %+v does not carry the demand %+v", a, c)
				}
				ai++
			case ui < len(res.Unassigned) && res.Unassigned[ui].SKU == c.SKU:
				ui++
			default:
				t.Fatalf("candidate %+v is neither the next assignment nor the next unassigned entry\nresult %+v", c, res)
			}
			got = append(got, c.SKU)
		}
		if ai != len(res.Assignments) || ui != len(res.Unassigned) || len(got) != len(cands) {
			t.Fatalf("result lists SKUs that are not candidates: %+v for %+v", res, cands)
		}
	})
}

func propSlotsByCode(slots []planning.Slot) map[slotplan.SlotCode]planning.Slot {
	m := map[slotplan.SlotCode]planning.Slot{}
	for _, s := range slots {
		m[s.Code] = s
	}
	return m
}

// propCheckFits verifies one assignment against the documented eligibility rules.
func propCheckFits(t *rapid.T, in planning.Input, a slotplan.Assignment, s planning.Slot) {
	p := in.Profiles[a.SKU]
	hazmat := slices.Contains(p.HandlingTags, planning.TagHazmat)
	norm := func(c planning.TemperatureClass) planning.TemperatureClass { return cmp.Or(c, planning.Ambient) }
	if hazmat != s.Hazmat || norm(p.TemperatureClass) != norm(s.TemperatureClass) {
		t.Fatalf("%+v sits in an incompatible slot %+v for profile %+v", a, s, p)
	}
	if (s.PickUnit == slotplan.PickCase) != (a.PickUnit == slotplan.PickCase) {
		t.Fatalf("%+v is picked in %q but slot %+v is a %q face", a, a.PickUnit, s, s.PickUnit)
	}
	var vol, weight float64
	if a.PickUnit == slotplan.PickCase {
		if p.Case == nil || in.LineUnitsGCD[a.SKU] < 1 || in.LineUnitsGCD[a.SKU]%p.Case.UnitsPerPack != 0 {
			t.Fatalf("%+v is CASE-picked but its case level %+v / demand gcd %d does not allow it", a, p.Case, in.LineUnitsGCD[a.SKU])
		}
		vol, weight = float64(p.Case.VolumeMM3), float64(p.Case.WeightG)
		want := int64(math.Min(math.Floor(s.MaxVolumeM3*1e9/vol), math.Floor(s.MaxWeightKg*1000/weight)))
		if a.CasesCapacity < 1 || a.CasesCapacity != want {
			t.Fatalf("%+v: cases capacity %d, want %d for slot %+v", a, a.CasesCapacity, want, s)
		}
	} else {
		if p.Unit == nil || a.CasesCapacity != 0 {
			t.Fatalf("%+v is EACH-picked without a unit size or with a case capacity", a)
		}
		vol, weight = float64(p.Unit.VolumeMM3), float64(p.Unit.WeightG)
	}
	if vol > s.MaxVolumeM3*1e9 || weight > s.MaxWeightKg*1000 {
		t.Fatalf("%+v: one handling unit (%.0f mm3, %.0f g) does not fit slot %+v", a, vol, weight, s)
	}
}

// propUnit restates how the pick unit is chosen: CASE when the profile has a usable case level, every positive
// demand line is a whole number of cases (the cases per pack divide the lines' gcd) and a CASE face exists.
func propUnit(in planning.Input, sku slotplan.SKU) slotplan.PickUnit {
	p, g := in.Profiles[sku], in.LineUnitsGCD[sku]
	faces := slices.ContainsFunc(in.Slots, func(s planning.Slot) bool { return s.PickUnit == slotplan.PickCase })
	c := p.Case
	if faces && c != nil && c.VolumeMM3 > 0 && c.WeightG > 0 && c.UnitsPerPack > 0 && g >= 1 && g%c.UnitsPerPack == 0 {
		return slotplan.PickCase
	}
	return slotplan.PickEach
}

// propSize is the volume and weight of what is picked, false when the SKU has no usable size for that unit.
func propSize(p planning.Profile, unit slotplan.PickUnit) (vol, weight int64, ok bool) {
	if unit == slotplan.PickCase {
		return p.Case.VolumeMM3, p.Case.WeightG, true
	}
	if p.Unit == nil || p.Unit.VolumeMM3 <= 0 || p.Unit.WeightG <= 0 {
		return 0, 0, false
	}
	return p.Unit.VolumeMM3, p.Unit.WeightG, true
}

// propEligible is the slots a SKU may take: hazmat and temperature compatible, the right kind of face, and large
// enough for one handling unit.
func propEligible(in planning.Input, sku slotplan.SKU, unit slotplan.PickUnit, vol, weight int64) (compatible, fitting []planning.Slot) {
	p := in.Profiles[sku]
	hazmat := slices.Contains(p.HandlingTags, planning.TagHazmat)
	norm := func(c planning.TemperatureClass) planning.TemperatureClass { return cmp.Or(c, planning.Ambient) }
	for _, s := range in.Slots {
		if s.Hazmat != hazmat || norm(s.TemperatureClass) != norm(p.TemperatureClass) || (s.PickUnit == slotplan.PickCase) != (unit == slotplan.PickCase) {
			continue
		}
		compatible = append(compatible, s)
		if float64(vol) <= s.MaxVolumeM3*1e9 && float64(weight) <= s.MaxWeightKg*1000 {
			fitting = append(fitting, s)
		}
	}
	return compatible, fitting
}

// propExpect is the documented decision for one candidate, given the slots earlier candidates took: no profile ->
// NoPhysicalProfile; no compatible slot, or every fitting one taken -> NoEligibleSlot; compatible slots but none
// large enough -> NoCapacityFit; else the slot it held before when still fitting and free, otherwise the best
// (lexically first) free fitting slot.
func propExpect(in planning.Input, c planning.SkuVelocity, taken map[slotplan.SlotCode]bool) (slot slotplan.SlotCode, reason slotplan.UnassignedReason) {
	unit := slotplan.PickEach
	if _, known := in.Profiles[c.SKU]; known {
		unit = propUnit(in, c.SKU)
	}
	vol, weight, ok := propSize(in.Profiles[c.SKU], unit)
	if _, known := in.Profiles[c.SKU]; !known || !ok {
		return "", slotplan.ReasonNoPhysicalProfile
	}
	compatible, fitting := propEligible(in, c.SKU, unit, vol, weight)
	if len(compatible) == 0 {
		return "", slotplan.ReasonNoEligibleSlot
	}
	if len(fitting) == 0 {
		return "", slotplan.ReasonNoCapacityFit
	}
	best := slotplan.SlotCode("")
	for _, s := range fitting {
		if taken[s.Code] {
			continue
		}
		if s.Code == in.Previous[c.SKU] {
			return s.Code, ""
		}
		if best == "" || s.Code < best {
			best = s.Code
		}
	}
	if best == "" {
		return "", slotplan.ReasonNoEligibleSlot
	}
	return best, ""
}

// TestPlanFollowsTheDocumentedPlacementAlgorithmProp: candidates are walked in rank order; each takes the slot it
// held before if that slot is still eligible and free (stickiness), else the best free eligible slot, and is
// unassigned with the documented reason when there is none.
func TestPlanFollowsTheDocumentedPlacementAlgorithmProp(t *testing.T) {
	pl := propPlanner(t)
	rapid.Check(t, func(t *rapid.T) {
		in := propDrawInput(t)
		res := propPlan(t, pl, in)
		taken, ai, ui := map[slotplan.SlotCode]bool{}, 0, 0
		for _, c := range propCandidates(in.Velocities) {
			slot, reason := propExpect(in, c, taken)
			if reason == "" {
				if ai >= len(res.Assignments) || res.Assignments[ai].SKU != c.SKU || res.Assignments[ai].Slot != slot {
					t.Fatalf("%+v: want slot %s (previous %q), result %+v", c, slot, in.Previous[c.SKU], res)
				}
				taken[slot] = true
				ai++
				continue
			}
			if ui >= len(res.Unassigned) || res.Unassigned[ui].SKU != c.SKU || res.Unassigned[ui].Reason != reason {
				t.Fatalf("%+v: want unassigned %s, result %+v", c, reason, res)
			}
			ui++
		}
	})
}

// TestPlanAssignmentsAreEligibleAndExclusiveProp: an assigned slot exists, belongs to one SKU only, matches the SKU's
// hazmat and temperature, is the right kind of face, and one handling unit fits it; a CASE face reports the
// whole cases it holds.
func TestPlanAssignmentsAreEligibleAndExclusiveProp(t *testing.T) {
	pl := propPlanner(t)
	rapid.Check(t, func(t *rapid.T) {
		in := propDrawInput(t)
		res := propPlan(t, pl, in)
		slots, used := propSlotsByCode(in.Slots), map[slotplan.SlotCode]bool{}
		for _, a := range res.Assignments {
			s, ok := slots[a.Slot]
			if !ok || used[a.Slot] {
				t.Fatalf("%+v uses an unknown or already used slot", a)
			}
			used[a.Slot] = true
			propCheckFits(t, in, a, s)
		}
	})
}

// TestPlanCasePickMaterialIsNeverEachPickedOnACaseFacilityProp: when a CASE face exists, a SKU whose demand is whole
// cases and that has a case level is placed on a CASE face or not at all.
func TestPlanCasePickMaterialIsNeverEachPickedOnACaseFacilityProp(t *testing.T) {
	pl := propPlanner(t)
	rapid.Check(t, func(t *rapid.T) {
		in := propDrawInput(t)
		res := propPlan(t, pl, in)
		caseFace := slices.ContainsFunc(in.Slots, func(s planning.Slot) bool { return s.PickUnit == slotplan.PickCase })
		for _, a := range res.Assignments {
			p, g := in.Profiles[a.SKU], in.LineUnitsGCD[a.SKU]
			wholeCases := p.Case != nil && p.Case.VolumeMM3 > 0 && p.Case.WeightG > 0 && p.Case.UnitsPerPack > 0 && g >= 1 && g%p.Case.UnitsPerPack == 0
			if caseFace && wholeCases && a.PickUnit != slotplan.PickCase {
				t.Fatalf("%+v is case-pick material but was EACH-picked although a CASE face exists", a)
			}
			if !caseFace && a.PickUnit == slotplan.PickCase {
				t.Fatalf("%+v is CASE-picked although no CASE face exists", a)
			}
		}
	})
}

// TestPlanABCClassFollowsCumulativePickShareProp: the class of a candidate is decided by the share of all picks held
// by the candidates ranked before it: A below ClassAPercent, B below ClassBPercent, else C.
func TestPlanABCClassFollowsCumulativePickShareProp(t *testing.T) {
	pl := propPlanner(t)
	rapid.Check(t, func(t *rapid.T) {
		in := propDrawInput(t)
		res := propPlan(t, pl, in)
		cands := propCandidates(in.Velocities)
		var total int64
		for _, c := range cands {
			total += c.Picks
		}
		before, classOf := int64(0), map[slotplan.SKU]slotplan.ABCClass{}
		for _, c := range cands {
			switch {
			case before*100 < int64(in.Params.ClassAPercent)*total:
				classOf[c.SKU] = slotplan.ClassA
			case before*100 < int64(in.Params.ClassBPercent)*total:
				classOf[c.SKU] = slotplan.ClassB
			default:
				classOf[c.SKU] = slotplan.ClassC
			}
			before += c.Picks
		}
		last := slotplan.ClassA
		for _, a := range res.Assignments {
			if a.Class != classOf[a.SKU] || a.Class < last {
				t.Fatalf("%+v: class %s, want %s (classes may only worsen down the rank order, last %s)", a, a.Class, classOf[a.SKU], last)
			}
			last = a.Class
		}
	})
}

// TestPlanIgnoresInputOrderProp: the same demand and slots listed in any order give the identical proposal.
func TestPlanIgnoresInputOrderProp(t *testing.T) {
	pl := propPlanner(t)
	rapid.Check(t, func(t *rapid.T) {
		in := propDrawInput(t)
		want := propPlan(t, pl, in)
		shuffled := in
		shuffled.Velocities = rapid.Permutation(in.Velocities).Draw(t, "velocities")
		shuffled.Slots = rapid.Permutation(in.Slots).Draw(t, "slots")
		if got := propPlan(t, pl, shuffled); !reflect.DeepEqual(got, want) {
			t.Fatalf("reordered input changed the proposal:\nwant %+v\ngot  %+v", want, got)
		}
	})
}

// TestPlanDoesNotMutateItsInputProp: planning leaves every input slice, map and pointee as it was, and planning
// twice gives the same answer.
func TestPlanDoesNotMutateItsInputProp(t *testing.T) {
	pl := propPlanner(t)
	rapid.Check(t, func(t *rapid.T) {
		in := propDrawInput(t)
		snapshot := propCloneInput(in)
		first := propPlan(t, pl, in)
		if !reflect.DeepEqual(in, snapshot) {
			t.Fatalf("Plan changed its input:\nbefore %+v\nafter  %+v", snapshot, in)
		}
		if second := propPlan(t, pl, in); !reflect.DeepEqual(first, second) {
			t.Fatalf("Plan is not deterministic: %+v vs %+v", first, second)
		}
	})
}

func propCloneInput(in planning.Input) planning.Input {
	out := in
	out.Velocities, out.Slots = slices.Clone(in.Velocities), slices.Clone(in.Slots)
	out.Profiles = map[slotplan.SKU]planning.Profile{}
	for k, p := range in.Profiles {
		cp := p
		cp.HandlingTags = slices.Clone(p.HandlingTags)
		if p.Unit != nil {
			u := *p.Unit
			cp.Unit = &u
		}
		if p.Case != nil {
			c := *p.Case
			cp.Case = &c
		}
		out.Profiles[k] = cp
	}
	out.Previous, out.LineUnitsGCD = map[slotplan.SKU]slotplan.SlotCode{}, map[slotplan.SKU]int64{}
	for k, v := range in.Previous {
		out.Previous[k] = v
	}
	for k, v := range in.LineUnitsGCD {
		out.LineUnitsGCD[k] = v
	}
	return out
}

// TestPlanIsAFixedPointOnItsOwnOutputProp: feeding a proposal back as the previous state changes nothing: the same
// assignments, no moves (the churn limit at its strongest).
func TestPlanIsAFixedPointOnItsOwnOutputProp(t *testing.T) {
	pl := propPlanner(t)
	rapid.Check(t, func(t *rapid.T) {
		in := propDrawInput(t)
		first := propPlan(t, pl, in)
		again := in
		again.Previous = map[slotplan.SKU]slotplan.SlotCode{}
		for _, a := range first.Assignments {
			again.Previous[a.SKU] = a.Slot
		}
		second := propPlan(t, pl, again)
		if !reflect.DeepEqual(second.Assignments, first.Assignments) || !reflect.DeepEqual(second.Unassigned, first.Unassigned) {
			t.Fatalf("re-planning from its own output changed the proposal:\nfirst  %+v\nsecond %+v", first, second)
		}
		if len(second.Moves) != 0 {
			t.Fatalf("re-planning from its own output produced moves: %+v", second.Moves)
		}
	})
}

// TestPlanMovesAreTheDiffAgainstPreviousProp: a move exists for a SKU exactly when its slot differs from the previous
// one (Assign: none before; Relocate: another; Vacate: it lost its slot), and only then.
func TestPlanMovesAreTheDiffAgainstPreviousProp(t *testing.T) {
	pl := propPlanner(t)
	rapid.Check(t, func(t *rapid.T) {
		in := propDrawInput(t)
		res := propPlan(t, pl, in)
		want := map[slotplan.SKU]slotplan.Move{}
		now := map[slotplan.SKU]slotplan.SlotCode{}
		for _, a := range res.Assignments {
			now[a.SKU] = a.Slot
			prev := in.Previous[a.SKU]
			switch {
			case prev == "":
				want[a.SKU] = slotplan.Move{SKU: a.SKU, To: a.Slot, Kind: slotplan.MoveAssign}
			case prev != a.Slot:
				want[a.SKU] = slotplan.Move{SKU: a.SKU, From: prev, To: a.Slot, Kind: slotplan.MoveRelocate}
			}
		}
		for sku, prev := range in.Previous {
			if _, still := now[sku]; !still && prev != "" {
				want[sku] = slotplan.Move{SKU: sku, From: prev, Kind: slotplan.MoveVacate}
			}
		}
		if len(res.Moves) != len(want) {
			t.Fatalf("moves %+v, want %+v", res.Moves, want)
		}
		for i, m := range res.Moves {
			if want[m.SKU] != m || (i > 0 && res.Moves[i-1].SKU >= m.SKU) {
				t.Fatalf("move %+v, want %+v (moves must be sorted by SKU): %+v", m, want[m.SKU], res.Moves)
			}
		}
	})
}

// TestPlanRefusesExactlyTheInvalidInputsProp: thresholds outside 1 <= A <= B <= 100, negative or empty demand,
// duplicate SKUs or slot codes, an empty slot code and a slot capacity that is NaN or above the bounds are refused with their own error and an empty result;
// every other input is planned.
func TestPlanRefusesExactlyTheInvalidInputsProp(t *testing.T) {
	pl := propPlanner(t)
	rapid.Check(t, func(t *rapid.T) {
		in := planning.Input{Params: planning.DefaultParameters()}
		if rapid.IntRange(0, 3).Draw(t, "bad params") == 0 {
			in.Params = planning.Parameters{ClassAPercent: rapid.IntRange(-1, 101).Draw(t, "A"), ClassBPercent: rapid.IntRange(-1, 101).Draw(t, "B")}
		}
		skus := rapid.SampledFrom([]slotplan.SKU{"S1", "S2", ""})
		for i, n := 0, rapid.IntRange(0, 3).Draw(t, "velocities"); i < n; i++ {
			in.Velocities = append(in.Velocities, planning.SkuVelocity{
				SKU: skus.Draw(t, "sku"), Picks: int64(rapid.IntRange(-1, 2).Draw(t, "picks")), Units: int64(rapid.IntRange(-1, 2).Draw(t, "units")),
			})
		}
		codes := rapid.SampledFrom([]slotplan.SlotCode{"L1", "L2", ""})
		for i, n := 0, rapid.IntRange(0, 3).Draw(t, "slots"); i < n; i++ {
			s := planning.Slot{Code: codes.Draw(t, "code"), MaxWeightKg: 10, MaxVolumeM3: 1}
			if rapid.IntRange(0, 5).Draw(t, "absurd capacity") == 0 { // beyond what casesCapacity can count
				s.MaxVolumeM3 = rapid.SampledFrom([]float64{1e300, math.Inf(1), math.NaN(), math.Nextafter(planning.MaxSlotVolumeM3, math.Inf(1))}).Draw(t, "volume")
				if rapid.Bool().Draw(t, "weight instead") {
					s.MaxVolumeM3, s.MaxWeightKg = 1, rapid.SampledFrom([]float64{1e300, math.Inf(1), math.NaN(), math.Nextafter(planning.MaxSlotWeightKg, math.Inf(1))}).Draw(t, "weight")
				}
			}
			in.Slots = append(in.Slots, s)
		}
		want := propExpectedError(in)
		res, err := pl.Plan(in)
		if !errors.Is(err, want) {
			t.Fatalf("Plan(%+v) error = %v, want %v", in, err, want)
		}
		if err != nil && !reflect.DeepEqual(res, planning.Result{}) {
			t.Fatalf("a refused input returned a result: %+v", res)
		}
	})
}

// propExpectedError restates the documented input rules in the order the planner checks them.
func propExpectedError(in planning.Input) error {
	a, b := in.Params.ClassAPercent, in.Params.ClassBPercent
	if a < 1 || b < a || b > 100 {
		return planning.ErrInvalidParameters
	}
	seen := map[slotplan.SKU]bool{}
	for _, v := range in.Velocities {
		if v.SKU == "" || v.Picks < 0 || v.Units < 0 {
			return planning.ErrInvalidVelocity
		}
		if seen[v.SKU] {
			return planning.ErrDuplicateVelocity
		}
		seen[v.SKU] = true
	}
	codes := map[slotplan.SlotCode]bool{}
	for _, s := range in.Slots {
		if s.Code == "" || !(s.MaxVolumeM3 <= planning.MaxSlotVolumeM3) || !(s.MaxWeightKg <= planning.MaxSlotWeightKg) {
			return planning.ErrInvalidSlot
		}
		if codes[s.Code] {
			return planning.ErrDuplicateSlot
		}
		codes[s.Code] = true
	}
	return nil
}

type propBrokenRanking struct{ mode string }

func (r propBrokenRanking) Rank(slots []planning.Slot) []planning.Slot {
	switch r.mode {
	case "drop":
		return slots[:max(len(slots)-1, 0)]
	case "duplicate":
		out := slices.Clone(slots)
		if len(out) > 1 {
			out[1] = out[0] // one slot twice, another one missing
		}
		return out
	default: // a code nobody listed
		out := slices.Clone(slots)
		if len(out) > 0 {
			out[0].Code = "UNLISTED"
		}
		return out
	}
}

// TestPlanRefusesARankingThatBreaksItsContractProp: a policy that drops a slot, repeats one or invents one is an
// error, never a silently wrong plan.
func TestPlanRefusesARankingThatBreaksItsContractProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		mode := rapid.SampledFrom([]string{"drop", "duplicate", "invent"}).Draw(t, "mode")
		pl, err := planning.NewPlanner(propBrokenRanking{mode})
		if err != nil {
			t.Fatal(err)
		}
		n := rapid.IntRange(2, 5).Draw(t, "slots")
		in := planning.Input{Params: planning.DefaultParameters()}
		for i := 0; i < n; i++ {
			in.Slots = append(in.Slots, planning.Slot{Code: propSlotCode(i)})
		}
		if _, err := pl.Plan(in); !errors.Is(err, planning.ErrRankingContract) {
			t.Fatalf("a %q ranking over %d slots: err = %v, want ErrRankingContract", mode, n, err)
		}
	})
}

func propGCD(a, b int64) int64 {
	for b != 0 {
		a, b = b, a%b
	}
	return a
}

// TestGCDOfIsTheGreatestCommonDivisorOfThePositivesProp: 0 without a positive value, otherwise a divisor of every
// positive value that no larger number divides, whatever the order and whatever non-positive values mix in.
func TestGCDOfIsTheGreatestCommonDivisorOfThePositivesProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		vals := rapid.SliceOfN(rapid.Int64Range(-5, 1000), 0, 6).Draw(t, "values")
		got := planning.GCDOf(vals)
		var pos []int64
		for _, v := range vals {
			if v >= 1 {
				pos = append(pos, v)
			}
		}
		if len(pos) == 0 {
			if got != 0 {
				t.Fatalf("GCDOf(%v) = %d, want 0 without a positive value", vals, got)
			}
			return
		}
		want := pos[0]
		for _, v := range pos[1:] {
			want = propGCD(want, v)
		}
		if got != want || got < 1 {
			t.Fatalf("GCDOf(%v) = %d, want %d", vals, got, want)
		}
		if shuffled := planning.GCDOf(rapid.Permutation(vals).Draw(t, "shuffled")); shuffled != got {
			t.Fatalf("GCDOf depends on order: %d vs %d", shuffled, got)
		}
	})
}
