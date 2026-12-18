package usecases_test

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strconv"
	"testing"
	"time"

	"pgregory.net/rapid"

	"github.com/claudioed/slotting-optimization/internal/adapters/outbound/memory"
	"github.com/claudioed/slotting-optimization/internal/application/repository"
	"github.com/claudioed/slotting-optimization/internal/application/usecases"
	"github.com/claudioed/slotting-optimization/internal/domain/planning"
	"github.com/claudioed/slotting-optimization/internal/domain/slotplan"
)

var propNow = time.Date(2026, 10, 8, 12, 0, 0, 0, time.UTC)

type propClock struct{}

func (propClock) Now() time.Time { return propNow }

// TestCursorRoundTripProp: DecodeCursor(EncodeCursor(id)) == id for every valid plan id; the empty cursor is the first
// page; a cursor that is not base64url of a valid plan id is ErrInvalidCursor.
func TestCursorRoundTripProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		id, err := slotplan.NewPlanID("plan-" + rapid.StringOfN(rapid.RuneFrom([]rune("abcXYZ019-_.:é世")), 1, 40, -1).Draw(t, "suffix"))
		if err != nil {
			t.Fatal(err)
		}
		got, err := usecases.DecodeCursor(usecases.EncodeCursor(id))
		if err != nil || got != id {
			t.Fatalf("DecodeCursor(EncodeCursor(%q)) = %q, %v", id, got, err)
		}
		if first, err := usecases.DecodeCursor(""); err != nil || first != "" {
			t.Fatalf("the empty cursor = %q, %v, want the first page", first, err)
		}
	})
}

// TestDecodeCursorAcceptsOnlyValidPlanIDsProp: whatever string is sent, an accepted cursor names a valid plan id and
// re-encodes to a cursor that decodes to the same id; a refused one is ErrInvalidCursor.
func TestDecodeCursorAcceptsOnlyValidPlanIDsProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		c := rapid.OneOf(rapid.String(), rapid.StringOfN(rapid.RuneFrom([]rune("abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-_=+/")), 0, 40, -1)).Draw(t, "cursor")
		id, err := usecases.DecodeCursor(c)
		if err != nil {
			if !errors.Is(err, usecases.ErrInvalidCursor) {
				t.Fatalf("DecodeCursor(%q) = %v, want ErrInvalidCursor", c, err)
			}
			return
		}
		if id == "" {
			if c != "" {
				t.Fatalf("DecodeCursor(%q) = the first page", c)
			}
			return
		}
		if _, err := slotplan.NewPlanID(string(id)); err != nil {
			t.Fatalf("DecodeCursor(%q) accepted the invalid plan id %q", c, id)
		}
		if back, err := usecases.DecodeCursor(usecases.EncodeCursor(id)); err != nil || back != id {
			t.Fatalf("re-encoding %q gave %q, %v", id, back, err)
		}
	})
}

type propStoredPlan struct {
	id    slotplan.PlanID
	site  slotplan.SiteID
	state slotplan.State
	at    time.Time
}

// propStorePlans saves n plans with drawn sites, states and generation instants (ties included).
func propStorePlans(t *rapid.T, repo *memory.SlotPlanRepo, n int) []propStoredPlan {
	w, err := slotplan.NewWindow(propNow.Add(-48*time.Hour), propNow.Add(-24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	var out []propStoredPlan
	for i := 0; i < n; i++ {
		site := slotplan.SiteID(rapid.SampledFrom([]string{"SITE-1", "SITE-2"}).Draw(t, "site"))
		at := propNow.Add(time.Duration(rapid.IntRange(0, 4).Draw(t, "hour")) * time.Hour)
		id := slotplan.PlanID("plan-" + strconv.Itoa(i))
		p, _, err := slotplan.Generate(slotplan.NewPlan{ID: id, Site: site, Window: w, Policy: slotplan.PolicyABCVelocityV1}, at)
		if err != nil {
			t.Fatal(err)
		}
		switch rapid.SampledFrom(propPlanStates).Draw(t, "state") {
		case slotplan.StateRejected:
			_, err = p.Reject("", at)
		case slotplan.StateSuperseded:
			if _, err = p.Approve("", at); err == nil {
				err = p.Supersede(at)
			}
		}
		if err != nil {
			t.Fatal(err)
		}
		if err := repo.Save(context.Background(), p, 0); err != nil {
			t.Fatal(err)
		}
		out = append(out, propStoredPlan{id: id, site: site, state: p.State(), at: at})
	}
	return out
}

var propPlanStates = []slotplan.State{slotplan.StateDraft, slotplan.StateRejected, slotplan.StateSuperseded}

func propDrawPlanQuery(t *rapid.T) usecases.ListPlansQuery {
	q := usecases.ListPlansQuery{Limit: rapid.IntRange(1, 6).Draw(t, "limit")}
	if rapid.Bool().Draw(t, "by site") {
		q.SiteID = rapid.SampledFrom([]string{"SITE-1", "SITE-2"}).Draw(t, "filter site")
	}
	if rapid.Bool().Draw(t, "by state") {
		q.State = string(rapid.SampledFrom(propPlanStates).Draw(t, "filter state"))
	}
	return q
}

// propWantPlans is the model: the stored plans matching the filters, newest first, ties by id descending.
func propWantPlans(stored []propStoredPlan, q usecases.ListPlansQuery) []slotplan.PlanID {
	var want []propStoredPlan
	for _, s := range stored {
		if (q.SiteID == "" || string(s.site) == q.SiteID) && (q.State == "" || string(s.state) == q.State) {
			want = append(want, s)
		}
	}
	slices.SortFunc(want, func(a, b propStoredPlan) int {
		return cmp.Or(-a.at.Compare(b.at), -cmp.Compare(a.id, b.id))
	})
	ids := make([]slotplan.PlanID, len(want))
	for i, w := range want {
		ids[i] = w.id
	}
	return ids
}

// propWalkPlans pages through the use case by next cursor, checking every page's shape, and returns the ids.
func propWalkPlans(t *rapid.T, uc *usecases.ListPlans, q usecases.ListPlansQuery, total int) []slotplan.PlanID {
	var got []slotplan.PlanID
	for pages := 0; ; pages++ {
		if pages > total+1 {
			t.Fatalf("paging did not terminate after %d pages", pages)
		}
		page, err := uc.Handle(context.Background(), q)
		if err != nil {
			t.Fatalf("page %d: %v", pages, err)
		}
		for _, p := range page.Items {
			got = append(got, p.ID())
		}
		if len(page.Items) > q.Limit {
			t.Fatalf("a page of %d exceeds limit %d", len(page.Items), q.Limit)
		}
		if page.NextCursor == "" {
			return got
		}
		if len(got) >= total {
			t.Fatalf("a next cursor after the last plan (%d of %d paged, limit %d)", len(got), total, q.Limit)
		}
		if len(page.Items) != q.Limit {
			t.Fatalf("a page of %d with a next cursor, want exactly %d", len(page.Items), q.Limit)
		}
		q.Cursor = page.NextCursor
	}
}

// TestListPlansPagesPartitionTheFilteredPlansNewestFirstProp: walking pages by next cursor yields every plan matching
// the filters exactly once, newest first (ties by id descending), in pages of at most limit and of exactly limit
// but the last; the last page, and only it, has no next cursor, even when the total is a multiple of limit.
func TestListPlansPagesPartitionTheFilteredPlansNewestFirstProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		repo := memory.NewSlotPlanRepo()
		stored := propStorePlans(t, repo, rapid.IntRange(0, 14).Draw(t, "plans"))
		q := propDrawPlanQuery(t)
		want := propWantPlans(stored, q)
		got := propWalkPlans(t, &usecases.ListPlans{Plans: repo}, q, len(want))
		if !slices.Equal(got, want) {
			t.Fatalf("paged %v, want %v", got, want)
		}
	})
}

// TestListPlansRejectsBadQueriesProp: a limit outside 1..MaxListLimit (0 = default), an unknown state and a malformed
// site are refused with their own errors; nothing else is.
func TestListPlansRejectsBadQueriesProp(t *testing.T) {
	uc := &usecases.ListPlans{Plans: memory.NewSlotPlanRepo()}
	rapid.Check(t, func(t *rapid.T) {
		q := usecases.ListPlansQuery{
			Limit:  rapid.IntRange(-2, usecases.MaxListLimit+2).Draw(t, "limit"),
			SiteID: rapid.SampledFrom([]string{"", "SITE-1", "a b", "a/b"}).Draw(t, "site"),
			State:  rapid.SampledFrom([]string{"", "Draft", "Approved", "draft", "Gone"}).Draw(t, "state"),
		}
		_, err := uc.Handle(context.Background(), q)
		switch {
		case q.Limit < 0 || q.Limit > usecases.MaxListLimit:
			if !errors.Is(err, usecases.ErrInvalidLimit) {
				t.Fatalf("%+v: err = %v, want ErrInvalidLimit", q, err)
			}
		case q.SiteID == "a b" || q.SiteID == "a/b":
			if !errors.Is(err, slotplan.ErrInvalidSiteID) {
				t.Fatalf("%+v: err = %v, want ErrInvalidSiteID", q, err)
			}
		case q.State == "draft" || q.State == "Gone":
			if !errors.Is(err, usecases.ErrInvalidState) {
				t.Fatalf("%+v: err = %v, want ErrInvalidState", q, err)
			}
		default:
			if err != nil {
				t.Fatalf("%+v: unexpected %v", q, err)
			}
		}
	})
}

type propTotals struct{ picks, units int64 }

// propStoreDemand applies drawn demand lines and returns the model of what the window of days holds for SITE-1:
// only ACTIVE lines due in [from, now) count; picks is their number, units their sum.
func propStoreDemand(t *rapid.T, ledger *memory.DemandLedger, days int) []planning.SkuVelocity {
	from := propNow.Add(-time.Duration(days) * 24 * time.Hour)
	model := map[slotplan.SKU]*propTotals{}
	for i, n := 0, rapid.IntRange(0, 25).Draw(t, "lines"); i < n; i++ {
		l := repository.DemandLine{
			SourceOrderID: "o" + strconv.Itoa(i), LineNo: 1,
			Site:   slotplan.SiteID(rapid.SampledFrom([]string{"SITE-1", "SITE-1", "SITE-2"}).Draw(t, "site")),
			SKU:    slotplan.SKU("SKU-" + strconv.Itoa(rapid.IntRange(0, 6).Draw(t, "sku"))),
			Units:  int64(rapid.IntRange(1, 9).Draw(t, "units")),
			DueAt:  propNow.Add(-time.Duration(rapid.IntRange(-24, 24*40).Draw(t, "hours ago")) * time.Hour),
			Active: rapid.IntRange(0, 4).Draw(t, "active") != 0,
		}
		if err := ledger.Apply(context.Background(), l); err != nil {
			t.Fatal(err)
		}
		if l.Active && l.Site == "SITE-1" && !l.DueAt.Before(from) && l.DueAt.Before(propNow) {
			if model[l.SKU] == nil {
				model[l.SKU] = &propTotals{}
			}
			model[l.SKU].picks++
			model[l.SKU].units += l.Units
		}
	}
	var want []planning.SkuVelocity
	for sku, v := range model {
		want = append(want, planning.SkuVelocity{SKU: sku, Picks: v.picks, Units: v.units})
	}
	slices.SortFunc(want, func(a, b planning.SkuVelocity) int {
		return cmp.Or(cmp.Compare(b.Picks, a.Picks), cmp.Compare(b.Units, a.Units), cmp.Compare(a.SKU, b.SKU))
	})
	return want
}

// TestSkuVelocityPagesPartitionTheDemandCopyProp: with ACTIVE and inactive lines, other sites and lines outside the
// window, the velocity pages walked by the keyset After cursor concatenate to exactly the model's per-SKU totals
// in (picks desc, units desc, sku asc) order, with More true on every page but the last.
func TestSkuVelocityPagesPartitionTheDemandCopyProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		ledger := memory.NewDemandLedger()
		days := rapid.IntRange(1, 30).Draw(t, "days")
		want := propStoreDemand(t, ledger, days)
		uc := &usecases.ListSkuVelocity{Demand: ledger, Clock: propClock{}, DefaultSite: "SITE-1"}
		q := usecases.SkuVelocityQuery{Limit: rapid.IntRange(1, 5).Draw(t, "limit"), WindowDays: days}
		var got []planning.SkuVelocity
		for pages := 0; ; pages++ {
			if pages > len(want)+1 {
				t.Fatalf("paging did not terminate")
			}
			res, err := uc.Handle(context.Background(), q)
			if err != nil {
				t.Fatal(err)
			}
			if len(res.Items) > q.Limit || (res.More && len(res.Items) != q.Limit) {
				t.Fatalf("page of %d with More=%v for limit %d", len(res.Items), res.More, q.Limit)
			}
			got = append(got, res.Items...)
			if !res.More {
				break
			}
			last := res.Items[len(res.Items)-1]
			q.After = &last
		}
		if !slices.Equal(got, want) {
			t.Fatalf("paged %+v, want %+v", got, want)
		}
	})
}
