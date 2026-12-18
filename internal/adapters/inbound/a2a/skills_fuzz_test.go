package a2a

import (
	"encoding/json"
	"testing"

	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/a2aproject/a2a-go/v2/a2asrv"
)

// FuzzSkillArgs: ANY argument bytes for the two read skills (and an unknown one) never panic and always get an
// answer: a result that belongs to the skill asked for, or a 400/404 problem. A 500 would mean a client-controlled
// value reached a failing dependency (the in-memory stores never fail).
func FuzzSkillArgs(f *testing.F) {
	for _, s := range []string{
		``, `{}`, `{"siteId":"SITE-1"}`, `{"siteId":""}`, `{"siteId":"a b"}`, `{"planId":"plan-1"}`, `{"planId":"x","siteId":"SITE-1"}`,
		`{"state":"Draft"}`, `{"state":"nope"}`, `{"siteId":"a\u0000b"}`, `{"siteId":1}`, `{"x":1}`, `{}}`, `null`, `[]`,
	} {
		for which := uint8(0); which < 3; which++ {
			f.Add(which, []byte(s))
		}
	}
	f.Fuzz(func(t *testing.T, which uint8, args []byte) {
		h := newHarness(t, "SITE-1")
		h.seed(t)
		h.draft(t)
		skill := []string{skillForwardSlotMap, skillSlotPlanReview, "nope"}[int(which)%3]
		res, prob := run(t.Context(), h.deps, skillRequest{Skill: skill, Arguments: json.RawMessage(args)})
		if prob != nil {
			if prob.Status != 400 && prob.Status != 404 {
				t.Fatalf("skill %s with %q: problem %+v, want 400 or 404", skill, args, prob)
			}
			return
		}
		ok := (skill == skillForwardSlotMap && res.dto.ForwardSlotMap != nil && res.dto.SlotPlan == nil) ||
			(skill == skillSlotPlanReview && res.dto.SlotPlan != nil && res.dto.ForwardSlotMap == nil)
		if !ok || res.summary == "" {
			t.Fatalf("skill %s answered %+v for %q", skill, res, args)
		}
	})
}

// FuzzParseSkillRequest: any text a client puts in the first part either becomes a request that names a skill
// (and was valid JSON) or a 400 malformed-skill-request problem; it never panics.
func FuzzParseSkillRequest(f *testing.F) {
	for _, s := range []string{
		``, ` `, `{}`, `{"skill":"forward_slot_map"}`, `{"skill":"slot_plan_review","arguments":{"planId":"plan-1"}}`,
		`{"skill":""}`, `{"skill":1}`, `{"skill":"x","extra":1}`, `{"skill":"x"}{"skill":"y"}`, `{"skill":"x"}}`, `[1]`, `null`, `"skill"`,
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, text string) {
		ec := &a2asrv.ExecutorContext{Message: &a2a.Message{Parts: []*a2a.Part{a2a.NewTextPart(text)}}}
		req, prob := parseSkillRequest(ec)
		if prob != nil {
			if prob.Status != 400 {
				t.Fatalf("parseSkillRequest(%q) problem %+v, want 400", text, prob)
			}
			return
		}
		if req.Skill == "" || !json.Valid([]byte(text)) {
			t.Fatalf("parseSkillRequest(%q) accepted %+v", text, req)
		}
	})
}
