package main

import (
	"errors"
	"fmt"
	"reflect"
	"strings"

	"github.com/pelletier/go-toml/v2"
)

// A managed text file is the user's own file plus marked sections. Only these
// sections belong to the installer. Edits anywhere else are ordinary use.
type section struct{ begin, end, server string }

var sections = []section{
	{beginRule, endRule, ""},
	{"# BEGIN Parallel Pens Go plan", "# END Parallel Pens Go plan", "parallel_pens_plan"},
	{"# BEGIN Parallel Pens Go review", "# END Parallel Pens Go review", "parallel_pens_review"},
}

func newline(text string) string {
	if strings.Contains(text, "\r\n") {
		return "\r\n"
	}
	return "\n"
}
func lf(text string) string { return strings.ReplaceAll(text, "\r\n", "\n") }

// Return equal offsets for a missing section and false for damaged markers.
func (s section) locate(text string) (int, int, bool) {
	i, j := strings.Index(text, s.begin), strings.Index(text, s.end)
	if i < 0 && j < 0 {
		return 0, 0, true
	}
	if i < 0 || j < i || strings.Count(text, s.begin) != 1 || strings.Count(text, s.end) != 1 {
		return 0, 0, false
	}
	return i, j + len(s.end), true
}
func (s section) body(text string) (string, bool) {
	i, j, ok := s.locate(text)
	return lf(text[i:j]), ok
}

// Undo what replaceBlock added. Keep the text on both sides apart.
func (s section) cut(text string) string {
	i, j, ok := s.locate(text)
	if !ok || i == j {
		return text
	}
	trim := func(t string) string { return strings.TrimSuffix(strings.TrimSuffix(t, "\n"), "\r") }
	head, tail := trim(trim(text[:i])), text[j:]
	tail = strings.TrimPrefix(strings.TrimPrefix(tail, "\r"), "\n")
	if head == "" || tail == "" {
		return head + tail
	}
	if !strings.HasSuffix(head, "\n") {
		head += newline(text)
	}
	if !strings.HasPrefix(tail, "\n") && !strings.HasPrefix(tail, "\r\n") {
		tail = newline(text) + tail
	}
	return head + tail
}
func hasSection(text string) bool {
	for _, s := range sections {
		if i, j, ok := s.locate(text); i != j || !ok {
			return true
		}
	}
	return false
}
func unmanaged(text string) string {
	for i := len(sections) - 1; i >= 0; i-- {
		text = sections[i].cut(text)
	}
	return text
}

const serviceMarker = "# BEGIN Parallel Pens Go "

// Settings outside the markers can still extend or replace a managed server.
func sameServers(want, live string, names ...string) bool {
	var a, b Object
	if toml.Unmarshal([]byte(want), &a) != nil || toml.Unmarshal([]byte(live), &b) != nil {
		return false
	}
	x, _ := a["mcp_servers"].(Object)
	y, _ := b["mcp_servers"].(Object)
	for _, name := range names {
		if !reflect.DeepEqual(x[name], y[name]) {
			return false
		}
	}
	return true
}

// Compare only the managed parts of an installed file with the current one.
func drift(want, live string) (edited, missing bool) {
	config := strings.Contains(want, serviceMarker)
	for _, s := range sections {
		a, ok := s.body(want)
		b, valid := s.body(live)
		if !ok || !valid || a != b && b != "" {
			return true, false
		}
		reference := want
		if a != b {
			missing = true
			reference = s.cut(want)
		}
		if config && s.server != "" && !sameServers(reference, live, s.server) {
			return true, false
		}
	}
	return false, missing
}
func driftError(path string, want, live Node) error {
	if hasSection(want.Body) && live.Kind != "link" {
		edited, missing := drift(want.Body, live.Body)
		if edited {
			return fmt.Errorf("the Parallel Pens section in %s was edited. Restore it, or delete the whole section and run update, then try again", path)
		}
		if missing {
			return fmt.Errorf("the Parallel Pens section is missing from %s. Run update to add it again, then retry", path)
		}
		return nil
	}
	if live.Kind == "" {
		return nil
	}
	return fmt.Errorf("preserving edited %s. Move it aside, then run update", path)
}

// Apply the installer's change between two versions to the user's current file.
// Report false if that would touch text the installer does not own.
func carry(from, live, to Node) (Node, bool) {
	if live == from {
		return to, true
	}
	if !hasSection(from.Body) && !hasSection(to.Body) {
		return to, live.Kind == ""
	}
	if live.Kind == "link" {
		return Node{}, false
	}
	// Prefer the original position of sections retired by a migration.
	if exact, ok := configPreamble(from, live, to); ok {
		return exact, true
	}
	body, ok := transplant(from.Body, live.Body, to.Body)
	if !ok {
		return Node{}, false
	}
	if strings.TrimSpace(body) == "" && (to.Kind == "" || live.Kind == "") {
		return Node{}, true
	}
	mode := live.Mode
	if live.Kind == "" {
		mode = to.Mode
	}
	return Node{"file", body, mode}, true
}
func transplant(from, live, to string) (string, bool) {
	rest, retired, err := legacySections(from, to)
	if err != nil || unmanaged(from) != unmanaged(rest) {
		return "", false
	}
	for i := len(sections) - 1; i >= 0; i-- {
		s := sections[i]
		old, a := s.body(from)
		next, b := s.body(to)
		current, c := s.body(live)
		if !a || !b || !c || current != old && current != next && current != "" {
			return "", false
		}
		if current == next || current == "" && old != "" {
			continue
		}
		nl := newline(live)
		block := strings.ReplaceAll(next, "\n", nl)
		start, stop, _ := s.locate(live)
		switch {
		case current == "":
			if live != "" {
				live += nl + nl
			}
			live += block + nl
		case next == "":
			live = s.cut(live)
		default:
			live = live[:start] + block + live[stop:]
		}
	}
	for _, block := range retired {
		nl := newline(live)
		if live != "" && !strings.HasSuffix(live, "\n") {
			live += nl
		}
		live += nl + strings.ReplaceAll(lf(block), "\n", nl) + nl
	}
	if !strings.Contains(from+to, serviceMarker) {
		return live, true
	}
	// Servers must match the version being applied, except deleted sections.
	names := []string{"cross_model_planner", "cross_model_reviewer"}
	var gone []string
	for _, s := range sections[1:] {
		if body, _ := s.body(live); body == "" {
			gone = append(gone, s.server)
		} else {
			names = append(names, s.server)
		}
	}
	return live, sameServers(to, live, names...) && sameServers("", live, gone...)
}

// Find stock Python sections that an installation removed between two versions.
func legacySections(from, to string) (rest string, blocks []string, err error) {
	rest = to
	if strings.Contains(to, plannerStart) && !strings.Contains(from, plannerStart) {
		i, j := strings.Index(to, plannerStart), strings.Index(to, plannerEnd)
		if rest, err = retirePlannerRule(to); err != nil || j < i {
			return "", nil, errors.New("customized planner rule")
		}
		blocks = append(blocks, to[i:j+len(plannerEnd)])
	}
	if !strings.Contains(from, serviceMarker) {
		return rest, blocks, nil
	}
	for _, mode := range []string{"plan", "review"} {
		before := rest
		if rest, err = retireService(rest, mode, true); err != nil {
			return "", nil, err
		}
		if n := len(before) - len(rest); n > 0 {
			i := 0
			for i < len(rest) && before[i] == rest[i] {
				i++
			}
			// The removed text can start earlier if it repeats its surroundings.
			for i > 0 && !strings.HasPrefix(before[i:], "[mcp_servers.cross_model_") && !strings.HasPrefix(before[i:], "# BEGIN Parallel Pens reviewer") {
				i--
			}
			blocks = append(blocks, before[i:i+n])
		}
	}
	return rest, blocks, nil
}
