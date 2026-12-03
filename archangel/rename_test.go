package main

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The program used to be called duo. This fails if any file in the repo still
// names the old binary or the old state, runtime or session paths. History
// (plans, host notes, todo) is allowed to.
func TestNoOldDuoPaths(t *testing.T) {
	old := []string{"go/bin/duo", "/duo/state", "state/duo", "duo-bright.sock", "duo-externals", "duo-kbd-backlight"}
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	allowed := func(rel string) bool {
		base := filepath.Base(rel)
		switch {
		case rel == "todo.md", rel == "archangel/rename_test.go":
			return true
		case strings.HasPrefix(base, "plan-") && strings.HasSuffix(base, ".md") && !strings.Contains(rel, "/"):
			return true
		case strings.HasPrefix(rel, "hosts/") && strings.HasSuffix(rel, ".md"):
			return true
		}
		return false
	}
	scanned := 0
	filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if d.Name() == ".git" {
				return filepath.SkipDir
			}
			return nil
		}
		rel, _ := filepath.Rel(root, p)
		if allowed(rel) || !d.Type().IsRegular() {
			return nil
		}
		if fi, err := d.Info(); err != nil || fi.Size() > 2<<20 {
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil || strings.IndexByte(string(b[:min(len(b), 8000)]), 0) >= 0 {
			return nil // unreadable or binary
		}
		scanned++
		for _, o := range old {
			if strings.Contains(string(b), o) {
				t.Errorf("%s still contains %q", rel, o)
			}
		}
		return nil
	})
	if scanned < 50 {
		t.Errorf("only scanned %d files: is the walk root right?", scanned)
	}
}
