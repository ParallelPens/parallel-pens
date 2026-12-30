package main

import (
	"crypto/rand"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
)

//go:embed skills/cross-model/models.json
var defaults []byte

type config struct {
	Defaults, Flagships, Families map[string]string
	Default                       string            `json:"default_effort"`
	Floors                        map[string]string `json:"claude_minimum_versions"`
}

var prefs config

func init() {
	if err := json.Unmarshal(defaults, &prefs); err != nil {
		panic(err)
	}
}

var hosts = []string{"codex", "claude", "antigravity"}

type Object = map[string]any
type Peer struct {
	Tool      string `json:"tool"`
	Family    string `json:"family"`
	Effort    string `json:"effort"`
	Named     bool   `json:"named_family"`
	Flagship  bool   `json:"flagship,omitempty"`
	Selection string `json:"selection,omitempty"`
	Model     string `json:"requested_model,omitempty"`
}
type Command struct {
	Mode      string   `json:"mode"`
	Host      string   `json:"host"`
	Shortcut  string   `json:"shortcut"`
	ScopeHint string   `json:"scope_hint,omitempty"`
	Peers     []Peer   `json:"peers"`
	Flags     []string `json:"flags"`
}

func (c Command) has(f string) bool { return slices.Contains(c.Flags, f) }

var errCommand = errors.New("no unambiguous supported shortcut")

func parse(host, raw string) (Command, error) {
	s := strings.TrimSpace(raw)
	canonical, hint := discussionRequest(s)
	if canonical != "" {
		s = canonical
	}
	if strings.HasPrefix(s, "\\*") {
		s = strings.TrimPrefix(s, "\\")
	}
	parts := strings.Split(s, " ")
	c := Command{Host: host, Shortcut: s, ScopeHint: hint, Mode: strings.TrimPrefix(parts[0], "*"), Flags: []string{}}
	if !slices.Contains(hosts, host) || (parts[0] != "*plan" && parts[0] != "*review") {
		return Command{}, errCommand
	}
	seen := map[string]bool{}
	effort := false
	for _, w := range parts[1:] {
		f := w
		if def := prefs.Defaults[w]; def != "" {
			f = def
		}
		switch {
		case prefs.Families[f] != "":
			if seen[f] || prefs.Families[f] == host {
				return Command{}, errCommand
			}
			seen[f] = true
			c.Peers = append(c.Peers, Peer{Tool: prefs.Families[f], Family: f, Effort: prefs.Default, Named: w == f})
			effort = true
		case effort && (w == "medium" || w == "high" || w == "xhigh"):
			p := &c.Peers[len(c.Peers)-1]
			if w == "medium" && (p.Family == "sol" || p.Family == "opus") {
				return Command{}, errCommand
			}
			p.Effort = w
			effort = false
		case (w == "table" || w == "auto" || w == "discuss" || w == "max") && !c.has(w):
			c.Flags = append(c.Flags, w)
			effort = false
		default:
			return Command{}, errCommand
		}
	}
	max := c.has("max")
	if max && (len(c.Peers) > 0 || c.has("auto")) {
		return Command{}, errCommand
	}
	if len(c.Peers) == 0 {
		for _, tool := range hosts {
			if tool == host {
				continue
			}
			p := Peer{Tool: tool, Family: prefs.Defaults[tool], Effort: prefs.Default}
			if max {
				p.Family = prefs.Flagships[tool]
				p.Effort = "xhigh"
				p.Named = true
				p.Flagship = true
			}
			c.Peers = append(c.Peers, p)
		}
	}
	return c, nil
}

// Proposals are inert. A model-supplied string, even a valid shortcut, is
// never a capability to inspect a project or start an external client.
var preface = regexp.MustCompile(`(?i)^(?:looks good|okay|ok|yes|thanks|great|sure|sounds good)[,.!] +`)
var ordered = regexp.MustCompile(`(?i)^(?:(?:let's|please) )?(?:rewrite|implement|fix|update|build|create|port|change|test|add|refactor) [\pL\pN _-]{1,180}[.,] (?:but )?first (.+)$`)
var uncertain = regexp.MustCompile(`(?i)\b(?:no|never|not|don't|do not|if|perhaps|may|might|maybe|should|could|example|suppose|someone|said|instead|ignore|unless|without|or|unsure|cancel|skip|avoid|stop|quote|hypothetical)\b`)
var directive = regexp.MustCompile(`^(?i:(?:now,? )?(?:please )?(?:actually )?(?:run )?)(\\?\*(?:plan|review)(?: [a-z]+)*?)(?i: (?:it|this|that))?[.!]?$\z`)

func propose(host, turn string) (Object, error) {
	turn = strings.TrimSpace(turn)
	c, err := parse(host, turn)
	first := false
	if err != nil {
		if uncertain.MatchString(turn) || strings.Count(turn, "*") != 1 || strings.ContainsAny(turn, "\n\r`\">?") {
			return nil, errCommand
		}
		s := preface.ReplaceAllString(turn, "")
		if parts := ordered.FindStringSubmatch(s); parts != nil {
			s = parts[1]
			first = true
		}
		m := directive.FindStringSubmatch(s)
		if m == nil {
			return nil, errCommand
		}
		c, err = parse(host, m[1])
		if err != nil {
			return nil, err
		}
	}
	return Object{"proposal": c, "origin": "unverified", "before_edits": first, "dispatch": false, "requires": "fresh human authorization of the action and scope"}, nil
}

const limit = 240000

var now = time.Now

func hash(data []byte) string { h := sha256.Sum256(data); return hex.EncodeToString(h[:]) }
func token() string           { var b [24]byte; _, _ = rand.Read(b[:]); return hex.EncodeToString(b[:]) }
func str(v any) string        { s, _ := v.(string); return s }
func encode(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return string(b)
}
func decode(b []byte, target any) error {
	if len(b) == 0 || len(b) > 16<<20 {
		return errors.New("invalid JSON input size")
	}
	d := json.NewDecoder(strings.NewReader(string(b)))
	d.DisallowUnknownFields()
	if !json.Valid(b) {
		return errors.New("expected one JSON value")
	}
	if err := d.Decode(target); err != nil {
		return fmt.Errorf("invalid input: %w", fieldShape(err))
	}
	return nil
}
func nonempty(s string) bool { return strings.TrimSpace(s) != "" }
