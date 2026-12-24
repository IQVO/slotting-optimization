package slotplan_test

import (
	"reflect"
	"time"

	"pgregory.net/rapid"

	"github.com/claudioed/slotting-optimization/internal/domain/slotplan"
)

// The observe actions of the lifecycle model: matching a relocation to a move and deriving execution progress.
// Both read the plan; neither may change it (check runs after them).

// lcReleased: only an Approved plan's moves were released, and a Superseded plan's released tasks run to
// completion (ADR 0010).
func (h *lcHarness) lcReleased() bool {
	return h.m.state == slotplan.StateApproved || h.m.state == slotplan.StateSuperseded
}

// lcBinsAgree is the documented rule: Relocate fixes both bins, Assign only the slot it fills (from any bin),
// Vacate only the slot it empties (to any bin).
func lcBinsAgree(m slotplan.Move, r slotplan.Relocation) bool {
	switch m.Kind {
	case slotplan.MoveAssign:
		return r.ToBin == m.To
	case slotplan.MoveVacate:
		return r.FromBin == m.From
	default:
		return r.FromBin == m.From && r.ToBin == m.To
	}
}

// drawRelocation draws a relocation that usually carries out one of the expected moves (index target), sometimes
// with a wrong bin, of another site, or of a SKU the plan has no move for (target -1).
func (h *lcHarness) drawRelocation(t *rapid.T) (slotplan.Relocation, int) {
	ms := h.pr.wantMs
	site := rapid.SampledFrom([]string{string(lcSite), string(lcSite), string(lcSite), "SITE-2"}).Draw(t, "site")
	sku, from, to, target := "SKU-Z", "ANY-1", "ANY-2", -1
	if len(ms) > 0 && rapid.IntRange(0, 4).Draw(t, "aim") > 0 {
		target = rapid.IntRange(0, len(ms)-1).Draw(t, "target")
		m := ms[target]
		sku, from, to = string(m.SKU), string(m.From), string(m.To)
		if m.Kind == slotplan.MoveAssign {
			from = "ANYWHERE"
		}
		if m.Kind == slotplan.MoveVacate {
			to = "ANYWHERE"
		}
		switch rapid.IntRange(0, 5).Draw(t, "wrong bin") {
		case 0:
			from = "ELSEWHERE"
		case 1:
			to = "ELSEWHERE"
		}
	}
	at := h.now.Add(time.Duration(rapid.IntRange(0, 60).Draw(t, "after")) * time.Minute)
	rel, err := slotplan.NewRelocation("reloc-1", site, sku, from, to, rapid.Int64Range(1, 9).Draw(t, "qty"), at)
	if err != nil {
		t.Fatalf("NewRelocation of a well-formed fact: %v", err)
	}
	return rel, target
}

func (h *lcHarness) predictRef(seq int, r slotplan.Relocation) (int, slotplan.UnmatchedReason) {
	ms := h.pr.wantMs
	switch {
	case !h.lcReleased():
		return -1, slotplan.UnmatchedPlanNotApproved
	case r.Site != lcSite:
		return -1, slotplan.UnmatchedSiteMismatch
	case seq < 0 || seq >= len(ms):
		return -1, slotplan.UnmatchedUnknownMove
	case ms[seq].SKU != r.SKU:
		return -1, slotplan.UnmatchedSKUMismatch
	}
	return seq, ""
}

func (h *lcHarness) predictBins(r slotplan.Relocation) (int, slotplan.UnmatchedReason) {
	if !h.lcReleased() {
		return -1, slotplan.UnmatchedPlanNotApproved
	}
	if r.Site != lcSite {
		return -1, slotplan.UnmatchedSiteMismatch
	}
	for i, m := range h.pr.wantMs {
		if m.SKU == r.SKU && lcBinsAgree(m, r) {
			return i, ""
		}
	}
	return -1, slotplan.UnmatchedNoMatchingMove
}

func lcLabel(prefix string, why slotplan.UnmatchedReason) string {
	if why == "" {
		return prefix + "matched"
	}
	return prefix + string(why)
}

// matchRef: the ref names the targeted move most of the time, else a neighbour or a position out of range.
func (h *lcHarness) matchRef(t *rapid.T) {
	rel, target := h.drawRelocation(t)
	if target >= 0 && rapid.IntRange(0, 4).Draw(t, "foreign sku") == 0 {
		// The ref names the targeted move but the fact carries another SKU: without this draw the sku-mismatch
		// refusal needed a stray seq landing on a move of another SKU, and the coverage twin missed it in CI.
		r, err := slotplan.NewRelocation(rel.ID, string(rel.Site), "SKU-Z", string(rel.FromBin), string(rel.ToBin), rel.Quantity, rel.At)
		if err != nil {
			t.Fatalf("NewRelocation of a well-formed fact: %v", err)
		}
		rel = r
	}
	seq := target
	if seq < 0 || rapid.IntRange(0, 3).Draw(t, "other seq") == 0 {
		seq = rapid.IntRange(-1, len(h.pr.wantMs)+1).Draw(t, "seq")
	}
	wantSeq, wantWhy := h.predictRef(seq, rel)
	gotSeq, gotWhy := h.p.MatchRef(slotplan.MoveRef{Plan: lcPlanID, Seq: seq}, rel)
	if gotSeq != wantSeq || gotWhy != wantWhy {
		t.Fatalf("%s plan: MatchRef(seq %d, %+v) = %d, %q; model %d, %q", h.m.state, seq, rel, gotSeq, gotWhy, wantSeq, wantWhy)
	}
	h.outcome(lcLabel("ref:", wantWhy))
}

func (h *lcHarness) matchBins(t *rapid.T) {
	rel, _ := h.drawRelocation(t)
	wantSeq, wantWhy := h.predictBins(rel)
	gotSeq, gotWhy := h.p.MatchBins(rel)
	if gotSeq != wantSeq || gotWhy != wantWhy {
		t.Fatalf("%s plan: MatchBins(%+v) = %d, %q; model %d, %q", h.m.state, rel, gotSeq, gotWhy, wantSeq, wantWhy)
	}
	h.outcome(lcLabel("bins:", wantWhy))
}

// progress: per expected move its SKU and kind, the summed quantity and latest instant of the executions at its
// position; executions out of range are ignored.
func (h *lcHarness) progress(t *rapid.T) {
	ms := h.pr.wantMs
	execs := propDrawExecutions(t, len(ms))
	qty, at := propModelProgress(execs, len(ms))
	want := slotplan.ExecutionProgress{MovesTotal: len(ms), MovesExecuted: len(qty)}
	for i, m := range ms {
		want.Moves = append(want.Moves, slotplan.MoveProgress{
			Seq: i, SKU: m.SKU, Kind: m.Kind, Executed: qty[i] > 0, ExecutedQuantity: qty[i], LastExecutedAt: at[i],
		})
		if at[i].After(want.LastExecutedAt) {
			want.LastExecutedAt = at[i]
		}
	}
	got := h.p.Progress(execs)
	gotMoves, wantMoves := got.Moves, want.Moves
	got.Moves, want.Moves = nil, nil
	if !reflect.DeepEqual(got, want) || !lcEq(gotMoves, wantMoves) {
		t.Fatalf("Progress(%+v) = %+v %+v, model %+v %+v", execs, got, gotMoves, want, wantMoves)
	}
}
