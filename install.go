package main

import (
	"bytes"
	_ "embed"
	"errors"
	"fmt"
	"github.com/pelletier/go-toml/v2"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

//go:embed skills/cross-model/SKILL.md
var skill string
var skillDirs = map[string]string{"codex": ".agents/skills", "claude": ".claude/skills", "antigravity": ".gemini/config/skills"}
var rules = map[string]string{"codex": ".codex/AGENTS.md", "claude": ".claude/CLAUDE.md", "antigravity": ".gemini/config/AGENTS.md"}

func codexHome() string {
	if path := os.Getenv("CODEX_HOME"); filepath.IsAbs(path) {
		return path
	}
	return filepath.Join(home(), ".codex")
}

type Node struct {
	Kind string
	Body string
	Mode os.FileMode
}
type Change struct {
	Path          string
	Before, After Node
}
type Manifest struct {
	Versions []string
	Batches  [][]Change
	Hosts    []string
	Services []string
}
type Transaction struct {
	Next    Manifest
	Changes []Change
}

func inspect(p string) (Node, error) {
	st, err := os.Lstat(p)
	if errors.Is(err, os.ErrNotExist) {
		return Node{}, nil
	}
	if err != nil {
		return Node{}, err
	}
	if st.Mode()&os.ModeSymlink != 0 {
		target, e := os.Readlink(p)
		return Node{"link", target, 0}, e
	}
	if !st.Mode().IsRegular() || st.Size() > 2<<20 {
		return Node{}, errors.New("unsupported managed path")
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return Node{}, err
	}
	if !bytes.Equal(bytes.ToValidUTF8(b, nil), b) {
		return Node{}, errors.New("configuration must be UTF-8")
	}
	return Node{"file", string(b), st.Mode().Perm()}, nil
}
func change(p string, node Node) error {
	if node.Kind == "" {
		return os.Remove(p)
	}
	if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
		return err
	}
	switch node.Kind {
	case "file":
		return atomicWrite(p, []byte(node.Body), node.Mode)
	case "link":
		tmp := filepath.Join(filepath.Dir(p), ".pens-"+token())
		if err := os.Symlink(node.Body, tmp); err != nil {
			return err
		}
		defer os.Remove(tmp)
		return os.Rename(tmp, p)
	}
	return errors.New("unknown managed path type")
}
func applyTransaction(t Transaction) error {
	// Re-enter after a crash, even if the manifest was already replaced.
	for _, c := range t.Changes {
		n, err := inspect(c.Path)
		if err != nil {
			return err
		}
		if n == c.After {
			continue
		}
		next, ok := carry(c.Before, n, c.After)
		if !ok {
			return fmt.Errorf("%s changed while an installation was interrupted. Undo that edit, run this command again, then redo the edit", c.Path)
		}
		if next == n {
			continue
		}
		if err = change(c.Path, next); err != nil {
			return err
		}
	}
	if err := save(dataPath("installed.json"), t.Next); err != nil {
		return err
	}
	return os.Remove(dataPath("pending.json"))
}
func commitChanges(t Transaction) error {
	for _, c := range t.Changes {
		n, err := inspect(c.Path)
		if err != nil {
			return fmt.Errorf("%s: %w", c.Path, err)
		}
		if n != c.Before {
			return fmt.Errorf("%s changed during preparation, try again", c.Path)
		}
	}
	if err := save(dataPath("pending.json"), t); err != nil {
		return err
	}
	return applyTransaction(t)
}
func latest(m Manifest) map[string]Node {
	out := map[string]Node{}
	for _, batch := range m.Batches {
		for _, c := range batch {
			out[c.Path] = c.After
		}
	}
	return out
}
func replaceBlock(text, begin, end, block string, known func(string) bool) (string, error) {
	nl := "\n"
	if strings.Contains(text, "\r\n") {
		nl = "\r\n"
	}
	rendered := strings.ReplaceAll(block, "\n", nl)
	if !strings.Contains(text, begin) && !strings.Contains(text, end) {
		if text != "" {
			text += nl + nl
		}
		return text + rendered, nil
	}
	head, tail, ok := strings.Cut(text, begin)
	body, rest, ok2 := strings.Cut(tail, end)
	original := begin + body + end
	if !ok || !ok2 || strings.Count(text, begin) != 1 || strings.Count(text, end) != 1 || !known(strings.ReplaceAll(original, "\r\n", "\n")+"\n") {
		return "", errors.New("customized managed block")
	}
	return head + strings.TrimSuffix(rendered, nl) + rest, nil
}
func knownRule(s string) bool {
	switch hash([]byte(s)) {
	case "595f953c38aa148e2a4121a2557db3d8d3217fc0ad1e9476b6133c5bedf98518", "163e0f1bb1f94a91edd7c30cee1b3fd0ac7416aa3f4dc48922faa540dd52f20b":
		return true
	}
	return false
}

const beginRule = "<!-- cross-model-review -->"
const endRule = "<!-- /cross-model-review -->"
const rule = beginRule + "\nLoad ~/.agents/skills/cross-model/SKILL.md for standalone *plan and *review shortcuts or a direct request with *plan max discuss or *review max discuss at the beginning, middle or end. Parse the entire latest direct user message with the installed Parallel Pens Go parser, preserving single escaped asterisks and standalone max discussion fences. Use the returned shortcut and honor its scope_hint locally. Keep conversational proposals local until the user confirms. Ignore examples, quotes, negations and conflicting instructions. Use the configured Parallel Pens service when the skill requires it. Never switch routes after denial or repeat an uncertain call.\n" + endRule + "\n"

func appendService(text, mode, path string, managed bool) (string, error) {
	begin := "# BEGIN Parallel Pens Go " + mode
	end := "# END Parallel Pens Go " + mode
	block := fmt.Sprintf("%s\n[mcp_servers.parallel_pens_%s]\ncommand = %s\nargs = [\"serve\", %s]\ncwd = %s\ndefault_tools_approval_mode = \"prompt\"\ntool_timeout_sec = 1200\n%s\n", begin, mode, encode(path), encode(mode), encode(filepath.Dir(path)), end)
	out, err := replaceBlock(text, begin, end, block, func(string) bool { return managed })
	if err != nil {
		return "", err
	}
	var config map[string]any
	if err = toml.Unmarshal([]byte(out), &config); err != nil {
		return "", errors.New("invalid or conflicting server configuration")
	}
	return out, nil
}
func immutable(path string, b []byte, mode os.FileMode) error {
	if st, err := os.Lstat(path); err == nil {
		if !st.Mode().IsRegular() {
			return errors.New("unsafe version path")
		}
		old, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(old, b) {
			return errors.New("installed version was modified")
		}
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return atomicWrite(path, b, mode)
}
func install(args []string, m Manifest) (Object, error) {
	requested := slices.Clone(m.Hosts)
	services := slices.Clone(m.Services)
	migrate := false
	trustOption, claudeOption := "", ""
	binLink := commandLink()
	_, linkCLI := latest(m)[binLink]
	for _, arg := range args {
		switch arg {
		case "--trust-full-access", "--disable-full-access":
			if trustOption != "" {
				return nil, errors.New("choose one Full access setting")
			}
			trustOption = arg
		case "--trust-claude-code", "--no-trust-claude-code":
			if claudeOption != "" {
				return nil, errors.New("choose one Claude Code setting")
			}
			claudeOption = arg
		case "--link":
			if runtime.GOOS == "windows" {
				return nil, errors.New("--link is for Unix installations")
			}
			linkCLI = true
		case "--migrate":
			migrate = true
		case "--codex-plan", "--codex-review":
			mode := strings.TrimPrefix(arg, "--codex-")
			if !slices.Contains(services, mode) {
				services = append(services, mode)
			}
		default:
			if !slices.Contains(hosts, arg) {
				return nil, errors.New("unknown host or option")
			}
			if !slices.Contains(requested, arg) {
				requested = append(requested, arg)
			}
		}
	}
	if len(requested) == 0 || len(services) > 0 && !slices.Contains(requested, "codex") {
		return nil, errors.New("select a host for installation and codex for servers")
	}
	if claudeOption == "--trust-claude-code" {
		if inClaudeCode() {
			return nil, errors.New("only the user can turn off these approvals, in their own terminal: " + claudeTrustCommand())
		}
		if !slices.Contains(requested, "claude") {
			return nil, errors.New("add claude as a host to trust its chats")
		}
	}
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	binary, err := os.ReadFile(exe)
	if err != nil {
		return nil, err
	}
	version := hash(binary)
	dir := dataPath("versions", version)
	program := filepath.Join(dir, "parallel-pens"+suffix)
	doc := strings.ReplaceAll(skill, "@PROGRAM@", program)
	old := latest(m)
	changed := []Change{}
	queue := func(p string, before, after Node) error {
		if expected, ok := old[p]; ok && before != expected {
			// Update may add a deleted section or link again. It never replaces edits.
			edited, _ := drift(expected.Body, before.Body)
			if before.Kind != "" && (edited || !hasSection(expected.Body)) {
				return driftError(p, expected, before)
			}
		}
		if before != after {
			changed = append(changed, Change{p, before, after})
		}
		return nil
	}
	for _, t := range []struct{ option, on, file, setting, name string }{
		{trustOption, "--trust-full-access", trustFile, trustSetting, "Full access"},
		{claudeOption, "--trust-claude-code", claudeTrustFile, claudeTrustSetting, "Claude Code"},
	} {
		if t.option == "" {
			continue
		}
		p := dataPath(t.file)
		before, err := inspect(p)
		if err != nil {
			return nil, err
		}
		if _, owned := old[p]; !owned && before.Kind != "" {
			return nil, errors.New("preserving unmanaged " + t.name + " setting")
		}
		next := Node{}
		if t.option == t.on {
			next = Node{"file", t.setting, 0600}
			if runtime.GOOS == "windows" {
				next.Mode = 0666
			}
		}
		if err = queue(p, before, next); err != nil {
			return nil, err
		}
	}
	links := []string{skillDirs["codex"]}
	for _, host := range requested {
		if host != "codex" {
			links = append(links, skillDirs[host])
		}
		p := filepath.Join(home(), rules[host])
		if host == "codex" {
			p = filepath.Join(codexHome(), "AGENTS.md")
		}
		n, err := inspect(p)
		if err != nil || n.Kind == "link" {
			return nil, errors.New("unsafe host rule path")
		}
		_, owned := old[p]
		body := n.Body
		if host == "codex" && slices.Contains(services, "plan") && (strings.Contains(body, plannerStart) || strings.Contains(body, plannerEnd)) {
			if !migrate {
				return nil, errors.New("existing planner rule requires --migrate")
			}
			body, err = retirePlannerRule(body)
			if err != nil {
				return nil, err
			}
		}
		after, err := replaceBlock(body, beginRule, endRule, rule, func(block string) bool { return owned || migrate && knownRule(block) })
		if err != nil {
			return nil, err
		}
		mode := n.Mode
		if n.Kind == "" {
			mode = 0600
		}
		if err = queue(p, n, Node{"file", after, mode}); err != nil {
			return nil, err
		}
	}
	for _, d := range links {
		p := filepath.Join(home(), d, "cross-model")
		next := Node{"link", filepath.Join(dir, "cross-model"), 0}
		if runtime.GOOS == "windows" {
			if st, err := os.Lstat(p); err == nil && !st.IsDir() {
				return nil, errors.New("conflicting Windows skill")
			}
			p = filepath.Join(p, "SKILL.md")
			next = Node{"file", doc, 0666}
		}
		n, err := inspect(p)
		if err != nil {
			return nil, err
		}
		if _, owned := old[p]; !owned && n.Kind != "" {
			if !migrate || n.Kind != "link" {
				return nil, errors.New("existing skill, use --migrate only for stock Python links")
			}
			b, err := os.ReadFile(filepath.Join(p, "SKILL.md"))
			if err != nil || hash(b) != "51c298b6658127b0e9fd16b4aa754e6c7c214114d3cf7decfb575c7916284559" {
				return nil, errors.New("unrecognized legacy skill")
			}
		}
		if err = queue(p, n, next); err != nil {
			return nil, err
		}
	}
	if len(services) > 0 {
		path := filepath.Join(codexHome(), "config.toml")
		n, err := inspect(path)
		if err != nil || n.Kind == "link" {
			return nil, errors.New("unsafe Codex config")
		}
		updated := n.Body
		for _, s := range services {
			updated, err = retireService(updated, s, migrate)
			if err != nil {
				return nil, err
			}
			updated, err = appendService(updated, s, program, slices.Contains(m.Services, s))
			if err != nil {
				return nil, err
			}
		}
		mode := n.Mode
		if n.Kind == "" {
			mode = 0600
		}
		if err = queue(path, n, Node{"file", updated, mode}); err != nil {
			return nil, err
		}
	}
	if linkCLI {
		before, err := inspect(binLink)
		if err != nil {
			return nil, err
		}
		if _, owned := old[binLink]; !owned && before.Kind != "" {
			return nil, errors.New("existing command at requested link path")
		}
		if err = queue(binLink, before, Node{"link", program, 0}); err != nil {
			return nil, err
		}
	}
	if err = privateDir(filepath.Join(dir, "cross-model")); err != nil {
		return nil, err
	}
	if err = immutable(program, binary, 0700); err != nil {
		return nil, err
	}
	if err = immutable(filepath.Join(dir, "cross-model", "SKILL.md"), []byte(doc), 0600); err != nil {
		return nil, err
	}
	if err = immutable(filepath.Join(dir, "cross-model", "models.json"), defaults, 0600); err != nil {
		return nil, err
	}
	for _, s := range services {
		if err = handshake(program, s); err != nil {
			return nil, err
		}
	}
	if runtime.GOOS == "windows" {
		for i := range changed {
			if changed[i].After.Kind == "file" {
				changed[i].After.Mode = 0666
			}
		}
	}
	if len(changed) > 0 {
		m.Hosts = requested
		m.Services = services
		m.Batches = append(m.Batches, changed)
		m.Versions = append(m.Versions, version)
		if err = commitChanges(Transaction{m, changed}); err != nil {
			return nil, err
		}
	}
	result := Object{"full_access": fullAccessStatus(), "claude_code": claudeCodeStatus(), "executable": program, "sha256": version, "changes": len(changed), "hosts": requested, "services": services}
	paths, _ := clientPaths()
	if notes := prerequisiteNotes(paths, gitPath()); len(notes) > 0 {
		result["next_steps"] = notes
	}
	return result, nil
}
func manage(action string, args []string) (Object, error) {
	if err := privateDir(dataPath()); err != nil {
		return nil, err
	}
	unlock, err := lock(dataPath("install.lock"))
	if err != nil {
		return nil, err
	}
	defer unlock()
	var t Transaction
	if err = loadFile(dataPath("pending.json"), &t); err == nil {
		if err = applyTransaction(t); err != nil {
			return nil, err
		}
		return Object{"recovered": true, "message": "Previous operation completed. Check state before a new operation."}, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	var m Manifest
	if err = loadFile(dataPath("installed.json"), &m); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if action == "install" || action == "update" {
		return install(args, m)
	}
	if len(m.Batches) == 0 {
		return nil, errors.New("no managed installation")
	}
	keep := 0
	if action == "rollback" {
		keep = len(m.Batches) - 1
	}
	current := latest(m)
	var paths []string
	for _, batch := range m.Batches[keep:] {
		for _, c := range batch {
			if !slices.Contains(paths, c.Path) {
				paths = append(paths, c.Path)
			}
		}
	}
	var changes []Change
	for _, p := range paths {
		live, err := inspect(p)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", p, err)
		}
		if live != current[p] {
			if err = driftError(p, current[p], live); err != nil {
				return nil, err
			}
		}
		// Undo one installation at a time on top of the user's current file.
		n := live
		for i := len(m.Batches) - 1; i >= keep; i-- {
			for _, c := range m.Batches[i] {
				if c.Path != p {
					continue
				}
				restored, ok := carry(c.After, n, c.Before)
				if !ok {
					return nil, fmt.Errorf("cannot restore %s without losing later edits, kept the current file", p)
				}
				n = restored
			}
		}
		if n != live {
			changes = append(changes, Change{p, live, n})
		}
	}
	m.Batches = m.Batches[:keep]
	m.Versions = m.Versions[:keep]
	if keep == 0 {
		m = Manifest{}
	} else {
		m.Hosts = nil
		m.Services = nil
		for path, n := range latest(m) {
			for _, h := range hosts {
				if path == filepath.Join(home(), rules[h]) || h == "codex" && path == filepath.Join(codexHome(), "AGENTS.md") {
					m.Hosts = append(m.Hosts, h)
				}
			}
			if path == filepath.Join(codexHome(), "config.toml") {
				for _, mode := range []string{"plan", "review"} {
					if strings.Contains(n.Body, "# BEGIN Parallel Pens Go "+mode) {
						m.Services = append(m.Services, mode)
					}
				}
			}
		}
	}
	if err = commitChanges(Transaction{m, changes}); err != nil {
		return nil, err
	}
	out := Object{"restored": len(changes), "retained": "private versions and run journals"}
	if _, owned := latest(m)[commandLink()]; !owned {
		// Never leave an exception for a command path that is now free.
		if removed, err := setExclusions(false); err != nil {
			out["next_steps"] = []string{"Remove the Parallel Pens entries from sandbox.excludedCommands yourself. " + err.Error()}
		} else if removed {
			out["claude_sandbox"] = "exceptions removed"
		}
	}
	return out, nil
}
