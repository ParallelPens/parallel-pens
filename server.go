package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

type pending struct {
	ID, Action string
	Preview    Preview
	Expires    time.Time
}
type server struct {
	mode   string
	active map[string]pending
	engine Runner
}

var textUnsafe = regexp.MustCompile("(?i)[\\x00-\\x09\\x0b-\\x1f\\x7f]|@|://|```|/Users/|/home/|~/|/private/|\\.env\\b|\\b(?:password|token|secret|authorization|api[-_ ]?key)\\s*[:=]|\\b[A-Za-z0-9_+/=-]{48,}\\b")

func specs(mode string) map[string]map[string]int {
	tools := map[string]map[string]int{
		"send_once":          {"ticket": 48, "approval_sha256": 64},
		"prepare_discussion": {"ticket": 48, "claim": 2400},
		"finish":             {"ticket": 48},
	}
	if mode == "plan" {
		tools["prepare_plan"] = map[string]int{"brief": 8000, "host_draft": 16000}
	} else {
		tools["prepare_review"] = map[string]int{"run_id": 48, "packet_sha256": 64, "packet_bytes": 6, "host_draft": 16000}
	}
	return tools
}
func toolList(mode string) []Object {
	tools := []Object{}
	for name, fields := range specs(mode) {
		var required []string
		props := Object{}
		for k, n := range fields {
			required = append(required, k)
			props[k] = Object{"type": "string", "minLength": 1, "maxLength": n}
		}
		slices.Sort(required)
		desc := "Prepare a local " + mode + " preview for Claude Fable and Antigravity Neon at xhigh. Keep drafts local."
		if name == "send_once" {
			desc = "Send the inspected preview once to the listed recipients under the current authorization policy. Usage may be billed."
		}
		if name == "finish" {
			desc = "Close this local session without dispatch."
		}
		tools = append(tools, Object{"name": name, "description": desc, "inputSchema": Object{"type": "object", "additionalProperties": false, "properties": props, "required": required}})
	}
	return tools
}
func (s *server) close(ticket string) error {
	p, ok := s.active[ticket]
	if !ok {
		return nil
	}
	delete(s.active, ticket)
	if s.mode == "plan" {
		return finishRun(p.ID)
	}
	return nil
}
func (s *server) call(name string, args map[string]string) (any, error) {
	for ticket, p := range s.active {
		if !now().Before(p.Expires) {
			s.close(ticket)
		}
	}
	fields, ok := specs(s.mode)[name]
	if !ok || len(fields) != len(args) {
		return nil, errors.New("unexpected tool or parameters")
	}
	for k, size := range fields {
		if !nonempty(args[k]) || utf8.RuneCountInString(args[k]) > size {
			return nil, errors.New("invalid text field")
		}
	}
	for _, k := range []string{"brief", "claim"} {
		if sensitive(args[k]) || textUnsafe.MatchString(args[k]) {
			return nil, errors.New("remove sensitive text, links, identifiers, paths or code")
		}
	}
	ticket := args["ticket"]
	if name == "finish" {
		return Object{"closed": true}, s.close(ticket)
	}
	if displayOnly() {
		return nil, errBlocked
	}
	var id, action string
	var input Submission
	p, exists := s.active[ticket]
	if ticket != "" {
		if !exists {
			return nil, errors.New("missing or expired ticket")
		}
		id = p.ID
		if name == "prepare_discussion" {
			if p.Action != "first-complete" {
				return nil, errors.New("one discussion only")
			}
			action = "discuss"
			input.Claim = args["claim"]
		}
	} else {
		if len(s.active) >= 16 {
			return nil, errors.New("close older sessions first")
		}
		ticket = token()
		action = "first"
		input.HostDraft = args["host_draft"]
		if s.mode == "plan" {
			c, _ := parse("codex", "*plan max discuss")
			r, err := prepare(c, Input{Brief: args["brief"]})
			if err != nil {
				return nil, err
			}
			id = r.ID
			s.active[ticket] = pending{ID: id, Action: "preparing", Expires: now().Add(5 * time.Minute)}
			defer func() {
				if s.active[ticket].Action == "preparing" {
					s.close(ticket)
				}
			}()
		} else {
			id = args["run_id"]
		}
	}
	r, done, err := openRun(id)
	if err != nil {
		return nil, err
	}
	defer done()
	if err = r.checkAccess(); err != nil {
		return nil, err
	}
	if r.Host != "codex" || r.Mode != s.mode || r.Shortcut != "*"+s.mode+" max discuss" || !r.fresh() {
		return nil, errors.New("requires a fresh matching Codex run")
	}
	if name == "send_once" {
		if p.Action != "first" && p.Action != "discuss" {
			return nil, errors.New("no pending preview")
		}
		// Consume even on rejection. Never reuse permission for a different transfer.
		s.active[ticket] = pending{ID: id, Action: "closed", Expires: p.Expires}
		sent := s.engine.dispatch(r, p.Preview, args["approval_sha256"])
		if sent != nil && !errors.Is(sent, errUnsaved) {
			return nil, sent
		}
		if p.Action == "first" {
			s.active[ticket] = pending{ID: id, Action: "first-complete", Expires: p.Expires}
		}
		result, err := r.result(p.Action)
		if err != nil {
			return nil, err
		}
		out := Object{"ticket": ticket, "result": result}
		if sent != nil {
			out["warning"] = sent.Error()
		}
		return out, nil
	}
	if action == "first" {
		if len(r.Stages) != 0 || r.Draft != nil {
			return nil, errors.New("already reserved or sent")
		}
		if s.mode == "review" && (r.Hash != args["packet_sha256"] || fmt.Sprint(len(r.Packet)) != args["packet_bytes"] || r.Evidence.Source == nil && r.Evidence.Artifact == nil) {
			return nil, errors.New("review digest, size or scope mismatch")
		}
		if err = checks(r.Evidence.Checks); err != nil {
			return nil, err
		}
		expected, _ := parse("codex", "*"+s.mode+" max discuss")
		r.Command = expected
		if r.Guidance != guidance || r.FirstTask != r.firstTask() {
			return nil, errors.New("snapshot instructions differ from this server")
		}
		r.Auto = nil
	}
	preview, err := s.engine.preview(r, action, input)
	if err != nil {
		return nil, err
	}
	if len(preview.Calls) == 0 {
		return nil, errors.New("no unsent recipients available, check client prerequisites")
	}
	s.active[ticket] = pending{id, action, preview, now().Add(30 * time.Minute)}
	return Object{"ticket": ticket, "preview": preview}, nil
}
func serve(mode string, in io.Reader, out io.Writer) error {
	if mode != "plan" && mode != "review" {
		return errors.New("choose plan or review")
	}
	engine := production()
	if mode == "review" {
		engine.timeout = reviewTimeout
	}
	s := server{mode: mode, engine: engine, active: map[string]pending{}}
	defer func() {
		for id := range s.active {
			s.close(id)
		}
	}()
	scan := bufio.NewScanner(in)
	scan.Buffer(make([]byte, 4096), 1<<20)
	for scan.Scan() {
		var msg struct {
			ID     json.RawMessage
			Method string
			Params struct {
				Name      string
				Arguments map[string]string
				Protocol  string `json:"protocolVersion"`
			}
		}
		if err := json.Unmarshal(scan.Bytes(), &msg); err != nil {
			if err = json.NewEncoder(out).Encode(Object{"jsonrpc": "2.0", "id": nil, "error": Object{"code": -32600, "message": "invalid request"}}); err != nil {
				return err
			}
			continue
		}
		if len(msg.ID) == 0 {
			continue
		}
		reply := Object{"jsonrpc": "2.0", "id": msg.ID}
		switch msg.Method {
		case "initialize":
			v := msg.Params.Protocol
			if v == "" {
				v = "2025-06-18"
			}
			reply["result"] = Object{"protocolVersion": v, "capabilities": Object{"tools": Object{}}, "serverInfo": Object{"name": "parallel_pens_" + mode, "version": version}}
		case "ping":
			reply["result"] = Object{}
		case "tools/list":
			reply["result"] = Object{"tools": toolList(mode)}
		case "tools/call":
			value, err := s.call(msg.Params.Name, msg.Params.Arguments)
			if err != nil {
				value = Object{"error": err.Error()}
			}
			reply["result"] = Object{"isError": err != nil, "content": []Object{{"type": "text", "text": encode(value)}}}
		default:
			reply["error"] = Object{"code": -32601, "message": "unknown method"}
		}
		if err := json.NewEncoder(out).Encode(reply); err != nil {
			return err
		}
	}
	return scan.Err()
}
func handshake(path, mode string) error {
	data, err := clientRun(filepath.Dir(path), path, "{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"tools/list\"}\n", 10*time.Second, "serve", mode)
	if err != nil || !strings.Contains(data, "prepare_"+mode) || !strings.Contains(data, "send_once") {
		return errors.New("offline server handshake failed")
	}
	return nil
}
