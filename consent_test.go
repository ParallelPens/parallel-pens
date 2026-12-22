package main

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type discard struct{ bytes.Buffer }

func (*discard) Close() error { return nil }

func TestMissingTerminalIsNotARefusal(t *testing.T) {
	dir := isolated(t)
	fixtureClients(t, dir)
	saved := openTerminal
	defer func() { openTerminal = saved }()
	openTerminal = func() (io.ReadCloser, io.WriteCloser, error) { return nil, nil, errors.New("no terminal") }
	r := newRun(t, "*plan max")
	draft := filepath.Join(dir, "draft.json")
	must(t, os.WriteFile(draft, []byte(`{"host_draft":"mine"}`), 0600))
	statuses := func() string {
		t.Helper()
		saved, release, err := openRun(r.ID)
		must(t, err)
		defer release()
		return encode(saved.redacted())
	}
	first := func() error {
		_, err := cli([]string{"first", "--run", r.ID, "--input-file", draft})
		return err
	}
	if err := first(); err == nil || !strings.Contains(err.Error(), "own terminal") {
		t.Fatal("no way forward", err)
	}
	if s := statuses(); strings.Count(s, "unsent") != 2 {
		t.Fatal("a missing terminal closed the run", s)
	}
	openTerminal = func() (io.ReadCloser, io.WriteCloser, error) {
		return io.NopCloser(strings.NewReader("no\n")), &discard{}, nil
	}
	if err := first(); !errors.Is(err, errDeclined) {
		t.Fatal(err)
	}
	if s := statuses(); strings.Count(s, "blocked") != 2 {
		t.Fatal("a refusal must be final", s)
	}
}
