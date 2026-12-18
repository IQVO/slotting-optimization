package slotplan_test

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"pgregory.net/rapid"

	"github.com/claudioed/slotting-optimization/internal/domain/slotplan"
)

var propEpoch = time.Date(2026, 10, 1, 8, 0, 0, 0, time.UTC)

// propDrawProposal draws a CONSISTENT proposal: distinct SKUs and slots, an assignment per assigned SKU, one
// move per SKU whose previous slot differs from the new one, a Vacate for SKUs that lost their slot, and an
// unassigned entry for the rest.
func propDrawProposal(t *rapid.T) slotplan.NewPlan {
	n := rapid.IntRange(0, 6).Draw(t, "skus")
	var as []slotplan.Assignment
	var ms []slotplan.Move
	var us []slotplan.Unassigned
	for i := 0; i < n; i++ {
		sku := slotplan.SKU("SKU-" + string(rune('A'+i)))
		slot := slotplan.SlotCode("SLOT-" + string(rune('A'+i)))
		switch rapid.IntRange(0, 3).Draw(t, "fate") {
		case 0: // assigned, new
			as = append(as, propAssignment(t, sku, slot))
			ms = append(ms, slotplan.Move{SKU: sku, To: slot, Kind: slotplan.MoveAssign})
		case 1: // assigned, moved from elsewhere
			as = append(as, propAssignment(t, sku, slot))
			ms = append(ms, slotplan.Move{SKU: sku, From: "OLD-" + slot, To: slot, Kind: slotplan.MoveRelocate})
		case 2: // lost its slot
			ms = append(ms, slotplan.Move{SKU: sku, From: "OLD-" + slot, Kind: slotplan.MoveVacate})
			us = append(us, slotplan.Unassigned{SKU: sku, Reason: rapid.SampledFrom([]slotplan.UnassignedReason{
				slotplan.ReasonNoEligibleSlot, slotplan.ReasonNoPhysicalProfile, slotplan.ReasonNoCapacityFit,
			}).Draw(t, "reason")})
		default: // assigned, unchanged: no move
			as = append(as, propAssignment(t, sku, slot))
		}
	}
	w, err := slotplan.NewWindow(propEpoch.Add(-28*24*time.Hour), propEpoch)
	if err != nil {
		t.Fatal(err)
	}
	return slotplan.NewPlan{
		ID: "plan-prop-1", Site: "SITE-1", Window: w, Policy: slotplan.PolicyABCVelocityV1,
		Assignments: as, Moves: ms, Unassigned: us,
	}
}

func propAssignment(t *rapid.T, sku slotplan.SKU, slot slotplan.SlotCode) slotplan.Assignment {
	a := slotplan.Assignment{
		SKU: sku, Slot: slot,
		Class: rapid.SampledFrom([]slotplan.ABCClass{slotplan.ClassA, slotplan.ClassB, slotplan.ClassC}).Draw(t, "class"),
		Picks: rapid.Int64Range(1, 500).Draw(t, "picks"), Units: rapid.Int64Range(0, 5000).Draw(t, "units"),
	}
	if rapid.Bool().Draw(t, "case") {
		a.PickUnit, a.CasesCapacity = slotplan.PickCase, rapid.Int64Range(1, 40).Draw(t, "cap")
	}
	return a
}

// propPlanHarness is the oracle of one SlotPlan. It knows only the documented lifecycle: a Draft plan can be
// approved or rejected, only an Approved plan can be superseded, every accepted command moves the version by
// one and stamps its instant, a refused command changes nothing, and a Rejected or Superseded plan is final.
type propPlanHarness struct {
	p       *slotplan.SlotPlan
	initial slotplan.Snapshot
	state   slotplan.State
	version int64
	now     time.Time
	// decision stamps the model expects
	approvedAt, rejectedAt, supersededAt time.Time
	reason                               string
	supersedes                           slotplan.PlanID
}

func (h *propPlanHarness) tick(t *rapid.T) {
	h.now = h.now.Add(time.Duration(rapid.IntRange(0, 90).Draw(t, "minutes")) * time.Minute)
}

func (h *propPlanHarness) refused(t *rapid.T, what string, err error, before slotplan.Snapshot, want error) {
	t.Helper()
	if !errors.Is(err, want) {
		t.Fatalf("%s: err = %v, want %v", what, err, want)
	}
	if after := h.p.Snapshot(); !reflect.DeepEqual(after, before) {
		t.Fatalf("%s was refused (%v) but changed the plan:\nbefore %+v\nafter  %+v", what, err, before, after)
	}
}

// propSupersedesArg draws the supersedes argument of Approve: usually empty or a valid other plan id, sometimes
// the plan's own id or something that is no plan id at all.
func propSupersedesArg(t *rapid.T) slotplan.PlanID {
	return rapid.SampledFrom([]slotplan.PlanID{
		"", "", "plan-prev-1", "plan-prev-2", "plan-prop-1", "prev", "plan-", "plan-has space", "plan-a/b",
	}).Draw(t, "supersedes")
}

func propSupersedesOK(s, self slotplan.PlanID) bool {
	if s == "" {
		return true
	}
	return s != self && strings.HasPrefix(string(s), "plan-") && !strings.ContainsAny(string(s), " /") && len(s) > len("plan-")
}

func (h *propPlanHarness) approve(t *rapid.T) {
	h.tick(t)
	sup := propSupersedesArg(t)
	before := h.p.Snapshot()
	events, err := h.p.Approve(sup, h.now)
	switch {
	case h.state != slotplan.StateDraft:
		h.refused(t, "Approve", err, before, slotplan.ErrNotDraft)
	case !propSupersedesOK(sup, h.initial.ID):
		h.refused(t, "Approve", err, before, slotplan.ErrInvalidSupersedes)
	default:
		if err != nil {
			t.Fatalf("Approve(%q) of a Draft plan: %v", sup, err)
		}
		h.state, h.approvedAt, h.supersedes = slotplan.StateApproved, h.now, sup
		h.version++
		h.checkApprovedEvent(t, events, sup)
	}
	if err != nil && len(events) != 0 {
		t.Fatalf("a refused Approve raised %d events", len(events))
	}
}

// checkApprovedEvent: one SlotPlanApproved at the new version, carrying the full assignment map and the moves.
func (h *propPlanHarness) checkApprovedEvent(t *rapid.T, events []slotplan.Event, sup slotplan.PlanID) {
	t.Helper()
	if len(events) != 1 {
		t.Fatalf("Approve raised %d events, want 1", len(events))
	}
	ev, ok := events[0].(slotplan.SlotPlanApproved)
	snap := h.p.Snapshot()
	if !ok || ev.PlanVersion() != h.version || !ev.OccurredAt().Equal(h.now) || ev.SupersedesPlanID != sup ||
		ev.PlanID() != h.initial.ID || ev.SiteID() != h.initial.Site ||
		!reflect.DeepEqual(ev.Assignments, snap.Assignments) || !reflect.DeepEqual(ev.Moves, snap.Moves) {
		t.Fatalf("Approve raised %+v, want the full map and moves at version %d", events[0], h.version)
	}
}

// propReasonArg draws a reject reason around the 500-rune limit, with surrounding blanks the aggregate trims.
func propReasonArg(t *rapid.T) string {
	pad := rapid.SampledFrom([]string{"", " ", "\t\n ", "  "}).Draw(t, "pad")
	n := rapid.SampledFrom([]int{0, 1, 17, 499, 500, 501, 502}).Draw(t, "len")
	body := strings.Repeat("é", n)
	if n > 0 && rapid.Bool().Draw(t, "inner blank") {
		body = "x" + body[len("é"):]
	}
	return pad + body + pad
}

func (h *propPlanHarness) reject(t *rapid.T) {
	h.tick(t)
	reason := propReasonArg(t)
	trimmed := strings.TrimSpace(reason)
	before := h.p.Snapshot()
	events, err := h.p.Reject(reason, h.now)
	switch {
	case h.state != slotplan.StateDraft:
		h.refused(t, "Reject", err, before, slotplan.ErrNotDraft)
	case utf8.RuneCountInString(trimmed) > 500:
		h.refused(t, "Reject", err, before, slotplan.ErrRejectReasonTooLong)
	default:
		if err != nil {
			t.Fatalf("Reject(%d runes) of a Draft plan: %v", utf8.RuneCountInString(reason), err)
		}
		h.state, h.rejectedAt, h.reason = slotplan.StateRejected, h.now, trimmed
		h.version++
		ev, ok := events[0].(slotplan.SlotPlanRejected)
		if len(events) != 1 || !ok || ev.Reason != trimmed || ev.PlanVersion() != h.version || !ev.OccurredAt().Equal(h.now) {
			t.Fatalf("Reject raised %+v, want one SlotPlanRejected(%q) at version %d", events, trimmed, h.version)
		}
	}
}

func (h *propPlanHarness) supersede(t *rapid.T) {
	h.tick(t)
	before := h.p.Snapshot()
	err := h.p.Supersede(h.now)
	if h.state != slotplan.StateApproved {
		h.refused(t, "Supersede", err, before, slotplan.ErrNotApproved)
		return
	}
	if err != nil {
		t.Fatalf("Supersede of an Approved plan: %v", err)
	}
	h.state, h.supersededAt = slotplan.StateSuperseded, h.now
	h.version++
}

// restore: a plan read back from its persisted form is the same plan.
func (h *propPlanHarness) restore(t *rapid.T) {
	snap := h.p.Snapshot()
	back, err := slotplan.Restore(snap)
	if err != nil {
		t.Fatalf("Restore(Snapshot()) of a live plan: %v", err)
	}
	if got := back.Snapshot(); !reflect.DeepEqual(got, snap) {
		t.Fatalf("Restore(Snapshot()) differs:\nwant %+v\ngot  %+v", snap, got)
	}
	// Continue on the restored plan: persistence must not change behavior.
	h.p = back
}

func (h *propPlanHarness) check(t *rapid.T) {
	s := h.p.Snapshot()
	if s.State != h.state || h.p.State() != h.state || s.Version != h.version || h.p.Version() != h.version {
		t.Fatalf("plan is %s v%d, model says %s v%d", s.State, s.Version, h.state, h.version)
	}
	if !s.ApprovedAt.Equal(h.approvedAt) || !s.RejectedAt.Equal(h.rejectedAt) || !s.SupersededAt.Equal(h.supersededAt) ||
		s.RejectReason != h.reason || s.SupersedesPlanID != h.supersedes {
		t.Fatalf("decision stamps differ from the model: %+v", s)
	}
	h.checkProposalUnchanged(t, s)
	if _, err := slotplan.Restore(s); err != nil {
		t.Fatalf("a live plan no longer satisfies Restore's invariants: %v", err)
	}
}

// checkProposalUnchanged: the proposal itself never changes after generation.
func (h *propPlanHarness) checkProposalUnchanged(t *rapid.T, s slotplan.Snapshot) {
	t.Helper()
	in := h.initial
	if s.ID != in.ID || s.Site != in.Site || s.Window != in.Window || s.Policy != in.Policy || !s.GeneratedAt.Equal(in.GeneratedAt) {
		t.Fatalf("the identity of the plan changed after generation: %+v vs %+v", s, in)
	}
	if !reflect.DeepEqual(s.Assignments, in.Assignments) || !reflect.DeepEqual(s.Moves, in.Moves) || !reflect.DeepEqual(s.Unassigned, in.Unassigned) {
		t.Fatalf("the proposal changed after generation: %+v vs %+v", s, in)
	}
}

// TestSlotPlanLifecycleModelProp drives one SlotPlan through arbitrary command sequences against the lifecycle
// oracle above.
func TestSlotPlanLifecycleModelProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		in := propDrawProposal(t)
		p, events, err := slotplan.Generate(in, propEpoch)
		if err != nil {
			t.Fatalf("Generate of a consistent proposal: %v", err)
		}
		if len(events) != 1 || events[0].EventName() != "SlotPlanGenerated" || events[0].PlanVersion() != 1 {
			t.Fatalf("Generate raised %+v, want one SlotPlanGenerated at version 1", events)
		}
		h := &propPlanHarness{p: p, initial: p.Snapshot(), state: slotplan.StateDraft, version: 1, now: propEpoch}
		h.check(t)
		t.Repeat(map[string]func(*rapid.T){
			"approve":   h.approve,
			"reject":    h.reject,
			"supersede": h.supersede,
			"restore":   h.restore,
			"":          h.check,
		})
	})
}
