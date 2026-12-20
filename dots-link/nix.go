package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

type nixKind int

const (
	nixNone  nixKind = iota // no nix, or nothing for this host
	nixOS                   // NixOS, built with nixos-rebuild
	nixPlain                // nix on another OS, built into the user profile
)

// Overridden in tests.
var (
	nixosMarker = "/etc/NIXOS"
	nixOnPath   = func() bool { _, err := exec.LookPath("nix"); return err == nil }
)

// nixDetect says which flavour this host runs. present is true when nix or
// NixOS exists but the repo has no config for this host.
func nixDetect(env *Env) (kind nixKind, present bool) {
	if exists(nixosMarker) {
		if exists(filepath.Join(env.DotsDir, "nix", "hosts", env.Host)) {
			return nixOS, true
		}
		return nixNone, true
	}
	if !nixOnPath() {
		return nixNone, false
	}
	if exists(filepath.Join(env.DotsDir, "nix", "plain", env.Host+".nix")) {
		return nixPlain, true
	}
	return nixNone, true
}

// nixPending: incoming nix/ changes always count, otherwise the wanted store
// path must be one the system or profile already has.
func nixPending(want string, have []string, incoming bool) bool {
	if incoming {
		return true
	}
	for _, h := range have {
		if h == want {
			return false
		}
	}
	return true
}

func nixCmd(args ...string) *exec.Cmd {
	return exec.Command("nix", append([]string{"--extra-experimental-features", "nix-command flakes"}, args...)...)
}

// nixOut runs nix and returns stdout only; stderr is returned on failure.
func nixOut(args ...string) (string, error) {
	var out, errb bytes.Buffer
	cmd := nixCmd(args...)
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("%v\n%s", err, strings.TrimSpace(errb.String()))
	}
	return strings.TrimSpace(out.String()), nil
}

func nixFlake(env *Env) string { return "path:" + filepath.Join(env.DotsDir, "nix") }

func nixAttr(env *Env, kind nixKind) string {
	if kind == nixOS {
		return nixFlake(env) + "#nixosConfigurations." + env.Host + ".config.system.build.toplevel"
	}
	return nixFlake(env) + "#" + env.Host
}

// path-info can reuse the flake evaluation cache on NixOS. A pending
// system may not exist in the store yet, so fall back to its declared path.
func nixWantedPath(env *Env, kind nixKind) (string, error) {
	attr := nixAttr(env, kind)
	if kind == nixOS {
		path, err := nixOut("path-info", "--no-write-lock-file", attr)
		if err == nil && filepath.IsAbs(path) && !strings.Contains(path, "\n") {
			return path, nil
		}
	}
	return nixOut("eval", "--raw", attr+".outPath")
}

// nixIncoming reports whether the incoming merge touches nix/.
func nixIncoming(dir string) bool {
	out, err := git(dir, "diff", "--name-only", "HEAD..@{u}", "--", "nix")
	return err == nil && out != ""
}

type nixPlan struct {
	kind    nixKind
	pending bool
	failed  bool
}

type profileElem struct {
	name      string // key in new profiles, index in old ones
	attrPath  string
	url       string
	storePath []string
}

// parseProfile reads `nix profile list --json`: elements is an object in new
// nix and an array in old.
func parseProfile(js string) []profileElem {
	var doc struct {
		Elements json.RawMessage `json:"elements"`
	}
	type el struct {
		AttrPath    string   `json:"attrPath"`
		OriginalURL string   `json:"originalUrl"`
		StorePaths  []string `json:"storePaths"`
	}
	var out []profileElem
	if json.Unmarshal([]byte(js), &doc) != nil {
		return nil
	}
	var m map[string]el
	if json.Unmarshal(doc.Elements, &m) == nil {
		for k, e := range m {
			out = append(out, profileElem{k, e.AttrPath, e.OriginalURL, e.StorePaths})
		}
		return out
	}
	var l []el
	if json.Unmarshal(doc.Elements, &l) == nil {
		for i, e := range l {
			out = append(out, profileElem{strconv.Itoa(i), e.AttrPath, e.OriginalURL, e.StorePaths})
		}
	}
	return out
}

// hostElem finds the profile entry installed from this host's flake output.
func hostElem(elems []profileElem, host string) *profileElem {
	for i, e := range elems {
		if strings.HasPrefix(e.url, "path:") && (e.attrPath == host || strings.HasSuffix(e.attrPath, "."+host)) {
			return &elems[i]
		}
	}
	return nil
}

func profileElems() ([]profileElem, error) {
	js, err := nixOut("profile", "list", "--json")
	return parseProfile(js), err
}

// nixCheck works out whether a rebuild is pending. incoming is the plan-phase
// "the merge touches nix/" signal. A failed eval is a warning, never fatal.
func nixCheck(env *Env, incoming bool) nixPlan {
	kind, present := nixDetect(env)
	if kind == nixNone {
		if present {
			info("nix: no config for %s", env.Host)
		}
		return nixPlan{}
	}
	var have []string
	if kind == nixOS {
		info("nix: checking %s against the running system ...", env.Host)
		cur, err := filepath.EvalSymlinks("/run/current-system")
		if err != nil {
			warnLine("!! nix: cannot resolve /run/current-system: %v", err)
			return nixPlan{kind: kind, pending: incoming, failed: true}
		}
		have = []string{cur}
	} else {
		info("nix: checking %s against the profile ...", env.Host)
		elems, err := profileElems()
		if err != nil {
			warnLine("!! nix: cannot list the profile: %v", err)
			return nixPlan{kind: kind, pending: incoming, failed: true}
		}
		for _, e := range elems {
			if e.attrPath == env.Host || strings.HasSuffix(e.attrPath, "."+env.Host) {
				have = append(have, e.storePath...)
			}
		}
	}
	want, err := nixWantedPath(env, kind)
	if err != nil {
		warnLine("!! nix: eval failed, rebuild not checked: %v", err)
		return nixPlan{kind: kind, pending: incoming, failed: true}
	}
	p := nixPlan{kind: kind, pending: nixPending(want, have, incoming)}
	if p.pending {
		fmt.Println("  " + label(styAdd, "nix", env.Host, "rebuild pending"))
	} else {
		info("nix: up to date")
	}
	return p
}

func run(cmd *exec.Cmd) error {
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	return cmd.Run()
}

// applyNix builds and switches. It returns true when the nix step failed, so
// the caller can refuse to end on a plain success line.
func applyNix(env *Env, planned nixPlan, yes bool) bool {
	if planned.kind == nixNone {
		return false
	}
	if yes {
		if planned.pending {
			info("nix skipped under --yes: run `dots-link sync` interactively to apply it")
		}
		return false
	}
	// Re-evaluated after the merge, like the system files are re-diffed.
	p := nixCheck(env, false)
	if p.failed {
		return true
	}
	if !p.pending {
		return false
	}

	var buf bytes.Buffer
	build := nixCmd("build", "--no-link", "--print-out-paths", nixAttr(env, p.kind))
	build.Stdin, build.Stdout, build.Stderr = os.Stdin, &buf, os.Stderr
	if err := build.Run(); err != nil {
		warnLine("!! nix build failed (%v): the running system was not changed", err)
		return true
	}
	lines := strings.Fields(buf.String())
	if len(lines) == 0 {
		warnLine("!! nix build printed no output path")
		return true
	}
	newPath := lines[0]

	var old *profileElem
	if p.kind == nixOS {
		if run(nixCmd("store", "diff-closures", "/run/current-system", newPath)) != nil {
			warnLine("!! nix: could not diff closures, continuing")
		}
	} else if elems, err := profileElems(); err == nil {
		if old = hostElem(elems, env.Host); old != nil && len(old.storePath) > 0 {
			run(nixCmd("store", "diff-closures", old.storePath[0], newPath))
		}
	}

	ok, err := confirm("apply nix changes?")
	if err != nil {
		warnLine("!! nix: %v", err)
		return true
	}
	if !ok {
		info("nix skipped")
		return false
	}

	var cmd *exec.Cmd
	switch {
	case p.kind == nixOS:
		cmd = exec.Command("sudo", "nixos-rebuild", "switch", "--option", "extra-experimental-features", "nix-command flakes",
			"--flake", nixFlake(env)+"#"+env.Host)
	case old != nil:
		cmd = nixCmd("profile", "upgrade", old.name)
	default: // newer nix calls this "add" and keeps "install" as an alias
		cmd = nixCmd("profile", "install", nixAttr(env, p.kind))
	}
	if err := run(cmd); err != nil {
		warnLine("!! nix apply failed (%v)", err)
		return true
	}
	fmt.Println("  " + label(styAdd, "nix", env.Host, "applied"))
	return false
}

var errNix = errors.New("nix step failed")
