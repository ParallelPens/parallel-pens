package main

import (
	"errors"
	"testing"
	"time"
)

func TestOldClaudeCatalog(t *testing.T) {
	isolated(t)
	must(t, privateDir(dataPath("catalogs")))
	lookup := refreshCatalog
	defer func() { refreshCatalog = lookup }()
	refreshCatalog = func(string) (map[string][]string, error) { return nil, errors.New("offline") }
	models := map[string][]string{"claude-fable-5-2": nil}
	for age, usable := range map[time.Duration]bool{23 * time.Hour: true, 25 * time.Hour: true, 6 * 24 * time.Hour: true, 8 * 24 * time.Hour: false, -time.Hour: false} {
		must(t, save(dataPath("catalogs", "claude.json"), Catalog{now().Add(-age), models}))
		got, note, err := catalog("claude")
		if (err == nil) != usable || usable && len(got) != 1 || (note != "") != (usable && age > 24*time.Hour) {
			t.Error(age, got, note, err)
		}
	}
	// The other lists come from the client itself. Without it, sending fails too.
	must(t, save(dataPath("catalogs", "codex.json"), Catalog{now().Add(-25 * time.Hour), models}))
	if _, _, err := catalog("codex"); err == nil {
		t.Error("used an old client list")
	}
}
