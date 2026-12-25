package main

import (
	"strings"
	"testing"
	"time"
)

func TestBallotFormatting(t *testing.T) {
	rubric := Scores{"null safety": 60, "time": 40}
	a := &Attempt{Keys: map[string]string{"1": "codex", "2": "opus"}}
	good := `{"1": {"null safety": 80, "time": 50}, "2": {"null safety": 60, "time": 70}}`
	for _, body := range []string{
		good, "```json\n" + good + "\n```", "Here are my scores:\n" + good, good + "\nPlan 1 is safer {see above}.",
		"Scores:\n\n```json\n" + good + "\n```\nBoth plans use struct{}.",
	} {
		a.Answer = body
		if m := ballot(a, rubric); len(m) != 2 || m["codex"].Weighted != 68 {
			t.Error("rejected", body)
		}
	}
	for _, body := range []string{
		"", "{}", "no scores", good + good, strings.Replace(good, "80", "null", 1), strings.Replace(good, "80", `"80"`, 1),
		strings.Replace(good, `{"null safety": 60, "time": 70}`, "null", 1), strings.TrimSuffix(good, "}"), "[" + good + "]",
		strings.Replace(good, "80", "180", 1), strings.Replace(good, `"time": 50`, `"cost": 50`, 1),
	} {
		a.Answer = body
		if ballot(a, rubric) != nil {
			t.Error("accepted", body)
		}
	}
	work := `{"findings": "null check missing", "plan": "Handle null.", "scores": {"null safety": 40, "time": 90}}`
	for _, body := range []string{work, "My review:\n" + work + "\nDone."} {
		if got := assess(body, rubric); got.Weighted == nil || *got.Weighted != 60 || got.Plan != "Handle null." || got.ScoreError != "" {
			t.Error(body, encode(got))
		}
	}
	if got := assess(strings.Replace(work, "40", "null", 1), rubric); got.Weighted != nil || got.Plan == "" {
		t.Error("accepted a missing score", encode(got))
	}
	// Hostile nesting must not take noticeable time.
	b := time.Now()
	a.Answer = strings.Repeat(`{"a":`, 200000)
	if ballot(a, rubric) != nil || time.Since(b) > 5*time.Second {
		t.Error("slow or accepted", time.Since(b))
	}
}
