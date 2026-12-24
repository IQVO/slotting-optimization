package usecases_test

import (
	"errors"
	"fmt"
	"reflect"
	"strconv"
	"strings"

	"pgregory.net/rapid"

	"github.com/claudioed/slotting-optimization/internal/application/usecases"
	"github.com/claudioed/slotting-optimization/internal/domain/slotplan"
)

// The relocation side of the service model (ADR 0010): RecordRelocation matches a StockRelocated to a move by its
// move reference, else by SKU and bins on the site's current plan, records it once per relocation id and never
// publishes anything; GetPlan.View derives the progress.

// svcRef is the move reference a fact carries, as the model built it (ok false: no reference).
type svcRef struct {
	ok   bool
	plan slotplan.PlanID
	seq  int
}

func svcReleased(p *svcPlan) bool {
	return p.state == slotplan.StateApproved || p.state == slotplan.StateSuperseded
}

// svcTargets lists the plans with moves, released ones first in the draw (the deep states need them).
func (h *svcHarness) svcTargets(t *rapid.T) []slotplan.PlanID {
	var released, any []slotplan.PlanID
	for _, id := range h.order {
		if p := h.plans[id]; len(p.moves) > 0 {
			any = append(any, id)
			if svcReleased(p) {
				released = append(released, id)
			}
		}
	}
	if len(released) > 0 && rapid.IntRange(0, 3).Draw(t, "released target") > 0 {
		return released
	}
	return any
}

// svcAim fills the SKU and bins of a fact that carries out move seq of plan id, sometimes off by one field.
func (h *svcHarness) svcAim(t *rapid.T, f *usecases.RelocationFact, id slotplan.PlanID, seq int) {
	p := h.plans[id]
	m := p.moves[seq]
	f.SiteCode, f.SKU, f.FromBin, f.ToBin = string(p.site), string(m.SKU), string(m.From), string(m.To)
	if m.Kind == slotplan.MoveAssign {
		f.FromBin = "RESERVE-1"
	}
	if m.Kind == slotplan.MoveVacate {
		f.ToBin = "RESERVE-1"
	}
	switch rapid.IntRange(0, 11).Draw(t, "fault") {
	case 0:
		f.SiteCode = map[string]string{"WH1": "WH2", "WH2": "WH1", "WH9": "WH1"}[f.SiteCode]
	case 1:
		f.SKU = "SKU-9"
	case 2:
		f.FromBin = "ELSEWHERE"
	case 3:
		f.ToBin = "ELSEWHERE"
	}
}

func (h *svcHarness) drawFact(t *rapid.T) (usecases.RelocationFact, svcRef) {
	h.r.nextLine++
	f := usecases.RelocationFact{
		RelocationID: fmt.Sprintf("R-%d", h.r.nextLine), SiteCode: "WH1", SKU: string(rapid.SampledFrom(svcSKUs).Draw(t, "sku")),
		FromBin: "A-01", ToBin: "A-02", Quantity: rapid.Int64Range(1, 5).Draw(t, "qty"),
		Reason:     rapid.SampledFrom([]string{"SLOTTING", "SLOTTING", "SLOTTING", " SLOTTING ", "MANUAL"}).Draw(t, "reason"),
		OccurredAt: h.r.clock.now,
	}
	if len(h.execs) > 0 && rapid.IntRange(0, 5).Draw(t, "reuse relocation id") == 0 {
		for id := range h.execs {
			f.RelocationID = id
			break
		}
	}
	if rapid.IntRange(0, 11).Draw(t, "invalid") == 0 {
		f.Quantity = 0
	}
	targets := h.svcTargets(t)
	id, seq := slotplan.PlanID(""), -1
	if len(targets) > 0 && rapid.IntRange(0, 4).Draw(t, "aim") > 0 {
		id = rapid.SampledFrom(targets).Draw(t, "target plan")
		seq = rapid.IntRange(0, len(h.plans[id].moves)-1).Draw(t, "target move")
		h.svcAim(t, &f, id, seq)
	}
	return f, h.svcSourceRef(t, &f, id, seq)
}

// svcSourceRef draws the fact's source_ref: the move reference of the target (sometimes another position), one of
// an unknown plan, a task id or nothing.
func (h *svcHarness) svcSourceRef(t *rapid.T, f *usecases.RelocationFact, id slotplan.PlanID, seq int) svcRef {
	ref := svcRef{}
	switch k := rapid.IntRange(0, 5).Draw(t, "source ref"); {
	case k <= 2 && id != "":
		ref = svcRef{ok: true, plan: id, seq: seq}
		if rapid.IntRange(0, 4).Draw(t, "other position") == 0 {
			ref.seq = rapid.IntRange(0, len(h.plans[id].moves)+1).Draw(t, "seq")
		}
	case k == 3:
		ref = svcRef{ok: true, plan: "plan-ghost", seq: 0}
	case k == 4:
		f.SourceRef = "TASK-7"
	}
	if ref.ok {
		f.SourceRef = string(ref.plan) + ":" + strconv.Itoa(ref.seq)
		if rapid.Bool().Draw(t, "padded ref") {
			f.SourceRef = " " + f.SourceRef + " "
		}
	}
	return ref
}

// matchModel predicts the plan and move a SLOTTING relocation executes, or why none.
func (h *svcHarness) matchModel(f usecases.RelocationFact, ref svcRef) (slotplan.PlanID, int, slotplan.UnmatchedReason) {
	if ref.ok {
		p, known := h.plans[ref.plan]
		switch {
		case !known:
			return "", -1, slotplan.UnmatchedUnknownPlan
		case !svcReleased(p):
			return ref.plan, -1, slotplan.UnmatchedPlanNotApproved
		case string(p.site) != f.SiteCode:
			return ref.plan, -1, slotplan.UnmatchedSiteMismatch
		case ref.seq >= len(p.moves):
			return ref.plan, -1, slotplan.UnmatchedUnknownMove
		case string(p.moves[ref.seq].SKU) != f.SKU:
			return ref.plan, -1, slotplan.UnmatchedSKUMismatch
		}
		return ref.plan, ref.seq, ""
	}
	cur, ok := h.current[slotplan.SiteID(f.SiteCode)]
	if !ok {
		return "", -1, slotplan.UnmatchedNoCurrentPlan
	}
	for i, m := range h.plans[cur].moves {
		if string(m.SKU) == f.SKU && svcBinsAgree(m, f) {
			return cur, i, ""
		}
	}
	return cur, -1, slotplan.UnmatchedNoMatchingMove
}

// svcBinsAgree: Relocate fixes both bins, Assign only the slot it fills, Vacate only the slot it empties.
func svcBinsAgree(m slotplan.Move, f usecases.RelocationFact) bool {
	switch m.Kind {
	case slotplan.MoveAssign:
		return f.ToBin == string(m.To)
	case slotplan.MoveVacate:
		return f.FromBin == string(m.From)
	default:
		return f.FromBin == string(m.From) && f.ToBin == string(m.To)
	}
}

func (h *svcHarness) predictReloc(eventID string, f usecases.RelocationFact, ref svcRef) (usecases.RelocationResult, string, error) {
	if f.Quantity < 1 {
		return usecases.RelocationResult{}, "invalid", usecases.ErrInvalidEvent
	}
	if h.claimed[eventID] {
		return usecases.RelocationResult{Outcome: usecases.OutcomeDuplicate, MoveSeq: -1}, "duplicate-event", nil
	}
	if strings.TrimSpace(f.Reason) != usecases.SlottingReason {
		return usecases.RelocationResult{Outcome: usecases.OutcomeUnmatched, MoveSeq: -1, Unmatched: slotplan.UnmatchedNotSlotting},
			string(slotplan.UnmatchedNotSlotting), nil
	}
	plan, seq, why := h.matchModel(f, ref)
	res := usecases.RelocationResult{Outcome: usecases.OutcomeUnmatched, Plan: plan, MoveSeq: -1, Unmatched: why}
	switch {
	case why != "":
		return res, string(why), nil
	case h.execs[f.RelocationID] != (svcExec{}):
		res.Outcome = usecases.OutcomeDuplicate
		return res, "duplicate-relocation", nil
	}
	res.Outcome, res.MoveSeq = usecases.OutcomeApplied, seq
	if ref.ok {
		return res, "applied:ref", nil
	}
	return res, "applied:bins", nil
}

func (h *svcHarness) send(t *rapid.T, eventID string, f usecases.RelocationFact, ref svcRef) string {
	want, label, wantErr := h.predictReloc(eventID, f, ref)
	got, err := h.r.relocate.Handle(h.r.ctx, eventID, f)
	switch {
	case wantErr != nil && !errors.Is(err, wantErr):
		t.Fatalf("RecordRelocation(%+v): err = %v, want %v", f, err, wantErr)
	case wantErr == nil && err != nil:
		t.Fatalf("RecordRelocation(%+v): %v", f, err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("RecordRelocation(%s, %+v) = %+v, model %+v", eventID, f, got, want)
	}
	if wantErr != nil {
		return label
	}
	h.claimed[eventID] = true
	if want.Outcome == usecases.OutcomeApplied {
		h.execs[f.RelocationID] = svcExec{plan: want.Plan, seq: want.MoveSeq, qty: f.Quantity}
	}
	return label
}

func (h *svcHarness) relocation(t *rapid.T) {
	h.tick(t)
	h.r.nextEvent++
	eventID := fmt.Sprintf("evt-%d", h.r.nextEvent)
	f, ref := h.drawFact(t)
	label := h.send(t, eventID, f, ref)
	h.outcome("reloc:" + label)
	if f.Quantity >= 1 {
		h.last = &svcCall{eventID: eventID, fact: f}
	}
}

// redeliver re-sends the previous relocation under the same CloudEvents id: a duplicate that records nothing.
func (h *svcHarness) redeliver(t *rapid.T) {
	if h.last == nil {
		t.Skip("nothing delivered yet")
	}
	if label := h.send(t, h.last.eventID, h.last.fact, svcRef{}); label != "duplicate-event" {
		t.Fatalf("a redelivery was %s, want a duplicate", label)
	}
	h.outcome("redeliver")
}

// viewPlan: the plan with its execution progress, from the executions the model recorded against it.
func (h *svcHarness) viewPlan(t *rapid.T) {
	id := h.svcPlanArg(t)
	_, label, want := h.predictDecision(id)
	if errors.Is(want, slotplan.ErrNotDraft) {
		want = nil
	}
	v, err := h.r.view.View(h.r.ctx, id)
	if want != nil {
		if !errors.Is(err, want) {
			t.Fatalf("View(%q): err = %v, want %v (%s)", id, err, want, label)
		}
		return
	}
	if err != nil {
		t.Fatalf("View(%q): %v", id, err)
	}
	p := h.plans[slotplan.PlanID(id)]
	if v.Plan.State() != p.state || v.Plan.Version() != p.version || v.Execution == nil {
		t.Fatalf("View(%q) = %s v%d (progress %v), model %s v%d", id, v.Plan.State(), v.Plan.Version(), v.Execution, p.state, p.version)
	}
	h.checkProgress(t, slotplan.PlanID(id), p, v.Execution)
}

func (h *svcHarness) checkProgress(t *rapid.T, id slotplan.PlanID, p *svcPlan, got *slotplan.ExecutionProgress) {
	qty := map[int]int64{}
	for _, e := range h.execs {
		if e.plan == id {
			qty[e.seq] += e.qty
		}
	}
	if got.MovesTotal != len(p.moves) || got.MovesExecuted != len(qty) {
		t.Fatalf("progress of %s = %+v, model %d moves, %d executed", id, got, len(p.moves), len(qty))
	}
	for i, m := range got.Moves {
		if m.ExecutedQuantity != qty[i] || m.Executed != (qty[i] > 0) {
			t.Fatalf("progress of %s move %d = %+v, model qty %d", id, i, m, qty[i])
		}
	}
	if len(qty) > 0 {
		h.outcome("view:progress")
	}
}
