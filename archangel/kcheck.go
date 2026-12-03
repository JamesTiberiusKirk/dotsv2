package main

// Kernel check: does the kernel agree with the rules? PURE and read-only. It
// reads <root>/sys/class/drm/card*-<conn>/{status,enabled,dpms} and nothing
// else. It never runs anything and never asks hyprctl: on 2026-09-22 hyprctl
// said a screen was on while the kernel had it off, so only the kernel is
// believed here.

import (
	"path/filepath"
	"sort"
	"strings"
)

type kkind string

const (
	kOffButWanted kkind = "off-but-wanted"  // wanted on, kernel says disabled
	kDpmsOff      kkind = "dpms-off"        // wanted on, enabled, but dpms is not On
	kOnButUnwant  kkind = "on-but-unwanted" // wanted off, kernel says enabled
	kGhost        kkind = "ghost"           // not connected but still enabled
	kStaleRule    kkind = "stale-rule"      // rule for a connector sysfs does not have
)

// kfinding is one disagreement between the rules and the kernel.
type kfinding struct {
	conn string
	kind kkind
	msg  string // one line, what is wrong
	todo string // one line, what to do about it
}

// kconn is one connector's kernel state. An empty field means the file was
// missing or unreadable, i.e. "cannot tell".
type kconn struct{ status, enabled, dpms string }

// kernelConns reads every connector, grouped by name. A connector can live
// under several cards (multi GPU). The one judged is the one whose status is
// "connected"; with several connected, the first by card name wins; with none
// connected, the first by card name is judged (so a ghost is still found).
func kernelConns(e monEnv) map[string]kconn {
	dirs, _ := filepath.Glob(e.root + "/sys/class/drm/card*-*")
	sort.Strings(dirs)
	out := map[string]kconn{}
	for _, d := range dirs {
		m := cardConn.FindStringSubmatch(d)
		if m == nil {
			continue
		}
		c := kconn{status: read(d + "/status"), enabled: read(d + "/enabled"), dpms: read(d + "/dpms")}
		if old, ok := out[m[1]]; ok && (old.status == "connected" || c.status != "connected") {
			continue
		}
		out[m[1]] = c
	}
	return out
}

// kernelCheck compares what the screens should be doing (want, from monRules)
// with what the kernel says. screensOff means the daemon turned the screens
// off on purpose, so dpms Off on a wanted-on output is correct. A missing or
// empty file means "cannot tell": no finding for that aspect, never a guess.
// A rule is judged against enabled/dpms only when the connector is not known
// to be unplugged; an unplugged one is the ghost check's business.
func kernelCheck(e monEnv, want []monRule, screensOff bool) []kfinding {
	conns := kernelConns(e)
	var fs []kfinding
	add := func(conn string, k kkind, msg, todo string) {
		fs = append(fs, kfinding{conn, k, msg, todo})
	}

	for _, r := range want {
		c, ok := conns[r.output]
		if !ok {
			add(r.output, kStaleRule, "rule names "+r.output+" but the kernel has no such connector",
				"drop the rule or check the cable and driver")
			continue
		}
		if c.status == "disconnected" || c.status == "unknown" {
			continue // unplugged: only the ghost check below applies
		}
		// a mirror target is on, showing another screen's picture
		if !r.disabled {
			if c.enabled == "disabled" {
				add(r.output, kOffButWanted, r.output+" should be on but the kernel has it disabled",
					"re-apply the monitor rules; if it stays off, replug or restart Hyprland")
			} else if c.enabled == "enabled" && c.dpms != "" && !strings.EqualFold(c.dpms, "on") && !screensOff {
				add(r.output, kDpmsOff, r.output+" is enabled but its dpms is "+c.dpms,
					"turn the screens on again (dpms on)")
			}
		} else if c.enabled == "enabled" {
			add(r.output, kOnButUnwant, r.output+" should be off but the kernel has it enabled",
				"re-apply the monitor rules")
		}
	}

	for name, c := range conns {
		if (c.status == "disconnected" || c.status == "unknown") && c.enabled == "enabled" {
			add(name, kGhost, name+" is "+c.status+" but still enabled in the kernel and holding a CRTC",
				"re-applying rules does not free it; restarting Hyprland is the known fix")
		}
	}

	sort.Slice(fs, func(i, j int) bool {
		if fs[i].conn != fs[j].conn {
			return fs[i].conn < fs[j].conn
		}
		return fs[i].kind < fs[j].kind
	})
	return fs
}

// kkey is a stable string for "did anything change since last time". Wording
// is left out on purpose: only which connector has which problem counts.
func kkey(fs []kfinding) string {
	parts := make([]string, len(fs))
	for i, f := range fs {
		parts[i] = f.conn + ":" + string(f.kind)
	}
	sort.Strings(parts)
	return strings.Join(parts, ",")
}

// kformat turns findings into the text of ONE notification. No findings gives
// an empty title: the caller shows nothing.
func kformat(fs []kfinding) (title, body string) {
	if len(fs) == 0 {
		return "", ""
	}
	title = "Screens: kernel disagrees with the rules"
	if len(fs) == 1 {
		title = "Screen: kernel disagrees with the rules"
	}
	lines := make([]string, len(fs))
	for i, f := range fs {
		lines[i] = f.msg + ". " + f.todo
	}
	return title, strings.Join(lines, "\n")
}
