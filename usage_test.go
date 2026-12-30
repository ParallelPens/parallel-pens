package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestHelpForEveryCommand(t *testing.T) {
	isolated(t)
	for _, name := range strings.Fields("setup install update rollback uninstall version sandbox doctor verify benchmarks serve parse propose prepare material status prefetch first discuss rank score metrics finish") {
		for _, flag := range []string{"--help", "-h"} {
			text, err := cli([]string{name, flag})
			if s, ok := text.(string); err != nil || !ok || !strings.Contains(s, name) {
				t.Errorf("%s %s: %v %v", name, flag, text, err)
			}
		}
		if !strings.Contains(help, name) {
			t.Error("missing in the overview", name)
		}
	}
	// Asking for help never creates, changes or removes anything.
	if _, err := os.Stat(dataPath()); !os.IsNotExist(err) {
		t.Fatal("help changed local state", err)
	}
	if text, err := cli([]string{"prepare", "--host", "claude", "--help"}); err != nil || !strings.Contains(text.(string), rubricExample) {
		t.Fatal(text, err)
	}
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"first", "--id", "x"}, "-id. See first --help"},
		{[]string{"parse", "--host", "claude", "--shortcut", "*plan", "max"}, "one argument"},
		{[]string{"review", "--host", "claude"}, `unknown command "review"`},
	} {
		if _, err := cli(c.args); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Error(c.args, err)
		}
	}
}

func TestInputShapesAreExplained(t *testing.T) {
	dir := isolated(t)
	file := filepath.Join(dir, "in.json")
	try := func(body string, args ...string) string {
		t.Helper()
		must(t, os.WriteFile(file, []byte(body), 0600))
		if _, err := cli(append(args, "--input-file", file)); err != nil {
			return err.Error()
		}
		return ""
	}
	prepare := []string{"prepare", "--host", "claude", "--shortcut", "*plan table"}
	for body, want := range map[string]string{
		`{"brief":"x","rubric":[{"name":"safety","weight":100}]}`: rubricExample,
		`{"brief":"x","rubric":{"safety":"100"}}`:                 rubricExample,
		`{"brief":"x","rubric":{"safety":90}}`:                    rubricExample,
		`{"brief":"x"}`:                                           rubricExample,
		`{"question":"x"}`:                                        "See prepare --help",
	} {
		if got := try(body, prepare...); !strings.Contains(got, want) {
			t.Errorf("%s: %s", body, got)
		}
	}
	if got := try(`{"brief":"x","rubric":{"safety":100}}`, "prepare", "--host", "claude", "--shortcut", "*plan"); !strings.Contains(got, "needs table") {
		t.Error(got)
	}
	if runs, _ := os.ReadDir(dataPath("runs")); len(runs) != 0 {
		t.Fatal("saved a refused request")
	}
	r := newRun(t, "*review table")
	if got := try(`{"host_draft":"x","host_plan":"y","scores":[50]}`, "first", "--run", r.ID); !strings.Contains(got, "scores must map") {
		t.Error(got)
	}
	if got := try(`{"host_draft":"x","host_plan":"y","scores":{"speed":50}}`, "first", "--run", r.ID); !strings.Contains(got, "exactly these criteria: safety, time") {
		t.Error(got)
	}
}

func TestRefusedShortcutsAreExplained(t *testing.T) {
	const send = "send exactly this: "
	for line, want := range map[string]string{
		"Can you look for improvements?\nJust use the commands we have. No need for more.\n\n*plan max discuss table": send + "*plan max discuss table",
		"Run \\*plan max  discuss table on the parser, private-name":                                                  send + "*plan max discuss table",
		"*review it please":        send + "*review",
		"*plan max discuss table.": send + "*plan max discuss table",
		"*plan fast":               `"fast" is not an option`,
		"*plan claude":             "current host",
		"*plan sol medium":         "sol does not support medium",
		"*plan discuss high":       "directly after the name",
		"*review max codex":        "max already selects",
		"*review codex max":        "max already selects",
		"*review max auto":         "max already selects",
		"*review codex codex":      "already selected",
		"*review codex astra":      "already selected",
		"*plan table table":        "table appears twice",
		"*plan and then *review":   "more than one shortcut",
		"plan this for me":         "has to contain *plan or *review",
	} {
		if _, err := parse("claude", line); err == nil {
			t.Fatal("recognition changed", line)
		}
		for _, action := range []string{"parse", "prepare"} {
			_, err := cli([]string{action, "--host", "claude", "--shortcut", line})
			if !errors.Is(err, errCommand) || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), "private-name") {
				t.Errorf("%s %q: %v", action, line, err)
				continue
			}
			// A suggestion has to work when the user sends it.
			if _, exact, ok := strings.Cut(err.Error(), send); ok {
				if _, err := parse("claude", exact); err != nil {
					t.Error("suggested a command that fails", exact)
				}
			}
		}
	}
	if _, err := cli([]string{"propose", "--host", "claude", "--shortcut", "Should we *review?"}); !errors.Is(err, errCommand) || !strings.Contains(err.Error(), "If this was a request") {
		t.Error(err)
	}
	if _, err := cli([]string{"parse", "--host", "chatgpt", "--shortcut", "*plan"}); err == nil || !strings.Contains(err.Error(), "--host codex, claude or antigravity") {
		t.Error(err)
	}
}
