package main

import (
	"strings"
	"sync/atomic"
	"testing"
)

// Built here, so that this file holds nothing that looks like a credential.
var leaky = `Replace password = "` + strings.Repeat("x9", 8) + `" with a lookup.`

func tableInput(size int) Input {
	body := strings.Repeat("plain words here. ", size/18)
	return Input{Brief: "check", Artifact: &body, Rubric: Scores{"safety": 80, "time": 20}}
}

// Answer first rounds with the given remediation plan and ballots with fifties.
func tableReviewers(calls *atomic.Int32, plan func(Peer) string) Runner {
	return dummy(func(p Peer, msg string) (string, error) {
		calls.Add(1)
		even := Scores{"safety": 50, "time": 50}
		if _, text, ok := strings.Cut(msg, "Plans: "); ok {
			votes := map[string]Scores{"1": even, "2": even, "3": even}
			if strings.Contains(text[:strings.IndexByte(text, '\n')], `"4":`) {
				votes["4"] = even
			}
			return encode(votes), nil
		}
		return encode(Object{"findings": "one", "plan": plan(p), "scores": even}), nil
	})
}

var hostTable = Submission{HostDraft: "mine", HostPlan: "fix it", Scores: Scores{"safety": 40, "time": 40}}

func TestTableMaterialLeavesRoomForPlans(t *testing.T) {
	isolated(t)
	c, err := parse("codex", "*review max discuss table")
	must(t, err)
	if _, err = prepare(c, tableInput(236000)); err == nil || !strings.Contains(err.Error(), "too much material for a table") {
		t.Fatal("accepted a table that cannot be ranked", err)
	}
	plain, err := parse("codex", "*review max discuss")
	must(t, err)
	large := tableInput(236000)
	large.Rubric = nil
	_, err = prepare(plain, large)
	must(t, err)
	// The largest review on record, with plans as long as the room allows.
	r, err := prepare(c, tableInput(169000))
	must(t, err)
	var calls atomic.Int32
	e := tableReviewers(&calls, func(Peer) string { return strings.Repeat("a step in the plan. ", 550) })
	host := hostTable
	host.HostPlan = strings.Repeat("a step in my plan. ", 550)
	runStage(t, e, r, "first", host)
	base := runStage(t, e, r, "rank", Submission{}).(Table).Leaders[0]
	final := runStage(t, e, r, "score", Submission{Base: base, Combined: host.HostPlan}).(Table)
	if len(final.Rows) != 4 || final.Rows[3].Average == nil || calls.Load() != 6 {
		t.Fatal(encode(final))
	}
}

func TestHostPlanIsCheckedBeforeTheFirstCall(t *testing.T) {
	for _, prefetched := range []bool{false, true} {
		isolated(t)
		c, err := parse("codex", "*review table")
		must(t, err)
		r, err := prepare(c, tableInput(180))
		must(t, err)
		var calls atomic.Int32
		e := tableReviewers(&calls, func(Peer) string { return "rename it" })
		if prefetched {
			runStage(t, e, r, "prefetch", Submission{})
		}
		before := calls.Load()
		for _, plan := range []string{leaky, strings.Repeat("a long step. ", 20000)} {
			bad := hostTable
			bad.HostPlan = plan
			if _, err = e.preview(r, "first", bad); err == nil || !strings.Contains(err.Error(), "host plan") || strings.Contains(err.Error(), "x9x9") {
				t.Fatal(err)
			}
			if r.Draft != nil || calls.Load() != before {
				t.Fatal("froze or sent a refused draft")
			}
			if _, err = r.result("first"); err == nil {
				t.Fatal("showed answers without a saved draft")
			}
		}
		runStage(t, e, r, "first", hostTable)
		runStage(t, e, r, "rank", Submission{})
		if calls.Load() != 4 {
			t.Fatal("unexpected calls", calls.Load())
		}
	}
	// Without a table the draft never leaves this machine.
	r := newRun(t, "*plan")
	var calls atomic.Int32
	runStage(t, tableReviewers(&calls, func(Peer) string { return "" }), r, "first", Submission{HostDraft: leaky})
}

func TestBallotNamesThePlanThatStopsIt(t *testing.T) {
	isolated(t)
	c, err := parse("codex", "*review table")
	must(t, err)
	r, err := prepare(c, tableInput(180))
	must(t, err)
	var calls atomic.Int32
	e := tableReviewers(&calls, func(p Peer) string {
		if p.Tool == "claude" {
			return leaky
		}
		return "rename it"
	})
	runStage(t, e, r, "first", hostTable)
	_, err = e.preview(r, "rank", Submission{})
	if err == nil || !strings.Contains(err.Error(), "plan from opus") || strings.Contains(err.Error(), "x9x9") || r.Stages["rank"] != nil || calls.Load() != 2 {
		t.Fatal(err)
	}
}

func TestRefusedCombinedPlanCanBeCorrected(t *testing.T) {
	isolated(t)
	c, err := parse("codex", "*review table")
	must(t, err)
	r, err := prepare(c, tableInput(150000))
	must(t, err)
	var calls atomic.Int32
	e := tableReviewers(&calls, func(Peer) string { return "rename it" })
	runStage(t, e, r, "first", hostTable)
	base := runStage(t, e, r, "rank", Submission{}).(Table).Leaders[0]
	for _, plan := range []string{strings.Repeat("a long step. ", 8000), leaky} {
		_, err = e.preview(r, "score", Submission{Base: base, Combined: plan})
		if err == nil || !strings.Contains(err.Error(), "combined plan") || strings.Contains(err.Error(), "x9x9") || r.Stages["score"] != nil {
			t.Fatal(err)
		}
	}
	runStage(t, e, r, "score", Submission{Base: base, Combined: "short plan"})
	if _, err = e.preview(r, "score", Submission{Base: base, Combined: "another plan"}); err == nil {
		t.Fatal("changed a scored plan")
	}
	if calls.Load() != 6 {
		t.Fatal("unexpected calls", calls.Load())
	}
}
