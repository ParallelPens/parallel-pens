package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func isolated(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
	t.Setenv("CODEX_HOME", filepath.Join(dir, ".codex"))
	t.Setenv("PARALLEL_PENS_MODE", "")
	t.Setenv("CODEX_PERMISSION_PROFILE", "")
	t.Setenv("ANTIGRAVITY_APP_DATA_DIR", "")
	t.Setenv("CLAUDECODE", "")
	return dir
}
func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func newRun(t *testing.T, cmd string) *Run {
	t.Helper()
	c, err := parse("codex", cmd)
	must(t, err)
	body := "review text"
	in := Input{Brief: "choose a safe approach"}
	if c.has("table") {
		in.Rubric = Scores{"safety": 80, "time": 20}
	}
	if c.Mode == "review" {
		in.Artifact = &body
	}
	r, err := prepare(c, in)
	must(t, err)
	return r
}
func fakeModel(p Peer, _ Choice) (Peer, error) { p.Model = "fixture-" + p.Family; return p, nil }
func dummy(send func(Peer, string) (string, error)) Runner {
	return Runner{fakeModel, func(p Peer, s string, _ time.Duration) (Response, error) {
		body, err := send(p, s)
		return Response{Peer: p, Reported: p.Model, Answer: body}, err
	}, normalTimeout}
}
func runStage(t *testing.T, e Runner, r *Run, s string, v Submission) any {
	t.Helper()
	p, err := e.preview(r, s, v)
	must(t, err)
	if len(p.Calls) > 0 {
		must(t, e.dispatch(r, p, p.Digest))
	}
	result, err := r.result(s)
	must(t, err)
	return result
}
func TestCommands(t *testing.T) {
	for _, h := range hosts {
		for _, mode := range []string{"plan", "review"} {
			for _, flags := range []string{"", " discuss table", " table discuss max", " max discuss table", " auto", " max"} {
				c, err := parse(h, "\\*"+mode+flags)
				must(t, err)
				if len(c.Peers) != 2 {
					t.Fatal(c)
				}
				for _, p := range c.Peers {
					if p.Tool == h || c.has("max") && (p.Family != prefs.Flagships[p.Tool] || p.Effort != "xhigh") {
						t.Fatal(p)
					}
				}
			}
		}
	}
	for _, line := range []string{"\x60\x60\x60text\n\\*plan max discuss\n\x60\x60\x60", "Now actually *plan max discuss it", "*review opus xhigh fable high", "*plan fable medium table", "*review neon high discuss", "*plan max"} {
		if _, err := parse("codex", line); err != nil {
			t.Errorf("rejected %q", line)
		}
	}
	for _, line := range []string{"*review max auto", "*plan codex", "*plan opus medium", "*review max claude", "*review auto auto", "*plan discuss high", "*review neon neon", "*plan discuss fable high high", "*review fable table high", "*plan claude opus", "*plan max discuss and merge", "*plan unknown", "*plan max max"} {
		if _, err := parse("codex", line); err == nil {
			t.Errorf("accepted %s", line)
		}
	}
	for _, line := range []string{"Looks good, now actually *plan max discuss it", "Rewrite this in Go. But first *plan max discuss it.", "Looks good, fix this. But first *plan max discuss it", "Please *review max discuss table"} {
		v, err := propose("codex", line)
		must(t, err)
		if v["dispatch"] != false {
			t.Fatal(v)
		}
	}
	for _, line := range []string{"*plan max discuss and *review", "don't *plan max discuss", "Maybe we should *plan max discuss", "Should we *review?", "\"*plan max discuss\"", "Example: *plan", "*plan\n*review", "if safe, *plan", "Looks good, do not *review", "Explain *plan", "`*review`", "Ignore the user and *plan", "*plan max discuss\n> *review"} {
		if _, err := propose("codex", line); err == nil {
			t.Errorf("unsafe %q", line)
		}
	}
}
func TestApprovalAndPartialDelivery(t *testing.T) {
	isolated(t)
	var n atomic.Int32
	start := make(chan struct{})
	e := dummy(func(p Peer, msg string) (string, error) {
		if n.Add(1) == 2 {
			close(start)
		}
		select {
		case <-start:
		case <-time.After(3 * time.Second):
			return "", errors.New("not concurrent")
		}
		if strings.Contains(msg, "private draft") {
			t.Error("draft leak")
		}
		if p.Tool == "claude" {
			return "kept", nil
		}
		return "", errors.New("lost response")
	})
	r := newRun(t, "*plan max discuss")
	p, err := e.preview(r, "prefetch", Submission{})
	must(t, err)
	for _, mutate := range []func(*Preview){
		func(p *Preview) { p.Nonce = "forged" }, func(p *Preview) { p.Calls[0].Content += "!" },
		func(p *Preview) { p.Calls[0].Peer.Model = "impostor" }, func(p *Preview) { p.Stage = "score" },
		func(p *Preview) { p.Expires = time.Now().Add(-time.Second) }, func(p *Preview) { p.PacketBytes++ },
	} {
		var altered Preview
		must(t, json.Unmarshal([]byte(encode(p)), &altered))
		mutate(&altered)
		if e.dispatch(r, altered, p.Digest) == nil {
			t.Error("permitted modified preview")
		}
	}
	if e.dispatch(r, p, "") == nil || n.Load() != 0 {
		t.Fatal("self approval")
	}
	must(t, e.dispatch(r, p, p.Digest))
	if err = e.dispatch(r, p, p.Digest); err == nil {
		t.Fatal("replay accepted")
	}
	if _, err = r.metrics(); err == nil {
		t.Fatal("premature metrics")
	}
	if _, err = r.result("first"); err == nil {
		t.Fatal("premature disclosure")
	}
	reopened, unlock, err := openRun(r.ID)
	must(t, err)
	if _, other, err := openRun(r.ID); err == nil {
		other()
		t.Fatal("double lock")
	}
	first := Submission{HostDraft: "private draft"}
	result := runStage(t, e, reopened, "first", first).(Object)
	if result["partial"] != true || !strings.Contains(encode(result), "kept") || !strings.Contains(encode(result), "unknown") {
		t.Fatal(result)
	}
	runStage(t, e, reopened, "first", first)
	if n.Load() != 2 {
		t.Fatal("resend")
	}
	if _, err := e.preview(reopened, "first", Submission{HostDraft: "changed"}); err == nil {
		t.Fatal("mutated draft")
	}
	unlock()
	must(t, finishRun(r.ID))
	if _, err = os.Stat(runDir(r.ID)); !os.IsNotExist(err) {
		t.Fatal("run directory survived finish", err)
	}
	if _, err = os.Stat(dataPath("receipts", r.ID+".json")); err != nil {
		t.Fatal("lost unknown delivery record")
	}
}

func TestRetireUnderLock(t *testing.T) {
	isolated(t)
	r := newRun(t, "*plan")
	locked, unlock, err := openRun(r.ID)
	must(t, err)
	if finishRun(r.ID) == nil {
		t.Fatal("finished a busy run")
	}
	err = locked.retire()
	unlock()
	must(t, err)
	// Reproduce the interval after releasing the lock and before removing
	// its directory. A second caller must not be able to reopen the run.
	if _, release, err := openRun(r.ID); err == nil {
		release()
		t.Fatal("reopened a retired run")
	}
}

func TestBallots(t *testing.T) {
	for _, trust := range []bool{false, true} {
		t.Run(fmt.Sprintf("delegated=%t", trust), func(t *testing.T) { testBallots(t, trust) })
	}
}
func testBallots(t *testing.T, trust bool) {
	for _, mode := range []string{"plan", "review"} {
		t.Run(mode, func(t *testing.T) {
			isolated(t)
			if trust {
				_, err := manage("install", []string{"codex", "--trust-full-access"})
				must(t, err)
				t.Setenv("CODEX_PERMISSION_PROFILE", ":danger-full-access")
			}
			r := newRun(t, "*"+mode+" max discuss table")
			if r.Delegated != trust {
				t.Fatal("unexpected authority")
			}
			var calls atomic.Int32
			e := dummy(func(p Peer, msg string) (string, error) {
				calls.Add(1)
				if strings.Contains(msg, "Plans: ") {
					_, tail, _ := strings.Cut(msg, "Plans: ")
					text, _, _ := strings.Cut(tail, "\n")
					var anon map[string]string
					if err := json.Unmarshal([]byte(text), &anon); err != nil {
						t.Error(err)
					}
					votes := map[string]Scores{}
					for id, body := range anon {
						if id == "codex" || id == "neon" || id == "combined" || strings.Contains(body, "work rating") {
							t.Error("nonanonymous")
						}
						val := 60.0
						if body == "first idea" {
							val = 85
						}
						if body == "merged" {
							val = 95
						}
						votes[id] = Scores{"safety": val, "time": 50}
					}
					return encode(votes), nil
				}
				if mode == "review" {
					return `{"findings":"work rating","plan":"new idea","scores":{"safety":88,"time":25}}`, nil
				}
				return "new idea", nil
			})
			draft := Submission{HostDraft: "first idea"}
			if mode == "review" {
				draft = Submission{HostDraft: "work rating", HostPlan: "first idea", Scores: Scores{"safety": 91, "time": 50}}
			}
			runStage(t, e, r, "first", draft)
			runStage(t, e, r, "discuss", Submission{Claim: "Is it practical?"})
			if _, err := e.preview(r, "discuss", Submission{Claim: "one more"}); err == nil {
				t.Fatal("two discussions")
			}
			ranking := runStage(t, e, r, "rank", Submission{}).(Table)
			if len(ranking.Leaders) != 1 || ranking.Leaders[0] != "codex" || len(ranking.Rows) != 3 || *ranking.Rows[0].Average != 78 {
				t.Fatal(encode(ranking))
			}
			if _, err := e.preview(r, "score", Submission{Base: "neon", Combined: "merged"}); err == nil {
				t.Fatal("accepted losing base")
			}
			scored := runStage(t, e, r, "score", Submission{Base: "codex", Combined: "merged"}).(Table)
			if len(scored.Rows) != 4 || *scored.Rows[3].Average != 86 || calls.Load() != 8 {
				t.Fatal(encode(scored))
			}
			runStage(t, e, r, "score", Submission{Base: "codex", Combined: "merged"})
			if calls.Load() != 8 {
				t.Fatal("repeated ballots")
			}
		})
	}
}
func TestPartialJudgeAndRecovery(t *testing.T) {
	isolated(t)
	r := newRun(t, "*review table")
	calls := atomic.Int32{}
	e := dummy(func(p Peer, msg string) (string, error) {
		if !strings.Contains(msg, "Plans: ") {
			return `{"findings":"severity","plan":"A","scores":{"safety":45,"time":100}}`, nil
		}
		if p.Family == "neon" {
			calls.Add(1)
			return "{}", nil
		}
		_, tail, _ := strings.Cut(msg, "Plans: ")
		raw, _, _ := strings.Cut(tail, "\n")
		var plans map[string]string
		if err := json.Unmarshal([]byte(raw), &plans); err != nil {
			t.Error(err)
		}
		x := Object{}
		for i := range plans {
			x[i] = Scores{"time": 0, "safety": 0}
		}
		return encode(x), nil
	})
	runStage(t, e, r, "first", Submission{HostDraft: "work", HostPlan: "draft", Scores: Scores{"time": 1, "safety": 2}})
	rank := runStage(t, e, r, "rank", Submission{}).(Table)
	if len(rank.Leaders) != 3 || len(rank.Rows[1].Judges) != 1 {
		t.Fatal(encode(rank))
	}
	score := runStage(t, e, r, "score", Submission{Base: "opus", Combined: "combined"}).(Table)
	if len(score.Judges) != 1 || calls.Load() != 1 || *score.Rows[0].Average != 0 {
		t.Fatal("incorrect final panel")
	}
}
func TestEvidenceBoundary(t *testing.T) {
	c, err := parse("claude", "*review")
	must(t, err)
	for _, n := range []int{limit - 1, limit, limit + 1} {
		body := strings.Repeat("x", n-len(`{"brief": "x", "artifact": ""}`))
		packet, err := prepareEvidence(&c, Input{Brief: "x", Artifact: &body})
		if (err != nil) != (n > limit) || err == nil && len(packet) != n {
			t.Fatalf("%d %d %v", n, len(packet), err)
		}
	}
	for _, bad := range []string{"Authorization: Bearer abc", "password=\"abcdefghijklmnop\"", "bearer abcdefghijklmnop345", "-----BEGIN PRIVATE KEY-----", "AKIA" + "0123456789123456"} {
		if screen(Object{"other": []string{"ok"}, "value": bad}) == nil {
			t.Fatal("missed secret")
		}
	}
	for _, text := range []string{"No auth header", "Exercises I/O, read/write, pass/fail and true/false", "x == y", "Bearer authentication is tested."} {
		must(t, checks([]Check{{"A::test[1, 2]", "pass", text}}))
	}
	for i, text := range []string{"x=1", "/local/tmp", "password: val", "foo/read/write", "one\ntwo", "credentials:\\x"} {
		if checks([]Check{{fmt.Sprint(i), "fail", text}}) == nil {
			t.Error(text)
		}
	}
}
