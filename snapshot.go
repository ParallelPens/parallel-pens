package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"github.com/pmezard/go-difflib/difflib"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

var excluded = regexp.MustCompile(`(?i)(?:^|[._-])(?:credentials?|secrets?|tokens?|passwords?|private|id_rsa|id_ed25519)(?:[._-]|$)|\.(pem|key|p12|pfx|jks|kdbx)$`)
var blocked = strings.Fields("local node_modules secrets credentials vendor __pycache__ agents.md claude.md gemini.md")

const extensions = " .c .h .cc .cpp .hpp .cs .go .rs .py .pyi .rb .php .java .kt .kts .scala .swift .m .mm .js .ts .jsx .tsx .mjs .cjs .vue .svelte .sh .bash .zsh .sql .graphql .html .css .scss .ex .exs .erl .hs .lua .r .dart "

func safeName(name string) bool {
	if !filepath.IsLocal(name) || path.Clean(name) != name || strings.ContainsAny(name, "\\:\x00\r\n\t") {
		return false
	}
	for _, part := range strings.Split(name, "/") {
		if part == "" || part[0] == '.' || excluded.MatchString(part) || slices.Contains(blocked, strings.ToLower(part)) {
			return false
		}
	}
	return true
}

// Variables that make Git use another repository, index or pathspec style.
var gitOverrides = strings.Fields("GIT_DIR GIT_WORK_TREE GIT_COMMON_DIR GIT_INDEX_FILE GIT_OBJECT_DIRECTORY GIT_ALTERNATE_OBJECT_DIRECTORIES GIT_NAMESPACE GIT_PREFIX GIT_GRAFT_FILE GIT_SHALLOW_FILE GIT_REPLACE_REF_BASE GIT_LITERAL_PATHSPECS GIT_GLOB_PATHSPECS GIT_NOGLOB_PATHSPECS GIT_ICASE_PATHSPECS")

// Read only what is already on this machine. Older Git versions ignore
// GIT_NO_LAZY_FETCH, so no transport protocol is allowed either.
func gitEnvironment() []string {
	env := slices.DeleteFunc(os.Environ(), func(entry string) bool {
		name, _, _ := strings.Cut(entry, "=")
		return slices.Contains(gitOverrides, strings.ToUpper(name))
	})
	return append(env, "GIT_NO_LAZY_FETCH=1", "GIT_ALLOW_PROTOCOL=none", "GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0")
}
func git(dir, input string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	// A repository can configure a monitor program. Reading evidence must not run it.
	prefix := []string{"--no-pager", "-c", "core.fsmonitor=false"}
	if args[0] != "check-ignore" {
		prefix = append(prefix, "--literal-pathspecs")
	}
	cmd := exec.CommandContext(ctx, "git", append(prefix, args...)...)
	cmd.Dir = dir
	cmd.Env = gitEnvironment()
	cmd.Stdin = strings.NewReader(input)
	var buf capBuffer
	buf.max = 16 << 20
	cmd.Stdout = &buf
	err := cmd.Run()
	if err != nil {
		return "", err
	}
	return buf.String(), nil
}
func ignored(root string, names []string) (map[string]bool, error) {
	out := map[string]bool{}
	if len(names) == 0 {
		return out, nil
	}
	s, err := git(root, strings.Join(names, "\x00")+"\x00", "check-ignore", "--no-index", "-z", "--stdin")
	var ex *exec.ExitError
	if err != nil && (!errors.As(err, &ex) || ex.ExitCode() != 1) {
		return nil, err
	}
	for _, n := range strings.Split(s, "\x00") {
		out[n] = true
	}
	return out, nil
}

type fileVersion struct {
	mode, body string
	info       os.FileInfo
}

func readVersion(root *os.Root, name string) (fileVersion, error) {
	if !safeName(name) {
		return fileVersion{}, errors.New("excluded or noncanonical path")
	}
	p := ""
	var st os.FileInfo
	for _, part := range strings.Split(name, "/") {
		p = filepath.Join(p, part)
		info, err := root.Lstat(p)
		if errors.Is(err, os.ErrNotExist) {
			return fileVersion{}, nil
		}
		if err != nil || info.Mode()&os.ModeSymlink != 0 {
			return fileVersion{}, errors.New("symlink or unreadable path")
		}
		st = info
	}
	if !st.Mode().IsRegular() || st.Size() > limit {
		return fileVersion{}, fmt.Errorf("not a regular file or over %d bytes", limit)
	}
	f, err := root.Open(name)
	if err != nil {
		return fileVersion{}, err
	}
	defer f.Close()
	check, err := f.Stat()
	if err != nil || !os.SameFile(st, check) {
		return fileVersion{}, errors.New("file changed while opening")
	}
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || len(b) > limit || sensitive(string(b)) {
		return fileVersion{}, errors.New("binary, oversized or possible credential")
	}
	mode := "100644"
	if st.Mode()&0111 != 0 {
		mode = "100755"
	}
	return fileVersion{mode, string(b), st}, nil
}
func snapshot(e *Evidence, in Input) (map[string]string, error) {
	raw, err := git("", "", "rev-parse", "--show-toplevel")
	if err != nil {
		return nil, err
	}
	dir, err := filepath.EvalSymlinks(strings.TrimRight(raw, "\r\n"))
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	base := in.Base
	if base == "" {
		base = "HEAD"
	}
	ref, err := git(dir, "", "rev-parse", "--verify", "--end-of-options", base+"^{tree}")
	if err != nil {
		all, fail := git(dir, "", "rev-list", "--all", "--max-count=1")
		if in.Base != "" || fail != nil || all != "" {
			return nil, errors.New("invalid Git base")
		}
	}
	e.Tree = strings.TrimSpace(ref)
	e.Source = map[string]string{}
	names := slices.Clone(in.Files)
	explicit := map[string]bool{}
	for _, n := range names {
		if explicit[n] {
			return nil, fmt.Errorf("%q is listed twice", n)
		}
		if !safeName(n) {
			return nil, fmt.Errorf("%q is excluded by name or is not a plain path from the repository root", n)
		}
		explicit[n] = true
	}
	if len(names) == 0 {
		return nil, errors.New("empty file list")
	}
	more := map[string]bool{}
	for _, d := range in.Dirs {
		if d != "." && !safeName(d) {
			return nil, fmt.Errorf("invalid source directory %q", d)
		}
		st, err := root.Lstat(d)
		if err != nil || !st.IsDir() {
			return nil, fmt.Errorf("source directory %q is missing or a symlink. Paths start at the repository root", d)
		}
		commands := [][]string{{"ls-files", "--cached", "-z", "--", d}}
		if e.Tree != "" {
			commands = append(commands, []string{"ls-tree", "-r", "--name-only", "-z", e.Tree, "--", d})
		}
		for _, args := range commands {
			data, err := git(dir, "", args...)
			if err != nil {
				return nil, err
			}
			for _, n := range strings.Split(data, "\x00") {
				if !explicit[n] && safeName(n) && strings.Contains(extensions, " "+strings.ToLower(path.Ext(n))+" ") {
					more[n] = true
				}
			}
		}
	}
	var extra []string
	for n := range more {
		extra = append(extra, n)
	}
	slices.Sort(extra)
	names = append(names, extra...)
	skip, err := ignored(dir, names)
	if err != nil {
		return nil, err
	}
	for n := range explicit {
		if skip[n] {
			return nil, fmt.Errorf("%q is ignored by Git", n)
		}
	}
	names = slices.DeleteFunc(names, func(n string) bool { return skip[n] })
	var batch map[string]fileVersion
	var unusable map[string]string
	var patches []string
	versions := map[string]fileVersion{}
	skipped := map[string]string{}
	total := 0
	for i, n := range names {
		if i%64 == 0 {
			batch, unusable, err = readBatch(dir, e.Tree, names[i:min(i+64, len(names))])
			if err != nil {
				return nil, err
			}
		}
		current, err := readVersion(root, n)
		old := batch[n]
		reason := unusable[n]
		if err != nil {
			reason = err.Error()
		} else if reason == "" && old.mode == "" && current.mode == "" {
			reason = "missing. Paths start at the repository root"
		}
		if reason != "" {
			if explicit[n] {
				return nil, fmt.Errorf("%s: %s", n, reason)
			}
			// One unsuitable neighbor must not stop the review of the named files.
			skipped[n] = reason
			continue
		}
		versions[n] = current
		if current.mode != "" {
			e.Source[n] = current.body
			e.Order = append(e.Order, n)
		}
		patch := unified(n, old, current)
		total += len(current.body) + len(patch)
		if total > limit {
			return nil, fmt.Errorf("scope exceeds %d bytes at %s. Choose fewer files or smaller source directories", limit, n)
		}
		if patch != "" {
			patches = append(patches, patch)
		}
	}
	e.Diff = strings.Join(patches, "\n")
	again, err := ignored(dir, names)
	if err != nil {
		return nil, err
	}
	for n, v := range versions {
		after, err := readVersion(root, n)
		if err != nil || again[n] || v.mode != after.mode || v.body != after.body || v.info != nil && (!os.SameFile(after.info, v.info) || !v.info.ModTime().Equal(after.info.ModTime())) {
			return nil, fmt.Errorf("%s changed while freezing evidence", n)
		}
	}
	return skipped, nil
}
func lines(s string) []string {
	a := strings.SplitAfter(s, "\n")
	if a[len(a)-1] == "" {
		a = a[:len(a)-1]
	}
	return a
}
func span(i, j int) string {
	if j == i {
		return fmt.Sprintf("%d,0", i)
	}
	if j == i+1 {
		return fmt.Sprint(i + 1)
	}
	return fmt.Sprintf("%d,%d", i+1, j-i)
}
func unified(n string, a, b fileVersion) string {
	if a.mode == b.mode && a.body == b.body {
		return ""
	}
	var dst bytes.Buffer
	fmt.Fprintf(&dst, "diff --git a/%s b/%s", n, n)
	switch {
	case a.mode == "":
		fmt.Fprintf(&dst, "\nnew file mode %s\n--- /dev/null\n+++ b/%s", b.mode, n)
		return dst.String()
	case b.mode == "":
		fmt.Fprintf(&dst, "\ndeleted file mode %s", a.mode)
	case a.mode != b.mode:
		fmt.Fprintf(&dst, "\nold mode %s\nnew mode %s", a.mode, b.mode)
	}
	if a.body == b.body {
		return dst.String()
	}
	target := "b/" + n
	if b.mode == "" {
		target = "/dev/null"
	}
	fmt.Fprintf(&dst, "\n--- a/%s\n+++ %s", n, target)
	left, right := lines(a.body), lines(b.body)
	emit := func(prefix string, items []string) {
		for _, s := range items {
			dst.WriteString("\n" + prefix + strings.TrimSuffix(s, "\n"))
			if !strings.HasSuffix(s, "\n") {
				dst.WriteString("\n\\ No newline at end of file")
			}
		}
	}
	for _, g := range difflib.NewMatcher(left, right).GetGroupedOpCodes(3) {
		first, last := g[0], g[len(g)-1]
		fmt.Fprintf(&dst, "\n@@ -%s +%s @@", span(first.I1, last.I2), span(first.J1, last.J2))
		for _, o := range g {
			switch o.Tag {
			case 'e':
				emit(" ", left[o.I1:o.I2])
			case 'r', 'd', 'i':
				emit("-", left[o.I1:o.I2])
				emit("+", right[o.J1:o.J2])
			}
		}
	}
	return dst.String()
}

// Batch only explicitly scoped, non-ignored paths. Verify the object identifier
// and exact byte count before splitting the next record from the stream.
func readBatch(dir, base string, names []string) (map[string]fileVersion, map[string]string, error) {
	out := map[string]fileVersion{}
	unusable := map[string]string{}
	if base == "" {
		return out, unusable, nil
	}
	tree, err := git(dir, "", append([]string{"ls-tree", "-zl", base, "--"}, names...)...)
	if err != nil {
		return nil, nil, err
	}
	type entry struct {
		name, mode, id string
		size           int
	}
	var entries []entry
	var ids strings.Builder
	for _, record := range strings.Split(tree, "\x00") {
		if record == "" {
			continue
		}
		meta, n, ok := strings.Cut(record, "\t")
		fields := strings.Fields(meta)
		if !ok || !slices.Contains(names, n) || len(fields) != 4 {
			return nil, nil, errors.New("invalid baseline entry")
		}
		if fields[1] != "blob" || fields[0] != "100644" && fields[0] != "100755" {
			unusable[n] = "symlink or submodule in the base version"
			continue
		}
		size, err := strconv.Atoi(fields[3])
		if err != nil {
			unusable[n] = "the base version is not on this computer. Let Git download it first, for example with git diff BASE -- FILE"
			continue
		}
		if size < 0 || size > limit {
			unusable[n] = fmt.Sprintf("base version over %d bytes", limit)
			continue
		}
		entries = append(entries, entry{n, fields[0], fields[2], size})
		ids.WriteString(fields[2] + "\n")
	}
	if len(entries) == 0 {
		return out, unusable, nil
	}
	stream, err := git(dir, ids.String(), "cat-file", "--batch")
	if err != nil {
		return nil, nil, err
	}
	for _, v := range entries {
		head, rest, ok := strings.Cut(stream, "\n")
		if !ok || head != fmt.Sprintf("%s blob %d", v.id, v.size) || len(rest) <= v.size || rest[v.size] != '\n' {
			return nil, nil, errors.New("inconsistent Git blob")
		}
		body := rest[:v.size]
		if sensitive(body) {
			unusable[v.name] = "binary or possible credential in the base version"
		} else {
			out[v.name] = fileVersion{v.mode, body, nil}
		}
		stream = rest[v.size+1:]
	}
	if stream != "" {
		return nil, nil, errors.New("extra Git data")
	}
	return out, unusable, nil
}
