package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func callLog(t *testing.T) []Object {
	t.Helper()
	b, err := os.ReadFile(dataPath("calls.jsonl"))
	must(t, err)
	var rows []Object
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		var row Object
		must(t, json.Unmarshal([]byte(line), &row))
		rows = append(rows, row)
	}
	return rows
}

// A reviewer that starts to answer and then hangs, next to one that says nothing.
func TestTimeoutIsExplained(t *testing.T) {
	dir := isolated(t)
	bin := filepath.Join(dir, ".local", "bin")
	started := `{"event":"init","init":{"model":"gemini-4-neon-xhigh"}}`
	shellClient(t, bin, "agy", `echo call >> "$HOME/calls"; cat >/dev/null; echo '`+started+`'; exec sleep 30`)
	shellClient(t, bin, "claude", `echo call >> "$HOME/calls"; cat >/dev/null; exec sleep 30`)
	fake := func(p Peer, _ Choice) (Peer, error) { p.Model = "model-" + p.Family; return p, nil }
	e := Runner{fake, invoke, 3 * time.Second}
	r := newRun(t, "*plan max")
	first := Submission{HostDraft: "draft"}
	runStage(t, e, r, "first", first)
	runStage(t, e, r, "first", first)
	if b, _ := os.ReadFile(filepath.Join(dir, "calls")); strings.Count(string(b), "call") != 2 {
		t.Fatalf("a timed out call was repeated: %q", b)
	}
	for _, a := range r.Stages["first"].Attempts {
		want := []string{a.Tool + " " + a.Family + " xhigh in the first stage", "timed out after 3s", "prompt was", "not repeated"}
		if a.Tool == "antigravity" {
			want = append(want, fmt.Sprintf("with %d bytes of output", len(started)+1))
		} else {
			want = append(want, "without any output")
		}
		for _, text := range want {
			if !strings.Contains(a.Error, text) {
				t.Errorf("%q lacks %q", a.Error, text)
			}
		}
		if a.Status != "unknown" || a.Bytes == 0 || a.Duration < 1 {
			t.Error(encode(a))
		}
	}
	for _, text := range []string{fmt.Sprintf(`"received_bytes":%d`, len(started)+1), `"prompt_bytes"`, `"seconds"`} {
		if s := encode(r.redacted()); !strings.Contains(s, text) {
			t.Error("missing in status and receipts", text, s)
		}
	}
	rows := callLog(t)
	if len(rows) != 2 || rows[0]["result"] != "timed out after 3s" || rows[0]["prompt_bytes"] == nil {
		t.Fatal(rows)
	}
}

func TestCallLogHoldsNoText(t *testing.T) {
	isolated(t)
	r := newRun(t, "*review")
	e := Runner{fakeModel, func(p Peer, _ string, _ time.Duration) (Response, error) {
		if p.Tool == "claude" {
			return Response{Peer: p, Answer: "private answer", Reported: "private words", Usage: map[string]float64{"input_tokens": 12}}, nil
		}
		return Response{}, errors.New("open /Users/private/file: denied")
	}, normalTimeout}
	runStage(t, e, r, "first", Submission{HostDraft: "private draft"})
	must(t, finishRun(r.ID))
	rows := callLog(t)
	s := encode(rows)
	for _, text := range []string{"private", "review text", "choose a safe", r.ID, r.Hash} {
		if strings.Contains(s, text) {
			t.Errorf("found %q in %s", text, s)
		}
	}
	if len(rows) != 2 || !strings.Contains(s, `"input_tokens":12`) || !strings.Contains(s, `"answered"`) || !strings.Contains(s, `"failed"`) {
		t.Fatal(s)
	}
	st, err := os.Lstat(dataPath("calls.jsonl"))
	must(t, err)
	if !private(dataPath("calls.jsonl"), st) {
		t.Fatal("others can read the log")
	}
	// Start over at the size limit and keep one older file.
	must(t, os.WriteFile(dataPath("calls.jsonl"), make([]byte, callLogSize+1), 0600))
	runStage(t, dummy(func(Peer, string) (string, error) { return "ok", nil }), newRun(t, "*plan"), "first", Submission{HostDraft: "draft"})
	if len(callLog(t)) != 2 {
		t.Fatal("did not start over")
	}
	if _, err = os.Stat(dataPath("calls.old.jsonl")); err != nil {
		t.Fatal(err)
	}
	// An unusable log never costs an answer or gets a line for an unsent call.
	must(t, os.Remove(dataPath("calls.jsonl")))
	must(t, os.Mkdir(dataPath("calls.jsonl"), 0700))
	runStage(t, dummy(func(Peer, string) (string, error) { return "ok", nil }), newRun(t, "*plan"), "first", Submission{HostDraft: "draft"})
	must(t, os.Remove(dataPath("calls.jsonl")))
	runStage(t, dummy(func(Peer, string) (string, error) { return "", errNotSent }), newRun(t, "*plan"), "first", Submission{HostDraft: "draft"})
	if _, err = os.Stat(dataPath("calls.jsonl")); !os.IsNotExist(err) {
		t.Fatal("logged a call that was never made", err)
	}
}

func TestKeyWarningsNameOnlyTheVariable(t *testing.T) {
	dir := isolated(t)
	for _, k := range billingKeys {
		t.Setenv(k.name, "")
	}
	fixtureClients(t, dir)
	file := filepath.Join(dir, "in.json")
	must(t, os.WriteFile(file, []byte(`{"brief":"x"}`), 0600))
	prepare := func(shortcut string) string {
		t.Helper()
		out, err := cli([]string{"prepare", "--summary", "--host", "codex", "--shortcut", shortcut, "--input-file", file})
		must(t, err)
		return encode(out)
	}
	if s := prepare("*plan") + encode(doctor()); strings.Contains(s, "_API_KEY") || strings.Contains(s, "warnings") {
		t.Fatal("warned without a key", s)
	}
	t.Setenv("ANTHROPIC_API_KEY", "fixture-value")
	for name, s := range map[string]string{"prepare": prepare("*plan"), "doctor": encode(doctor())} {
		if !strings.Contains(s, "ANTHROPIC_API_KEY is set") || strings.Contains(s, "fixture-value") {
			t.Error(name, s)
		}
	}
	if s := prepare("*plan antigravity"); strings.Contains(s, "ANTHROPIC") {
		t.Error("warned about a client that is not used", s)
	}
	s := server{"plan", map[string]pending{}, dummy(nil)}
	out, err := s.call("prepare_plan", map[string]string{"brief": "sample", "host_draft": "host"})
	must(t, err)
	if text := encode(out.(Object)["warnings"]); !strings.Contains(text, "ANTHROPIC_API_KEY") || strings.Contains(text, "fixture-value") {
		t.Error(text)
	}
	must(t, s.close(str(out.(Object)["ticket"])))
}
