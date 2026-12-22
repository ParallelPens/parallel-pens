package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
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
	fieldsByName := specs(mode)
	for _, name := range slices.Sorted(maps.Keys(fieldsByName)) {
		fields := fieldsByName[name]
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
func (p pending) lapsed() bool { return !now().Before(p.Preview.Expires) }

// Report whether an earlier preview of this run can still be approved.
func (s *server) open(id string) bool {
	for _, p := range s.active {
		if p.ID == id && p.Action == "first" && !p.lapsed() {
			return true
		}
	}
	return false
}
func (r *Run) unsentOnly() bool {
	first := r.Stages["first"]
	return len(r.Stages) == 1 && first != nil && !slices.ContainsFunc(first.Attempts, func(a *Attempt) bool { return a.Status != "unsent" })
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
			if p.Action != "first-complete" && (p.Action != "discuss" || !p.lapsed()) {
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
	if name == "send_once" && (p.Action == "first" || p.Action == "discuss") && p.lapsed() && args["approval_sha256"] == p.Preview.Digest {
		// A late approval is not a refusal. A new preview needs its own approval.
		if p.Action == "discuss" {
			s.active[ticket] = pending{ID: id, Action: "first-complete", Expires: p.Expires}
		} else if err := s.close(ticket); err != nil {
			return nil, err
		}
		return nil, errors.New("this preview expired before approval, nothing was sent. Use the same prepare tool with the same text for a new preview")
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
			if args["approval_sha256"] != p.Preview.Digest {
				sent = errors.Join(sent, r.block(p.Preview))
			}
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
		if (len(r.Stages) != 0 || r.Draft != nil) && (s.open(id) || !r.unsentOnly()) {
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
	s := &server{mode: mode, engine: engine, active: map[string]pending{}}
	defer func() {
		for id := range s.active {
			s.close(id)
		}
	}()
	return s.run(in, out)
}

const maxRequest = 1 << 20

// Read one line. Skip the rest of an oversized one so the next stays readable.
func readRequest(r *bufio.Reader) (line []byte, oversized bool, err error) {
	for {
		part, err := r.ReadSlice('\n')
		if oversized = oversized || len(line)+len(part) > maxRequest; oversized {
			line = nil
		} else {
			line = append(line, part...)
		}
		if err == bufio.ErrBufferFull {
			continue
		}
		if err == io.EOF && (oversized || len(line) > 0) {
			err = nil
		}
		return line, oversized, err
	}
}

type request struct {
	id        json.RawMessage
	name      string
	args      map[string]string
	cancelled bool
}

// Tool calls run one at a time in order. Reading continues meanwhile, so a long
// send does not block pings or cancellation of calls that are still waiting.
func (s *server) run(in io.Reader, out io.Writer) error {
	var mu sync.Mutex
	var broken error
	waiting := map[string]*request{}
	reply := func(id json.RawMessage, field string, value any) {
		if id == nil {
			id = json.RawMessage("null")
		}
		mu.Lock()
		defer mu.Unlock()
		if broken == nil {
			broken = json.NewEncoder(out).Encode(Object{"jsonrpc": "2.0", "id": id, field: value})
		}
	}
	fail := func(id json.RawMessage, code int, message string) {
		reply(id, "error", Object{"code": code, "message": message})
	}
	stopped := func() error {
		mu.Lock()
		defer mu.Unlock()
		return broken
	}
	queue := make(chan *request, 64)
	var worker sync.WaitGroup
	worker.Go(func() {
		for q := range queue {
			mu.Lock()
			skip := q.cancelled || broken != nil
			if waiting[string(q.id)] == q {
				delete(waiting, string(q.id))
			}
			mu.Unlock()
			if skip {
				continue
			}
			value, err := s.call(q.name, q.args)
			if err != nil {
				value = Object{"error": err.Error()}
			}
			reply(q.id, "result", Object{"isError": err != nil, "content": []Object{{"type": "text", "text": encode(value)}}})
		}
	})
	defer worker.Wait()
	defer close(queue)
	lines := bufio.NewReaderSize(in, 64<<10)
	for stopped() == nil {
		line, oversized, err := readRequest(lines)
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		if oversized {
			fail(nil, -32600, "request too large")
			continue
		}
		var msg struct{ ID, Method, Params json.RawMessage }
		if json.Unmarshal(line, &msg) != nil {
			fail(nil, -32600, "invalid request")
			continue
		}
		var method string
		if json.Unmarshal(msg.Method, &method) != nil {
			fail(msg.ID, -32600, "invalid request")
			continue
		}
		if len(msg.ID) == 0 {
			var cancel struct{ RequestID json.RawMessage }
			if method == "notifications/cancelled" && json.Unmarshal(msg.Params, &cancel) == nil {
				mu.Lock()
				if q := waiting[string(cancel.RequestID)]; q != nil {
					q.cancelled = true
				}
				mu.Unlock()
			}
			continue
		}
		var params struct {
			Name      string
			Arguments map[string]json.RawMessage
			Protocol  string `json:"protocolVersion"`
		}
		if len(msg.Params) > 0 && json.Unmarshal(msg.Params, &params) != nil {
			fail(msg.ID, -32602, "invalid parameters")
			continue
		}
		switch method {
		case "initialize":
			v := params.Protocol
			if v == "" {
				v = "2025-06-18"
			}
			reply(msg.ID, "result", Object{"protocolVersion": v, "capabilities": Object{"tools": Object{}}, "serverInfo": Object{"name": "parallel_pens_" + s.mode, "version": version}})
		case "ping":
			reply(msg.ID, "result", Object{})
		case "tools/list":
			reply(msg.ID, "result", Object{"tools": toolList(s.mode)})
		case "tools/call":
			q := &request{id: msg.ID, name: params.Name, args: map[string]string{}}
			invalid := ""
			for k, raw := range params.Arguments {
				var text *string
				if json.Unmarshal(raw, &text) != nil || text == nil {
					invalid = k
					break
				}
				q.args[k] = *text
			}
			if invalid != "" {
				fail(msg.ID, -32602, fmt.Sprintf("argument %q must be text", tail(invalid, 80)))
				continue
			}
			mu.Lock()
			waiting[string(q.id)] = q
			mu.Unlock()
			select {
			case queue <- q:
			default:
				fail(msg.ID, -32000, "too many waiting requests")
			}
		default:
			fail(msg.ID, -32601, "unknown method")
		}
	}
	return stopped()
}
func handshake(path, mode string) error {
	data, err := clientRun(filepath.Dir(path), path, "{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"tools/list\"}\n", 10*time.Second, "serve", mode)
	if err != nil || !strings.Contains(data, "prepare_"+mode) || !strings.Contains(data, "send_once") {
		return errors.New("offline server handshake failed")
	}
	return nil
}
