package main

import (
	"errors"
	"os"
)

// The user explicitly delegates decisions about scoped reads and provider
// charges to a Full access agent. The profile is a routing signal, not proof
// of who issued a command. Never infer consent just from an unattended shell.
type accessMode string

const (
	prompted           accessMode = "native"
	delegated          accessMode = "trusted-full-access"
	accessBlocked      accessMode = "display-only"
	trustFile                     = "full-access.json"
	trustSetting                  = "{\"version\":1,\"trust_agent_for_plans_and_reviews\":true}\n"
	claudeTrustFile               = "claude-code.json"
	claudeTrustSetting            = "{\"version\":1,\"skip_approvals_in_claude_code\":true}\n"
)

func trustsFullAccess() bool { return trusts(trustFile, trustSetting) }

// Claude Code does not tell a command which permission mode its chat uses, so
// this choice covers all of its chats. It is separate from Full access trust,
// whose users were promised that restricted chats keep their approvals.
func trustsClaudeCode() bool { return trusts(claudeTrustFile, claudeTrustSetting) }
func inClaudeCode() bool     { return os.Getenv("CLAUDECODE") != "" }

func trusts(name, setting string) bool {
	// An interrupted trust change must finish before any delegated sends.
	if _, err := os.Lstat(dataPath("pending.json")); !errors.Is(err, os.ErrNotExist) {
		return false
	}
	path := dataPath(name)
	st, err := os.Lstat(path)
	if err != nil || !st.Mode().IsRegular() || st.Size() != int64(len(setting)) || !private(path, st) {
		return false
	}
	b, err := os.ReadFile(path)
	return err == nil && string(b) == setting
}

type accessDecision struct {
	mode            accessMode
	source, session string
}

func access() accessMode { return currentAccess().mode }

func currentAccess() accessDecision {
	mode := os.Getenv("PARALLEL_PENS_MODE")
	profile := os.Getenv("CODEX_PERMISSION_PROFILE")
	if mode == "native" {
		return accessDecision{mode: prompted}
	}
	d := accessDecision{mode: accessBlocked}
	if mode != "" && mode != "full-access" {
		return d
	}
	if profile != "" && profile != ":danger-full-access" {
		if mode == "" {
			d.mode = prompted
		}
		return d
	}
	d.source, d.session = antigravityDesktop()
	if d.source != "" {
		// Explicit full-access cannot upgrade a restricted or unknown chat.
		if d.session == "" || profile != "" {
			if mode == "" && profile == "" && d.source != "unverified" {
				d.mode = prompted
			}
			return d
		}
	} else if profile == "" && inClaudeCode() && trustsClaudeCode() {
		d.mode = delegated
		return d
	} else if mode == "" && profile == "" {
		d.mode = prompted
		return d
	}
	if trustsFullAccess() {
		d.mode = delegated
	}
	return d
}

func displayOnly() bool { return access() == accessBlocked }

var errBlocked = errors.New("blocked before dispatch: Full access requires local opt-in and a compatible host profile. No automatic fallback")

// A prepared run must never acquire new authority just because its
// environment or the installation changed while it was waiting.
func (r *Run) checkAccess() error {
	d := currentAccess()
	if d.mode != accessBlocked && (r.Delegated != (d.mode == delegated) || r.DesktopSession != d.session) {
		return errors.New("run authorization mode changed, check existing receipts before starting a new request")
	}
	if d.mode == accessBlocked {
		return errBlocked
	}
	return nil
}

func fullAccessStatus() string {
	if trustsFullAccess() {
		return "trusted for plans and reviews"
	}
	return "display only"
}
func claudeCodeStatus() string {
	if trustsClaudeCode() {
		return "trusted for plans and reviews"
	}
	return "asks before each stage"
}

// An agent must not remove the approvals that hold it back.
func claudeTrustCommand() string {
	program, err := os.Executable()
	if err != nil || linked() {
		program = commandLink()
	}
	return program + " update --trust-claude-code"
}
