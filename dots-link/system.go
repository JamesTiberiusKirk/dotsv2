package main

import (
	"bytes"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// System files (udev rules, elogind hooks, runit services) can't be symlinked
// into the repo the way home dotfiles are: udev reads its rules before /home —
// a separate btrfs subvolume — is mounted, so the link would dangle and the
// rule would be silently skipped. So these are copied, root-owned.
//
// The diff is computed without sudo (every target here is world-readable);
// sudo is invoked only to apply, once per approved file.
type sysMap struct {
	src    string     // repo-relative dir
	dst    string     // absolute install dir
	enable bool       // runit: also link each sv dir into runsvdir/default
	reload [][]string // run once (as root) if anything in this mapping changed
}

var sysMaps = []sysMap{
	{src: "system/etc/udev/rules.d", dst: "/etc/udev/rules.d", reload: [][]string{
		{"udevadm", "control", "--reload"},
		{"udevadm", "trigger", "--subsystem-match=hidraw", "--subsystem-match=cpu", "--subsystem-match=pci", "--subsystem-match=usb"},
	}},
	{src: "system/etc/elogind/sleep.conf.d", dst: "/etc/elogind/sleep.conf.d"},
	// elogind runs sleep hooks out of /lib, not /etc
	{src: "system/etc/elogind/system-sleep", dst: "/lib/elogind/system-sleep"},
	{src: "system/etc/runit/sv", dst: "/etc/runit/sv", enable: true},
	// cron job definitions and the wrapper they call (wrapper: system/usr/local/bin/job)
	{src: "system/etc/cron.hourly", dst: "/etc/cron.hourly"},
	{src: "system/etc/cron.weekly", dst: "/etc/cron.weekly"},
	{src: "system/usr/local/bin", dst: "/usr/local/bin"},
	// polkitd watches this folder, no reload needed
	{src: "system/usr/share/polkit-1/rules.d", dst: "/usr/share/polkit-1/rules.d"},
}

const runsvdirDefault = "/etc/runit/runsvdir/default"

type sysAction struct {
	enable bool // ln -sfn instead of a copy
	remove bool // rm -f a stale installed file
	src    string
	dst    string
	mode   os.FileMode
	note   string
	mapIdx int
}

// computeSystemActions diffs the repo's system/ tree against the installed
// files. Read-only, no sudo. Host-scoped: only files covered by a `system/`
// entry in this host's manifest are considered (legion is systemd, the mac has
// no /etc/udev — their manifests simply list none).
func computeSystemActions(env *Env) ([]sysAction, error) {
	manifest, err := localManifest(env)
	if err != nil {
		return nil, err
	}
	sysEntries := manifest.SystemEntries()
	if len(sysEntries) == 0 {
		return nil, nil
	}
	covered := func(rel string) bool {
		for _, e := range sysEntries {
			if rel == e || strings.HasPrefix(rel, e+"/") {
				return true
			}
		}
		return false
	}
	var acts []sysAction
	for i, m := range sysMaps {
		root := filepath.Join(env.DotsDir, m.src)
		err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return nil
			}
			rel, err := filepath.Rel(root, p)
			if err != nil {
				return nil
			}
			fi, err := d.Info()
			if err != nil {
				return nil
			}
			if !covered(filepath.ToSlash(filepath.Join(m.src, rel))) {
				return nil
			}
			a := sysAction{src: p, dst: filepath.Join(m.dst, rel), mode: fi.Mode().Perm(), mapIdx: i}
			switch note := diffInstalled(p, a.dst, a.mode); note {
			case "":
			default:
				a.note = note
				acts = append(acts, a)
			}
			return nil
		})
		if err != nil && !os.IsNotExist(err) {
			return nil, fmt.Errorf("scan %s: %w", m.src, err)
		}
		if !m.enable {
			continue
		}
		ents, _ := os.ReadDir(root)
		for _, e := range ents {
			if !e.IsDir() || !covered(m.src+"/"+e.Name()) {
				continue
			}
			link := filepath.Join(runsvdirDefault, e.Name())
			if _, err := os.Lstat(link); err == nil {
				continue
			}
			acts = append(acts, sysAction{enable: true, src: filepath.Join(m.dst, e.Name()), dst: link,
				note: "service not enabled", mapIdx: i})
		}
	}
	// Stale files: shipped once, deleted from the repo since.
	if hist, err := gitRaw(env.DotsDir, "log", "--pretty=format:", "--name-only", "--no-renames", "--", "system"); err == nil {
		acts = append(acts, staleSystemActions(splitLines(hist),
			func(p string) bool { return exists(filepath.Join(env.DotsDir, p)) },
			func(p string) bool { fi, err := os.Lstat(p); return err == nil && fi.Mode().IsRegular() },
			sysMaps)...)
	}
	return acts, nil
}

// staleSystemActions plans removal of installed files the repo once shipped
// (path in git history) but no longer has. Pure: inTree reports whether a
// repo-relative path exists in the working tree, isFile whether a destination
// is a regular file (symlinks and dirs are never touched).
// ponytail: ownership is inferred from history by path only, not content, so a
// same-named file later installed by something else would be offered for
// removal; the per-file confirm is the guard. Upgrade path: a state file of
// installed files.
func staleSystemActions(history []string, inTree, isFile func(string) bool, maps []sysMap) []sysAction {
	var acts []sysAction
	seen := map[string]bool{}
	for _, p := range history {
		if p == "" || seen[p] {
			continue
		}
		seen[p] = true
		if inTree(p) {
			continue
		}
		for i, m := range maps {
			// ponytail: stale service dirs are left alone, removing files under
			// a running service half-removes it. Upgrade path: disable the link,
			// then remove the dir.
			if m.enable || !strings.HasPrefix(p, m.src+"/") {
				continue
			}
			dst := filepath.Join(m.dst, strings.TrimPrefix(p, m.src+"/"))
			if isFile(dst) {
				acts = append(acts, sysAction{remove: true, dst: dst, note: "no longer in repo", mapIdx: i})
			}
		}
	}
	return acts
}

// computeServiceActions plans enabling the host's `service` lines: package-shipped
// sv dirs, so nothing is copied, only linked. Returns the names whose sv dir is
// missing (package not installed) so the caller can warn.
func computeServiceActions(env *Env) (acts []sysAction, missing []string, err error) {
	manifest, err := localManifest(env)
	if err != nil {
		return nil, nil, err
	}
	for _, name := range manifest.Services() {
		sv := filepath.Join("/etc/runit/sv", name)
		if _, err := os.Stat(sv); err != nil {
			missing = append(missing, name)
			continue
		}
		link := filepath.Join(runsvdirDefault, name)
		if _, err := os.Lstat(link); err == nil {
			continue
		}
		// mapIdx -1: no sysMaps entry, so no reload hook fires
		acts = append(acts, sysAction{enable: true, src: sv, dst: link, note: "service not enabled", mapIdx: -1})
	}
	return acts, missing, nil
}

func warnMissingServices(missing []string) {
	for _, n := range missing {
		warnLine("service %s: /etc/runit/sv/%s missing (package not installed?) — skipped", n, n)
	}
}

// diffInstalled returns "" when the installed file already matches, otherwise a
// short reason. An unreadable target is reported as such — never guessed at.
func diffInstalled(src, dst string, mode os.FileMode) string {
	want, err := os.ReadFile(src)
	if err != nil {
		return "unreadable in repo"
	}
	fi, err := os.Stat(dst)
	if os.IsNotExist(err) {
		return "new"
	}
	if err != nil {
		return "unreadable — verify with sudo"
	}
	got, err := os.ReadFile(dst)
	if err != nil {
		return "unreadable — verify with sudo"
	}
	if !bytes.Equal(want, got) {
		return "changed"
	}
	if fi.Mode().Perm() != mode {
		return fmt.Sprintf("mode %04o → %04o", fi.Mode().Perm(), mode)
	}
	return ""
}

func renderSystemPlan(acts []sysAction) {
	if len(acts) == 0 {
		return
	}
	section("system files (root, copied):")
	for _, a := range acts {
		tag, sty := "install", styAdd
		if a.enable {
			tag = "enable"
		}
		if a.remove {
			tag, sty = "remove", styRemove
		}
		fmt.Println("  " + label(sty, tag, a.dst, a.note))
	}
}

// applySystem copies each approved file with sudo, then runs each affected
// mapping's reload hook once.
func applySystem(acts []sysAction, yes bool) error {
	if len(acts) == 0 {
		return nil
	}
	touched := map[int]bool{}
	for _, a := range acts {
		if !yes {
			what := fmt.Sprintf("install %s (%s)?", a.dst, a.note)
			if a.enable {
				what = fmt.Sprintf("enable service %s?", filepath.Base(a.dst))
			}
			if a.remove {
				what = fmt.Sprintf("remove %s (%s)?", a.dst, a.note)
			}
			ok, err := confirm(what)
			if err != nil {
				return err
			}
			if !ok {
				fmt.Println("  " + label(styMuted, "skipped", a.dst, ""))
				continue
			}
		}
		var cmd []string
		if a.remove {
			cmd = []string{"rm", "-f", "--", a.dst}
		} else if a.enable {
			cmd = []string{"ln", "-sfn", a.src, a.dst}
		} else {
			cmd = []string{"install", "-D", "-m", fmt.Sprintf("%04o", a.mode), a.src, a.dst}
		}
		if err := sudoRun(cmd); err != nil {
			return err
		}
		if a.remove {
			fmt.Println("  " + label(styRemove, "removed", a.dst, ""))
		} else {
			fmt.Println("  " + label(styAdd, "installed", a.dst, ""))
		}
		touched[a.mapIdx] = true
	}
	for i, m := range sysMaps {
		if !touched[i] {
			continue
		}
		for _, c := range m.reload {
			if err := sudoRun(c); err != nil {
				return err
			}
			fmt.Println("  " + label(styAdd, "ran", strings.Join(c, " "), ""))
		}
	}
	return nil
}

func sudoRun(args []string) error {
	cmd := exec.Command("sudo", args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("sudo %s: %w", strings.Join(args, " "), err)
	}
	return nil
}
