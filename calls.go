package main

import (
	"errors"
	"os"
	"regexp"
	"strings"
	"time"
)

// Large enough for thousands of calls. One older file is kept.
const callLogSize = 1 << 20

var modelID = regexp.MustCompile(`^[A-Za-z0-9._@\[\]-]{1,80}$`)

// finish deletes a run with its metrics. Keep one line per call, so that slow or
// failing reviewers can be compared later. It holds only numbers, fixed words
// and model IDs. Never add prompts, answers, file names or the run ID. Losing a
// line must not affect the run.
func (r *Run) logCall(stage string, a *Attempt, err error) {
	row := Object{"started": a.Started.UTC().Format(time.RFC3339), "version": version, "mode": r.Mode, "stage": stage, "tool": a.Tool, "family": a.Family, "effort": a.Effort,
		"model": a.Model, "result": callResult(a, err), "seconds": a.Duration, "prompt_bytes": a.Bytes}
	if a.Received > 0 {
		row["received_bytes"] = a.Received
	}
	if modelID.MatchString(a.Reported) {
		row["reported_model"] = a.Reported
	}
	for k, v := range a.Usage {
		row[k] = v
	}
	path := dataPath("calls.jsonl")
	if st, e := os.Lstat(path); e == nil {
		if !st.Mode().IsRegular() || !private(path, st) {
			return
		}
		if st.Size() > callLogSize {
			_ = os.Rename(path, dataPath("calls.old.jsonl"))
		}
	}
	f, e := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
	if e != nil {
		return
	}
	_, _ = f.WriteString(encode(row) + "\n")
	_ = f.Close()
}

// Errors that start with "client" are our own fixed sentences. Others can name
// a local path.
func callResult(a *Attempt, err error) string {
	var late *timeoutError
	switch {
	case a.Status == "received":
		return "answered"
	case errors.As(err, &late):
		return "timed out after " + late.limit.String()
	case err != nil && strings.HasPrefix(err.Error(), "client "):
		return err.Error()
	case err == nil:
		return "no usable answer"
	}
	return "failed"
}

// These replace the subscription that people expect to use. Report the name of
// a variable that is set and never its value.
var billingKeys = []struct{ tool, name, effect string }{
	{"claude", "ANTHROPIC_API_KEY", "Claude Code then charges that key instead of your subscription"},
	{"claude", "ANTHROPIC_AUTH_TOKEN", "Claude Code can use it instead of your subscription"},
	{"codex", "CODEX_API_KEY", "Codex can use it instead of your sign-in"},
}

func keyWarnings(used func(tool string) bool) []string {
	var notes []string
	for _, k := range billingKeys {
		if used(k.tool) && os.Getenv(k.name) != "" {
			notes = append(notes, k.name+" is set. "+k.effect+". Unset it before starting this app if you did not intend that.")
		}
	}
	return notes
}
func (r *Run) keyWarnings() []string {
	return keyWarnings(func(tool string) bool {
		for _, p := range r.Peers {
			if p.Tool == tool {
				return true
			}
		}
		return false
	})
}
