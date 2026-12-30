package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
)

const normalTimeout = 480 * time.Second
const reviewTimeout = 900 * time.Second

// The Mac apps bundle a Codex client outside the user's home. Tests move this
// folder so that they can never start the real one.
var applications = "/Applications"

func executable(tool string) (string, error) {
	name := tool
	if tool == "antigravity" {
		name = "agy"
	}
	if !slices.Contains(hosts, tool) {
		return "", errors.New("unknown provider")
	}
	var candidates []string
	if tool == "codex" && runtime.GOOS == "darwin" {
		for _, app := range []string{"Codex", "ChatGPT"} {
			candidates = append(candidates, filepath.Join(applications, app+".app/Contents/Resources/codex-cli/CodexCLI.app/Contents/MacOS/codex"))
		}
	}
	candidates = append(candidates, filepath.Join(home(), ".local", "bin", name+suffix))
	for _, p := range candidates {
		if path, err := exec.LookPath(p); err == nil {
			return path, nil
		}
	}
	p, err := exec.LookPath(name)
	if err != nil || !filepath.IsAbs(p) {
		return "", errors.New("signed-in client not found: " + tool)
	}
	return p, nil
}
func fetch(url string) (string, error) {
	client := http.Client{Timeout: 30 * time.Second, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if req.URL.Scheme != "https" || len(via) > 4 {
			return errors.New("invalid redirect")
		}
		return nil
	}}
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "parallel-pens-public-catalog/1")
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return "", fmt.Errorf("publisher returned %d", resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 6000001))
	if err != nil || len(b) > 6000000 {
		return "", errors.New("publisher data unavailable or too large")
	}
	return strings.TrimPrefix(string(b), "\ufeff"), nil
}

// Nothing left this machine. The attempt can be approved and sent again.
var errNotSent = errors.New("client could not start, nothing sent")

// Report a known cause in our own words. Client output can contain private text,
// so never pass it on.
var failureCauses = []struct {
	pattern *regexp.Regexp
	reason  string
}{
	{regexp.MustCompile(`(?i)(?:usage|rate|session|weekly|spend(?:ing)?|credit) limit|quota|too many requests|\b429\b|credit balance|resource_exhausted`), "usage limit reached"},
	{regexp.MustCompile(`(?i)(?:unknown|unexpected|unrecognized|invalid) (?:option|argument|flag|value)|flag provided but not defined`), "the client rejected an option, check its version"},
	{regexp.MustCompile(`(?i)not (?:logged|signed) in|/login|\b(?:log|sign) in\b|unauthori[sz]ed|unauthenticated|\b401\b|invalid api key`), "sign-in needed"},
	{regexp.MustCompile(`(?i)model\b.{0,60}(?:not found|not exist|not available|unavailable|not supported)|(?:unknown|invalid|unsupported) model`), "model unavailable"},
	{regexp.MustCompile(`(?i)overloaded|service unavailable|internal server error|\b(?:502|503|529)\b`), "provider unavailable"},
	{regexp.MustCompile(`(?i)enotfound|econn[a-z]+|etimedout|dns|network|connection (?:refused|reset|error|failed)|could not connect`), "connection failed"},
}

func failureReason(stderr, stdout string) string {
	for _, line := range strings.Split(stdout, "\n") {
		if lower := strings.ToLower(line); strings.Contains(lower, "error") || strings.Contains(lower, "fail") {
			stderr += "\n" + line
		}
	}
	for _, cause := range failureCauses {
		if cause.pattern.MatchString(stderr) {
			return cause.reason
		}
	}
	return ""
}

// Say how much arrived, so that a stalled client differs from a slow one.
type timeoutError struct {
	limit    time.Duration
	received int
}

func (e *timeoutError) Error() string {
	if e.received == 0 {
		return fmt.Sprintf("client timed out after %s without any output", e.limit)
	}
	return fmt.Sprintf("client timed out after %s with %d bytes of output but no finished answer", e.limit, e.received)
}

func tail(s string, n int) string { return s[max(0, len(s)-n):] }

func clientRun(dir, path, input string, timeout time.Duration, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Dir = dir
	cmd.Stdin = strings.NewReader(input)
	cmd.WaitDelay = 3 * time.Second
	output := &capBuffer{max: 4 << 20}
	cmd.Stdout = output
	// Use a file, not a pipe. A helper that keeps a pipe open would turn a
	// successful answer into an error.
	if notes, err := os.CreateTemp("", "pens-client-"); err == nil {
		defer os.Remove(notes.Name())
		defer notes.Close()
		cmd.Stderr = notes
	}
	err := runClient(cmd)
	if err == nil {
		return output.String(), nil
	}
	if cmd.Process == nil {
		return "", errNotSent
	}
	if ctx.Err() != nil {
		return "", &timeoutError{timeout, output.Len()}
	}
	if output.full {
		return "", errors.New("client output too large")
	}
	message := ""
	if notes, ok := cmd.Stderr.(*os.File); ok {
		if size, err := notes.Seek(0, io.SeekEnd); err == nil {
			b := make([]byte, min(size, 8<<10))
			n, _ := notes.ReadAt(b, size-int64(len(b)))
			message = string(b[:n])
		}
	}
	reason := failureReason(message, tail(output.String(), 8<<10))
	if reason == "" {
		reason = "no recognized cause"
	}
	if code := cmd.ProcessState.ExitCode(); code > 0 {
		return "", fmt.Errorf("client failed: %s (exit code %d)", reason, code)
	}
	return "", fmt.Errorf("client failed: %s", reason)
}

type Catalog struct {
	Checked time.Time
	Models  map[string][]string
}

func refresh(tool string) (map[string][]string, error) {
	models := map[string][]string{}
	if tool == "claude" {
		page, err := fetch("https://platform.claude.com/docs/en/models/overview.md")
		if err != nil {
			return nil, err
		}
		_, section, ok := strings.Cut(page, "## Latest models")
		if !ok {
			return nil, errors.New("latest Claude catalog missing")
		}
		section, _, _ = strings.Cut(section, "\n## ")
		row := regexp.MustCompile(`(?m)^\| Claude API ID \|.+$`).FindString(section)
		for _, id := range regexp.MustCompile("`(claude-[a-z]+-[0-9]+(?:-[0-9]+)*)`").FindAllStringSubmatch(row, -1) {
			models[id[1]] = nil
		}
	} else {
		path, err := executable(tool)
		if err != nil {
			return nil, err
		}
		dir, err := os.MkdirTemp("", "pens-catalog-")
		if err != nil {
			return nil, err
		}
		defer os.RemoveAll(dir)
		if tool == "codex" {
			data, err := clientRun(dir, path, "", 50*time.Second, "debug", "models")
			if err != nil {
				return nil, err
			}
			var rows struct {
				Models []struct {
					Slug, Visibility string
					Levels           []struct{ Effort string } `json:"supported_reasoning_levels"`
				}
			}
			if err = json.Unmarshal([]byte(data), &rows); err != nil {
				return nil, err
			}
			for _, r := range rows.Models {
				if r.Visibility != "hide" {
					for _, v := range r.Levels {
						models[r.Slug] = append(models[r.Slug], v.Effort)
					}
				}
			}
		} else {
			data, err := clientRun(dir, path, "", 50*time.Second, "models")
			if err != nil {
				return nil, err
			}
			for _, s := range strings.Split(data, "\n") {
				if strings.HasPrefix(s, "gemini-") {
					models[strings.Fields(s)[0]] = nil
				}
			}
		}
	}
	if len(models) == 0 {
		return nil, errors.New("empty model catalog")
	}
	return models, nil
}

var refreshCatalog = refresh

// The Claude list comes from a public page, so Claude can work while the page
// cannot be reached. Reuse an old list for up to a week and tell the user.
func catalog(tool string) (models map[string][]string, note string, err error) {
	if err = privateDir(dataPath("catalogs")); err != nil {
		return nil, "", err
	}
	p := dataPath("catalogs", tool+".json")
	var cache Catalog
	cached := loadFile(p, &cache) == nil && cache.Models != nil
	if cached && recent(cache.Checked) {
		return cache.Models, "", nil
	}
	if models, err = refreshCatalog(tool); err != nil {
		if age := now().Sub(cache.Checked); tool == "claude" && cached && age >= 0 && age < 7*24*time.Hour {
			return cache.Models, "Model list from " + cache.Checked.UTC().Format("2 January 2006") + ", the current list is unavailable", nil
		}
		return nil, "", err
	}
	return models, "", save(p, Catalog{now(), models})
}
func recent(t time.Time) bool { age := now().Sub(t); return age >= 0 && age < 24*time.Hour }
func versionParts(v string) []int {
	var parts []int
	for _, s := range strings.FieldsFunc(v, func(r rune) bool { return r == '.' || r == '-' }) {
		n, _ := strconv.Atoi(s)
		parts = append(parts, n)
	}
	return parts
}
func selectModel(p Peer, models map[string][]string) (string, error) {
	family := regexp.QuoteMeta(p.Family)
	var pattern string
	var min []int
	switch p.Tool {
	case "claude":
		pattern = `^claude-` + family + `-(\d+(?:-\d+)*)$`
		min = versionParts(prefs.Floors[p.Family])
	case "codex":
		pattern = `^gpt-(\d+(?:\.\d+)*)-` + family + "$"
	case "antigravity":
		pattern = `^gemini-(\d+(?:\.\d+)*)-` + family + "-" + p.Effort + "$"
	default:
		return "", errors.New("unknown client")
	}
	re := regexp.MustCompile(pattern)
	var winner string
	var best []int
	for id, levels := range models {
		match := re.FindStringSubmatch(id)
		if match == nil || p.Tool == "codex" && !slices.Contains(levels, p.Effort) {
			continue
		}
		parts := versionParts(match[1])
		if slices.Compare(parts, min) >= 0 && slices.Compare(parts, best) > 0 {
			winner = id
			best = parts
		}
	}
	if winner == "" {
		return "", errors.New("requested family or effort unavailable")
	}
	return winner, nil
}
func resolve(p Peer, choice Choice) (Peer, error) {
	if _, err := executable(p.Tool); err != nil {
		return p, err
	}
	if p.Model != "" {
		return p, nil
	}
	models, note, err := catalog(p.Tool)
	if err != nil {
		return p, err
	}
	if !p.Named && choice.Family != "" && nonempty(choice.Evidence) && choice.Family != p.Family {
		cp := p
		cp.Family = choice.Family
		if id, e := selectModel(cp, models); e == nil && !(p.Tool == "claude" && prefs.Families[cp.Family] != "claude") && !(p.Effort == "medium" && (cp.Family == "sol" || cp.Family == "opus")) {
			cp.Selection = joined(choice.Evidence, note)
			cp.Model = id
			return cp, nil
		}
		p.Selection = "Unverified choice, retained preset"
	}
	p.Selection = joined(p.Selection, note)
	p.Model, err = selectModel(p, models)
	return p, err
}
func joined(a, b string) string {
	if a == "" || b == "" {
		return a + b
	}
	return a + ". " + b
}

type Response struct {
	Peer
	Answer   string             `json:"answer,omitempty"`
	Reported string             `json:"reported_model,omitempty"`
	Warning  string             `json:"warning,omitempty"`
	Usage    map[string]float64 `json:"usage,omitempty"`
}

func usage(tool string, record Object) map[string]float64 {
	u, _ := record["usage"].(Object)
	out := map[string]float64{}
	keys := map[string]string{"input_tokens": "input_tokens", "output_tokens": "output_tokens", "cache_read_tokens": "cache_read_tokens", "cache_write_tokens": "cache_write_tokens", "reasoning_tokens": "reasoning_output_tokens"}
	switch tool {
	case "codex":
		keys["cache_read_tokens"] = "cached_input_tokens"
	case "claude":
		keys["cache_read_tokens"] = "cache_read_input_tokens"
		keys["cache_write_tokens"] = "cache_creation_input_tokens"
	case "antigravity":
		keys["reasoning_tokens"] = "thinking_tokens"
	}
	for k, src := range keys {
		if v, ok := u[src].(float64); ok && v >= 0 && v == float64(int64(v)) {
			out[k] = v
		}
	}
	if _, ok := out["input_tokens"]; ok && tool == "claude" {
		out["input_tokens"] += out["cache_read_tokens"] + out["cache_write_tokens"]
	}
	if c, ok := record["total_cost_usd"].(float64); ok && c >= 0 {
		out["cost_usd"] = c
	}
	return out
}

// Clients add a release date or a context size to the same model's ID.
var modelDetail = regexp.MustCompile(`(?:[-@]20\d{6})?(?:\[[a-z0-9]+\])?$`)

func sameModel(a, b string) bool {
	return modelDetail.ReplaceAllString(a, "") == modelDetail.ReplaceAllString(b, "")
}

// An answer is already paid for. Keep it when the client names another model
// and say so. Reject only missing, failed or ambiguous answers.
func receipt(p Peer, data, result string) (Response, error) {
	bad := errors.New("incomplete or conflicting client receipt")
	r := Response{Peer: p}
	var record Object
	var reported []string
	note := func(id string) {
		if id != "" {
			reported = append(reported, id)
		}
	}
	if p.Tool == "claude" {
		if json.Unmarshal([]byte(data), &record) != nil {
			return Response{}, bad
		}
		if record["is_error"] == true {
			if reason := failureReason(str(record["result"]), ""); reason != "" {
				return Response{}, errors.New("client failed: " + reason)
			}
			return Response{}, errors.New("client reported an error")
		}
		r.Answer = str(record["result"])
		note(str(record["model"]))
		// Helpers can use other families. A helper of the same family does not
		// matter as long as the requested model was also used.
		used, _ := record["modelUsage"].(Object)
		var family []string
		for id := range used {
			if strings.HasPrefix(id, "claude-"+p.Family+"-") {
				family = append(family, id)
			}
		}
		slices.Sort(family)
		if i := slices.IndexFunc(family, func(id string) bool { return sameModel(id, p.Model) }); i >= 0 {
			family = family[i : i+1]
		}
		for _, id := range family {
			note(id)
		}
		if len(reported) == 0 {
			r.Warning = "client did not confirm its model"
		}
	} else {
		for _, s := range strings.Split(data, "\n") {
			if !strings.HasPrefix(s, "{") {
				continue
			}
			var event Object
			if json.Unmarshal([]byte(s), &event) != nil {
				return Response{}, bad
			}
			if p.Tool == "codex" {
				typ := str(event["type"])
				if typ == "turn.started" || typ == "turn.completed" {
					note(str(event["model"]))
				}
				if typ == "turn.completed" {
					record = event
					r.Answer = result
				}
			} else {
				if event["event"] == "init" {
					init, _ := event["init"].(Object)
					note(str(init["model"]))
				}
				if event["event"] == "result" {
					if record != nil {
						return Response{}, bad
					}
					record, _ = event["result"].(Object)
					if record["status"] != "SUCCESS" {
						return Response{}, errors.New("client did not report success")
					}
					note(str(record["model"]))
					r.Answer = str(record["response"])
				}
			}
		}
	}
	if !nonempty(r.Answer) || record == nil {
		return Response{}, bad
	}
	for _, id := range reported {
		if r.Reported == "" || !sameModel(id, p.Model) {
			r.Reported = id
		}
		if !sameModel(id, p.Model) {
			r.Warning = fmt.Sprintf("client reported %q instead of the requested %s", tail(id, 80), p.Model)
			break
		}
	}
	r.Usage = usage(p.Tool, record)
	r.Answer = strings.TrimSpace(r.Answer)
	return r, nil
}
func invoke(p Peer, prompt string, timeout time.Duration) (Response, error) {
	dir, err := os.MkdirTemp("", "pens-peer-")
	if err != nil {
		return Response{}, fmt.Errorf("%w: %v", errNotSent, err)
	}
	defer os.RemoveAll(dir)
	cli, err := executable(p.Tool)
	if err != nil {
		return Response{}, fmt.Errorf("%w: %v", errNotSent, err)
	}
	var args []string
	switch p.Tool {
	case "claude":
		args = []string{"-p", "--safe-mode", "--tools", "", "--no-chrome", "--no-session-persistence", "--strict-mcp-config", "--mcp-config", `{"mcpServers":{}}`, "--output-format", "json", "--model", p.Model, "--effort", p.Effort}
	case "antigravity":
		deny := []string{"read_file(*)", "write_file(*)", "command(*)", "mcp(*)", "read_url(*)", "execute_url(*)"}
		args = []string{"--sandbox", "--mode", "plan", "--disable-slash-commands", "--settings", encode(Object{"permissions": Object{"deny": deny}}), "--model", p.Model, "--effort", p.Effort, "--input-format", "stream-json", "--output-format", "stream-json"}
		prompt = encode(Object{"event": "user", "message": Object{"content": prompt}}) + "\n"
	case "codex":
		args = []string{"exec", "--ephemeral", "--ignore-user-config", "--ignore-rules", "--skip-git-repo-check", "-c", `default_permissions="peer"`, "-c", `permissions.peer.filesystem={":root"="deny",":minimal"="read",":workspace_roots"={"."="read"}}`, "-c", "permissions.peer.network.enabled=false", "-c", `approval_policy="never"`, "-c", "project_doc_max_bytes=0", "-c", `shell_environment_policy.inherit="none"`, "-c", `web_search="disabled"`, "-c", `model_reasoning_effort="` + p.Effort + `"`, "--enable", "skip_host_skill_discovery", "-m", p.Model}
		for _, f := range strings.Fields("apps plugins hooks multi_agent multi_agent_v2 browser_use browser_use_external in_app_browser computer_use image_generation view_image skill_search shell_snapshot") {
			args = append(args, "--disable", f)
		}
		args = append(args, "--json", "-o", filepath.Join(dir, "result"), "-")
	}
	data, err := clientRun(dir, cli, prompt, timeout, args...)
	if err != nil {
		return Response{}, err
	}
	result := ""
	if p.Tool == "codex" {
		f, err := os.Open(filepath.Join(dir, "result"))
		if err != nil {
			return Response{}, err
		}
		defer f.Close()
		b, err := io.ReadAll(io.LimitReader(f, 1<<20))
		if err != nil || len(b) == 1<<20 {
			return Response{}, errors.New("invalid response size")
		}
		result = string(b)
	}
	return receipt(p, data, result)
}
