package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// Installed client fixtures speak the real adapter protocols and have no
// account, network, interpreter, compiler or repository dependency.
func TestMain(m *testing.M) {
	name := strings.TrimSuffix(filepath.Base(os.Args[0]), suffix)
	if os.Getenv("PENS_FIXTURE") == "offline" && (name == "claude" || name == "agy" || name == "codex") {
		raw, _ := io.ReadAll(os.Stdin)
		if !strings.Contains(string(raw), "design a sample timer") || strings.Contains(string(raw), "local opinion") {
			os.Exit(2)
		}
		args := os.Args
		arg := func(flag string) string {
			for i, s := range args {
				if s == flag && i+1 < len(args) {
					return args[i+1]
				}
			}
			os.Exit(3)
			return ""
		}
		switch name {
		case "claude":
			if arg("--tools") != "" || arg("--effort") != "xhigh" {
				os.Exit(4)
			}
			fmt.Println(encode(Object{"result": "fixture A", "model": arg("--model"), "usage": Object{"input_tokens": 14}}))
		case "agy":
			if !strings.Contains(arg("--settings"), "read_file(*)") || arg("--mode") != "plan" {
				os.Exit(5)
			}
			fmt.Println(encode(Object{"event": "result", "result": Object{"status": "SUCCESS", "model": arg("--model"), "response": "fixture B"}}))
		case "codex":
			if os.WriteFile(arg("-o"), []byte("fixture C"), 0600) != nil {
				os.Exit(6)
			}
			fmt.Println(encode(Object{"type": "turn.completed", "model": arg("-m")}))
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}
func fixtureClients(t *testing.T, dir string) {
	t.Helper()
	bin := filepath.Join(dir, ".local", "bin")
	must(t, os.MkdirAll(bin, 0700))
	test, err := os.Executable()
	must(t, err)
	for _, name := range []string{"claude", "agy", "codex"} {
		dest := filepath.Join(bin, name+suffix)
		// Windows cannot unlink a hard link to the running test executable.
		if runtime.GOOS != "windows" && os.Link(test, dest) == nil {
			continue
		}
		data, err := os.ReadFile(test)
		must(t, err)
		must(t, os.WriteFile(dest, data, 0700))
	}
	t.Setenv("PENS_FIXTURE", "offline")
	t.Setenv("PATH", bin)
	must(t, privateDir(dataPath("catalogs")))
	for tool, id := range map[string]string{"claude": "claude-fable-5-2", "antigravity": "gemini-4-neon-xhigh", "codex": "gpt-6.2-astra"} {
		must(t, save(dataPath("catalogs", tool+".json"), Catalog{now(), map[string][]string{id: {"xhigh"}}}))
	}
}
func TestInstalledBinary(t *testing.T) {
	program := os.Getenv("PENS_TEST_BINARY")
	if program == "" {
		program = filepath.Join(t.TempDir(), "parallel-pens"+suffix)
		cmd := exec.Command("go", "build", "-o", program, ".")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	gitPath, _ := exec.LookPath("git")
	dir := isolated(t)
	t.Chdir(dir)
	fixtureClients(t, dir)
	if runtime.GOOS != "windows" && gitPath != "" {
		must(t, os.Symlink(gitPath, filepath.Join(dir, ".local", "bin", "git")))
	}
	for _, tool := range []string{"go", "python", "python3"} {
		if _, err := exec.LookPath(tool); err == nil {
			t.Fatal("unexpected prerequisite", tool)
		}
	}
	call := func(args ...string) Object {
		t.Helper()
		cmd := exec.Command(program, args...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%s %v %s", args, err, out)
		}
		var obj Object
		must(t, json.Unmarshal(out, &obj))
		return obj
	}
	must(t, os.MkdirAll(codexHome(), 0700))
	path := filepath.Join(codexHome(), "AGENTS.md")
	original := []byte("original instructions\r\n")
	must(t, os.WriteFile(path, original, 0600))
	args := []string{"install", "codex", "claude", "antigravity", "--codex-plan", "--codex-review"}
	config := call(args...)
	program = str(config["executable"])
	scope := "For all unreviewed changes you did in this chat"
	line := scope + " \\*review max discuss"
	parsed := call("parse", "--host", "codex", "--shortcut", line)
	if parsed["shortcut"] != "*review max discuss" || parsed["scope_hint"] != scope {
		t.Fatal("installed parser lost the review or its scope", parsed)
	}
	if call("propose", "--host", "codex", "--shortcut", line)["dispatch"] != false {
		t.Fatal("a proposal cannot authorize dispatch")
	}
	if call(args...)["changes"] != float64(0) {
		t.Fatal("non-idempotent")
	}
	if call("doctor")["full_access"] != "display only" {
		t.Fatal("wrong mode")
	}
	cmd := exec.Command(program, "serve", "plan")
	input, err := cmd.StdinPipe()
	must(t, err)
	stdout, err := cmd.StdoutPipe()
	must(t, err)
	must(t, cmd.Start())
	defer cmd.Process.Kill()
	scanner := bufio.NewScanner(stdout)
	rpc := func(name string, params Object, wantErr bool) Object {
		t.Helper()
		must(t, json.NewEncoder(input).Encode(Object{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": Object{"name": name, "arguments": params}}))
		if !scanner.Scan() {
			t.Fatal("no response")
		}
		var response struct {
			Result struct {
				Content []struct{ Text string }
				IsError bool
			}
		}
		must(t, json.Unmarshal(scanner.Bytes(), &response))
		if response.Result.IsError != wantErr {
			t.Fatal(scanner.Text())
		}
		var out Object
		must(t, json.Unmarshal([]byte(response.Result.Content[0].Text), &out))
		return out
	}
	rpc("prepare_review", Object{}, true)
	preview := rpc("prepare_plan", Object{"brief": "design a sample timer", "host_draft": "local opinion"}, false)
	if strings.Contains(encode(preview), "local opinion") {
		t.Fatal("leak")
	}
	ticket := preview["ticket"]
	grant := Object{"ticket": ticket, "approval_sha256": preview["preview"].(Object)["approval_sha256"]}
	out := rpc("send_once", grant, false)
	if !strings.Contains(encode(out), "fixture A") || !strings.Contains(encode(out), "fixture B") {
		t.Fatal(out)
	}
	rpc("send_once", grant, true)
	rpc("finish", Object{"ticket": ticket}, false)
	must(t, input.Close())
	must(t, cmd.Wait())
	installed, err := os.ReadFile(path)
	must(t, err)
	must(t, os.WriteFile(path, []byte("later edits"), 0600))
	if exec.Command(program, "uninstall").Run() == nil {
		t.Fatal("clobbered edits")
	}
	must(t, os.WriteFile(path, installed, 0600))
	call("uninstall")
	b, err := os.ReadFile(path)
	must(t, err)
	if string(b) != string(original) {
		t.Fatal("restore failed")
	}
}
func TestServiceBoundaries(t *testing.T) {
	isolated(t)
	calls := 0
	s := server{"review", map[string]pending{}, dummy(func(p Peer, msg string) (string, error) { calls++; return "ok", nil })}
	r := newRun(t, "*review max discuss")
	input := map[string]string{"run_id": r.ID, "packet_bytes": fmt.Sprint(len(r.Packet)), "packet_sha256": "bad", "host_draft": "host"}
	if _, err := s.call("prepare_review", input); err == nil {
		t.Fatal("modified digest")
	}
	input["packet_sha256"] = r.Hash
	t.Setenv("PARALLEL_PENS_MODE", "full-access")
	if _, err := s.call("prepare_review", input); err == nil {
		t.Fatal("full access dispatch")
	}
	t.Setenv("PARALLEL_PENS_MODE", "native")
	obj, err := s.call("prepare_review", input)
	must(t, err)
	ticket := str(obj.(Object)["ticket"])
	if _, err := s.call("send_once", map[string]string{"ticket": ticket, "approval_sha256": "wrong"}); err == nil {
		t.Fatal("wrong digest")
	}
	if calls != 0 {
		t.Fatal("client dispatched")
	}
	if _, err := s.call("prepare_review", input); err == nil {
		t.Fatal("repeat snapshot")
	}
	s.close(ticket)
}
func TestClientsAndUsage(t *testing.T) {
	p := Peer{Tool: "claude", Family: "fable", Model: "claude-fable-5-2", Effort: "xhigh"}
	if _, err := selectModel(p, map[string][]string{"claude-fable-5": nil}); err == nil {
		t.Fatal("obsolete model")
	}
	if m, e := selectModel(p, map[string][]string{"claude-fable-5-2": nil, "claude-fable-5-10": nil}); e != nil || m != "claude-fable-5-10" {
		t.Fatal(m, e)
	}
	if r, err := receipt(p, `{"result":"ok","model":"claude-fable-5-2","modelUsage":{"claude-fable-5":{}}}`, ""); err != nil || r.Warning == "" || r.Reported != "claude-fable-5" {
		t.Fatal("conflicting models are not flagged", r, err)
	}
	r, err := receipt(p, `{"result":"ok","modelUsage":{"claude-fable-5-2":{}},"usage":{"input_tokens":2,"cache_read_input_tokens":3}}`, "")
	must(t, err)
	if r.Usage["input_tokens"] != 5 {
		t.Fatal(r)
	}
	if _, err := receipt(Peer{Tool: "antigravity"}, `{"event":"init"}`, ""); err == nil {
		t.Fatal("incomplete client")
	}
	r, err = receipt(Peer{Tool: "codex"}, `{"type":"turn.completed"}`, "reply")
	must(t, err)
	if r.Reported != "" {
		t.Fatal("invented model")
	}
}
func TestStaleBenchmarkCache(t *testing.T) {
	isolated(t)
	must(t, privateDir(dataPath("benchmarks")))
	orig := now
	defer func() { now = orig }()
	clock := time.Unix(2000000, 0)
	now = func() time.Time { return clock }
	count := 0
	publisher := func(string) (string, error) {
		count++
		if count > 1 {
			return "", errors.New("offline")
		}
		return `{"reviewerMetrics":[{"name":"mock","rank":1}]}`, nil
	}
	cachedFeed("ReviewBench", publisher)
	cachedFeed("ReviewBench", publisher)
	if count != 1 {
		t.Fatal("not cached")
	}
	clock = clock.Add(24 * time.Hour)
	v := cachedFeed("ReviewBench", publisher)
	if count != 2 || v.Error == "" || len(v.Rows) != 1 {
		t.Fatal(v)
	}
}
func TestRecoverInterruptedInstall(t *testing.T) {
	isolated(t)
	must(t, privateDir(dataPath()))
	a, b := filepath.Join(home(), "a"), filepath.Join(home(), "b")
	file := Node{"file", "managed", 0600}
	if runtime.GOOS == "windows" {
		file.Mode = 0666
	}
	changes := []Change{{a, Node{}, file}, {b, Node{}, file}}
	must(t, change(a, file))
	must(t, save(dataPath("pending.json"), Transaction{Manifest{Batches: [][]Change{changes}}, changes}))
	result, err := manage("install", nil)
	must(t, err)
	if result["recovered"] != true {
		t.Fatal(result)
	}
	if got, err := inspect(b); err != nil || got != file {
		t.Fatal("incomplete recovery")
	}
}
