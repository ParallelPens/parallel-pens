package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func startService(t *testing.T, s *server) (func(string), func() string, func()) {
	t.Helper()
	in, client := io.Pipe()
	replies, out := io.Pipe()
	done := make(chan error, 1)
	go func() { done <- s.run(in, out); out.Close() }()
	lines := make(chan string, 100)
	go func() {
		scan := bufio.NewScanner(replies)
		scan.Buffer(nil, 4<<20)
		for scan.Scan() {
			lines <- scan.Text()
		}
		close(lines)
	}()
	send := func(line string) {
		t.Helper()
		if _, err := io.WriteString(client, line+"\n"); err != nil {
			t.Fatal(err)
		}
	}
	read := func() string {
		t.Helper()
		select {
		case line := <-lines:
			return line
		case <-time.After(20 * time.Second):
			t.Fatal("no reply")
			return ""
		}
	}
	return send, read, func() {
		t.Helper()
		client.Close()
		select {
		case err := <-done:
			must(t, err)
		case <-time.After(20 * time.Second):
			t.Fatal("service did not stop")
		}
	}
}
func toolCall(id int, name string, args any) string {
	return encode(Object{"jsonrpc": "2.0", "id": id, "method": "tools/call", "params": Object{"name": name, "arguments": args}})
}

func TestServiceErrorsKeepRequestID(t *testing.T) {
	isolated(t)
	s := &server{mode: "review", active: map[string]pending{}, engine: dummy(nil)}
	send, read, stop := startService(t, s)
	send(toolCall(7, "prepare_review", Object{"packet_bytes": 123}))
	if line := read(); !strings.Contains(line, `"id":7`) || !strings.Contains(line, "packet_bytes") {
		t.Error(line)
	}
	send(`{"jsonrpc":"2.0","id":8,"method":"tools/call","params":[1]}`)
	if line := read(); !strings.Contains(line, `"id":8`) || !strings.Contains(line, "error") {
		t.Error(line)
	}
	send(strings.Repeat("x", 2<<20))
	if line := read(); !strings.Contains(line, `"id":null`) || !strings.Contains(line, "too large") {
		t.Error(line)
	}
	send("not json")
	if line := read(); !strings.Contains(line, "invalid request") {
		t.Error(line)
	}
	send(`{"jsonrpc":"2.0","id":"last","method":"ping"}`)
	if line := read(); !strings.Contains(line, `"id":"last"`) {
		t.Error("service stopped after bad input", line)
	}
	stop()
	for range 20 {
		if encode(toolList("review")) != encode(toolList("review")) {
			t.Fatal("tool order changes")
		}
	}
}

func TestServiceRespondsWhileSending(t *testing.T) {
	isolated(t)
	started, release := make(chan bool, 8), make(chan bool)
	s := &server{mode: "plan", active: map[string]pending{}, engine: dummy(func(Peer, string) (string, error) {
		started <- true
		<-release
		return "answer", nil
	})}
	send, read, stop := startService(t, s)
	prepare := Object{"brief": "Check the synthetic timer", "host_draft": "mine"}
	grant := func(line string) Object {
		var reply struct {
			Result struct{ Content []struct{ Text string } }
		}
		must(t, json.Unmarshal([]byte(line), &reply))
		var out struct {
			Ticket  string
			Preview Preview
		}
		must(t, json.Unmarshal([]byte(reply.Result.Content[0].Text), &out))
		return Object{"ticket": out.Ticket, "approval_sha256": out.Preview.Digest}
	}
	send(toolCall(1, "prepare_plan", prepare))
	first := grant(read())
	send(toolCall(2, "prepare_plan", prepare))
	second := grant(read())
	send(toolCall(3, "send_once", first))
	<-started
	send(`{"jsonrpc":"2.0","id":4,"method":"ping"}`)
	if line := read(); !strings.Contains(line, `"id":4`) {
		t.Fatal(line)
	}
	// A call cancelled before its turn is never sent. One in progress is kept.
	send(toolCall(5, "send_once", second))
	send(`{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":5}}`)
	send(`{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":3}}`)
	send(`{"jsonrpc":"2.0","id":6,"method":"ping"}`)
	if line := read(); !strings.Contains(line, `"id":6`) {
		t.Fatal(line)
	}
	close(release)
	if line := read(); !strings.Contains(line, `"id":3`) || !strings.Contains(line, "answer") {
		t.Fatal("lost a paid answer", line)
	}
	send(`{"jsonrpc":"2.0","id":9,"method":"ping"}`)
	if line := read(); !strings.Contains(line, `"id":9`) || len(started) != 1 {
		t.Fatal("sent a cancelled call", line, len(started))
	}
	stop()
}

func TestLateApprovalCanBePreparedAgain(t *testing.T) {
	isolated(t)
	orig := now
	defer func() { now = orig }()
	clock := orig()
	now = func() time.Time { return clock }
	var calls atomic.Int32
	engine := dummy(nil)
	engine.send = func(p Peer, _ string, _ time.Duration) (Response, error) {
		calls.Add(1)
		return Response{Peer: p, Answer: "ok"}, nil
	}
	s := &server{mode: "review", active: map[string]pending{}, engine: engine}
	r := newRun(t, "*review max discuss")
	r.Peers = r.Peers[:1]
	input := map[string]string{"run_id": r.ID, "packet_bytes": fmt.Sprint(len(r.Packet)), "packet_sha256": r.Hash, "host_draft": "mine"}
	prepare := func(name string, args map[string]string) map[string]string {
		t.Helper()
		v, err := s.call(name, args)
		must(t, err)
		return map[string]string{"ticket": str(v.(Object)["ticket"]), "approval_sha256": v.(Object)["preview"].(Preview).Digest}
	}
	grant := prepare("prepare_review", input)
	clock = clock.Add(6 * time.Minute)
	if _, err := s.call("send_once", grant); err == nil || !strings.Contains(err.Error(), "prepare") || calls.Load() != 0 {
		t.Fatal("late approval", err, calls.Load())
	}
	changed := map[string]string{"run_id": r.ID, "packet_bytes": input["packet_bytes"], "packet_sha256": r.Hash, "host_draft": "changed"}
	if _, err := s.call("prepare_review", changed); err == nil {
		t.Fatal("changed the draft")
	}
	again := prepare("prepare_review", input)
	if _, err := s.call("send_once", grant); err == nil || calls.Load() != 0 {
		t.Fatal("old approval still works", err)
	}
	if _, err := s.call("prepare_review", input); err == nil {
		t.Fatal("two open previews")
	}
	_, err := s.call("send_once", again)
	must(t, err)
	sent := calls.Load()
	if sent == 0 {
		t.Fatal("not sent")
	}
	claim := map[string]string{"ticket": again["ticket"], "claim": "Is it correct?"}
	late := prepare("prepare_discussion", claim)
	clock = clock.Add(6 * time.Minute)
	if _, err = s.call("send_once", late); err == nil {
		t.Fatal("late discussion")
	}
	_, err = s.call("send_once", prepare("prepare_discussion", claim))
	must(t, err)
	if calls.Load() != 2*sent {
		t.Fatal("unexpected calls", calls.Load())
	}
	if _, err = s.call("prepare_review", input); err == nil {
		t.Fatal("repeated a sent review")
	}
}

func TestNativePlanTableGuards(t *testing.T) {
	isolated(t)
	t.Setenv("CODEX_PERMISSION_PROFILE", "protected")
	orig := now
	defer func() { now = orig }()
	clock := orig()
	now = func() time.Time { return clock }

	var calls atomic.Int32
	s := server{"plan", map[string]pending{}, dummy(func(p Peer, text string) (string, error) {
		calls.Add(1)
		if strings.Contains(text, "Plans: ") {
			return `{"1":{"quality":70},"2":{"quality":70},"3":{"quality":70}}`, nil
		}
		return "reviewer draft", nil
	})}
	type args = map[string]string
	deny := func(tool string, fields args) {
		t.Helper()
		before := calls.Load()
		if _, err := s.call(tool, fields); err == nil || calls.Load() != before {
			t.Fatal("unexpected success or dispatch", tool, fields)
		}
	}
	prepare := func(tool string, fields args) args {
		t.Helper()
		before := calls.Load()
		v, err := s.call(tool, fields)
		must(t, err)
		obj := v.(Object)
		p := obj["preview"].(Preview)
		if calls.Load() != before || p.Digest != p.digest() || len(p.Calls) != 2 {
			t.Fatal("premature dispatch or invalid preview", p)
		}
		if strings.Contains(encode(p), "host opinion") != (p.Stage == "rank" || p.Stage == "score") {
			t.Fatal("wrong round for anonymous host plan")
		}
		return args{"ticket": str(obj["ticket"]), "approval_sha256": p.Digest}
	}
	approve := func(grant args) {
		t.Helper()
		_, err := s.call("send_once", grant)
		must(t, err)
		deny("send_once", grant)
	}

	for _, name := range []string{"prepare_plan_table", "prepare_rank", "prepare_score"} {
		if specs("review")[name] != nil || !strings.Contains(encode(toolList("plan")), name) {
			t.Fatal("incorrect tool list", name)
		}
	}
	for _, invalid := range []string{`[]`, `{"speed":50}`, `{"quality":100,"safety":0}`, `{"\u002fUsers/private":100}`, `{"x":null}`} {
		deny("prepare_plan_table", args{"brief": "sample", "host_draft": "draft", "rubric": invalid})
	}
	in := args{"brief": "sample", "rubric": `{"quality":100}`, "host_draft": "https://private.invalid"}
	deny("prepare_plan_table", in)
	in["host_draft"] = "host opinion"
	first := prepare("prepare_plan_table", in)
	ticket := args{"ticket": first["ticket"]}
	claim := args{"ticket": first["ticket"], "claim": "Can we undo delivery?"}
	score := args{"ticket": first["ticket"], "base": "codex", "combined": "first synthesis"}
	deny("prepare_rank", ticket)
	deny("prepare_score", score)
	approve(first)
	deny("prepare_score", score)
	rank := prepare("prepare_rank", ticket)
	deny("prepare_rank", ticket)
	deny("prepare_discussion", claim)
	deny("prepare_score", score)
	clock = clock.Add(6 * time.Minute)
	deny("send_once", rank)
	deny("prepare_discussion", claim)
	fresh := prepare("prepare_rank", ticket)
	if fresh["approval_sha256"] == rank["approval_sha256"] {
		t.Fatal("expired approval reused")
	}
	approve(fresh)
	deny("prepare_rank", ticket)
	deny("prepare_discussion", claim)
	deny("prepare_score", args{"ticket": first["ticket"], "base": "other", "combined": "plan"})
	deny("prepare_score", args{"ticket": first["ticket"], "base": "codex", "combined": "read /Users/private"})
	old := prepare("prepare_score", score)
	clock = clock.Add(6 * time.Minute)
	deny("send_once", old)
	deny("prepare_score", args{"ticket": first["ticket"], "base": "codex", "combined": "changed synthesis"})
	final := prepare("prepare_score", score)
	deny("send_once", old) // A stale digest consumes the new preview without sending it.
	deny("send_once", final)
	deny("prepare_score", score)
	_, err := s.call("finish", ticket)
	must(t, err)
	deny("send_once", final)
	if calls.Load() != 4 || len(s.active) != 0 {
		t.Fatal("unexpected dispatch or leaked ticket", calls.Load())
	}

	plain := prepare("prepare_plan", args{"brief": "sample", "host_draft": "host opinion"})
	approve(plain)
	deny("prepare_rank", args{"ticket": plain["ticket"]})
	must(t, s.close(plain["ticket"]))
}
