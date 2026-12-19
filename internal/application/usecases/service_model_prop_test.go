package usecases_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"pgregory.net/rapid"

	"github.com/claudioed/slotting-optimization/internal/adapters/kafka/cloudevents"
	"github.com/claudioed/slotting-optimization/internal/adapters/outbound/kafka"
	"github.com/claudioed/slotting-optimization/internal/adapters/outbound/memory"
	"github.com/claudioed/slotting-optimization/internal/application/repository"
	"github.com/claudioed/slotting-optimization/internal/application/usecases"
	"github.com/claudioed/slotting-optimization/internal/domain/planning"
	"github.com/claudioed/slotting-optimization/internal/domain/slotplan"
)

// The service model: the write use cases (GeneratePlan, ApprovePlan, RejectPlan, RecordRelocation) and the plan
// view, run over the in-memory adapters (every store a unit-of-work participant, so a refusal provably changes
// nothing) and the REAL CloudEvents encoder. The model holds the plans' lifecycle, the site's current plan, the
// claimed CloudEvents ids, the recorded executions and the exact list of published CloudEvents (type, subject).
//
// The REST Idempotency-Key guard is bound to *pgxpool.Pool (no in-memory store), so it cannot run here; the
// idempotency key modelled is the consumer's: a redelivered CloudEvents id is a duplicate and records nothing, and
// a relocation id already recorded (republished under another event id) is a duplicate too.

const svcTypePrefix = "com.warehouse.wms.slotting-optimization.slotplan."

var svcStart = time.Date(2026, 10, 8, 12, 0, 0, 0, time.UTC)

// svcSites are the sites of the fixture: the forward slots of each and the SKUs with a profile.
var (
	svcSlots = map[slotplan.SiteID][]string{"WH1": {"A-01", "A-02", "A-03"}, "WH2": {"B-01", "B-02"}}
	svcSKUs  = []slotplan.SKU{"SKU-1", "SKU-2", "SKU-3", "SKU-4", "SKU-5"} // SKU-5 has no profile
)

type svcClock struct{ now time.Time }

func (c *svcClock) Now() time.Time { return c.now }

type svcIDs struct{ n int }

func (s *svcIDs) NewPlanID() slotplan.PlanID {
	s.n++
	return slotplan.PlanID(fmt.Sprintf("plan-svc-%d", s.n))
}

type svcPlan struct {
	site    slotplan.SiteID
	state   slotplan.State
	version int64
	moves   []slotplan.Move
}

type svcExec struct {
	plan slotplan.PlanID
	seq  int
	qty  int64
}

type svcEvent struct{ typ, subject string }

// svcCall is one RecordRelocation call, kept so redeliver can re-send it.
type svcCall struct {
	eventID string
	fact    usecases.RelocationFact
}

type svcRig struct {
	ctx       context.Context
	clock     *svcClock
	plans     *memory.SlotPlanRepo
	outbox    *memory.OutboxRepo
	execs     *memory.MoveExecutionLedger
	demand    *memory.DemandLedger
	generate  *usecases.GeneratePlan
	approve   *usecases.ApprovePlan
	reject    *usecases.RejectPlan
	relocate  *usecases.RecordRelocation
	view      *usecases.GetPlan
	nextEvent int
	nextLine  int
}

type svcHarness struct {
	r       *svcRig
	plans   map[slotplan.PlanID]*svcPlan
	order   []slotplan.PlanID
	current map[slotplan.SiteID]slotplan.PlanID
	claimed map[string]bool
	execs   map[string]svcExec
	events  []svcEvent
	last    *svcCall
	cov     *modelCoverage
}

func newSvcRig(t *rapid.T) *svcRig {
	ctx := context.Background()
	r := &svcRig{
		ctx: ctx, clock: &svcClock{now: svcStart}, plans: memory.NewSlotPlanRepo(), outbox: memory.NewOutboxRepo(),
		execs: memory.NewMoveExecutionLedger(), demand: memory.NewDemandLedger(),
	}
	profiles, catalogue, processed := memory.NewProfileDirectory(), memory.NewSlotCatalogue(), memory.NewProcessedEventRepo()
	for _, sku := range svcSKUs[:4] {
		if err := profiles.Save(ctx, repository.ProductProfile{SKU: sku, Unit: &planning.UnitSize{VolumeMM3: 1_000_000, WeightG: 1000}, Version: 1}); err != nil {
			t.Fatal(err)
		}
	}
	for site, codes := range svcSlots {
		zone := repository.Zone{ID: "Z-" + string(site), SiteCode: string(site), ZoneCode: "FWD", TemperatureClass: planning.Ambient}
		if err := catalogue.SaveZone(ctx, zone); err != nil {
			t.Fatal(err)
		}
		for _, c := range codes {
			s := repository.Slot{Code: slotplan.SlotCode(c), ZoneID: zone.ID, Role: repository.RoleStorage, MaxWeightKg: 40, MaxVolumeM3: 0.5}
			if err := catalogue.SaveSlot(ctx, s); err != nil {
				t.Fatal(err)
			}
		}
	}
	uow := memory.NewUnitOfWork(r.plans, r.outbox, r.execs, processed, r.demand, profiles, catalogue)
	n := 0
	enc := &kafka.Encoder{NewID: func() string { n++; return fmt.Sprintf("ce-%d", n) }}
	w := usecases.Writer{Plans: r.plans, Outbox: r.outbox, Encoder: enc, UoW: uow, Clock: r.clock}
	planner, err := planning.NewPlanner(planning.LexicalRanking{})
	if err != nil {
		t.Fatal(err)
	}
	r.generate = &usecases.GeneratePlan{
		Writer: w, Demand: r.demand, Profiles: profiles, Catalogue: catalogue, IDs: &svcIDs{}, Planner: planner,
		DefaultSite: "WH1", ForwardZoneCodes: []string{"FWD"},
	}
	r.approve, r.reject = &usecases.ApprovePlan{Writer: w}, &usecases.RejectPlan{Writer: w}
	r.relocate = &usecases.RecordRelocation{Intake: usecases.Intake{UoW: uow, Processed: processed}, Plans: r.plans, Executions: r.execs}
	r.view = &usecases.GetPlan{Plans: r.plans, Executions: r.execs}
	return r
}

func (h *svcHarness) outcome(label string) {
	if h.cov != nil {
		h.cov.states[label]++
	}
}

func (h *svcHarness) tick(t *rapid.T) {
	h.r.clock.now = h.r.clock.now.Add(time.Duration(rapid.IntRange(1, 30).Draw(t, "minutes")) * time.Minute)
}

// demandLine changes the world: a new order line for a SKU of a site, due an hour ago, so later plans rank and
// therefore place the SKUs differently.
func (h *svcHarness) demandLine(t *rapid.T) {
	h.tick(t)
	h.r.nextLine++
	site := rapid.SampledFrom([]slotplan.SiteID{"WH1", "WH2"}).Draw(t, "demand site")
	line := repository.DemandLine{
		SourceOrderID: fmt.Sprintf("SO-%d", h.r.nextLine), LineNo: 1, Site: site,
		SKU: rapid.SampledFrom(svcSKUs).Draw(t, "demand sku"), Units: rapid.Int64Range(1, 9).Draw(t, "units"),
		DueAt: h.r.clock.now.Add(-time.Hour), Active: true,
	}
	if err := h.r.demand.Apply(h.r.ctx, line); err != nil {
		t.Fatal(err)
	}
}

// expect compares a use case's error with the model's prediction (want nil = accepted) and records the outcome.
func (h *svcHarness) expect(t *rapid.T, name, label string, err, want error) bool {
	t.Helper()
	switch {
	case want != nil && !errors.Is(err, want):
		t.Fatalf("%s: err = %v, want %v", name, err, want)
	case want == nil && err != nil:
		t.Fatalf("%s: refused with %v, the model accepts it", name, err)
	case want == nil:
		h.outcome("ok:" + name + label)
		return true
	}
	h.outcome("refused:" + name + ":" + label)
	return false
}

func svcPredictGenerate(site string, days int) (slotplan.SiteID, string, error) {
	if strings.Contains(site, " ") {
		return "", "site", slotplan.ErrInvalidSiteID
	}
	if days < 0 || days > 365 {
		return "", "lookback", usecases.ErrInvalidLookback
	}
	if site == "" {
		return "WH1", "", nil
	}
	return slotplan.SiteID(site), "", nil
}

func (h *svcHarness) generate(t *rapid.T) {
	h.tick(t)
	site := rapid.SampledFrom([]string{"WH1", "WH1", "WH2", "WH2", "", "WH9", "bad site"}).Draw(t, "site")
	days := rapid.SampledFrom([]int{0, 0, 1, 28, 365, 366, -1}).Draw(t, "lookback")
	wantSite, label, want := svcPredictGenerate(site, days)
	p, err := h.r.generate.Handle(h.r.ctx, usecases.GenerateInput{SiteID: site, LookbackDays: days})
	if !h.expect(t, "generate", label, err, want) {
		return
	}
	if _, dup := h.plans[p.ID()]; dup {
		t.Fatalf("GeneratePlan minted the id %s twice", p.ID())
	}
	snap := p.Snapshot()
	if snap.Site != wantSite || snap.State != slotplan.StateDraft || snap.Version != 1 || !snap.GeneratedAt.Equal(h.r.clock.now) {
		t.Fatalf("generated %+v, want a Draft v1 of %s at %v", snap, wantSite, h.r.clock.now)
	}
	h.plans[p.ID()] = &svcPlan{site: wantSite, state: slotplan.StateDraft, version: 1, moves: snap.Moves}
	h.order = append(h.order, p.ID())
	h.events = append(h.events, svcEvent{svcTypePrefix + "SlotPlanGenerated", string(p.ID())})
	var data struct {
		Moves int `json:"move_count"`
	}
	h.lastData(t, &data)
	if data.Moves != len(snap.Moves) {
		t.Fatalf("SlotPlanGenerated says %d moves, the plan has %d", data.Moves, len(snap.Moves))
	}
}

// svcPlanArg draws a plan id: usually one the model knows, sometimes an unknown or a malformed one.
func (h *svcHarness) svcPlanArg(t *rapid.T) string {
	if len(h.order) > 0 && rapid.IntRange(0, 5).Draw(t, "known") > 0 {
		return string(rapid.SampledFrom(h.order).Draw(t, "plan"))
	}
	return rapid.SampledFrom([]string{"plan-ghost", "not a plan", ""}).Draw(t, "odd plan")
}

func (h *svcHarness) predictDecision(id string) (*svcPlan, string, error) {
	if _, err := slotplan.NewPlanID(id); err != nil {
		return nil, "id", slotplan.ErrInvalidPlanID
	}
	p, ok := h.plans[slotplan.PlanID(id)]
	if !ok {
		return nil, "unknown", repository.ErrPlanNotFound
	}
	if p.state != slotplan.StateDraft {
		return p, "not-draft", slotplan.ErrNotDraft
	}
	return p, "", nil
}

func (h *svcHarness) approvePlan(t *rapid.T) {
	h.tick(t)
	id := h.svcPlanArg(t)
	p, label, want := h.predictDecision(id)
	prev := slotplan.PlanID("")
	if want == nil {
		prev = h.current[p.site]
	}
	if want == nil && prev != "" {
		label = ":supersede"
	}
	got, err := h.r.approve.Handle(h.r.ctx, id)
	if !h.expect(t, "approve", label, err, want) {
		return
	}
	if prev != "" {
		old := h.plans[prev]
		old.state, old.version = slotplan.StateSuperseded, old.version+1
	}
	p.state, p.version = slotplan.StateApproved, p.version+1
	h.current[p.site] = slotplan.PlanID(id)
	if got.State() != slotplan.StateApproved || got.Version() != p.version {
		t.Fatalf("ApprovePlan returned %s v%d, model Approved v%d", got.State(), got.Version(), p.version)
	}
	h.events = append(h.events, svcEvent{svcTypePrefix + "SlotPlanApproved", id})
	h.checkApprovedData(t, prev, p.moves)
}

// checkApprovedData: the published SlotPlanApproved names the superseded plan and carries the plan's moves.
func (h *svcHarness) checkApprovedData(t *rapid.T, prev slotplan.PlanID, moves []slotplan.Move) {
	var data struct {
		Supersedes string `json:"supersedes_plan_id"`
		Moves      []struct {
			SKU  string `json:"sku"`
			From string `json:"from_slot"`
			To   string `json:"to_slot"`
			Kind string `json:"kind"`
		} `json:"moves"`
	}
	h.lastData(t, &data)
	if data.Supersedes != string(prev) || len(data.Moves) != len(moves) {
		t.Fatalf("SlotPlanApproved data %+v, want supersedes %q and %d moves", data, prev, len(moves))
	}
	for i, m := range moves {
		w := data.Moves[i]
		if w.SKU != string(m.SKU) || w.From != string(m.From) || w.To != string(m.To) || w.Kind != string(m.Kind) {
			t.Fatalf("published move %d = %+v, plan move %+v", i, w, m)
		}
	}
}

func (h *svcHarness) rejectPlan(t *rapid.T) {
	h.tick(t)
	id := h.svcPlanArg(t)
	reason := rapid.SampledFrom([]string{"", "  wrong mix  ", strings.Repeat("r", 500), strings.Repeat("r", 501)}).Draw(t, "reason")
	p, label, want := h.predictDecision(id)
	if want == nil && len(strings.TrimSpace(reason)) > 500 {
		label, want = "too-long", slotplan.ErrRejectReasonTooLong
	}
	got, err := h.r.reject.Handle(h.r.ctx, id, reason)
	if !h.expect(t, "reject", label, err, want) {
		return
	}
	p.state, p.version = slotplan.StateRejected, p.version+1
	if got.State() != slotplan.StateRejected || got.Version() != p.version {
		t.Fatalf("RejectPlan returned %s v%d, model Rejected v%d", got.State(), got.Version(), p.version)
	}
	h.events = append(h.events, svcEvent{svcTypePrefix + "SlotPlanRejected", id})
	var data struct {
		Reason string `json:"reason"`
	}
	h.lastData(t, &data)
	if data.Reason != strings.TrimSpace(reason) {
		t.Fatalf("SlotPlanRejected reason %q, want %q", data.Reason, strings.TrimSpace(reason))
	}
}

// lastData decodes the newest outbox row as a CloudEvent and its data into v.
func (h *svcHarness) lastData(t *rapid.T, v any) {
	msgs := h.r.outbox.Messages()
	if len(msgs) == 0 {
		t.Fatal("no outbox row")
	}
	ev, err := cloudevents.Decode(msgs[len(msgs)-1].Value)
	if err != nil {
		t.Fatalf("outbox row is not a CloudEvent: %v", err)
	}
	if err := json.Unmarshal(ev.Data(), v); err != nil {
		t.Fatalf("data of %s: %v", ev.Type(), err)
	}
}

// check: every stored plan is the model's, each site's current plan is the model's, and the outbox holds exactly
// the CloudEvents the model published, in order, each with its own id.
func (h *svcHarness) check(t *rapid.T) {
	for id, m := range h.plans {
		p, err := h.r.plans.Get(h.r.ctx, id)
		if err != nil {
			t.Fatalf("plan %s: %v", id, err)
		}
		if p.Site() != m.site || p.State() != m.state || p.Version() != m.version || !reflect.DeepEqual(p.Snapshot().Moves, m.moves) {
			t.Fatalf("plan %s is %s %s v%d, model %s %s v%d", id, p.Site(), p.State(), p.Version(), m.site, m.state, m.version)
		}
	}
	for _, site := range []slotplan.SiteID{"WH1", "WH2", "WH9"} {
		cur, err := h.r.plans.Current(h.r.ctx, site)
		want, ok := h.current[site]
		if ok != (err == nil) || (ok && cur.ID() != want) {
			t.Fatalf("current plan of %s = %v, %v; model %q", site, cur, err, want)
		}
	}
	h.checkOutbox(t)
}

func (h *svcHarness) checkOutbox(t *rapid.T) {
	msgs := h.r.outbox.Messages()
	if len(msgs) != len(h.events) {
		t.Fatalf("outbox holds %d CloudEvents, the model published %d", len(msgs), len(h.events))
	}
	ids := map[string]bool{}
	for i, msg := range msgs {
		ev, err := cloudevents.Decode(msg.Value)
		if err != nil {
			t.Fatalf("outbox row %d is not a CloudEvent: %v", i, err)
		}
		if got := (svcEvent{ev.Type(), ev.Subject()}); got != h.events[i] || ids[ev.ID()] {
			t.Fatalf("outbox row %d = %+v (id %s), model %+v", i, got, ev.ID(), h.events[i])
		}
		ids[ev.ID()] = true
	}
}

func (h *svcHarness) states() []string {
	var out []string
	for _, p := range h.plans {
		out = append(out, string(p.state))
	}
	return out
}

func svcRun(t *testing.T, cov *modelCoverage) {
	rapid.Check(t, func(t *rapid.T) {
		h := &svcHarness{
			r: newSvcRig(t), plans: map[slotplan.PlanID]*svcPlan{}, current: map[slotplan.SiteID]slotplan.PlanID{},
			claimed: map[string]bool{}, execs: map[string]svcExec{}, cov: cov,
		}
		for range rapid.IntRange(2, 6).Draw(t, "initial lines") {
			h.demandLine(t)
		}
		cov.repeat(t, map[string]func(*rapid.T){
			"demand":    h.demandLine,
			"generate":  h.generate,
			"approve":   h.approvePlan,
			"reject":    h.rejectPlan,
			"relocate":  h.relocation,
			"redeliver": h.redeliver,
			"view":      h.viewPlan,
		}, h.check, h.states)
	})
}

// TestSlottingServiceModelProp drives the write use cases and the plan view over the in-memory adapters against the
// service model: plan lifecycle across plans of a site, CloudEvents published (type, subject, count, payload), the
// consumer idempotency (redelivery and relocation-id replay record nothing) and execution progress.
func TestSlottingServiceModelProp(t *testing.T) { svcRun(t, nil) }

// TestSlottingServiceModelPropCoverage: every state and outcome is reached. It pools three rapid.Check runs into one
// counter (about 30 required outcomes) so a single unlucky run at the default 100 checks cannot flake it.
func TestSlottingServiceModelPropCoverage(t *testing.T) {
	cov := newModelCoverage()
	for range 3 {
		svcRun(t, cov)
	}
	cov.require(t, string(slotplan.StateDraft), string(slotplan.StateApproved), string(slotplan.StateRejected), string(slotplan.StateSuperseded),
		"ok:generate", "refused:generate:site", "refused:generate:lookback",
		"ok:approve", "ok:approve:supersede", "refused:approve:id", "refused:approve:unknown", "refused:approve:not-draft",
		"ok:reject", "refused:reject:id", "refused:reject:unknown", "refused:reject:not-draft", "refused:reject:too-long",
		"reloc:applied:ref", "reloc:applied:bins", "reloc:duplicate-relocation", "reloc:invalid",
		"reloc:"+string(slotplan.UnmatchedUnknownPlan), "reloc:"+string(slotplan.UnmatchedNoCurrentPlan),
		"reloc:"+string(slotplan.UnmatchedPlanNotApproved), "reloc:"+string(slotplan.UnmatchedSiteMismatch),
		"reloc:"+string(slotplan.UnmatchedUnknownMove), "reloc:"+string(slotplan.UnmatchedSKUMismatch),
		"reloc:"+string(slotplan.UnmatchedNoMatchingMove), "reloc:"+string(slotplan.UnmatchedNotSlotting),
		"redeliver", "view:progress",
	)
}
