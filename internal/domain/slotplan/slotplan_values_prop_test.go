package slotplan_test

import (
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode"

	"pgregory.net/rapid"

	"github.com/claudioed/slotting-optimization/internal/domain/slotplan"
)

// propToken draws a valid token: 1..64 runes, no space, no control character, no '/'.
func propToken() *rapid.Generator[string] {
	return rapid.StringOfN(rapid.RuneFrom([]rune("abcXYZ019-_.:#é世")), 1, 64, -1)
}

func propBadRune() *rapid.Generator[string] {
	return rapid.SampledFrom([]string{"/", " ", "\t", "\n", "\x00", "\u00a0", "\u2003", "\x7f"})
}

type propConstructor struct {
	name   string
	prefix string
	make   func(string) (string, error)
}

func propConstructors() []propConstructor {
	return []propConstructor{
		{"SiteID", "", func(s string) (string, error) { v, err := slotplan.NewSiteID(s); return string(v), err }},
		{"SKU", "", func(s string) (string, error) { v, err := slotplan.NewSKU(s); return string(v), err }},
		{"SlotCode", "", func(s string) (string, error) { v, err := slotplan.NewSlotCode(s); return string(v), err }},
		{"PolicyName", "", func(s string) (string, error) { v, err := slotplan.NewPolicyName(s); return string(v), err }},
		{"PlanID", "plan-", func(s string) (string, error) { v, err := slotplan.NewPlanID(s); return string(v), err }},
	}
}

// TestTokenConstructorsAcceptExactlyValidTokensProp: a valid token comes back unchanged; a token with one forbidden
// rune injected anywhere, one over 64 runes, or an empty one is refused. PlanID additionally needs the
// "plan-" prefix and a non-empty suffix.
func TestTokenConstructorsAcceptExactlyValidTokensProp(t *testing.T) {
	for _, c := range propConstructors() {
		t.Run(c.name, func(t *testing.T) {
			rapid.Check(t, func(t *rapid.T) {
				valid := c.prefix + rapid.StringOfN(rapid.RuneFrom([]rune("abcXYZ019-_.:#é世")), 1, 50, -1).Draw(t, "suffix")
				got, err := c.make(valid)
				if err != nil || got != valid {
					t.Fatalf("%s(%q) = %q, %v; want the token unchanged", c.name, valid, got, err)
				}
				runes := []rune(valid)
				at := rapid.IntRange(0, len(runes)).Draw(t, "at")
				bad := string(runes[:at]) + propBadRune().Draw(t, "bad") + string(runes[at:])
				if _, err := c.make(bad); err == nil {
					t.Fatalf("%s(%q) accepted a forbidden rune", c.name, bad)
				}
				if _, err := c.make(valid + strings.Repeat("a", 65)); err == nil {
					t.Fatalf("%s accepted more than 64 runes", c.name)
				}
			})
		})
	}
}

// TestTokenLengthBoundaryProp: 64 runes (not bytes) is the largest accepted token.
func TestTokenLengthBoundaryProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		n := rapid.IntRange(1, 66).Draw(t, "runes")
		r := rapid.SampledFrom([]string{"a", "é", "世"}).Draw(t, "rune")
		_, err := slotplan.NewSKU(strings.Repeat(r, n))
		if (err == nil) != (n <= 64) {
			t.Fatalf("NewSKU(%d x %q): err = %v, want accepted iff n <= 64", n, r, err)
		}
	})
}

// TestPlanIDPrefixRuleProp: only "plan-" followed by something is a plan id.
func TestPlanIDPrefixRuleProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		s := rapid.OneOf(propToken(), rapid.SampledFrom([]string{"plan-", "plan", "Plan-1", "plan-1", "xplan-1"})).Draw(t, "s")
		_, err := slotplan.NewPlanID(s)
		want := strings.HasPrefix(s, "plan-") && len(s) > len("plan-")
		if (err == nil) != want {
			t.Fatalf("NewPlanID(%q): err = %v, want accepted = %v", s, err, want)
		}
	})
}

// TestNewWindowAcceptsExactlyOrderedNonZeroInstantsProp: from < to and neither zero; the result is in UTC and holds the
// same instants.
func TestNewWindowAcceptsExactlyOrderedNonZeroInstantsProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		inst := func(name string) time.Time {
			if rapid.IntRange(0, 9).Draw(t, name+" zero") == 0 {
				return time.Time{}
			}
			zone := time.FixedZone("z", rapid.IntRange(-12, 14).Draw(t, name+" zone")*3600)
			return time.Unix(rapid.Int64Range(1_700_000_000, 1_800_000_000).Draw(t, name), 0).In(zone)
		}
		from, to := inst("from"), inst("to")
		w, err := slotplan.NewWindow(from, to)
		ok := !from.IsZero() && !to.IsZero() && from.Before(to)
		if (err == nil) != ok {
			t.Fatalf("NewWindow(%v, %v): err = %v, want accepted = %v", from, to, err, ok)
		}
		if err == nil && (w.From.Location() != time.UTC || w.To.Location() != time.UTC || !w.From.Equal(from) || !w.To.Equal(to)) {
			t.Fatalf("NewWindow(%v, %v) = %+v, want the same instants in UTC", from, to, w)
		}
	})
}

// TestMoveRefRoundTripProp: String and ParseMoveRef are inverse over every valid ref.
func TestMoveRefRoundTripProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		id, err := slotplan.NewPlanID("plan-" + rapid.StringOfN(rapid.RuneFrom([]rune("abc019-:")), 1, 30, -1).Draw(t, "id"))
		if err != nil {
			t.Skip()
		}
		ref := slotplan.MoveRef{Plan: id, Seq: rapid.IntRange(0, 1<<30).Draw(t, "seq")}
		got, ok := slotplan.ParseMoveRef(ref.String())
		if !ok || got != ref {
			t.Fatalf("ParseMoveRef(%q) = %+v, %v; want %+v", ref.String(), got, ok, ref)
		}
	})
}

// TestParseMoveRefRejectsMalformedSequenceProp: a sign, a blank or a non-digit in the sequence part is never a ref.
func TestParseMoveRefRejectsMalformedSequenceProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		seq := rapid.OneOf(
			rapid.SampledFrom([]string{"", "-1", "+1", " 1", "1 ", "1.0", "0x1", "１", "99999999999999999999"}),
			rapid.Custom(func(t *rapid.T) string {
				return "x" + rapid.StringOfN(rapid.RuneFrom([]rune("0123456789")), 1, 5, -1).Draw(t, "digits")
			}),
		).Draw(t, "seq")
		if ref, ok := slotplan.ParseMoveRef("plan-1:" + seq); ok {
			t.Fatalf("ParseMoveRef(plan-1:%q) = %+v, want it refused", seq, ref)
		}
	})
}

// propRaw draws a proposal that is mostly consistent but may break any rule: SKUs repeat, slots collide, a move
// points elsewhere, a metric or a reason is invalid. Most values are valid so that a good share of the proposals
// is accepted and the invariants are really exercised.
func propRaw(t *rapid.T) slotplan.NewPlan {
	oneIn := func(n int, name string) bool { return rapid.IntRange(0, n-1).Draw(t, name) == 0 }
	slot := rapid.SampledFrom([]slotplan.SlotCode{"L1", "L2", "L3", "L4"})
	var in slotplan.NewPlan
	n := rapid.IntRange(0, 5).Draw(t, "assignments")
	for i := 0; i < n; i++ {
		sku := slotplan.SKU("S" + strconv.Itoa(i))
		if oneIn(12, "dup sku") {
			sku = "S0"
		}
		a := slotplan.Assignment{
			SKU: sku, Slot: slot.Draw(t, "slot"), Class: slotplan.ClassB,
			Picks: rapid.Int64Range(1, 3).Draw(t, "picks"), Units: rapid.Int64Range(0, 3).Draw(t, "units"),
			PickUnit: rapid.SampledFrom([]slotplan.PickUnit{"", "EACH"}).Draw(t, "unit"),
		}
		if oneIn(3, "case") {
			a.PickUnit, a.CasesCapacity = slotplan.PickCase, rapid.Int64Range(1, 3).Draw(t, "cap")
		}
		if oneIn(14, "bad assignment") {
			a.Picks, a.Class, a.CasesCapacity = rapid.Int64Range(-1, 0).Draw(t, "bad picks"), "Z", rapid.Int64Range(-1, 3).Draw(t, "bad cap")
		}
		in.Assignments = append(in.Assignments, a)
		switch rapid.IntRange(0, 5).Draw(t, "move") {
		case 0: // no move: the SKU stays where it was
		case 1:
			in.Moves = append(in.Moves, slotplan.Move{SKU: sku, From: "OLD-" + slotplan.SlotCode(sku), To: a.Slot, Kind: slotplan.MoveRelocate})
		case 2:
			if oneIn(2, "move elsewhere") { // a move that contradicts the assignment
				in.Moves = append(in.Moves, slotplan.Move{SKU: sku, To: slot.Draw(t, "elsewhere"), Kind: slotplan.MoveAssign})
				break
			}
			fallthrough
		default:
			in.Moves = append(in.Moves, slotplan.Move{SKU: sku, To: a.Slot, Kind: slotplan.MoveAssign})
		}
	}
	for j := n; j < n+2; j++ { // SKUs without a slot: vacated and/or unassigned
		sku := slotplan.SKU("S" + strconv.Itoa(j))
		if oneIn(2, "vacated") {
			in.Moves = append(in.Moves, slotplan.Move{SKU: sku, From: "OLD-" + slotplan.SlotCode(sku), Kind: slotplan.MoveVacate})
		}
		if oneIn(2, "unassigned") {
			reason := slotplan.ReasonNoCapacityFit
			if oneIn(10, "bad reason") {
				reason = "Because"
			}
			in.Unassigned = append(in.Unassigned, slotplan.Unassigned{SKU: sku, Reason: reason})
		}
	}
	w, _ := slotplan.NewWindow(propEpoch.Add(-time.Hour), propEpoch)
	in.ID, in.Site, in.Window, in.Policy = "plan-raw", "SITE-1", w, slotplan.PolicyABCVelocityV1
	return in
}

func propConsistent(t *rapid.T, s slotplan.Snapshot) {
	bySKU := propCheckAssignments(t, s.Assignments)
	propCheckMoves(t, s.Moves, bySKU, s.Assignments)
	for _, u := range s.Unassigned {
		if _, in := bySKU[u.SKU]; in || !u.Reason.Valid() {
			t.Fatalf("an accepted plan lists an assigned or ill-reasoned unassigned SKU: %+v", u)
		}
	}
	for _, order := range [][]slotplan.SKU{
		skus(s.Assignments, func(a slotplan.Assignment) slotplan.SKU { return a.SKU }),
		skus(s.Moves, func(m slotplan.Move) slotplan.SKU { return m.SKU }),
		skus(s.Unassigned, func(u slotplan.Unassigned) slotplan.SKU { return u.SKU }),
	} {
		if !slices.IsSorted(order) {
			t.Fatalf("a stored plan is not sorted by SKU: %v", order)
		}
	}
}

// propCheckAssignments: distinct SKUs and slots, valid metrics, a pick unit that agrees with the case capacity.
func propCheckAssignments(t *rapid.T, as []slotplan.Assignment) map[slotplan.SKU]slotplan.SlotCode {
	bySKU, slots := map[slotplan.SKU]slotplan.SlotCode{}, map[slotplan.SlotCode]bool{}
	for _, a := range as {
		if _, dup := bySKU[a.SKU]; dup || slots[a.Slot] || a.SKU == "" || a.Slot == "" || a.Picks < 1 || a.Units < 0 || !a.Class.Valid() {
			t.Fatalf("an accepted plan holds a bad or duplicated assignment: %+v", as)
		}
		if (a.PickUnit == slotplan.PickCase) != (a.CasesCapacity >= 1) || (a.PickUnit != slotplan.PickCase && a.CasesCapacity != 0) {
			t.Fatalf("an accepted plan holds a pick unit / capacity mismatch: %+v", a)
		}
		bySKU[a.SKU], slots[a.Slot] = a.Slot, true
	}
	return bySKU
}

// propCheckMoves: every move agrees with the assignments (Assign and Relocate land on the SKU's slot, Vacate is
// for a SKU that has none).
func propCheckMoves(t *rapid.T, ms []slotplan.Move, bySKU map[slotplan.SKU]slotplan.SlotCode, as []slotplan.Assignment) {
	for _, m := range ms {
		slot, assigned := bySKU[m.SKU]
		var ok bool
		switch m.Kind {
		case slotplan.MoveAssign:
			ok = assigned && m.From == "" && slot == m.To
		case slotplan.MoveRelocate:
			ok = assigned && m.From != "" && m.From != m.To && slot == m.To
		case slotplan.MoveVacate:
			ok = !assigned && m.From != "" && m.To == ""
		}
		if !ok {
			t.Fatalf("an accepted plan holds a move that contradicts the assignments: %+v in %+v", m, as)
		}
	}
}

func skus[T any](xs []T, key func(T) slotplan.SKU) []slotplan.SKU {
	out := make([]slotplan.SKU, len(xs))
	for i, x := range xs {
		out[i] = key(x)
	}
	return out
}

// TestGenerateAcceptsOnlyConsistentPlansProp: whatever shape a proposal has, an accepted plan keeps every
// documented invariant (a slot holds one SKU, a SKU is in one slot, moves and unassigned entries agree with
// the assignments, content sorted by SKU) and does not depend on the order the caller listed things in.
func TestGenerateAcceptsOnlyConsistentPlansProp(t *testing.T) {
	accepted := 0
	rapid.Check(t, func(t *rapid.T) {
		in := propRaw(t)
		p, _, err := slotplan.Generate(in, propEpoch)
		if err != nil {
			return
		}
		accepted++
		snap := p.Snapshot()
		propConsistent(t, snap)
		rev := in
		rev.Assignments, rev.Moves, rev.Unassigned = slices.Clone(in.Assignments), slices.Clone(in.Moves), slices.Clone(in.Unassigned)
		slices.Reverse(rev.Assignments)
		slices.Reverse(rev.Moves)
		slices.Reverse(rev.Unassigned)
		q, _, err := slotplan.Generate(rev, propEpoch)
		if err != nil || !reflect.DeepEqual(q.Snapshot(), snap) {
			t.Fatalf("the same proposal listed in reverse gave %v / %+v, want %+v", err, q, snap)
		}
	})
	if accepted == 0 {
		t.Fatal("the generator never produced an acceptable proposal: the property checked nothing")
	}
	t.Logf("%d proposals were accepted", accepted)
}

// propExecPlan builds an Approved plan of site SITE-1 whose move i (0-based, in SKU order) is of the kind drawn:
// SKU-<i+1> is assigned to SLOT-<i+1> (Assign from nowhere, Relocate from OLD-<i+1>), or loses OLD-<i+1> (Vacate).
func propExecPlan(t *rapid.T, k int) (*slotplan.SlotPlan, []slotplan.Move) {
	var as []slotplan.Assignment
	var ms []slotplan.Move
	for i := 1; i <= k; i++ {
		sku, slot := slotplan.SKU("SKU-"+strconv.Itoa(i)), slotplan.SlotCode("SLOT-"+strconv.Itoa(i))
		old := slotplan.SlotCode("OLD-" + strconv.Itoa(i))
		switch rapid.IntRange(0, 2).Draw(t, "kind") {
		case 0:
			as = append(as, slotplan.Assignment{SKU: sku, Slot: slot, Class: slotplan.ClassA, Picks: 1})
			ms = append(ms, slotplan.Move{SKU: sku, To: slot, Kind: slotplan.MoveAssign})
		case 1:
			as = append(as, slotplan.Assignment{SKU: sku, Slot: slot, Class: slotplan.ClassA, Picks: 1})
			ms = append(ms, slotplan.Move{SKU: sku, From: old, To: slot, Kind: slotplan.MoveRelocate})
		default:
			ms = append(ms, slotplan.Move{SKU: sku, From: old, Kind: slotplan.MoveVacate})
		}
	}
	w, _ := slotplan.NewWindow(propEpoch.Add(-time.Hour), propEpoch)
	p, _, err := slotplan.Generate(slotplan.NewPlan{ID: "plan-x", Site: "SITE-1", Window: w, Policy: slotplan.PolicyABCVelocityV1, Assignments: as, Moves: ms}, propEpoch)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Approve("", propEpoch); err != nil {
		t.Fatal(err)
	}
	return p, ms
}

// propModelProgress is the oracle of Progress: per in-range position the summed quantity and the latest instant;
// executions outside the plan's positions are ignored.
func propModelProgress(execs []slotplan.MoveExecution, k int) (qty map[int]int64, at map[int]time.Time) {
	qty, at = map[int]int64{}, map[int]time.Time{}
	for _, e := range execs {
		if e.Seq < 0 || e.Seq >= k {
			continue
		}
		qty[e.Seq] += e.Quantity
		if e.At.After(at[e.Seq]) {
			at[e.Seq] = e.At
		}
	}
	return qty, at
}

func propDrawExecutions(t *rapid.T, k int) []slotplan.MoveExecution {
	return rapid.SliceOfN(rapid.Custom(func(t *rapid.T) slotplan.MoveExecution {
		return slotplan.MoveExecution{
			Seq: rapid.IntRange(-2, k+2).Draw(t, "seq"), Quantity: rapid.Int64Range(1, 50).Draw(t, "qty"),
			At: propEpoch.Add(time.Duration(rapid.IntRange(0, 500).Draw(t, "at")) * time.Minute),
		}
	}), 0, 12).Draw(t, "execs")
}

// TestProgressCountsDistinctExecutedMovesProp: MovesExecuted is the number of distinct in-range positions that have
// an execution (executions out of range are ignored), the quantity of a move is the sum of its executions and
// its last instant the latest of them, whatever order the ledger lists them in.
func TestProgressCountsDistinctExecutedMovesProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		k := rapid.IntRange(0, 5).Draw(t, "moves")
		p, _ := propExecPlan(t, k)
		execs := propDrawExecutions(t, k)
		got := p.Progress(execs)
		wantQty, wantAt := propModelProgress(execs, k)
		if got.MovesTotal != k || len(got.Moves) != k || got.MovesExecuted != len(wantQty) {
			t.Fatalf("progress = %+v, want %d moves with %d executed", got, k, len(wantQty))
		}
		for i, m := range got.Moves {
			if m.Seq != i || m.Executed != (wantQty[i] > 0) || m.ExecutedQuantity != wantQty[i] || !m.LastExecutedAt.Equal(wantAt[i]) {
				t.Fatalf("move %d progress = %+v, want qty %d at %v", i, m, wantQty[i], wantAt[i])
			}
		}
		rev := slices.Clone(execs)
		slices.Reverse(rev)
		if !reflect.DeepEqual(p.Progress(rev), got) {
			t.Fatal("progress depends on the order of the executions")
		}
	})
}

// propRelocationOf is the relocation that carries out move m: its SKU and the bins its kind fixes (an Assign
// leaves from anywhere, a Vacate goes anywhere).
func propRelocationOf(t *rapid.T, m slotplan.Move) slotplan.Relocation {
	from, to := string(m.From), string(m.To)
	if m.Kind == slotplan.MoveAssign {
		from = "ANYWHERE"
	}
	if m.Kind == slotplan.MoveVacate {
		to = "ANYWHERE"
	}
	rel, err := slotplan.NewRelocation("r1", "SITE-1", string(m.SKU), from, to, 3, propEpoch)
	if err != nil {
		t.Fatal(err)
	}
	return rel
}

// propCheckNoMatch fails unless rel matches no move of p by bins, for the stated reason.
func propCheckNoMatch(t *rapid.T, p *slotplan.SlotPlan, rel slotplan.Relocation, want slotplan.UnmatchedReason, what string) {
	t.Helper()
	if got, why := p.MatchBins(rel); got != -1 || why != want {
		t.Fatalf("%s matched: %d, %q (want %q)", what, got, why, want)
	}
}

// TestMatchRefAndMatchBinsAgreeOnAMoveProp: for an Approved plan, the relocation that carries out a move (its SKU and
// the bins its kind fixes: Relocate both, Assign only the slot it fills, Vacate only the slot it empties) is
// matched to that very move by bins and by ref; a relocation of another site, into or out of other bins, or past
// the last move matches nothing.
func TestMatchRefAndMatchBinsAgreeOnAMoveProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		k := rapid.IntRange(1, 5).Draw(t, "moves")
		p, moves := propExecPlan(t, k)
		i := rapid.IntRange(0, k-1).Draw(t, "i")
		m := moves[i]
		rel := propRelocationOf(t, m)
		if got, why := p.MatchBins(rel); got != i || why != "" {
			t.Fatalf("MatchBins = %d, %q; want move %d (%+v)", got, why, i, m)
		}
		if got, why := p.MatchRef(slotplan.MoveRef{Plan: p.ID(), Seq: i}, rel); got != i || why != "" {
			t.Fatalf("MatchRef = %d, %q; want move %d", got, why, i)
		}
		other := rel
		other.Site = "SITE-2"
		propCheckNoMatch(t, p, other, slotplan.UnmatchedSiteMismatch, "a relocation of another site")
		if m.Kind != slotplan.MoveVacate {
			other = rel
			other.ToBin = "ELSEWHERE"
			propCheckNoMatch(t, p, other, slotplan.UnmatchedNoMatchingMove, "a relocation into the wrong bin")
		}
		if m.Kind != slotplan.MoveAssign {
			other = rel
			other.FromBin = "ELSEWHERE"
			propCheckNoMatch(t, p, other, slotplan.UnmatchedNoMatchingMove, "a relocation out of the wrong bin")
		}
		if got, why := p.MatchRef(slotplan.MoveRef{Plan: p.ID(), Seq: k}, rel); got != -1 || why != slotplan.UnmatchedUnknownMove {
			t.Fatalf("a ref past the last move matched: %d, %q", got, why)
		}
	})
}

// TestNewRelocationRequiresEveryFieldProp: an accepted relocation had non-blank identifiers, quantity >= 1 and an
// instant; the result is in UTC.
func TestNewRelocationRequiresEveryFieldProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		field := rapid.SampledFrom([]string{"r1", "SITE-1", "SKU-1", "A", "B", "", " ", "\t"})
		id, site, sku, from, to := field.Draw(t, "id"), field.Draw(t, "site"), field.Draw(t, "sku"), field.Draw(t, "from"), field.Draw(t, "to")
		qty := rapid.Int64Range(-1, 3).Draw(t, "qty")
		at := rapid.SampledFrom([]time.Time{{}, propEpoch.In(time.FixedZone("z", 3600))}).Draw(t, "at")
		rel, err := slotplan.NewRelocation(id, site, sku, from, to, qty, at)
		ok := qty >= 1 && !at.IsZero()
		for _, f := range []string{id, site, sku, from, to} {
			ok = ok && strings.TrimFunc(f, unicode.IsSpace) != ""
		}
		if (err == nil) != ok {
			t.Fatalf("NewRelocation(%q,%q,%q,%q,%q,%d,%v): err = %v, want accepted = %v", id, site, sku, from, to, qty, at, err, ok)
		}
		if err == nil && (rel.At.Location() != time.UTC || !rel.At.Equal(at)) {
			t.Fatalf("relocation instant %v is not %v in UTC", rel.At, at)
		}
	})
}
