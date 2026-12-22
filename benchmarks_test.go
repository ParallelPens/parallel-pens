package main

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestBenchmarkRetryAfterFailure(t *testing.T) {
	isolated(t)
	must(t, privateDir(dataPath("benchmarks")))
	online, calls := false, 0
	get := func(url string) (string, error) {
		calls++
		if !online {
			return "", errors.New("offline")
		}
		return `{"rows":[{"row":{"category":"overall","model_name":"m","rating":95}}]}`, nil
	}
	orig := now
	defer func() { now = orig }()
	clock := orig()
	now = func() time.Time { return clock }
	if f := cachedFeed("Arena", get); f.Error == "" {
		t.Fatal(f)
	}
	online = true
	clock = clock.Add(2 * time.Minute)
	if cachedFeed("Arena", get); calls != 1 {
		t.Fatal("hammered a failing publisher")
	}
	clock = clock.Add(10 * time.Minute)
	if f := cachedFeed("Arena", get); f.Error != "" || len(f.Rows) != 1 {
		t.Fatal("failure stuck", f)
	}
	online = false
	clock = clock.Add(23 * time.Hour)
	if f := cachedFeed("Arena", get); calls != 2 || f.Error != "" {
		t.Fatal("ignored a fresh result")
	}
	clock = clock.Add(2 * time.Hour)
	if f := cachedFeed("Arena", get); len(f.Rows) != 1 || !strings.Contains(f.Error, "offline") {
		t.Fatal("lost stale rows", f)
	}
}
