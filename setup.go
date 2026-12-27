package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

// Keep questions and progress separate from the installer's JSON receipt.
func setup(in io.Reader, out io.Writer, args []string) (any, error) {
	if len(args) > 1 || len(args) == 1 && args[0] != "--migrate" {
		return nil, errors.New("use setup [--migrate] or install HOST ... for scripted installation")
	}
	var installed Manifest
	if err := loadFile(dataPath("installed.json"), &installed); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, errors.New("cannot read installation record, check doctor before setup")
	}
	if _, err := os.Lstat(dataPath("pending.json")); !errors.Is(err, os.ErrNotExist) {
		return nil, errors.New("pending installation, run update to recover it before setup")
	}
	scanner := bufio.NewScanner(in)
	ask := func(prompt string) (string, error) {
		if _, err := fmt.Fprint(out, prompt+" "); err != nil {
			return "", err
		}
		if !scanner.Scan() {
			return "", errors.New("setup cancelled before installation")
		}
		return strings.ToLower(strings.TrimSpace(scanner.Text())), nil
	}
	choose := func(prompt string, choices ...string) (string, error) {
		for {
			answer, err := ask(prompt)
			if err != nil || slices.Contains(choices, answer) {
				return answer, err
			}
			fmt.Fprintln(out, "Choose one of the listed options.")
		}
	}
	fmt.Fprintln(out, "Parallel Pens", version, "· Setup\nThis check runs locally. No model calls or sign-ins.")
	paths, found := clientPaths()
	for _, h := range hosts {
		fmt.Fprintf(out, "  %-13s %s\n", h, paths[h])
	}
	for _, note := range prerequisiteNotes(paths, gitPath()) {
		fmt.Fprintln(out, note)
	}
	fmt.Fprintln(out, "Choose where you will type shortcuts. Other signed-in clients can still answer as peers.")
	fmt.Fprintln(out, "Hosts you select will get a shared skill and a marked section in their personal instructions.")
	if len(installed.Hosts) > 0 {
		fmt.Fprintln(out, "Already installed hosts will be kept:", strings.Join(installed.Hosts, ", "))
		found = installed.Hosts
	}
	prompt := "Hosts (space-separated names, all, or q to cancel)"
	if len(found) != 0 {
		prompt += " [" + strings.Join(found, " ") + "]"
	}
	var selected []string
	for {
		line, err := ask(prompt)
		if err != nil {
			return nil, err
		}
		if line == "q" {
			return "Setup cancelled.", nil
		}
		names := strings.Fields(strings.ReplaceAll(line, ",", " "))
		if line == "all" {
			names = hosts
		}
		if line == "" {
			names = found
		}
		selected = slices.Clone(installed.Hosts)
		valid := len(names) > 0
		for _, h := range names {
			if !slices.Contains(hosts, h) {
				valid = false
				break
			}
			if !slices.Contains(selected, h) {
				selected = append(selected, h)
			}
		}
		if valid {
			break
		}
		fmt.Fprintln(out, "Select codex, claude or antigravity.")
	}
	flags := append(slices.Clone(selected), args...)
	if slices.Contains(selected, "codex") && len(installed.Services) < 2 {
		answer, err := choose("Add both optional Codex services for prompted max discussions? [y/N]", "", "n", "no", "y", "yes")
		if err != nil {
			return nil, err
		}
		if answer == "y" || answer == "yes" {
			flags = append(flags, "--codex-plan", "--codex-review")
		}
	}
	link := commandLink()
	_, linked := latest(installed)[link]
	if suffix == "" && !linked {
		if _, err := os.Lstat(link); errors.Is(err, os.ErrNotExist) {
			answer, err := choose("Add the parallel-pens command to ~/.local/bin? [Y/n]", "", "n", "no", "y", "yes")
			if err != nil {
				return nil, err
			}
			if answer != "n" && answer != "no" {
				flags = append(flags, "--link")
				linked = true
			}
		} else {
			fmt.Fprintln(out, "Leaving the existing command path alone. Use the installed executable shown below.")
		}
	}
	exception := false
	if linked && slices.Contains(selected, "claude") && !hasExclusions() && os.Getenv("CLAUDECODE") == "" {
		fmt.Fprintln(out, sandboxNotice)
		answer, err := choose("Add this exception to ~/.claude/settings.json? [y/N]", "", "n", "no", "y", "yes")
		if err != nil {
			return nil, err
		}
		exception = answer == "y" || answer == "yes"
	}
	trust := trustsFullAccess()
	if trust {
		fmt.Fprintln(out, "Keeping your current Full access trust. Use update --disable-full-access to revoke it.")
	} else {
		fmt.Fprintln(out, "Full access is display-only by default. Trust lets Full access agents read selected files and send plans and reviews to other providers on your accounts without extra Parallel Pens prompts. Calls may cost money. Restricted chats keep their approvals.")
		answer, err := choose("Type TRUST to enable this on this machine or press Return to keep it off.", "", "n", "no", "trust")
		if err != nil {
			return nil, err
		}
		if answer == "trust" {
			flags = append(flags, "--trust-full-access")
			trust = true
		}
	}
	claudeTrust := trustsClaudeCode()
	if claudeTrust {
		fmt.Fprintln(out, "Claude Code chats keep running without approvals. Use update --no-trust-claude-code to bring them back.")
	} else if slices.Contains(selected, "claude") && !inClaudeCode() {
		fmt.Fprintln(out, "In Claude Code you approve every stage of a plan or review. You can skip that in all of your Claude Code chats, whatever their permission mode. Claude then reads selected files and sends them to other providers on your accounts without showing you first. Calls may cost money. Claude Code's own permission rules still apply.")
		answer, err := choose("Type TRUST to skip these approvals in Claude Code or press Return to keep them.", "", "n", "no", "trust")
		if err != nil {
			return nil, err
		}
		if answer == "trust" {
			flags = append(flags, "--trust-claude-code")
			claudeTrust = true
		}
	}
	fmt.Fprintln(out, "Will run parallel-pens install", strings.Join(flags, " "))
	if trust {
		fmt.Fprintln(out, "Full access agents can send plans and reviews without additional prompts.")
	} else {
		fmt.Fprintln(out, "Full access will remain display-only.")
	}
	if claudeTrust {
		fmt.Fprintln(out, "Claude Code chats can send plans and reviews without additional prompts.")
	}
	if exception {
		fmt.Fprintln(out, "Claude Code's shell sandbox will allow plan and review commands.")
	}
	answer, err := choose("Apply these changes? [y/N]", "", "n", "no", "y", "yes")
	if err != nil {
		return nil, err
	}
	if answer != "yes" && answer != "y" {
		return "Setup cancelled.", nil
	}
	result, err := manage("install", flags)
	if err != nil || result["recovered"] == true {
		return result, err
	}
	fmt.Fprintln(out, "Installed executable:", result["executable"])
	if exception {
		// The installation already succeeded, so a problem here is only a note.
		if _, err := setExclusions(true); err != nil {
			fmt.Fprintln(out, "The sandbox exception was not added.", err)
		}
	}
	command := "./parallel-pens"
	if suffix != "" {
		command = `.\parallel-pens.exe`
	}
	if linked && !slices.Contains(filepath.SplitList(os.Getenv("PATH")), filepath.Dir(link)) {
		fmt.Fprintln(out, "The link is outside PATH. Use the full path or add ~/.local/bin to PATH.")
	} else if linked {
		if resolved, err := exec.LookPath("parallel-pens"); err == nil && resolved == link {
			command = "parallel-pens"
		}
	}
	fmt.Fprintln(out, "Restart the selected apps and open a fresh chat. Ask it to run Parallel Pens doctor to check its active permissions.")
	fmt.Fprintf(out, "To check sign-in and model listings from this terminal, run %s doctor --online\n", command)
	return result, nil
}
