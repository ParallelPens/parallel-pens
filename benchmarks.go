package main

import (
	"encoding/csv"
	"encoding/json"
	"errors"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

type Feed struct {
	URL     string    `json:"url"`
	Metric  string    `json:"metric"`
	Rows    []Object  `json:"rows"`
	Checked time.Time `json:"checked"`
	Fetched time.Time `json:"fetched_utc"`
	Error   string    `json:"error,omitempty"`
}
type reader func(string) (string, error)

func readFeed(name string, get reader) (Feed, error) {
	var f Feed
	switch name {
	case "LiveBench":
		f.Metric = "LiveBench reasoning and coding, same release and effort"
		const site = "https://livebench.ai"
		page, err := get(site)
		if err != nil {
			return f, err
		}
		m := regexp.MustCompile(`src="\./(static/js/main\.[a-zA-Z0-9]+\.js)"`).FindStringSubmatch(page)
		if len(m) != 2 {
			return f, errors.New("no release list")
		}
		js, err := get(site + "/" + m[1])
		if err != nil {
			return f, err
		}
		versions := regexp.MustCompile(`"20[0-9]{6}"`).FindAllString(js, -1)
		slices.Sort(versions)
		versions = slices.Compact(versions)
		slices.Reverse(versions)
		for _, v := range versions[:min(4, len(versions))] {
			release := strings.Trim(v, "\"")
			f.URL = site + "/data/" + release + "/table.csv"
			data, err := get(f.URL)
			if err != nil {
				continue
			}
			rows, err := csv.NewReader(strings.NewReader(data)).ReadAll()
			if err != nil || len(rows) < 2 {
				continue
			}
			a, b, c := slices.Index(rows[0], "model"), slices.Index(rows[0], "reasoning"), slices.Index(rows[0], "coding")
			if min(a, b, c) < 0 {
				continue
			}
			for _, r := range rows[1:] {
				row := Object{"model": r[a], "release": release, "reasoning": r[b], "coding": r[c]}
				if _, tail, ok := strings.Cut(js, encode(r[a])+":{"); ok {
					chunk, _, _ := strings.Cut(tail[:min(1000, len(tail))], "}")
					if m := regexp.MustCompile(`effort:"([a-z]+)"`).FindStringSubmatch(chunk); len(m) == 2 {
						row["effort"] = m[1]
					}
				}
				f.Rows = append(f.Rows, row)
			}
			break
		}
	case "ReviewBench":
		f.URL = "https://review-bench.ai/api/leaderboard/metrics?severities=High&preference=balanced"
		f.Metric = "High severity, balanced, same configuration only"
		s, err := get(f.URL)
		if err != nil {
			return f, err
		}
		var value struct{ ReviewerMetrics []Object }
		if err = json.Unmarshal([]byte(s), &value); err != nil {
			return f, err
		}
		for _, r := range value.ReviewerMetrics {
			f.Rows = append(f.Rows, Object{"model": r["name"], "configuration": r["configurationDisplayLabel"], "rank": r["rank"], "release": r["snapshotDate"]})
		}
	case "Arena", "Arena-coding":
		cat, endpoint := "overall", "rows"
		params := url.Values{"dataset": {"lmarena-ai/leaderboard-dataset"}, "config": {"text"}, "split": {"latest"}, "offset": {"0"}, "length": {"100"}}
		if name == "Arena-coding" {
			cat = "coding"
			endpoint = "filter"
			params.Set("length", "30")
			params.Set("where", `"category" = 'coding'`)
		}
		f.URL = "https://datasets-server.huggingface.co/" + endpoint + "?" + params.Encode()
		f.Metric = "Arena text preference, " + cat
		s, err := get(f.URL)
		if err != nil {
			return f, err
		}
		var value struct{ Rows []struct{ Row Object } }
		if err = json.Unmarshal([]byte(s), &value); err != nil {
			return f, err
		}
		for _, entry := range value.Rows {
			r := entry.Row
			if r["category"] == cat {
				f.Rows = append(f.Rows, Object{"model": r["model_name"], "release": r["leaderboard_publish_date"], "value": r["rating"], "low": r["rating_lower"], "high": r["rating_upper"]})
			}
		}
	}
	if len(f.Rows) == 0 {
		return f, errors.New("empty publisher results")
	}
	return f, nil
}
func cachedFeed(name string, get reader) Feed {
	path := dataPath("benchmarks", name+".json")
	var prev Feed
	if loadFile(path, &prev) == nil && recent(prev.Checked) {
		// Retry a failure soon, but not on every call.
		if prev.Error == "" || now().Sub(prev.Checked) < 10*time.Minute {
			return prev
		}
	}
	v, err := readFeed(name, get)
	if err != nil {
		v = prev
		v.Error = "publisher data unavailable: " + err.Error()
	} else {
		v.Fetched = now().UTC()
	}
	v.Checked = now()
	if save(path, v) != nil {
		v.Error += " cache write failed"
	}
	return v
}
func benchmarks(task string, families []string) (any, error) {
	if !slices.Contains([]string{"planning", "other-review", "code-review"}, task) {
		return nil, errors.New("choose planning, other-review or code-review")
	}
	if err := privateDir(dataPath("benchmarks")); err != nil {
		return nil, err
	}
	if len(families) == 0 {
		families = []string{"gpt", "claude", "gemini", "codex"}
	}
	sources := []string{"LiveBench", "Arena"}
	if task == "code-review" {
		sources = append(sources, "Arena-coding", "ReviewBench")
	}
	out := map[string]Feed{}
	var mu sync.Mutex
	var group sync.WaitGroup
	for _, name := range sources {
		group.Go(func() {
			v := cachedFeed(name, fetch)
			v.Rows = slices.DeleteFunc(v.Rows, func(r Object) bool {
				for _, fam := range families {
					if strings.Contains(strings.ToLower(str(r["model"])), strings.ToLower(fam)) {
						return false
					}
				}
				return true
			})
			mu.Lock()
			out[name] = v
			mu.Unlock()
		})
	}
	group.Wait()
	return out, nil
}
