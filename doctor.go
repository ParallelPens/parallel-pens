package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"
)

func clientPaths() (map[string]string, []string) {
	paths := map[string]string{}
	var found []string
	for _, h := range hosts {
		p, err := executable(h)
		if err != nil {
			paths[h] = "missing"
		} else {
			paths[h] = p
			found = append(found, h)
		}
	}
	return paths, found
}

func gitPath() string {
	if p, err := exec.LookPath("git"); err == nil {
		return p
	}
	return "missing"
}

func prerequisiteNotes(paths map[string]string, git string) []string {
	var missing []string
	for _, h := range hosts {
		if paths[h] == "missing" {
			if h == "antigravity" {
				h = "agy (Antigravity)"
			}
			missing = append(missing, h)
		}
	}
	notes := []string{}
	if len(missing) > 0 {
		notes = append(notes, "Missing on this machine or PATH: "+strings.Join(missing, ", ")+". Install and sign in to each CLI you want to use as a peer.")
		notes = append(notes, "Bare *plan and *review use both other clients. With one peer, name it explicitly, for example *review codex from Claude Code.")
	}
	if git == "missing" {
		notes = append(notes, "Install Git for code reviews. Text-only requests can still run.")
	}
	return notes
}

func doctor() Object {
	paths, _ := clientPaths()
	git := gitPath()
	d := currentAccess()
	status := installationHealth()
	notes := prerequisiteNotes(paths, git)
	switch status["status"] {
	case "absent":
		notes = append(notes, "Run setup to select hosts and configure shortcuts.")
	case "pending":
		notes = append(notes, "Run update to recover the interrupted operation, then check doctor again.")
	case "attention":
		notes = append(notes, "Inspect the installation issues before making changes. Preserve any customized files.")
	}
	if d.source == "unverified" {
		notes = append(notes, "Cannot verify Antigravity Desktop permissions. Check the current chat and app version.")
	} else if d.mode == accessBlocked && !trustsFullAccess() {
		notes = append(notes, "Full access is display-only. Use setup to review the optional trust setting.")
	}
	notes = append(notes, keyWarnings(func(tool string) bool { return paths[tool] != "missing" })...)
	state := "ready"
	if !stateWritable() {
		state = "blocked"
		hint := sandboxHelp()
		services, _ := status["services"].([]string)
		if d.mode == prompted && status["status"] == "ok" && os.Getenv("CODEX_PERMISSION_PROFILE") != "" && slices.Contains(services, "plan") {
			hint = "Use the native parallel_pens_plan service directly for *plan max discuss and *plan max discuss table. Other CLI commands may need separate permission."
		}
		notes = append(notes, "This shell cannot save a run or reach the reviewers. "+hint)
	}
	out := Object{
		"version": version, "state": state, "git": git, "clients": paths, "login": "not checked offline",
		"full_access": fullAccessStatus(), "claude_code": claudeCodeStatus(), "active_mode": d.mode, "home": dataPath(),
		"installation": status, "next_steps": notes,
	}
	if d.source != "" {
		out["antigravity_preset"] = d.source
	}
	return out
}

func matchesBinary(program, digest string) bool {
	st, err := os.Lstat(program)
	if err != nil || !st.Mode().IsRegular() || st.Size() > 128<<20 || !private(program, st) {
		return false
	}
	if _, err = exec.LookPath(program); err != nil {
		return false
	}
	f, err := os.Open(program)
	if err != nil {
		return false
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(f, 128<<20))
	return err == nil && n == st.Size() && hex.EncodeToString(h.Sum(nil)) == digest
}

// Consult only the known installation paths. Never emit private file contents
// or execute an installed binary to determine its health.
func installationHealth() Object {
	if _, err := os.Lstat(dataPath("pending.json")); !errors.Is(err, os.ErrNotExist) {
		return Object{"status": "pending"}
	}
	var m Manifest
	err := loadFile(dataPath("installed.json"), &m)
	if errors.Is(err, os.ErrNotExist) || err == nil && len(m.Batches) == 0 && len(m.Versions) == 0 && len(m.Hosts) == 0 {
		return Object{"status": "absent"}
	}
	invalid := Object{"status": "attention", "issues": []string{"invalid or unsafe installation record"}}
	if err != nil || len(m.Batches) == 0 || len(m.Batches) != len(m.Versions) || len(m.Hosts) == 0 {
		return invalid
	}
	digest := m.Versions[len(m.Versions)-1]
	if raw, err := hex.DecodeString(digest); err != nil || len(raw) != sha256.Size {
		return invalid
	}
	dir := dataPath("versions", digest)
	program := filepath.Join(dir, "parallel-pens"+suffix)
	var issues []string
	if !matchesBinary(program, digest) {
		issues = append(issues, "installed executable missing, changed or inaccessible")
	}
	managed := latest(m)
	check := func(path, label string) {
		want, ok := managed[path]
		actual, err := inspect(path)
		if ok && err == nil {
			if want == actual {
				return
			}
			if edited, missing := drift(want.Body, actual.Body); actual.Kind == "file" && hasSection(want.Body) && !edited && !missing {
				return
			}
		}
		issues = append(issues, label+" missing, changed or inaccessible")
	}
	dirs := []string{skillDirs["codex"]}
	for _, host := range m.Hosts {
		if !slices.Contains(hosts, host) {
			return invalid
		}
		p := filepath.Join(home(), rules[host])
		if host == "codex" {
			p = filepath.Join(codexHome(), "AGENTS.md")
		} else {
			dirs = append(dirs, skillDirs[host])
		}
		check(p, host+" instructions")
	}
	for _, folder := range dirs {
		p := filepath.Join(home(), folder, "cross-model")
		if suffix != "" {
			p = filepath.Join(p, "SKILL.md")
		}
		check(p, folder+" skill")
	}
	if len(m.Services) > 0 {
		check(filepath.Join(codexHome(), "config.toml"), "Codex services")
	}
	for _, p := range []string{dataPath(trustFile), dataPath(claudeTrustFile), commandLink()} {
		if _, owned := managed[p]; owned {
			check(p, filepath.Base(p))
		}
	}
	for name, want := range map[string]string{"SKILL.md": strings.ReplaceAll(skill, "@PROGRAM@", program), "models.json": string(defaults)} {
		file, err := inspect(filepath.Join(dir, "cross-model", name))
		if err != nil || file.Kind != "file" || file.Body != want {
			issues = append(issues, name+" missing or differs from this build")
		}
	}
	out := Object{"status": "ok", "hosts": m.Hosts, "services": m.Services, "executable": program}
	if len(issues) > 0 {
		sort.Strings(issues)
		out["status"] = "attention"
		out["issues"] = issues
	}
	return out
}

func diagnostics(args []string) (any, error) {
	if len(args) == 0 {
		return doctor(), nil
	}
	if len(args) == 4 && args[0] == "--live" && args[3] == "--allow-billing" {
		return liveCheck(args[1], args[2], production())
	}
	if args[0] != "--online" || len(args) > 2 || len(args) == 2 && !slices.Contains(hosts, args[1]) {
		return nil, errors.New("use doctor, doctor --online [codex|claude|antigravity], or doctor --live HOST PEER --allow-billing")
	}
	tools := hosts
	if len(args) == 2 {
		tools = args[1:]
	}
	out := doctor()
	dir, err := os.MkdirTemp("", "pens-doctor-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	if path := str(out["git"]); path != "missing" {
		// A launcher can exist on PATH even when its toolchain is unavailable.
		// Run it only when the user explicitly asks to check the clients.
		if v, e := clientRun(dir, path, "", 10*time.Second, "--version"); e != nil || !strings.HasPrefix(v, "git version ") {
			out["git_status"] = "unavailable"
			out["next_steps"] = append(out["next_steps"].([]string), "Git was found but did not report its version. Check git --version and use the build for your CPU before code review.")
		} else {
			out["git_status"] = "available"
		}
	} else {
		out["git_status"] = "missing"
	}
	checks := Object{}
	for _, tool := range tools {
		p, err := executable(tool)
		if err != nil {
			checks[tool] = Object{"login": "client missing"}
			continue
		}
		auth := authCheck(tool, func(args ...string) (string, error) {
			return clientRun(dir, p, "", 15*time.Second, args...)
		})
		row := Object{"login": auth}
		checks[tool] = row
		if auth != "signed in" {
			row["action"] = map[string]string{"codex": "codex login", "claude": "claude auth login", "antigravity": "agy login"}[tool]
			row["catalog"] = "skipped"
			continue
		}
		models, err := refresh(tool)
		if err != nil {
			row["catalog"] = "unavailable"
			continue
		}
		row["catalog"] = "client listing"
		if tool == "claude" {
			row["catalog"] = "public listing"
		}
		for kind, p := range map[string]Peer{
			"default": {Tool: tool, Family: prefs.Defaults[tool], Effort: prefs.Default},
			"max":     {Tool: tool, Family: prefs.Flagships[tool], Effort: "xhigh"},
		} {
			id, err := selectModel(p, models)
			if err != nil {
				id = "not listed"
			}
			row[kind] = id
		}
	}
	out["login"] = checks
	out["model_access"] = "Catalog matches only. No inference was requested."
	return out, nil
}

// Interpret only the status signal. Discard all other account and quota data.
func authCheck(tool string, run func(...string) (string, error)) string {
	switch tool {
	case "codex":
		if _, err := run("login", "status"); err == nil {
			return "signed in"
		}
	case "claude":
		raw, err := run("auth", "status", "--json")
		var data struct{ LoggedIn *bool }
		if json.Unmarshal([]byte(raw), &data) == nil && data.LoggedIn != nil {
			if !*data.LoggedIn {
				return "signed out"
			}
			if err == nil {
				return "signed in"
			}
		}
	case "antigravity":
		raw, err := run("usage", "--json")
		var data struct {
			Status  string
			Command struct{ Name string }
		}
		if err == nil && json.Unmarshal([]byte(raw), &data) == nil && data.Status == "SUCCESS" && data.Command.Name == "usage" {
			return "signed in"
		}
	}
	return "unverified"
}

// An explicit live check uses the same authorization, journal and delivery
// rules as a plan. Never accept user material or return the peer's raw answer.
func liveCheck(host, peer string, runner Runner) (out Object, err error) {
	if !slices.Contains(hosts, peer) || host == peer {
		return nil, errors.New("select a distinct peer")
	}
	if err := requireState(); err != nil {
		return nil, err
	}
	c, err := parse(host, "*plan "+peer)
	if err != nil {
		return nil, err
	}
	r, err := prepare(c, Input{Brief: "In one sentence, design a sample timer that pauses and resumes. Text only. Do not use tools."})
	if err != nil {
		return nil, err
	}
	defer func() {
		if e := finishRun(r.ID); e != nil {
			err = errors.Join(err, fmt.Errorf("check run %s before any further calls: %w", r.ID, e))
		}
	}()
	locked, unlock, err := openRun(r.ID)
	if err != nil {
		return nil, err
	}
	defer unlock()
	p, err := runner.preview(locked, "first", Submission{HostDraft: "Save the remaining duration when paused."})
	if err != nil {
		return nil, err
	}
	if len(p.Calls) != 1 {
		return nil, errors.New("no request sent, check the peer with doctor --online")
	}
	if !locked.Delegated {
		if err = confirm("One synthetic plan call may be billed.\n" + encode(p)); err != nil {
			return nil, errors.Join(err, locked.block(p))
		}
	}
	if err = runner.dispatch(locked, p, p.Digest); err != nil {
		return nil, fmt.Errorf("check run %s before retrying: %w", r.ID, err)
	}
	a := locked.Stages["first"].Attempts[0]
	if a.Status != "received" {
		return nil, fmt.Errorf("unconfirmed delivery, may be billed. Do not retry. Check receipt %s", r.ID)
	}
	return Object{"peer": peer, "status": a.Status, "requested_model": a.Model, "reported_model": a.Reported, "seconds": a.Duration}, nil
}
