package main

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// Type the one-use code from the prompt, or the given answer.
type typist struct {
	screen *bytes.Buffer
	answer string
	line   io.Reader
}

func (t *typist) Read(p []byte) (int, error) {
	if t.line == nil {
		if t.answer == "" {
			t.answer = regexp.MustCompile(`type (\S+) and press Return`).FindStringSubmatch(t.screen.String())[1]
		}
		t.line = strings.NewReader(t.answer + "\n")
	}
	return t.line.Read(p)
}
func (*typist) Close() error { return nil }

func answerWith(t *testing.T, answer string) *bytes.Buffer {
	t.Helper()
	saved, screen := openTerminal, &discard{}
	t.Cleanup(func() { openTerminal = saved })
	openTerminal = func() (io.ReadCloser, io.WriteCloser, error) {
		return &typist{screen: &screen.Buffer, answer: answer}, screen, nil
	}
	return &screen.Buffer
}
func unixOnly(t *testing.T) {
	t.Helper()
	if suffix != "" {
		t.Skip("Claude Code has no shell sandbox on Windows")
	}
}
func writeSettings(t *testing.T, text string) {
	t.Helper()
	must(t, os.MkdirAll(filepath.Dir(claudeSettings()), 0700))
	must(t, os.WriteFile(claudeSettings(), []byte(text), 0640))
}
func readSettings(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(claudeSettings())
	must(t, err)
	return string(b)
}

func TestExceptionsNameOnlyReviewCommands(t *testing.T) {
	isolated(t)
	list := exclusions()
	for _, s := range list {
		if !strings.HasPrefix(s, commandLink()+" ") || strings.Count(s, "*") != 1 || !strings.HasSuffix(s, " *") {
			t.Fatal("pattern is wider than one command", s)
		}
	}
	for _, name := range strings.Fields("setup install update rollback uninstall sandbox serve verify") {
		if slices.Contains(unsandboxed, name) {
			t.Fatal("must stay in the sandbox", name)
		}
	}
	// A command that stores or sends a run must not be forgotten either.
	for _, name := range strings.Fields("doctor prepare prefetch first discuss rank score status material metrics finish benchmarks") {
		if !slices.Contains(unsandboxed, name) {
			t.Fatal("missing", name)
		}
	}
}

func TestExceptionEditsKeepUserSettings(t *testing.T) {
	isolated(t)
	for _, text := range []string{
		"",
		"{}",
		"{ }\n",
		`{"model":"opus"}`,
		"{\n  \"model\": \"opus\",\n  \"note\": \"a } b { \\\" \\u00e9 é\"\n}\n",
		"{\r\n  \"model\": \"opus\"\r\n}\r\n",
		"{\n  \"hooks\": {\"sandbox\": {\"excludedCommands\": [\"decoy\"]}},\n  \"sandbox\": {}\n}\n",
		"{\n\t\"sandbox\": {\n\t\t\"enabled\": true,\n\t\t\"network\": {\"allowLocalBinding\": true}\n\t}\n}\n",
		`{"sandbox":{"excludedCommands":[]}}`,
		"{\n  \"sandbox\": {\n    \"excludedCommands\": [\n      \"docker compose *\"\n    ],\n    \"enabled\": true\n  },\n  \"big\": 12345678901234567890\n}\n",
	} {
		added, err := editExclusions(text, true)
		must(t, err)
		var c claudeConfig
		must(t, json.Unmarshal([]byte(added), &c))
		for _, s := range exclusions() {
			if !slices.Contains(c.Sandbox.Excluded, s) {
				t.Fatal("missing", s, added)
			}
		}
		// Every original line outside the list survives as it was.
		for _, part := range []string{`"model": "opus"`, `"a } b { \" \u00e9 é"`, `"decoy"`, `"docker compose *"`, "12345678901234567890", "\t\t\"enabled\": true,\n\t\t\"network\": {\"allowLocalBinding\": true}\n\t}"} {
			if strings.Contains(text, part) && !strings.Contains(added, part) {
				t.Fatalf("lost %s in %s", part, added)
			}
		}
		if again, err := editExclusions(added, true); err != nil || again != added {
			t.Fatal("not repeatable", err)
		}
		removed, err := editExclusions(added, false)
		must(t, err)
		if strings.Contains(removed, "parallel-pens") {
			t.Fatal(removed)
		}
		if strings.Contains(text, "docker") && removed != text {
			t.Fatalf("round trip changed the file\n%s\n%s", text, removed)
		}
	}
	for _, text := range []string{"[]", "null", "// comment\n{}", `{"sandbox":true}`, `{"sandbox":{"excludedCommands":"docker *"}}`, `{"sandbox":{"excludedCommands":[1]}}`, `{"sandbox":{},"sandbox":{}}`, `{"a":1`} {
		if out, err := editExclusions(text, true); err == nil {
			t.Fatal("accepted", text, out)
		}
	}
}

func TestOnlyTheUserAddsTheException(t *testing.T) {
	unixOnly(t)
	isolated(t)
	add := func() error { _, err := cli([]string{"sandbox", "claude"}); return err }
	if err := add(); err == nil || !strings.Contains(err.Error(), "update --link") {
		t.Fatal("needs the managed link", err)
	}
	_, err := manage("install", []string{"claude", "--link"})
	must(t, err)
	writeSettings(t, "{\n  \"model\": \"opus\"\n}\n")
	original := readSettings(t)
	t.Setenv("CLAUDECODE", "1")
	answerWith(t, "")
	if err := add(); err == nil || !strings.Contains(err.Error(), "own terminal") {
		t.Fatal("an agent added its own exception", err)
	}
	t.Setenv("CLAUDECODE", "")
	answerWith(t, "yes")
	if err := add(); err == nil || !strings.Contains(err.Error(), "nothing changed") || readSettings(t) != original {
		t.Fatal("changed without the code", err)
	}
	screen := answerWith(t, "")
	must(t, add())
	if !strings.Contains(screen.String(), claudeSettings()) || !strings.Contains(screen.String(), exclusions()[0]) {
		t.Fatal("the user could not see the change", screen)
	}
	st, err := os.Stat(claudeSettings())
	must(t, err)
	if !hasExclusions() || st.Mode().Perm() != 0640 || !strings.Contains(readSettings(t), "\"model\": \"opus\"\n}\n") {
		t.Fatal(st.Mode(), readSettings(t))
	}
	screen.Reset()
	must(t, add())
	if screen.Len() != 0 {
		t.Fatal("asked again for an existing exception")
	}
	_, err = cli([]string{"sandbox", "claude", "--remove"})
	must(t, err)
	if strings.Contains(readSettings(t), "parallel-pens") {
		t.Fatal("exception survived removal")
	}
	for _, args := range [][]string{{"sandbox"}, {"sandbox", "codex"}, {"sandbox", "claude", "--yes"}, {"sandbox", "claude", "--remove", "x"}} {
		if _, err := cli(args); err == nil {
			t.Fatal(args)
		}
	}
}

func TestExceptionFollowsLinkedSettings(t *testing.T) {
	unixOnly(t)
	dir := isolated(t)
	target := filepath.Join(dir, "dotfiles.json")
	must(t, os.WriteFile(target, []byte("{}"), 0600))
	must(t, os.MkdirAll(filepath.Dir(claudeSettings()), 0700))
	must(t, os.Symlink(target, claudeSettings()))
	changed, err := setExclusions(true)
	must(t, err)
	if n, _ := inspect(claudeSettings()); !changed || n.Kind != "link" || !hasExclusions() {
		t.Fatal("replaced the link", n)
	}
	must(t, os.Remove(target))
	if _, err := setExclusions(true); err == nil {
		t.Fatal("wrote through a broken link")
	}
}

func TestUninstallRemovesTheException(t *testing.T) {
	unixOnly(t)
	isolated(t)
	_, err := manage("install", []string{"claude", "--link"})
	must(t, err)
	writeSettings(t, `{"sandbox":{"excludedCommands":["docker compose *"]}}`)
	_, err = setExclusions(true)
	must(t, err)
	_, err = manage("update", []string{"--trust-full-access"})
	must(t, err)
	_, err = manage("rollback", nil)
	must(t, err)
	if !hasExclusions() {
		t.Fatal("rolling back an update keeps the command link and its exception")
	}
	out, err := manage("uninstall", nil)
	must(t, err)
	if out["claude_sandbox"] != "exceptions removed" || strings.Contains(readSettings(t), "parallel-pens") || !strings.Contains(readSettings(t), "docker compose *") {
		t.Fatal(out, readSettings(t))
	}
}

// Stand in for the sandbox: the run folder is readable and not writable.
func TestBlockedShellStopsBeforeAskingAnything(t *testing.T) {
	unixOnly(t)
	if os.Getuid() == 0 {
		t.Skip("root can write anywhere")
	}
	isolated(t)
	_, err := manage("install", []string{"claude", "--link"})
	must(t, err)
	if doctor()["state"] != "ready" {
		t.Fatal("a fresh installation is ready")
	}
	must(t, privateDir(dataPath("runs")))
	must(t, os.Chmod(dataPath("runs"), 0500))
	t.Cleanup(func() { os.Chmod(dataPath("runs"), 0700) })
	screen := answerWith(t, "")
	id := strings.Repeat("a", 48)
	for _, args := range [][]string{
		{"prepare", "--host", "claude", "--shortcut", "*plan codex", "--input-file", "missing"},
		{"first", "--run", id}, {"status", "--run", id}, {"finish", "--run", id},
		{"benchmarks", "planning"}, {"doctor", "--live", "claude", "codex", "--allow-billing"},
	} {
		if _, err := cli(args); err == nil || !strings.Contains(err.Error(), "nothing was read or sent") {
			t.Fatal(args, err)
		}
	}
	if screen.Len() != 0 {
		t.Fatal("asked for approval that could not be used")
	}
	if _, err := cli([]string{"parse", "--host", "claude", "--shortcut", "*plan codex"}); err != nil {
		t.Fatal("parsing needs no storage", err)
	}
	// The skill follows the last step. Earlier ones depend on the installed clients.
	advice := func() string {
		d := doctor()
		steps := d["next_steps"].([]string)
		return str(d["state"]) + " " + steps[len(steps)-1]
	}
	t.Setenv("CLAUDECODE", "")
	if s := advice(); !strings.HasPrefix(s, "blocked") || strings.Contains(s, "Claude Code") {
		t.Fatal(s)
	}
	t.Setenv("CLAUDECODE", "1")
	if s := advice(); !strings.Contains(s, commandLink()+" sandbox claude") {
		t.Fatal("missing one-time setup", s)
	}
	_, err = setExclusions(true)
	must(t, err)
	if s := advice(); strings.Contains(s, "sandbox claude") || !strings.Contains(s, "Run it on its own as "+commandLink()) {
		t.Fatal("missing command form", s)
	}
}

func TestSetupOffersTheException(t *testing.T) {
	unixOnly(t)
	for answer, want := range map[string]bool{"": false, "y": true} {
		isolated(t)
		var log strings.Builder
		_, err := setup(strings.NewReader("claude\n\n"+answer+"\n\n\ny\n"), &log, nil)
		must(t, err)
		if hasExclusions() != want || !strings.Contains(log.String(), "with your normal access") || trustsFullAccess() {
			t.Fatal(answer, log.String())
		}
	}
	// Without the link there is no command for the exception to name.
	isolated(t)
	var log strings.Builder
	_, err := setup(strings.NewReader("claude\nn\n\n\ny\n"), &log, nil)
	must(t, err)
	if strings.Contains(log.String(), "exception") {
		t.Fatal(log.String())
	}
}
