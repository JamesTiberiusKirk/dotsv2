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
