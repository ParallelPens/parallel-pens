package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Codex is the reviewer here. The tests of the installed program leave it out,
// because on a Mac they would find the real client inside the desktop app.
func codexReviewer(t *testing.T) func(in string, args ...string) (any, error) {
	t.Helper()
	dir := isolated(t)
	saved := applications
	applications = filepath.Join(dir, "Applications")
	t.Cleanup(func() { applications = saved })
	fixtureClients(t, dir)
	_, err := manage("install", []string{"claude", "--trust-claude-code"})
	must(t, err)
	t.Setenv("CLAUDECODE", "1")
	return func(in string, args ...string) (any, error) {
		t.Helper()
		file := filepath.Join(dir, "input.json")
		must(t, os.WriteFile(file, []byte(in), 0600))
		value, err := cli(append(args, "--input-file", file))
		if err != nil {
			return nil, err
		}
		var out any
		must(t, json.Unmarshal([]byte(encode(value)), &out))
		return out, nil
	}
}

func TestCodexReviewer(t *testing.T) {
	run := codexReviewer(t)
	call := func(in string, args ...string) Object {
		t.Helper()
		out, err := run(in, args...)
		must(t, err)
		return out.(Object)
	}
	for _, mode := range []string{"plan", "review"} {
		in := Object{"brief": "design a sample timer"}
		if mode == "review" {
			in["artifact"] = "timer design"
		}
		r := call(encode(in), "prepare", "--summary", "--host", "claude", "--shortcut", "*"+mode+" max discuss")
		id := str(r["run"])
		first := call(`{"host_draft":"local opinion"}`, "first", "--run", id)
		peers := first["peers"].([]any)
		codex := peers[0].(Object)
		if first["partial"] != false || codex["tool"] != "codex" || codex["answer"] != "fixture C" || codex["reported_model"] != "gpt-6.2-astra" || codex["effort"] != "xhigh" {
			t.Fatal(encode(first))
		}
		talk, err := run(`{"claim":"Should pauses count?"}`, "discuss", "--run", id)
		must(t, err)
		if strings.Count(encode(talk), `"status":"received"`) != 2 {
			t.Fatal(encode(talk))
		}
		call("{}", "finish", "--run", id)
	}
	r := call(`{"brief":"design a sample timer","rubric":{"safety":80,"speed":20}}`, "prepare", "--summary", "--host", "claude", "--shortcut", "*plan max table")
	id := str(r["run"])
	call(`{"host_draft":"local opinion"}`, "first", "--run", id)
	ranking := call("{}", "rank", "--run", id)
	if encode(ranking["leaders"]) != `["claude"]` || !strings.Contains(encode(ranking["rows"]), `"astra"`) {
		t.Fatal(encode(ranking))
	}
	final := call(`{"base":"claude","combined":"combined timer"}`, "score", "--run", id)
	row := final["rows"].([]any)[3].(Object)
	if row["plan"] != "combined" || row["average"] != float64(82) || row["judges"].(Object)["astra"] == nil {
		t.Fatal(encode(final))
	}
}
