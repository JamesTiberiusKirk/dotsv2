package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestMigrateState(t *testing.T) {
	cases := []struct {
		name         string
		old, new     bool
		wantOldAfter bool
		wantMarker   string // content of archangel/marker afterwards, "" = none
	}{
		{"old only", true, false, false, "old"},
		{"new only", false, true, false, "new"},
		{"both", true, true, true, "new"},
		{"neither", false, false, false, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			root := t.TempDir()
			t.Setenv("XDG_STATE_HOME", root) // logf writes under it too
			mk := func(dir, val string) {
				os.MkdirAll(filepath.Join(root, dir), 0755)
				os.WriteFile(filepath.Join(root, dir, "marker"), []byte(val), 0644)
			}
			if c.old {
				mk("duo", "old")
			}
			if c.new {
				mk("archangel", "new")
			}
			migrateState(root)
			if _, err := os.Stat(filepath.Join(root, "duo")); (err == nil) != c.wantOldAfter {
				t.Errorf("old dir present = %v, want %v", err == nil, c.wantOldAfter)
			}
			b, _ := os.ReadFile(filepath.Join(root, "archangel", "marker"))
			if string(b) != c.wantMarker {
				t.Errorf("archangel/marker = %q, want %q", b, c.wantMarker)
			}
		})
	}
}
