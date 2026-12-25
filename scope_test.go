package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func scopeRepo(t *testing.T) (func(...string) string, func(string, string)) {
	t.Helper()
	dir := isolated(t)
	t.Chdir(dir)
	run := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.com"}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatal(args, string(out))
		}
		return strings.TrimSpace(string(out))
	}
	run("init", "-q")
	return run, func(p, body string) {
		t.Helper()
		must(t, os.MkdirAll(filepath.Dir(p), 0700))
		must(t, os.WriteFile(p, []byte(body), 0600))
	}
}

func TestUnsuitableExtraFilesAreSkipped(t *testing.T) {
	run, write := scopeRepo(t)
	secret := "key = \"sk_live_" + strings.Repeat("aB3", 8) + "\"\n"
	write("main.go", "before\n")
	write("lib/caller.go", "useful\n")
	write("lib/big.go", strings.Repeat("x\n", limit/2+1))
	write("lib/live.go", secret)
	write("lib/fixed.go", secret)
	want := []string{"lib/big.go", "lib/live.go", "lib/fixed.go"}
	if runtime.GOOS != "windows" {
		must(t, os.Symlink("caller.go", "lib/link.go"))
		want = append(want, "lib/link.go")
	}
	run("add", ".")
	run("commit", "-qm", "base")
	write("main.go", "after\n")
	write("lib/fixed.go", "clean\n")
	c, err := parse("codex", "*review")
	must(t, err)
	r, err := prepare(c, Input{Brief: "inspect", Files: []string{"main.go"}, Dirs: []string{"lib"}})
	must(t, err)
	if !strings.Contains(r.Packet, "useful") || strings.Contains(r.Packet, "sk_live_") || len(r.Skipped) != len(want) {
		t.Fatal(encode(r.Skipped))
	}
	for _, name := range want {
		if r.Skipped[name] == "" || strings.Contains(r.Packet, name) || !strings.Contains(encode(r.summary()), name) {
			t.Error("not reported", name)
		}
		// A file the user named is never dropped silently.
		if _, err := prepare(c, Input{Brief: "inspect", Files: []string{name}}); err == nil || !strings.Contains(err.Error(), name) {
			t.Error("not named", name, err)
		}
	}
	for _, name := range []string{"absent.go", "token.go", "../up.go"} {
		if _, err := prepare(c, Input{Brief: "inspect", Files: []string{name}}); err == nil || !strings.Contains(err.Error(), name) {
			t.Error("not named", name, err)
		}
	}
}

func TestGitStaysLocal(t *testing.T) {
	run, write := scopeRepo(t)
	write("main.go", "first\n")
	run("add", ".")
	run("commit", "-qm", "one")
	write("main.go", "second\n")
	run("commit", "-qam", "two")
	source, _ := filepath.Abs(".")
	c, err := parse("codex", "*review")
	must(t, err)

	// Another repository in the environment must not be compared.
	other := t.TempDir()
	run("init", "-q", other)
	t.Setenv("GIT_DIR", filepath.Join(other, ".git"))
	t.Setenv("GIT_WORK_TREE", other)
	r, err := prepare(c, Input{Brief: "inspect", Files: []string{"main.go"}, Base: "HEAD~1"})
	must(t, err)
	if !strings.Contains(r.Packet, "-first") {
		t.Fatal("compared with another repository", r.Packet)
	}
	os.Unsetenv("GIT_DIR")
	os.Unsetenv("GIT_WORK_TREE")

	if runtime.GOOS != "windows" {
		marker := filepath.Join(other, "ran")
		hook := filepath.Join(other, "monitor")
		must(t, os.WriteFile(hook, []byte("#!/bin/sh\n: > '"+marker+"'\n"), 0700))
		run("config", "core.fsmonitor", hook)
		_, err = prepare(c, Input{Brief: "inspect", Files: []string{"main.go"}, Dirs: []string{"."}})
		must(t, err)
		if _, err = os.Stat(marker); err == nil {
			t.Fatal("ran a program from the repository's configuration")
		}
		run("config", "--unset", "core.fsmonitor")
	}

	run("config", "uploadpack.allowFilter", "true")
	clone := filepath.Join(t.TempDir(), "partial")
	run("clone", "-q", "--filter=blob:none", "file:///"+strings.TrimPrefix(filepath.ToSlash(source), "/"), clone)
	t.Chdir(clone)
	missing := func() string { return run("rev-list", "--objects", "--all", "--missing=print") }
	before := missing()
	if !strings.Contains(before, "?") {
		t.Skip("this Git version made a full clone")
	}
	if _, err = prepare(c, Input{Brief: "inspect", Files: []string{"main.go"}, Base: "HEAD~1"}); err == nil || !strings.Contains(err.Error(), "main.go") || !strings.Contains(err.Error(), "download") {
		t.Fatal("no explanation", err)
	}
	if missing() != before {
		t.Fatal("contacted the remote")
	}
	_, err = prepare(c, Input{Brief: "inspect", Files: []string{"main.go"}})
	must(t, err)
}
