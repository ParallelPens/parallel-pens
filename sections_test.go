package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func readText(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	must(t, err)
	return string(b)
}

const userConfig = "model = \"gpt\"\n\n[projects.\"/old\"]\ntrust_level = \"trusted\"\n"

// Install over existing files, then let the user edit around the managed sections.
func installThenEdit(t *testing.T) (string, string) {
	t.Helper()
	dir := isolated(t)
	rules, config := filepath.Join(dir, ".claude", "CLAUDE.md"), filepath.Join(codexHome(), "config.toml")
	for p, body := range map[string]string{rules: "# Mine\n\n- first\n", config: userConfig} {
		must(t, os.MkdirAll(filepath.Dir(p), 0700))
		must(t, os.WriteFile(p, []byte(body), 0600))
	}
	// The handshake needs a real service, so add its section without one.
	_, err := manage("install", []string{"codex", "claude"})
	must(t, err)
	before, err := inspect(config)
	must(t, err)
	after := before
	for _, mode := range []string{"plan", "review"} {
		after.Body, err = appendService(after.Body, mode, "/old/parallel-pens", false)
		must(t, err)
	}
	var m Manifest
	must(t, loadFile(dataPath("installed.json"), &m))
	step := []Change{{config, before, after}}
	m.Batches, m.Versions = append(m.Batches, step), append(m.Versions, m.Versions[0])
	must(t, commitChanges(Transaction{m, step}))
	must(t, os.WriteFile(rules, []byte("- above\n"+readText(t, rules)+"\n- below\n"), 0600))
	must(t, os.WriteFile(config, []byte("effort = \"high\"\n"+readText(t, config)+"[projects.\"/new\"]\ntrust_level = \"trusted\"\n"), 0600))
	return rules, config
}

func TestEditsAroundSectionsSurvive(t *testing.T) {
	rules, config := installThenEdit(t)
	if got := installationHealth()["status"]; got != "ok" {
		t.Fatal("doctor reports ordinary edits as damage", got)
	}
	edited := readText(t, rules)
	_, err := manage("update", []string{"antigravity"})
	must(t, err)
	if readText(t, rules) != edited {
		t.Fatal("update changed the user's text")
	}
	_, err = manage("rollback", nil)
	must(t, err)
	_, err = manage("rollback", nil)
	must(t, err)
	if text := readText(t, config); strings.Contains(text, "parallel_pens") || !strings.Contains(text, "/new") || !strings.HasPrefix(text, "effort = \"high\"\n"+userConfig) {
		t.Fatal("rollback lost settings", text)
	}
	_, err = manage("uninstall", nil)
	must(t, err)
	text := readText(t, rules)
	if strings.Contains(text, "cross-model") || !strings.HasPrefix(text, "- above\n# Mine\n\n- first\n") || !strings.HasSuffix(text, "\n- below\n") {
		t.Fatal("uninstall lost instructions", text)
	}
}

func TestSectionEditsAreNamedAndRecoverable(t *testing.T) {
	rules, config := installThenEdit(t)
	saved := map[string]string{rules: readText(t, rules), config: readText(t, config)}
	for path, change := range map[string][2]string{
		rules:  {"Load ~/.agents", "Never load ~/.agents"},
		config: {`"prompt"`, `"always"`},
	} {
		must(t, os.WriteFile(path, []byte(strings.Replace(saved[path], change[0], change[1], 1)), 0600))
		actions := []string{"uninstall"}
		if path == rules {
			actions = append(actions, "update")
		}
		for _, action := range actions {
			if _, err := manage(action, nil); err == nil || !strings.Contains(err.Error(), path) {
				t.Fatal("accepted or did not name an edited section", action, err)
			}
		}
		must(t, os.WriteFile(path, []byte(saved[path]), 0600))
	}
	// Settings that extend our server tables would dangle without the section.
	must(t, os.WriteFile(config, []byte(saved[config]+"[mcp_servers.parallel_pens_plan.env]\nA = \"b\"\n"), 0600))
	if _, err := manage("uninstall", nil); err == nil {
		t.Fatal("left a broken server table")
	}
	must(t, os.WriteFile(config, []byte(saved[config]), 0600))
	// Deleting the whole section is the documented way out.
	i, j := strings.Index(saved[rules], beginRule), strings.Index(saved[rules], endRule)+len(endRule)
	must(t, os.WriteFile(rules, []byte(saved[rules][:i]+saved[rules][j:]), 0600))
	if _, err := manage("uninstall", nil); err == nil || !strings.Contains(err.Error(), "update") {
		t.Fatal("no way out", err)
	}
	if installationHealth()["status"] != "attention" {
		t.Fatal("doctor missed a deleted section")
	}
	_, err := manage("install", []string{"claude"})
	must(t, err)
	if strings.Count(readText(t, rules), beginRule) != 1 {
		t.Fatal("section not restored")
	}
	_, err = manage("uninstall", nil)
	must(t, err)
	if text := readText(t, rules); strings.Contains(text, "cross-model") || !strings.Contains(text, "- below") {
		t.Fatal(text)
	}
}

func TestEditDuringInterruptedInstall(t *testing.T) {
	for _, applied := range []bool{false, true} {
		isolated(t)
		must(t, privateDir(dataPath()))
		p := filepath.Join(home(), "CLAUDE.md")
		before := Node{"file", "mine\n", 0600}
		after := Node{"file", "mine\n\n\n" + rule, 0600}
		live := before
		if applied {
			live = after
		}
		must(t, os.WriteFile(p, []byte(live.Body+"later\n"), 0600))
		changes := []Change{{p, before, after}}
		must(t, save(dataPath("pending.json"), Transaction{Manifest{Batches: [][]Change{changes}, Versions: []string{"x"}}, changes}))
		_, err := manage("update", nil)
		must(t, err)
		if text := readText(t, p); strings.Count(text, beginRule) != 1 || !strings.Contains(text, "later\n") {
			t.Fatal("lost an edit or the section", text)
		}
		_, err = manage("uninstall", nil)
		must(t, err)
		if text := readText(t, p); strings.Contains(text, beginRule) || !strings.HasPrefix(text, "mine\n") || !strings.HasSuffix(text, "later\n") {
			t.Fatal(text)
		}
	}
}

// Files that migrated from the Python version also hold sections that the
// installer retired. Restore them even if the surrounding text changed.
func TestUninstallAfterMigrationAndEdits(t *testing.T) {
	dir := isolated(t)
	plan := legacyStanza("plan", filepath.Join(dir, "python3"), filepath.Join(codexHome(), "cross-model-planner"))
	review := legacyStanza("review", filepath.Join(dir, "python3"), filepath.Join(codexHome(), "parallel-pens-review", strings.Repeat("a", 64)))
	original := "name = \"mine\"\n" + plan + "\n\n[projects.\"/kept\"]\ntrust_level = \"trusted\"\n\n" + review + "\n"
	installed := original
	var err error
	for _, mode := range []string{"plan", "review"} {
		installed, err = retireService(installed, mode, true)
		must(t, err)
		installed, err = appendService(installed, mode, "/go/parallel-pens", false)
		must(t, err)
	}
	p := filepath.Join(codexHome(), "config.toml")
	must(t, os.MkdirAll(codexHome(), 0700))
	must(t, os.WriteFile(p, []byte(installed+"[projects.\"/new\"]\ntrust_level = \"trusted\"\n"), 0600))
	must(t, privateDir(dataPath()))
	must(t, save(dataPath("installed.json"), Manifest{Versions: []string{"x"}, Batches: [][]Change{{{p, Node{"file", original, 0600}, Node{"file", installed, 0600}}}}}))
	_, err = manage("uninstall", nil)
	must(t, err)
	text := readText(t, p)
	for _, want := range []string{plan, review, "/kept", "/new", "name = \"mine\""} {
		if strings.Count(text, want) != 1 {
			t.Fatal("missing or repeated", want, text)
		}
	}
	if strings.Contains(text, "parallel_pens_") {
		t.Fatal("kept a managed service", text)
	}
}

func TestMissingLinkIsReplaced(t *testing.T) {
	dir := isolated(t)
	_, err := manage("install", []string{"codex", "--trust-full-access"})
	must(t, err)
	link := filepath.Join(dir, skillDirs["codex"], "cross-model")
	must(t, os.RemoveAll(link))
	_, err = manage("update", nil)
	must(t, err)
	if _, err = os.Lstat(link); err != nil {
		t.Fatal("update did not restore the skill", err)
	}
	// Deleting the trust file revokes trust. No restore may bring it back.
	_, err = manage("update", []string{"--disable-full-access"})
	must(t, err)
	_, err = manage("rollback", nil)
	must(t, err)
	must(t, os.Remove(dataPath(trustFile)))
	_, err = manage("rollback", nil)
	must(t, err)
	if trustsFullAccess() {
		t.Fatal("restored deleted trust")
	}
}
