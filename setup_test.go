package main

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func wizardInput(hosts, services, trust, confirm string) string {
	lines := []string{hosts}
	if services != "-" {
		lines = append(lines, services)
	}
	if suffix == "" {
		lines = append(lines, "")
		if hosts == "" || hosts == "all" || strings.Contains(hosts, "claude") {
			lines = append(lines, "") // Decline the sandbox exception.
		}
	}
	lines = append(lines, trust)
	if hosts == "" || hosts == "all" || strings.Contains(hosts, "claude") {
		lines = append(lines, "") // Keep the approvals in Claude Code.
	}
	return strings.Join(append(lines, confirm, ""), "\n")
}

func TestSetupCancelled(t *testing.T) {
	isolated(t)
	for _, input := range []string{"", "invalid\nq\n", wizardInput("all", "y", "TRUST", ""), "claude\n"} {
		var prompt strings.Builder
		_, err := setup(strings.NewReader(input), &prompt, nil)
		if err == nil && !strings.Contains(prompt.String(), "Hosts") {
			t.Fatal("missing host selection")
		}
		if _, err = os.Stat(dataPath()); !os.IsNotExist(err) {
			t.Fatal("cancellation changed installation")
		}
	}
	if _, err := setup(strings.NewReader(""), io.Discard, []string{"--trust-full-access"}); err == nil {
		t.Fatal("unexpected setup argument")
	}
}

func TestSetupSelectionAndHealth(t *testing.T) {
	dir := isolated(t)
	t.Setenv("PATH", dir)
	var log strings.Builder
	in := wizardInput("typo\nclaude, claude", "-", "TRUST", "y")
	_, err := setup(strings.NewReader(in), &log, nil)
	must(t, err)
	if !strings.Contains(log.String(), "Missing") || !strings.Contains(log.String(), "Git") || !strings.Contains(log.String(), "may cost money") || !trustsFullAccess() {
		t.Fatal(log.String())
	}
	status := installationHealth()
	if status["status"] != "ok" || encode(status["hosts"]) != `["claude"]` {
		t.Fatal(status)
	}
	// A second setup must preserve the choice without asking for trust again.
	log.Reset()
	again := "\n\ny\n" // The declined Claude Code choice is offered again.
	if suffix == "" {
		again = "\n" + again // So is the sandbox exception.
	}
	_, err = setup(strings.NewReader(again), &log, nil)
	must(t, err)
	if strings.Contains(log.String(), "Type TRUST to enable") || !trustsFullAccess() {
		t.Fatal("trust was not retained")
	}
	p := filepath.Join(dir, rules["claude"])
	must(t, os.WriteFile(p, []byte("private unrelated data"), 0600))
	if h := installationHealth(); h["status"] != "attention" || strings.Contains(encode(h), "private unrelated data") {
		t.Fatal(h)
	}
	must(t, os.WriteFile(dataPath("pending.json"), []byte("{}"), 0600))
	if installationHealth()["status"] != "pending" {
		t.Fatal("pending change ignored")
	}
}

func TestDiagnosticOptions(t *testing.T) {
	isolated(t)
	if installationHealth()["status"] != "absent" {
		t.Fatal("unexpected installation")
	}
	for _, args := range [][]string{{"--online", "other"}, {"--online", "claude", "codex"}, {"--live", "codex", "claude"}, {"--live", "codex", "codex", "--allow-billing"}, {"--live", "codex", "claude discuss", "--allow-billing"}, {"--allow-billing"}} {
		if _, err := diagnostics(args); err == nil {
			t.Fatal(args)
		}
	}
	if _, err := os.Stat(dataPath()); !os.IsNotExist(err) {
		t.Fatal("invalid input created state")
	}
	for _, tc := range []struct{ tool, command, body, want string }{
		{"claude", "auth status --json", `{"loggedIn":true,"email":"private"}`, "signed in"},
		{"claude", "auth status --json", `{"loggedIn":false}`, "signed out"},
		{"claude", "auth status --json", "not json", "unverified"},
		{"antigravity", "usage --json", `{"status":"SUCCESS","command":{"name":"usage","data":{"private":"private"}}}`, "signed in"},
		{"antigravity", "usage --json", `{"status":"SUCCESS"}`, "unverified"},
		{"codex", "login status", "private", "signed in"},
	} {
		got := authCheck(tc.tool, func(args ...string) (string, error) {
			if strings.Join(args, " ") != tc.command {
				t.Fatal(args)
			}
			return tc.body, nil
		})
		if got != tc.want {
			t.Fatal(got)
		}
		if authCheck(tc.tool, func(...string) (string, error) { return "", errors.New("private") }) != "unverified" {
			t.Fatal("failed check leaked data or claimed success")
		}
	}
}

func TestDiagnosticLiveOnce(t *testing.T) {
	isolated(t)
	t.Setenv("CODEX_PERMISSION_PROFILE", ":danger-full-access")
	calls := 0
	client := dummy(func(p Peer, s string) (string, error) {
		calls++
		if p.Tool != "claude" || p.Effort != "high" || !strings.Contains(s, "design a sample timer") {
			t.Error("unexpected scope")
		}
		if calls > 1 {
			return "", errors.New("network timeout")
		}
		return "private answer", nil
	})
	if _, err := liveCheck("codex", "claude", client); !errors.Is(err, errBlocked) || calls != 0 {
		t.Fatal("no trust")
	}
	_, err := manage("install", []string{"codex", "--trust-full-access"})
	must(t, err)
	result, err := liveCheck("codex", "claude", client)
	must(t, err)
	if result["status"] != "received" || calls != 1 || strings.Contains(encode(result), "private answer") {
		t.Fatal(result)
	}
	if _, err = liveCheck("codex", "claude", client); err == nil || !strings.Contains(err.Error(), "Do not retry") || calls != 2 {
		t.Fatal("uncertain request repeated or ignored")
	}
	files, err := os.ReadDir(dataPath("receipts"))
	must(t, err)
	if len(files) != 1 {
		t.Fatal("missing uncertainty receipt")
	}
	runs, err := os.ReadDir(dataPath("runs"))
	must(t, err)
	if len(runs) != 0 {
		t.Fatal("probe left open runs")
	}
}

// CI passes the executable extracted from a signed archive. Exercise the
// interactive entry point without a source checkout or compilers on PATH.
func TestPackagedSetup(t *testing.T) {
	program := os.Getenv("PENS_TEST_BINARY")
	if program == "" {
		program = filepath.Join(t.TempDir(), "parallel-pens"+suffix)
		if out, err := exec.Command("go", "build", "-o", program, ".").CombinedOutput(); err != nil {
			t.Fatalf("%s %v", out, err)
		}
	}
	dir := isolated(t)
	t.Chdir(dir)
	fixtureClients(t, dir)
	t.Setenv("CODEX_PERMISSION_PROFILE", ":danger-full-access")
	call := func(input string, args ...string) Object {
		t.Helper()
		cmd := exec.Command(program, args...)
		cmd.Stdin = strings.NewReader(input)
		var log strings.Builder
		cmd.Stderr = &log
		b, err := cmd.Output()
		if err != nil {
			t.Fatalf("%v %v %s", args, err, log.String())
		}
		var obj Object
		must(t, json.Unmarshal(b, &obj))
		return obj
	}
	health := func(want, mode string) {
		t.Helper()
		d := call("", "doctor")
		if d["installation"].(Object)["status"] != want || d["active_mode"] != mode {
			t.Fatal(d)
		}
	}
	health("absent", "display-only")
	first := call(wizardInput("", "y", "", "yes"), "setup")
	if len(first["hosts"].([]any)) != 3 || len(first["services"].([]any)) != 2 {
		t.Fatal(first)
	}
	program = str(first["executable"])
	health("ok", "display-only")
	call("", "update", "--trust-full-access")
	health("ok", "trusted-full-access")
	call("", "rollback")
	health("ok", "display-only")
	call("", "uninstall")
	health("absent", "display-only")
}
