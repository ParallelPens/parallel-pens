package main

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestReceiptKeepsPaidAnswer(t *testing.T) {
	p := Peer{Tool: "claude", Family: "fable", Model: "claude-fable-5-2"}
	for data, mismatch := range map[string]bool{
		`{"result":"ok","model":"claude-fable-5-2"}`:                                                          false,
		`{"result":"ok","model":"claude-fable-5-2-20261101"}`:                                                 false,
		`{"result":"ok","model":"claude-fable-5-2[1m]"}`:                                                      false,
		`{"result":"ok","modelUsage":{"claude-fable-5-2[1m]":{},"claude-haiku-5":{}}}`:                        false,
		`{"result":"ok","model":"claude-fable-5-2","modelUsage":{"claude-fable-5":{},"claude-fable-5-2":{}}}`: false,
		`{"result":"ok","model":"claude-fable-5-2","modelUsage":{"claude-fable-5":{}}}`:                       true,
		`{"result":"ok","model":"claude-opus-5-5"}`:                                                           true,
		`{"result":"ok","modelUsage":{"claude-fable-5-20260101":{}}}`:                                         true,
		`{"result":"ok"}`: true,
	} {
		r, err := receipt(p, data, "")
		if err != nil || r.Answer != "ok" || (r.Warning != "") != mismatch {
			t.Errorf("%s: %+v %v", data, r, err)
		}
	}
	for tool, data := range map[string]string{
		"codex":       `{"type":"turn.completed","model":"gpt-9-other"}`,
		"antigravity": `{"event":"init","init":{"model":"gemini-9"}}` + "\n" + `{"event":"result","result":{"status":"SUCCESS","response":"ok"}}`,
	} {
		r, err := receipt(Peer{Tool: tool, Model: "asked"}, data, "ok")
		if err != nil || r.Answer != "ok" || !strings.Contains(r.Warning, "asked") {
			t.Error(tool, r, err)
		}
	}
	for _, data := range []string{`{"result":""}`, `{"is_error":true,"result":"no"}`, `broken`} {
		if _, err := receipt(p, data, ""); err == nil {
			t.Error("accepted", data)
		}
	}
}

func shellClient(t *testing.T, dir, name, script string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("POSIX process fixture")
	}
	p := filepath.Join(dir, name)
	must(t, os.MkdirAll(dir, 0700))
	must(t, os.WriteFile(p, []byte("#!/bin/sh\n"+script+"\n"), 0700))
	return p
}

func TestFailureReasons(t *testing.T) {
	dir := t.TempDir()
	for script, want := range map[string]string{
		`echo "Error: usage limit reached, private detail" >&2; exit 1`:               "usage limit",
		`echo '{"is_error":true,"result":"You have hit your session limit"}'; exit 1`: "usage limit",
		`echo "error: unknown option '--safe-mode'" >&2; exit 2`:                      "option",
		`echo "Please run /login" >&2; exit 1`:                                        "sign",
		`echo "getaddrinfo ENOTFOUND api.example" >&2; exit 1`:                        "connection",
		`echo "something with a private detail" >&2; exit 7`:                          "exit code 7",
		`head -c 5000000 /dev/zero`:                                                   "too large",
		`exec sleep 5`:                                                                "timed out",
	} {
		p := shellClient(t, dir, "client", script)
		wait := 20 * time.Second
		if want == "timed out" {
			wait = 700 * time.Millisecond
		}
		_, err := clientRun(dir, p, "x", wait)
		if err == nil || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), "private") || errors.Is(err, errNotSent) {
			t.Errorf("%s: %v", script, err)
		}
	}
	if _, err := clientRun(dir, filepath.Join(dir, "absent"), "x", time.Second); !errors.Is(err, errNotSent) {
		t.Error("a client that never started counts as sent", err)
	}
}

func TestNeverStartedStaysUnsent(t *testing.T) {
	isolated(t)
	broken := true
	e := dummy(func(p Peer, _ string) (string, error) {
		if broken && p.Tool == "claude" {
			return "", errNotSent
		}
		return "ok", nil
	})
	r := newRun(t, "*plan")
	first := Submission{HostDraft: "draft"}
	runStage(t, e, r, "first", first)
	if a := r.Stages["first"].Attempts; !strings.Contains(encode(a), `"unsent"`) || strings.Contains(encode(a), `"unknown"`) {
		t.Fatal(encode(a))
	}
	broken = false
	p, err := e.preview(r, "first", first)
	must(t, err)
	if len(p.Calls) != 1 || p.Calls[0].Peer.Tool != "claude" {
		t.Fatal("cannot retry a client that never started")
	}
}

func TestStatusExplainsFailure(t *testing.T) {
	isolated(t)
	e := dummy(func(Peer, string) (string, error) { return "", errors.New("usage limit reached") })
	r := newRun(t, "*plan")
	runStage(t, e, r, "first", Submission{HostDraft: "draft"})
	if s := encode(r.redacted()); !strings.Contains(s, "usage limit") || !strings.Contains(s, "unknown") {
		t.Fatal(s)
	}
}

func TestAnswerSurvivesFailedSave(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("directory permissions")
	}
	isolated(t)
	var r *Run
	e := dummy(func(Peer, string) (string, error) {
		return "paid answer", os.Chmod(runDir(r.ID), 0500)
	})
	r = newRun(t, "*plan")
	defer os.Chmod(runDir(r.ID), 0700)
	p, err := e.preview(r, "first", Submission{HostDraft: "draft"})
	must(t, err)
	err = e.dispatch(r, p, p.Digest)
	if !errors.Is(err, errUnsaved) {
		t.Fatal(err)
	}
	if out, err := r.result("first"); err != nil || strings.Count(encode(out), "paid answer") != 2 {
		t.Fatal("lost a paid answer", out, err)
	}
}
