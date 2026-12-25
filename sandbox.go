package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
)

// Claude Code can run shell commands in a sandbox. It blocks saved runs, the
// reviewers' sign-ins and their network. Its settings can name commands that
// run outside it. Name only the commands a plan or review needs. Leave out
// everything that changes the installation, its trust or these settings.
var unsandboxed = strings.Fields("doctor prepare prefetch first discuss rank score status material metrics finish benchmarks")

func commandLink() string { return filepath.Join(home(), ".local", "bin", "parallel-pens") }
func claudeSettings() string {
	return filepath.Join(home(), ".claude", "settings.json")
}

// Use the stable link. A wildcard for the version folder would also match
// paths that lead elsewhere.
func exclusions() []string {
	var out []string
	for _, name := range unsandboxed {
		out = append(out, commandLink()+" "+name+" *")
	}
	return out
}

// Check where a run would be saved, or the closest folder that exists.
func stateWritable() bool {
	for _, p := range []string{dataPath("runs"), dataPath(), filepath.Dir(dataPath())} {
		if _, err := os.Stat(p); err == nil {
			return writable(p)
		}
	}
	return false
}

// Stop before reading or asking anything if the result could not be saved.
func requireState() error {
	if stateWritable() {
		return nil
	}
	return errors.New("this shell cannot save a run, nothing was read or sent. " + sandboxHelp())
}
func sandboxHelp() string {
	if os.Getenv("CLAUDECODE") == "" {
		return "Use the host's own permission prompt to run this command outside its sandbox, or run it in your own terminal."
	}
	if !hasExclusions() {
		return "Claude Code's sandbox blocks Parallel Pens. Ask the user to run this once in their own terminal: " + setupCommand()
	}
	return "Claude Code's sandbox still applies to this form of the command. Run it on its own as " + commandLink() + ", with no quotes around that path and no cd, variables, pipes, redirects or other commands. Pass JSON with --input-file."
}
func setupCommand() string {
	command := "sandbox claude"
	if !linked() {
		command = "update --link && " + commandLink() + " " + command
	}
	program, err := os.Executable()
	if err != nil || linked() {
		program = commandLink()
	}
	return program + " " + command
}

// The settings name this link, so it must be the one the installer manages.
func linked() bool {
	var m Manifest
	if loadFile(dataPath("installed.json"), &m) != nil {
		return false
	}
	want, ok := latest(m)[commandLink()]
	actual, err := inspect(commandLink())
	return ok && err == nil && want.Kind == "link" && want == actual
}

type claudeConfig struct {
	Sandbox struct {
		Excluded []string `json:"excludedCommands"`
	} `json:"sandbox"`
}

func hasExclusions() bool {
	b, err := os.ReadFile(claudeSettings())
	var c claudeConfig
	if err != nil || json.Unmarshal(b, &c) != nil {
		return false
	}
	return !slices.ContainsFunc(exclusions(), func(s string) bool { return !slices.Contains(c.Sandbox.Excluded, s) })
}

// Find the value of a key in the JSON object that starts at an offset.
func member(text string, from int, key string) (start, end int, err error) {
	d := json.NewDecoder(strings.NewReader(text[from:]))
	if t, err := d.Token(); err != nil || t != json.Delim('{') {
		return 0, 0, errors.New("expected a JSON object")
	}
	for d.More() {
		name, err := d.Token()
		if err != nil {
			return 0, 0, err
		}
		var raw json.RawMessage
		if err = d.Decode(&raw); err != nil {
			return 0, 0, err
		}
		if name != key {
			continue
		}
		if end != 0 {
			return 0, 0, fmt.Errorf("%q appears twice", key)
		}
		end = from + int(d.InputOffset())
		start = end - len(raw)
	}
	return start, end, nil
}

// Put a member first in the JSON object that starts at an offset.
func insertMember(text string, from int, indent, key, value string) string {
	head, rest := text[:from+1], text[from+1:]
	entry := "\n" + indent + encode(key) + ": " + value
	if empty := strings.TrimLeft(rest, " \t\r\n"); strings.HasPrefix(empty, "}") {
		return head + entry + "\n" + strings.TrimSuffix(indent, "  ") + empty
	}
	return head + entry + "," + rest
}
func jsonLines(list []string) string {
	if len(list) == 0 {
		return "[]"
	}
	var lines []string
	for _, s := range list {
		lines = append(lines, "      "+encode(s))
	}
	return "[\n" + strings.Join(lines, ",\n") + "\n    ]"
}

// Change only our own entries. Keep every other byte the user wrote.
func editExclusions(text string, add bool) (string, error) {
	if strings.TrimSpace(text) == "" {
		text = "{}\n"
	}
	var before Object
	if err := json.Unmarshal([]byte(text), &before); err != nil {
		return "", errors.New("not valid JSON")
	}
	root := strings.Index(text, "{")
	if root < 0 {
		return "", errors.New("expected a JSON object")
	}
	var list []string
	box, boxEnd, err := member(text, root, "sandbox")
	if err != nil {
		return "", err
	}
	start, end := 0, 0
	if boxEnd != 0 {
		if start, end, err = member(text, box, "excludedCommands"); err != nil {
			return "", fmt.Errorf("sandbox: %w", err)
		}
		if end != 0 && json.Unmarshal([]byte(text[start:end]), &list) != nil {
			return "", errors.New("sandbox.excludedCommands is not a list of commands")
		}
	}
	ours := exclusions()
	next := slices.DeleteFunc(slices.Clone(list), func(s string) bool { return !add && slices.Contains(ours, s) })
	if add {
		for _, s := range ours {
			if !slices.Contains(next, s) {
				next = append(next, s)
			}
		}
	}
	if slices.Equal(next, list) {
		return text, nil
	}
	out := ""
	switch {
	case end != 0:
		out = text[:start] + jsonLines(next) + text[end:]
	case boxEnd != 0:
		out = insertMember(text, box, "    ", "excludedCommands", jsonLines(next))
	default:
		out = insertMember(text, root, "  ", "sandbox", "{\n    \"excludedCommands\": "+jsonLines(next)+"\n  }")
	}
	// Prove that nothing else changed before replacing a personal file.
	var after Object
	var c claudeConfig
	if json.Unmarshal([]byte(out), &after) != nil || json.Unmarshal([]byte(out), &c) != nil || !slices.Equal(c.Sandbox.Excluded, next) || !reflect.DeepEqual(withoutExclusions(before), withoutExclusions(after)) {
		return "", errors.New("could not change it safely")
	}
	return out, nil
}
func withoutExclusions(settings Object) Object {
	if box, ok := settings["sandbox"].(Object); ok {
		delete(box, "excludedCommands")
		if len(box) == 0 {
			delete(settings, "sandbox")
		}
	}
	return settings
}

// Report whether the file changed.
func setExclusions(add bool) (bool, error) {
	path := claudeSettings()
	fail := func(err error) (bool, error) {
		return false, fmt.Errorf("%s was not changed: %w", path, err)
	}
	// Dotfile setups link this file. Replace its target, not the link.
	if target, err := filepath.EvalSymlinks(path); err == nil {
		path = target
	} else if !errors.Is(err, os.ErrNotExist) {
		return fail(err)
	}
	n, err := inspect(path)
	if err != nil {
		return fail(err)
	}
	if n.Kind == "link" {
		return fail(errors.New("it is a broken link"))
	}
	if n.Kind == "" && !add {
		return false, nil
	}
	next, err := editExclusions(n.Body, add)
	if err != nil {
		return fail(err)
	}
	if next == n.Body {
		return false, nil
	}
	if n.Kind == "" {
		n.Mode = 0600
	}
	if err = change(path, Node{"file", next, n.Mode}); err != nil {
		return fail(err)
	}
	return true, nil
}

const sandboxNotice = "Claude Code's shell sandbox blocks Parallel Pens. An exception lets its plan and review commands run with your normal access, so they can save runs and reach your signed-in reviewers. Its own approval rules stay the same. Installing, updating and changing trust remain in the sandbox."

// Let the user decide in their own terminal. An agent cannot approve this.
func sandboxCommand(args []string) (any, error) {
	remove := len(args) == 2 && args[1] == "--remove"
	if len(args) == 0 || args[0] != "claude" || len(args) > 1 && !remove {
		return nil, errors.New("use sandbox claude [--remove]")
	}
	if suffix != "" {
		return nil, errors.New("Claude Code has no shell sandbox on Windows, nothing to change")
	}
	if remove {
		changed, err := setExclusions(false)
		return Object{"settings": claudeSettings(), "changed": changed}, err
	}
	if os.Getenv("CLAUDECODE") != "" {
		return nil, errors.New("only the user can add this exception, in their own terminal: " + setupCommand())
	}
	if !linked() {
		return nil, errors.New("the exception needs the installed command link. Run " + setupCommand())
	}
	if strings.ContainsAny(commandLink(), " \t*") {
		return nil, errors.New("Claude Code cannot match a command path that contains spaces or asterisks")
	}
	if hasExclusions() {
		return Object{"settings": claudeSettings(), "changed": false}, nil
	}
	if err := confirm(sandboxNotice + "\n\nAdds to sandbox.excludedCommands in " + claudeSettings() + ":\n  " + strings.Join(exclusions(), "\n  ")); err != nil {
		if errors.Is(err, errDeclined) {
			return nil, errors.New("cancelled, nothing changed")
		}
		return nil, errors.New("nothing changed. Run this in your own terminal: " + setupCommand())
	}
	changed, err := setExclusions(true)
	return Object{"settings": claudeSettings(), "changed": changed}, err
}
