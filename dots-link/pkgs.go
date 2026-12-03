package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// Package lists this host converges against: the shared pair plus its own.
func pkgLists(host string) []string {
	return []string{
		".config/installed_packages/common.txt",
		".config/installed_packages/fonts.txt",
		".config/installed_packages/" + host + ".txt",
	}
}

// The same idea for things no repo carries: one directory under pkgbuilds/ per
// entry, built with makepkg. Kept in their own lists because they are installed
// by a different command, not because they are a different kind of package —
// pacman -Qq sees both once they are in.
func buildLists(host string) []string {
	return []string{
		".config/installed_packages/pkgbuilds-common.txt",
		".config/installed_packages/pkgbuilds-" + host + ".txt",
	}
}

func parsePkgs(content string) map[string]bool {
	set := map[string]bool{}
	for _, l := range strings.Split(content, "\n") {
		l = strings.TrimSpace(l)
		if l != "" && !strings.HasPrefix(l, "#") {
			set[l] = true
		}
	}
	return set
}

// listedPackages returns every package named in this host's lists, read from
// the working tree so uncommitted list edits count. Full set, not a merge
// delta: a list entry missing locally is offered on every run until installed,
// whichever commit added it and whoever declined it last time. Saying no just
// skips it.
func listedPackages(dir, host string) []string {
	return readLists(dir, pkgLists(host))
}

// Local PKGBUILD names. Each must match a directory under pkgbuilds/ *and* the
// pkgname inside it — the name is what pacman is asked about afterwards.
func listedBuilds(dir, host string) []string {
	return readLists(dir, buildLists(host))
}

func readLists(dir string, files []string) []string {
	set := map[string]bool{}
	for _, f := range files {
		c, err := os.ReadFile(filepath.Join(dir, f))
		if err != nil {
			continue
		}
		for p := range parsePkgs(string(c)) {
			set[p] = true
		}
	}
	out := make([]string, 0, len(set))
	for p := range set {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}

// filterInstalled drops packages the local pacman db already satisfies.
// `pacman -T` rather than a name match against -Qq: it honours provides, so a
// host list can swap in a variant (deathstar: wezterm-git) while common.txt
// keeps naming the plain package, and neither is offered again.
// No pacman (mac) -> nothing to converge.
func filterInstalled(pkgs []string) []string {
	if _, err := exec.LookPath("pacman"); err != nil || len(pkgs) == 0 {
		return nil
	}
	// exits 127 when anything is missing; the missing names are on stdout either way
	out, _ := exec.Command("pacman", append([]string{"-T"}, pkgs...)...).Output()
	missing := parsePkgs(string(out))
	kept := pkgs[:0:0]
	for _, p := range pkgs {
		if missing[p] {
			kept = append(kept, p)
		}
	}
	return kept
}

// pkgWork is everything a converge still has to install, split by the command
// that installs it. Carried as one value so the three call sites in sync.go
// cannot pick up one half and drop the other.
type pkgWork struct {
	dir    string
	pkgs   []string
	builds []string
}

func (w pkgWork) empty() bool { return len(w.pkgs) == 0 && len(w.builds) == 0 }

func missingPkgs(dir, host string) pkgWork {
	return pkgWork{
		dir:    dir,
		pkgs:   filterInstalled(listedPackages(dir, host)),
		builds: filterInstalled(listedBuilds(dir, host)),
	}
}

func renderPkgPlan(w pkgWork) {
	if w.empty() {
		return
	}
	section("packages listed but not installed:")
	for _, p := range w.builds {
		fmt.Println("  " + label(styAdd, "build", p, "pkgbuilds/"+p))
	}
	for _, p := range w.pkgs {
		fmt.Println("  " + label(styAdd, "install", p, ""))
	}
}

// installPackages offers the missing packages to yay. Interactive only: under
// --yes (install.sh) it is skipped — the converge's own package pass covers
// the same lists moments later.
func installPackages(w pkgWork, yes bool) error {
	if w.empty() {
		return nil
	}
	if yes {
		info("packages skipped under --yes — install.sh's package pass handles them")
		return nil
	}
	n := len(w.pkgs) + len(w.builds)
	ok, err := confirm(fmt.Sprintf("install %d missing package(s)?", n))
	if err != nil {
		return err
	}
	if !ok {
		info("packages skipped")
		return nil
	}
	// Local builds first: a repo package may well depend on one.
	if err := runBuilds(w); err != nil {
		return err
	}
	if len(w.pkgs) == 0 {
		return nil
	}
	if _, err := exec.LookPath("yay"); err != nil {
		info("yay not found — install by hand: %s", strings.Join(w.pkgs, " "))
		return nil
	}
	cmd := exec.Command("yay", append([]string{"-S", "--needed"}, w.pkgs...)...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("yay: %w", err)
	}
	return nil
}

// makepkg per listed PKGBUILD, in its own directory. One failing build does not
// stop the rest: they are independent, and the next run offers it again anyway.
func runBuilds(w pkgWork) error {
	if _, err := exec.LookPath("makepkg"); err != nil && len(w.builds) > 0 {
		info("makepkg not found — skipping local builds: %s", strings.Join(w.builds, " "))
		return nil
	}
	for _, b := range w.builds {
		d := filepath.Join(w.dir, "pkgbuilds", b)
		if _, err := os.Stat(filepath.Join(d, "PKGBUILD")); err != nil {
			warnLine("!! no pkgbuilds/%s/PKGBUILD — listed but nothing to build", b)
			continue
		}
		fmt.Println("  " + label(styAdd, "building", b, ""))
		cmd := exec.Command("makepkg", "-si", "--needed", "--noconfirm")
		cmd.Dir = d
		cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
		if err := cmd.Run(); err != nil {
			warnLine("!! makepkg %s failed: %v", b, err)
		}
	}
	return nil
}

// Hyprland plugins every Linux host runs, one "name url" per line. hyprpm
// builds them against the running Hyprland, so pacman cannot carry them.
const plugList = ".config/installed_packages/hyprpm.txt"

type plugin struct {
	name, url string
	add       bool // repo not installed yet; false = installed but switched off
}

// parsePlugins reads "name url" lines. Comments and malformed lines are dropped.
func parsePlugins(content string) []plugin {
	var out []plugin
	for _, l := range strings.Split(content, "\n") {
		if f := strings.Fields(l); len(f) == 2 && !strings.HasPrefix(f[0], "#") {
			out = append(out, plugin{name: f[0], url: f[1]})
		}
	}
	return out
}

var ansiColour = regexp.MustCompile(`\x1b\[[0-9;]*m`)

// parseHyprpmList maps plugin name -> enabled from `hyprpm list`, which prints
// a "Plugin <name>" line followed by an "enabled: true|false" line, in colour.
func parseHyprpmList(out string) map[string]bool {
	state := map[string]bool{}
	name := ""
	for _, l := range strings.Split(ansiColour.ReplaceAllString(out, ""), "\n") {
		f := strings.Fields(l)
		if len(f) < 2 {
			continue
		}
		switch key, val := f[len(f)-2], f[len(f)-1]; {
		case key == "Plugin":
			name = val
			state[name] = false
		case key == "enabled:" && name != "":
			state[name] = val == "true"
		}
	}
	return state
}

// missingPlugins returns the listed plugins hyprpm does not have enabled, read
// from the working tree like the package lists. No hyprpm (mac) -> nothing.
func missingPlugins(dir string) []plugin {
	if _, err := exec.LookPath("hyprpm"); err != nil {
		return nil
	}
	c, err := os.ReadFile(filepath.Join(dir, plugList))
	if err != nil {
		return nil
	}
	out, _ := exec.Command("hyprpm", "list").Output()
	have := parseHyprpmList(string(out))
	var miss []plugin
	for _, p := range parsePlugins(string(c)) {
		on, installed := have[p.name]
		if on {
			continue
		}
		p.add = !installed
		miss = append(miss, p)
	}
	return miss
}

func renderPlugPlan(plugs []plugin) {
	if len(plugs) == 0 {
		return
	}
	section("hyprland plugins listed but not enabled:")
	for _, p := range plugs {
		tag := "enable"
		if p.add {
			tag = "add"
		}
		fmt.Println("  " + label(styAdd, tag, p.name, p.url))
	}
}

// installPlugins adds and enables the missing plugins. hyprpm builds against
// the running Hyprland and asks for sudo itself, so it needs a live session:
// without one (ssh, the install chroot) the plugins wait for the next sync.
// One failing plugin does not stop the rest.
func installPlugins(plugs []plugin, yes bool) error {
	if len(plugs) == 0 {
		return nil
	}
	if os.Getenv("HYPRLAND_INSTANCE_SIGNATURE") == "" {
		warnLine("!! hyprland plugins skipped: no Hyprland session here, re-run sync from inside one")
		return nil
	}
	if !yes {
		ok, err := confirm(fmt.Sprintf("install %d hyprland plugin(s)?", len(plugs)))
		if err != nil {
			return err
		}
		if !ok {
			info("plugins skipped")
			return nil
		}
	}
	for _, p := range plugs {
		steps := [][]string{{"enable", p.name}}
		if p.add {
			steps = [][]string{{"add", p.url}, {"enable", p.name}}
		}
		for _, s := range steps {
			cmd := exec.Command("hyprpm", s...)
			cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
			if err := cmd.Run(); err != nil {
				warnLine("!! hyprpm %s failed: %v", strings.Join(s, " "), err)
				break
			}
		}
	}
	info("plugins load on next login, or now with ~/.config/hypr/scripts/load-plugins.sh")
	return nil
}
