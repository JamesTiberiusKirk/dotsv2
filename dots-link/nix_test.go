package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestNixDetect(t *testing.T) {
	dots := t.TempDir()
	marker := filepath.Join(t.TempDir(), "NIXOS")
	env := newEnvAt(t.TempDir(), dots, "box")
	nixosMarker = marker
	nixOnPath = func() bool { return false }

	if k, p := nixDetect(env); k != nixNone || p {
		t.Fatalf("no nix: got %v %v, want silent", k, p)
	}
	nixOnPath = func() bool { return true }
	if k, p := nixDetect(env); k != nixNone || !p {
		t.Fatalf("nix, no config: got %v %v, want none+present", k, p)
	}
	os.MkdirAll(filepath.Join(dots, "nix", "plain"), 0o755)
	os.WriteFile(filepath.Join(dots, "nix", "plain", "box.nix"), []byte("pkgs: []"), 0o644)
	if k, _ := nixDetect(env); k != nixPlain {
		t.Fatalf("want plain, got %v", k)
	}
	os.WriteFile(marker, nil, 0o644)
	if k, p := nixDetect(env); k != nixNone || !p {
		t.Fatalf("NixOS without hosts dir: got %v %v", k, p)
	}
	os.MkdirAll(filepath.Join(dots, "nix", "hosts", "box"), 0o755)
	if k, _ := nixDetect(env); k != nixOS {
		t.Fatalf("want nixos, got %v", k)
	}
}

func TestNixPending(t *testing.T) {
	if nixPending("/a", []string{"/a"}, false) {
		t.Fatal("same path must be up to date")
	}
	if !nixPending("/b", []string{"/a"}, false) {
		t.Fatal("different path must be pending")
	}
	if !nixPending("/a", []string{"/a"}, true) {
		t.Fatal("incoming nix/ change must be pending")
	}
}

func TestParseProfile(t *testing.T) {
	newer := `{"elements":{"box":{"attrPath":"packages.x86_64-linux.box","originalUrl":"path:/d/nix","storePaths":["/s/1"]}},"version":3}`
	older := `{"elements":[{"attrPath":"packages.x86_64-linux.box","originalUrl":"path:/d/nix","storePaths":["/s/1"]}],"version":2}`
	for js, name := range map[string]string{newer: "box", older: "0"} {
		e := hostElem(parseProfile(js), "box")
		if e == nil || e.name != name || e.storePath[0] != "/s/1" {
			t.Fatalf("parseProfile(%s) = %+v", js, e)
		}
	}
}

func TestNixWantedPath(t *testing.T) {
	dir := t.TempDir()
	env := newEnvAt(dir, dir, "box")
	t.Setenv("PATH", dir)
	script := `#!/bin/sh
shift 2
echo "$@" >> "$LOG"
case "$1" in
  path-info) [ -n "$CACHED" ] || exit 1; echo "$CACHED" ;;
  eval) echo /nix/store/wanted ;;
esac
`
	if err := os.WriteFile(filepath.Join(dir, "nix"), []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
	attr := nixAttr(env, nixOS)
	lookup := "path-info --no-write-lock-file " + attr + "\n"
	eval := "eval --raw " + attr + ".outPath\n"
	for _, tc := range []struct {
		name                string
		kind                nixKind
		cached, want, calls string
	}{
		{"cached", nixOS, "/nix/store/current", "/nix/store/current", lookup},
		{"unbuilt", nixOS, "", "/nix/store/wanted", lookup + eval},
		{"plain", nixPlain, "", "/nix/store/wanted", "eval --raw " + nixAttr(env, nixPlain) + ".outPath\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			log := filepath.Join(dir, tc.name)
			t.Setenv("LOG", log)
			t.Setenv("CACHED", tc.cached)
			got, err := nixWantedPath(env, tc.kind)
			if err != nil || got != tc.want {
				t.Fatalf("got %q, %v, want %q", got, err, tc.want)
			}
			if calls, err := os.ReadFile(log); err != nil || string(calls) != tc.calls {
				t.Fatalf("calls %q, %v, want %q", calls, err, tc.calls)
			}
		})
	}
}
