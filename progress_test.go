package main

import (
	"errors"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestStatusWhileReviewersAnswer(t *testing.T) {
	isolated(t)
	r := newRun(t, "*plan")
	var calls atomic.Int32
	answered, release := make(chan struct{}), make(chan struct{})
	e := dummy(func(p Peer, _ string) (string, error) {
		calls.Add(1)
		if p.Tool == "claude" {
			defer close(answered)
			return "private answer", nil
		}
		<-release
		return "", errors.New("lost response")
	})
	status := func() string {
		t.Helper()
		out, err := cli([]string{"status", "--run", r.ID})
		must(t, err)
		if strings.Contains(encode(out), "private answer") {
			t.Fatal("status showed an answer")
		}
		return encode(out)
	}
	open, done, err := openRun(r.ID)
	must(t, err)
	// The other command is still at its approval question.
	if s := status(); !strings.Contains(s, `"busy":true`) || !strings.Contains(s, "waiting for your approval") {
		t.Fatal(s)
	}
	p, err := e.preview(open, "prefetch", Submission{})
	must(t, err)
	sent := make(chan error)
	go func() { sent <- e.dispatch(open, p, p.Digest) }()
	<-answered
	for end := time.Now().Add(5 * time.Second); !strings.Contains(status(), `"received"`); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("no progress", status())
		}
	}
	if s := status(); !strings.Contains(s, `"busy":true`) || strings.Count(s, `"waiting"`) != 1 || strings.Contains(s, "unknown") {
		t.Fatal(s)
	}
	for _, stage := range []string{"first", "finish"} {
		if _, err := cli([]string{stage, "--run", r.ID}); !errors.Is(err, errBusy) || !strings.Contains(err.Error(), "still answering") {
			t.Fatal(stage, err)
		}
	}
	close(release)
	must(t, <-sent)
	done()
	// The durable record keeps its cautious wording once the command has ended.
	if s := status(); strings.Contains(s, "busy") || !strings.Contains(s, `"received"`) || !strings.Contains(s, `"unknown"`) {
		t.Fatal(s)
	}
	if _, err := os.Stat(progressFile(r.ID)); !os.IsNotExist(err) {
		t.Fatal("left progress behind", err)
	}
	if calls.Load() != 2 {
		t.Fatal("unexpected calls", calls.Load())
	}
}

func TestInterruptedSendLeavesNoFalseProgress(t *testing.T) {
	isolated(t)
	r := newRun(t, "*plan")
	must(t, save(progressFile(r.ID), Object{"delivery": Object{}, "stage": "first"}))
	_, done, err := openRun(r.ID)
	must(t, err)
	defer done()
	if s := encode(progress(r.ID)); strings.Contains(s, "still answering") {
		t.Fatal(s)
	}
}
