package mcp

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/claudioed/slotting-optimization/internal/adapters/outbound/memory"
	"github.com/claudioed/slotting-optimization/internal/application/usecases"
	"github.com/claudioed/slotting-optimization/internal/domain/slotplan"
)

type fuzzClock struct{}

func (fuzzClock) Now() time.Time { return time.Date(2026, 10, 8, 12, 0, 0, 0, time.UTC) }

// fuzzPlanIDs are the plans the fuzzed store holds: one Approved and one Rejected plan of SITE-1 and one Draft of SITE-2.
var fuzzPlanIDs = []slotplan.PlanID{"plan-fuzz-1", "plan-fuzz-2", "plan-fuzz-3"}

// fuzzDeps wires the read tools over in-memory stores that never fail.
func fuzzDeps(t *testing.T) Deps {
	t.Helper()
	plans := memory.NewSlotPlanRepo()
	w, err := slotplan.NewWindow(time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	for i, id := range fuzzPlanIDs {
		site := slotplan.SiteID("SITE-1")
		if i == 2 {
			site = "SITE-2"
		}
		p, _, err := slotplan.Generate(slotplan.NewPlan{
			ID: id, Site: site, Window: w, Policy: slotplan.PolicyABCVelocityV1,
			Assignments: []slotplan.Assignment{{SKU: "SKU-1", Slot: "A-01", Class: slotplan.ClassA, Picks: 3, Units: 9}},
			Moves:       []slotplan.Move{{SKU: "SKU-1", To: "A-01", Kind: slotplan.MoveAssign}},
		}, w.To.Add(time.Duration(i)*time.Hour))
		if err != nil {
			t.Fatal(err)
		}
		switch i {
		case 0:
			_, err = p.Approve("", w.To.Add(time.Hour))
		case 1:
			_, err = p.Reject("no", w.To.Add(time.Hour))
		}
		if err != nil {
			t.Fatal(err)
		}
		if err := plans.Save(context.Background(), p, 0); err != nil {
			t.Fatal(err)
		}
	}
	return Deps{
		GetPlan:          &usecases.GetPlan{Plans: plans, Executions: memory.NewMoveExecutionLedger()},
		ListPlans:        &usecases.ListPlans{Plans: plans},
		ListForwardSlots: &usecases.ListForwardSlots{Plans: plans, DefaultSite: "SITE-1"},
		ListSkuVelocity:  &usecases.ListSkuVelocity{Demand: memory.NewDemandLedger(), Clock: fuzzClock{}, DefaultSite: "SITE-1"},
	}
}

// fuzzClientError reports whether err is a tool error with a CLIENT slug. With stores that never fail, an
// "internal-error" would mean a client-controlled argument reached a failing path.
func fuzzClientError(err error) bool {
	for _, slug := range []string{"invalid-plan-id", "invalid-site-id", "invalid-limit", "invalid-cursor", "invalid-state", "plan-not-found"} {
		if strings.HasPrefix(err.Error(), slug+": ") {
			return true
		}
	}
	return false
}

// fuzzGetSlotPlan: the plan answered is the one asked for, and only a stored plan is ever answered.
func fuzzGetSlotPlan(t *testing.T, d Deps, planID string) {
	t.Helper()
	v, err := d.getSlotPlan(context.Background(), planIDInput{PlanID: planID})
	if err != nil {
		if !fuzzClientError(err) {
			t.Fatalf("get_slot_plan(%q): %v", planID, err)
		}
		return
	}
	if v.PlanID != planID || !slices.Contains(fuzzPlanIDs, slotplan.PlanID(planID)) {
		t.Fatalf("get_slot_plan(%q) answered plan %q", planID, v.PlanID)
	}
}

// fuzzListSlotPlans: a client error or a page whose next_cursor is accepted back.
func fuzzListSlotPlans(t *testing.T, d Deps, in listPlansInput) {
	t.Helper()
	page, err := d.listSlotPlans(context.Background(), in)
	if err != nil {
		if !fuzzClientError(err) {
			t.Fatalf("list_slot_plans(%+v): %v", in, err)
		}
		return
	}
	if page.NextCursor == "" {
		return
	}
	in.Cursor = page.NextCursor
	if _, err := d.listSlotPlans(context.Background(), in); err != nil {
		t.Fatalf("list_slot_plans rejected the next_cursor it returned (%q): %v", page.NextCursor, err)
	}
}

// FuzzToolArguments: any argument values for the four read tools never panic and yield either a result or a
// client-error slug, never internal-error; a returned cursor is accepted back.
func FuzzToolArguments(f *testing.F) {
	f.Add("plan-fuzz-1", "SITE-1", "Approved", "", 10, 28)
	f.Add("plan-fuzz-2", "", "", "", 1, 1)
	f.Add("", "", "", "!!", 0, 0)
	f.Add("plan-", "a b", "draft", "cGxhbi1mdXp6LTE", -1, 366)
	f.Add("plan-\x00", "SITE/1", "Superseded", "cGxhbi0", 501, -3)
	f.Fuzz(func(t *testing.T, planID, siteID, state, cursor string, limit, windowDays int) {
		d := fuzzDeps(t)
		fuzzGetSlotPlan(t, d, planID)
		fuzzListSlotPlans(t, d, listPlansInput{Limit: limit, Cursor: cursor, SiteID: siteID, State: state})
		if _, err := d.getForwardSlots(context.Background(), forwardSlotsInput{SiteID: siteID}); err != nil && !fuzzClientError(err) {
			t.Fatalf("get_forward_slots(%q): %v", siteID, err)
		}
		if _, err := d.getSkuVelocity(context.Background(), skuVelocityInput{SiteID: siteID, Limit: limit, WindowDays: windowDays}); err != nil && !fuzzClientError(err) {
			t.Fatalf("get_sku_velocity(%q,%d,%d): %v", siteID, limit, windowDays, err)
		}
	})
}

// FuzzParseForwardSlotsURI: an accepted URI names exactly one non-empty site and rebuilds to the same URI, so what
// a client sends is exactly what was parsed; everything else is an error.
func FuzzParseForwardSlotsURI(f *testing.F) {
	for _, s := range []string{
		"", "warehouse://slotting-optimization/forward-slots/SITE-1", "warehouse://slotting-optimization/forward-slots/",
		"warehouse://slotting-optimization/forward-slots/a/b", "http://x/forward-slots/SITE-1", "warehouse://slotting-optimization/forward-slots/a b",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, uri string) {
		site, err := parseForwardSlotsURI(uri)
		if err != nil {
			return
		}
		if site == "" || strings.Contains(site, "/") {
			t.Fatalf("parseForwardSlotsURI(%q) = %q without error", uri, site)
		}
		if rebuilt := "warehouse://slotting-optimization/forward-slots/" + site; rebuilt != uri {
			t.Fatalf("parseForwardSlotsURI(%q) = %q, which rebuilds to %q", uri, site, rebuilt)
		}
	})
}
