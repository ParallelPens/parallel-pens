package main

import (
	"archive/zip"
	"bytes"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var heading = regexp.MustCompile(`(?m)^#+ (.+)$`)
var notInAnchor = regexp.MustCompile(`[^\pL\pN _-]`)

func anchors(text string) map[string]bool {
	found := map[string]bool{}
	for _, m := range heading.FindAllStringSubmatch(text, -1) {
		found[strings.ReplaceAll(notInAnchor.ReplaceAllString(strings.ToLower(m[1]), ""), " ", "-")] = true
	}
	return found
}

// Every link in an unpacked download has to lead somewhere.
func TestPackagedLinks(t *testing.T) {
	t.Chdir(filepath.Join("..", ".."))
	for _, name := range []string{"parallel-pens", "parallel-pens.exe"} {
		raw, err := bundle(name, []byte("program"), []byte("signature"))
		if err != nil {
			t.Fatal(err)
		}
		archive, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
		if err != nil {
			t.Fatal(err)
		}
		files := map[string]string{}
		for _, f := range archive.File {
			r, err := f.Open()
			if err != nil {
				t.Fatal(err)
			}
			b, err := io.ReadAll(r)
			r.Close()
			if err != nil {
				t.Fatal(err)
			}
			files[f.Name] = string(b)
		}
		local, remote := 0, 0
		for file, text := range files {
			if !strings.HasSuffix(file, ".md") {
				continue
			}
			for _, m := range link.FindAllStringSubmatch(text, -1) {
				target, anchor, _ := strings.Cut(m[2], "#")
				if there, ok := strings.CutPrefix(target, repository); ok {
					remote++
					there = strings.TrimSuffix(there, "?raw=true")
					if _, err := os.Stat(filepath.FromSlash(there)); err != nil {
						t.Errorf("%s: %s is not in the repository", file, there)
					}
					continue
				}
				if strings.Contains(target, ":") {
					continue
				}
				local++
				if target == "" {
					target = path.Base(file)
				}
				body, ok := files[path.Join(path.Dir(file), target)]
				if !ok {
					t.Errorf("%s: dead link %s", file, m[2])
				} else if anchor != "" && !anchors(body)[anchor] {
					t.Errorf("%s: missing section %s", file, m[2])
				}
			}
		}
		if local < 10 || remote < 10 {
			t.Fatal("the check no longer finds the links", local, remote)
		}
	}
	for _, bad := range []string{"[x](docs/absent.md)", "[x](../outside.md)", `<img src="docs/absent.png">`} {
		if _, err := repositoryLinks("README.md", []byte(bad)); err == nil {
			t.Error("packaged a dead link", bad)
		}
	}
	same := "[a](https://example.com/x) [b](#section) [c](docs/go-guide.md#installation)"
	if out, err := repositoryLinks("README.md", []byte(same)); err != nil || string(out) != same {
		t.Error(string(out), err)
	}
}
