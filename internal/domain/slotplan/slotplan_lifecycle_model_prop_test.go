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

// The identity of every plan the lifecycle model generates, written as literals: the model never reads its
// expectations back from the aggregate.
const (
	lcPlanID slotplan.PlanID = "plan-prop-1"
	lcSite   slotplan.SiteID = "SITE-1"
)

// lcZones are the zones the caller's clock may report in; the plan stores every instant in UTC.
var lcZones = []*time.Location{time.UTC, time.FixedZone("BRT", -3*3600), time.FixedZone("CET", 3600)}

func lcWindow() slotplan.Window {
	return slotplan.Window{From: propEpoch.Add(-28 * 24 * time.Hour), To: propEpoch}
}

// lcProposal is a proposal as the caller hands it to Generate (in any order) and as the model expects the plan
// to keep it: sorted by SKU, with the zero pick unit spelled EACH.
type lcProposal struct {
	in     slotplan.NewPlan
	wantAs []slotplan.Assignment
	wantMs []slotplan.Move
	wantUs []slotplan.Unassigned
}

// lcDrawProposal draws a CONSISTENT proposal over SKU-A..SKU-F (so creation order IS SKU order): per SKU an
// assignment with an Assign or Relocate move, a Vacate plus an unassigned entry, or an unchanged assignment.
// The caller's lists are then shuffled, the window handed over in another zone.
func lcDrawProposal(t *rapid.T) lcProposal {
	n := rapid.IntRange(0, 6).Draw(t, "skus")
	var pr lcProposal
	for i := 0; i < n; i++ {
		sku := slotplan.SKU("SKU-" + string(rune('A'+i)))
		slot := slotplan.SlotCode("SLOT-" + string(rune('A'+i)))
		old := "OLD-" + slot
		fate := rapid.IntRange(0, 3).Draw(t, "fate")
		if fate != 2 {
			a := lcAssignment(t, sku, slot)
			pr.in.Assignments = append(pr.in.Assignments, a)
			if a.PickUnit == "" {
				a.PickUnit = slotplan.PickEach
			}
			pr.wantAs = append(pr.wantAs, a)
		}
		var m *slotplan.Move
		switch fate {
		case 0:
			m = &slotplan.Move{SKU: sku, To: slot, Kind: slotplan.MoveAssign}
		case 1:
			m = &slotplan.Move{SKU: sku, From: old, To: slot, Kind: slotplan.MoveRelocate}
		case 2:
			m = &slotplan.Move{SKU: sku, From: old, Kind: slotplan.MoveVacate}
			u := slotplan.Unassigned{SKU: sku, Reason: rapid.SampledFrom([]slotplan.UnassignedReason{
				slotplan.ReasonNoEligibleSlot, slotplan.ReasonNoPhysicalProfile, slotplan.ReasonNoCapacityFit,
			}).Draw(t, "reason")}
			pr.in.Unassigned = append(pr.in.Unassigned, u)
			pr.wantUs = append(pr.wantUs, u)
		}
		if m != nil {
			pr.in.Moves = append(pr.in.Moves, *m)
			pr.wantMs = append(pr.wantMs, *m)
		}
	}
	pr.in.Assignments = rapid.Permutation(pr.in.Assignments).Draw(t, "assignment order")
	pr.in.Moves = rapid.Permutation(pr.in.Moves).Draw(t, "move order")
	pr.in.Unassigned = rapid.Permutation(pr.in.Unassigned).Draw(t, "unassigned order")
	zone := rapid.SampledFrom(lcZones).Draw(t, "window zone")
	w := lcWindow()
	pr.in.ID, pr.in.Site, pr.in.Policy = lcPlanID, lcSite, slotplan.PolicyABCVelocityV1
	pr.in.Window = slotplan.Window{From: w.From.In(zone), To: w.To.In(zone)}
	return pr
}

func lcAssignment(t *rapid.T, sku slotplan.SKU, slot slotplan.SlotCode) slotplan.Assignment {
	a := slotplan.Assignment{
		SKU: sku, Slot: slot,
		Class: rapid.SampledFrom([]slotplan.ABCClass{slotplan.ClassA, slotplan.ClassB, slotplan.ClassC}).Draw(t, "class"),
		Picks: rapid.Int64Range(1, 500).Draw(t, "picks"), Units: rapid.Int64Range(0, 5000).Draw(t, "units"),
	}
	switch rapid.IntRange(0, 2).Draw(t, "pick unit") {
	case 0:
		a.PickUnit, a.CasesCapacity = slotplan.PickCase, rapid.Int64Range(1, 40).Draw(t, "cap")
	case 1:
		a.PickUnit = slotplan.PickEach
	}
	return a
}

// lcModel is what the model knows of the plan's decision: the documented lifecycle only. A Draft plan can be
// approved or rejected, only an Approved plan can be superseded, every accepted command moves the version by one
// and stamps its instant (in UTC), a refused command changes nothing, Rejected and Superseded are final.
type lcModel struct {
	state                                slotplan.State
	version                              int64
	approvedAt, rejectedAt, supersededAt time.Time
	reason                               string
	supersedes                           slotplan.PlanID
}

type lcHarness struct {
	p   *slotplan.SlotPlan
	pr  lcProposal
	m   lcModel
	now time.Time
	cov *modelCoverage
}

// lcEq compares two lists, an empty list and a nil one being the same list.
func lcEq[T any](a, b []T) bool {
	if len(a) == 0 && len(b) == 0 {
		return true
	}
	return reflect.DeepEqual(a, b)
}

// lcSameSnapshot compares two snapshots field by field (lists via lcEq).
func lcSameSnapshot(a, b slotplan.Snapshot) bool {
	as, ams, aus := a.Assignments, a.Moves, a.Unassigned
	bs, bms, bus := b.Assignments, b.Moves, b.Unassigned
	a.Assignments, a.Moves, a.Unassigned, b.Assignments, b.Moves, b.Unassigned = nil, nil, nil, nil, nil, nil
	return reflect.DeepEqual(a, b) && lcEq(as, bs) && lcEq(ams, bms) && lcEq(aus, bus)
}

// expected is the snapshot the model predicts.
func (h *lcHarness) expected() slotplan.Snapshot {
	return slotplan.Snapshot{
		ID: lcPlanID, Site: lcSite, Window: lcWindow(), Policy: slotplan.PolicyABCVelocityV1, State: h.m.state,
		Assignments: h.pr.wantAs, Moves: h.pr.wantMs, Unassigned: h.pr.wantUs, GeneratedAt: propEpoch,
		ApprovedAt: h.m.approvedAt, RejectedAt: h.m.rejectedAt, SupersededAt: h.m.supersededAt,
		RejectReason: h.m.reason, SupersedesPlanID: h.m.supersedes, Version: h.m.version,
	}
}

func (h *lcHarness) header(at time.Time) slotplan.Header {
	return slotplan.Header{Plan: lcPlanID, Site: lcSite, Version: h.m.version, At: at.UTC()}
}

// tick advances the caller's clock and reports it in a drawn zone.
func (h *lcHarness) tick(t *rapid.T) time.Time {
	h.now = h.now.Add(time.Duration(rapid.IntRange(0, 90).Draw(t, "minutes")) * time.Minute)
	return h.now.In(rapid.SampledFrom(lcZones).Draw(t, "zone"))
}

func (h *lcHarness) outcome(label string) {
	if h.cov != nil {
		h.cov.states[label]++
	}
}

// settle compares a command's error with the model's prediction (want nil = accepted). A refusal must leave the
// plan exactly as it was and raise no event. It reports whether the command was accepted.
func (h *lcHarness) settle(t *rapid.T, name, label string, err, want error, events int, before slotplan.Snapshot) bool {
	t.Helper()
	switch {
	case want != nil && !errors.Is(err, want):
		t.Fatalf("%s: err = %v, want %v", name, err, want)
	case want == nil && err != nil:
		t.Fatalf("%s: refused with %v, the model accepts it", name, err)
	case want == nil:
		h.outcome("ok:" + name)
		return true
	}
	if events != 0 {
		t.Fatalf("a refused %s raised %d events", name, events)
	}
	if after := h.p.Snapshot(); !lcSameSnapshot(after, before) {
		t.Fatalf("%s was refused (%v) but changed the plan:\nbefore %+v\nafter  %+v", name, err, before, after)
	}
	h.outcome("refused:" + name + ":" + label)
	return false
}

// lcSupersedesArg draws the supersedes argument of Approve: usually empty or a valid other plan id, sometimes the
// plan's own id or something that is no plan id at all.
func lcSupersedesArg(t *rapid.T) slotplan.PlanID {
	return rapid.SampledFrom([]slotplan.PlanID{
		"", "", "plan-prev-1", "plan-prev-2", lcPlanID, "prev", "plan-", "plan-has space", "plan-a/b",
	}).Draw(t, "supersedes")
}

// lcValidSupersedes lists the arguments the model knows to be another plan's valid id.
var lcValidSupersedes = map[slotplan.PlanID]bool{"": true, "plan-prev-1": true, "plan-prev-2": true}

func (h *lcHarness) predictApprove(sup slotplan.PlanID) (string, error) {
	if h.m.state != slotplan.StateDraft {
		return "not-draft", slotplan.ErrNotDraft
	}
	if !lcValidSupersedes[sup] {
		return "supersedes", slotplan.ErrInvalidSupersedes
	}
	return "", nil
}

func (h *lcHarness) approve(t *rapid.T) {
	at := h.tick(t)
	sup := lcSupersedesArg(t)
	label, want := h.predictApprove(sup)
	before := h.p.Snapshot()
	events, err := h.p.Approve(sup, at)
	if !h.settle(t, "approve", label, err, want, len(events), before) {
		return
	}
	h.m.state, h.m.approvedAt, h.m.supersedes = slotplan.StateApproved, at.UTC(), sup
	h.m.version++
	if len(events) != 1 {
		t.Fatalf("Approve raised %d events, want 1", len(events))
	}
	ev, ok := events[0].(slotplan.SlotPlanApproved)
	if !ok || ev.Header != h.header(at) || ev.SupersedesPlanID != sup || !lcEq(ev.Assignments, h.pr.wantAs) || !lcEq(ev.Moves, h.pr.wantMs) {
		t.Fatalf("Approve raised %+v, want the full map and moves under %+v", events[0], h.header(at))
	}
}

// lcReasonArg draws a reject reason around the 500-rune limit, with surrounding blanks the aggregate trims.
func lcReasonArg(t *rapid.T) string {
	pad := rapid.SampledFrom([]string{"", " ", "\t\n ", "  "}).Draw(t, "pad")
	n := rapid.SampledFrom([]int{0, 1, 17, 499, 500, 501, 502}).Draw(t, "len")
	body := strings.Repeat("é", n)
	if n > 0 && rapid.Bool().Draw(t, "inner blank") {
		body = "x" + body[len("é"):]
	}
	return pad + body + pad
}

func (h *lcHarness) predictReject(trimmed string) (string, error) {
	if h.m.state != slotplan.StateDraft {
		return "not-draft", slotplan.ErrNotDraft
	}
	if utf8.RuneCountInString(trimmed) > 500 {
		return "too-long", slotplan.ErrRejectReasonTooLong
	}
	return "", nil
}

func (h *lcHarness) reject(t *rapid.T) {
	at := h.tick(t)
	reason := lcReasonArg(t)
	trimmed := strings.TrimSpace(reason)
	label, want := h.predictReject(trimmed)
	before := h.p.Snapshot()
	events, err := h.p.Reject(reason, at)
	if !h.settle(t, "reject", label, err, want, len(events), before) {
		return
	}
	h.m.state, h.m.rejectedAt, h.m.reason = slotplan.StateRejected, at.UTC(), trimmed
	h.m.version++
	wantEv := []slotplan.Event{slotplan.SlotPlanRejected{Header: h.header(at), Reason: trimmed}}
	if !reflect.DeepEqual(events, wantEv) {
		t.Fatalf("Reject raised %+v, want %+v", events, wantEv)
	}
}

func (h *lcHarness) supersede(t *rapid.T) {
	at := h.tick(t)
	var want error
	if h.m.state != slotplan.StateApproved {
		want = slotplan.ErrNotApproved
	}
	before := h.p.Snapshot()
	err := h.p.Supersede(at)
	if !h.settle(t, "supersede", "not-approved", err, want, 0, before) {
		return
	}
	h.m.state, h.m.supersededAt = slotplan.StateSuperseded, at.UTC()
	h.m.version++
}

// restore: a plan read back from its persisted form is the same plan, whatever zone the store hands the instants
// back in; the run continues on the restored one, so persistence must not change behaviour.
func (h *lcHarness) restore(t *rapid.T) {
	snap := h.p.Snapshot()
	zone := rapid.SampledFrom(lcZones).Draw(t, "store zone")
	stored := snap
	stored.Window = slotplan.Window{From: snap.Window.From.In(zone), To: snap.Window.To.In(zone)}
	for _, at := range []*time.Time{&stored.GeneratedAt, &stored.ApprovedAt, &stored.RejectedAt, &stored.SupersededAt} {
		if !at.IsZero() {
			*at = at.In(zone)
		}
	}
	back, err := slotplan.Restore(stored)
	if err != nil {
		t.Fatalf("Restore(Snapshot()) of a live plan: %v", err)
	}
	if got := back.Snapshot(); !lcSameSnapshot(got, snap) {
		t.Fatalf("Restore(Snapshot()) differs:\nwant %+v\ngot  %+v", snap, got)
	}
	h.p = back
}

func (h *lcHarness) check(t *rapid.T) {
	want := h.expected()
	if got := h.p.Snapshot(); !lcSameSnapshot(got, want) {
		t.Fatalf("plan differs from the model:\ngot  %+v\nwant %+v", got, want)
	}
	if h.p.ID() != lcPlanID || h.p.Site() != lcSite || h.p.State() != h.m.state || h.p.Version() != h.m.version {
		t.Fatalf("getters %s %s %s v%d, model %s v%d", h.p.ID(), h.p.Site(), h.p.State(), h.p.Version(), h.m.state, h.m.version)
	}
	back, err := slotplan.Restore(want)
	if err != nil {
		t.Fatalf("the model's state is one Restore refuses: %v", err)
	}
	if got := back.Snapshot(); !lcSameSnapshot(got, want) {
		t.Fatalf("Restore(model) = %+v", got)
	}
}

func (h *lcHarness) states() []string { return []string{string(h.m.state)} }

func lcRun(t *testing.T, cov *modelCoverage) {
	rapid.Check(t, func(t *rapid.T) {
		pr := lcDrawProposal(t)
		zone := rapid.SampledFrom(lcZones).Draw(t, "generated zone")
		p, events, err := slotplan.Generate(pr.in, propEpoch.In(zone))
		if err != nil {
			t.Fatalf("Generate of a consistent proposal: %v", err)
		}
		h := &lcHarness{p: p, pr: pr, m: lcModel{state: slotplan.StateDraft, version: 1}, now: propEpoch, cov: cov}
		wantEv := []slotplan.Event{slotplan.SlotPlanGenerated{
			Header: h.header(propEpoch), Window: lcWindow(), Policy: slotplan.PolicyABCVelocityV1,
			AssignmentCount: len(pr.wantAs), MoveCount: len(pr.wantMs), UnassignedCount: len(pr.wantUs),
		}}
		if !reflect.DeepEqual(events, wantEv) {
			t.Fatalf("Generate raised %+v, want %+v", events, wantEv)
		}
		h.check(t)
		cov.repeat(t, map[string]func(*rapid.T){
			"approve":   h.approve,
			"reject":    h.reject,
			"supersede": h.supersede,
			"restore":   h.restore,
			"matchRef":  h.matchRef,
			"matchBins": h.matchBins,
			"progress":  h.progress,
		}, h.check, h.states)
	})
}

// TestSlotPlanLifecycleModelProp drives one SlotPlan through arbitrary command sequences, legal and illegal,
// against the lifecycle model: every return value, error, event and the persisted form are predicted.
func TestSlotPlanLifecycleModelProp(t *testing.T) { lcRun(t, nil) }

// TestSlotPlanLifecycleModelPropCoverage: the generator reaches every state, every accepted and refused command
// and every match outcome (at rapid's default 100 checks, as gremlins runs it).
func TestSlotPlanLifecycleModelPropCoverage(t *testing.T) {
	cov := newModelCoverage()
	lcRun(t, cov)
	cov.require(t,
		string(slotplan.StateApproved), string(slotplan.StateRejected), string(slotplan.StateSuperseded),
		"ok:approve", "ok:reject", "ok:supersede",
		"refused:approve:not-draft", "refused:approve:supersedes", "refused:reject:not-draft", "refused:reject:too-long",
		"refused:supersede:not-approved",
		"ref:"+string(slotplan.UnmatchedPlanNotApproved), "ref:"+string(slotplan.UnmatchedSiteMismatch),
		"ref:"+string(slotplan.UnmatchedUnknownMove), "ref:"+string(slotplan.UnmatchedSKUMismatch), "ref:matched",
		"bins:"+string(slotplan.UnmatchedPlanNotApproved), "bins:"+string(slotplan.UnmatchedSiteMismatch),
		"bins:"+string(slotplan.UnmatchedNoMatchingMove), "bins:matched",
	)
}
