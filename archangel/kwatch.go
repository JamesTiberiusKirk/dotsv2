package main

// The daemon's kernel check: card C's kernelCheck, wired in.
//
// kdecide is the whole policy and is pure. kwatch is the goroutine around it:
// every kTick, and after any apply or dpms change once the grace is over, it
// reads the kernel and executes the decision.

import (
	"os"
	"os/exec"
	"sync"
	"time"
)

// kGrace: how long after an apply, a dpms change or a settle the kernel is
// left alone. A modeset in flight shows connectors as disabled or dpms Off for
// a moment and would be reported as a fault. It is below kTick on purpose: the
// timer tick that follows a re-apply then lands outside the grace and is the
// re-check.
const kGrace = 4 * time.Second

const kTick = 5 * time.Second

var (
	kMu    sync.Mutex
	kLast  time.Time // last apply or dpms change
	kBusy  int       // settles in progress
	kNudge = make(chan struct{}, 1)
)

// kTouch marks "the screens just changed" and asks kwatch to look once the
// grace is over.
func kTouch() {
	kMu.Lock()
	kLast = time.Now()
	kMu.Unlock()
	select {
	case kNudge <- struct{}{}:
	default:
	}
}

// kSettling brackets a settle: no check runs inside it.
func kSettling() func() {
	kMu.Lock()
	kBusy++
	kMu.Unlock()
	return func() {
		kMu.Lock()
		kBusy--
		kMu.Unlock()
		kTouch()
	}
}

// kQuiet is how long to wait before the kernel may be read, 0 when it may.
func kQuiet() (wait time.Duration, since time.Duration) {
	kMu.Lock()
	defer kMu.Unlock()
	since = time.Since(kLast)
	if kLast.IsZero() {
		since = kGrace
	}
	if kBusy > 0 {
		return time.Second, since
	}
	return max(kGrace-since, 0), since
}

type kact int

const (
	kNothing kact = iota
	kReapply
	kNotify
	kCleared
)

// kstate is what the daemon remembers between checks.
type kstate struct {
	key       string // kkey of the last findings, "" = none
	reapplied bool   // already re-applied for this key
	notified  bool   // already notified for this key
}

// kdecide: one re-apply per distinct problem, then one notification, then
// quiet until the findings change. Ghosts are never re-applied (the hint says
// it does not free them): notify once. Inside the grace nothing happens.
//
// A finding is acted on the second time it is seen, never the first. One
// reading proves nothing: a tick can land between the kernel seeing a plug and
// Hyprland lighting the screen, or in the middle of a modeset another process
// started (the CLI's apply, a config reload), which the grace cannot know of.
func kdecide(st kstate, fs []kfinding, since time.Duration) (kstate, kact) {
	if since < kGrace {
		return st, kNothing
	}
	key := kkey(fs)
	if key != st.key {
		acted := st.reapplied || st.notified
		st = kstate{key: key}
		if key == "" && acted {
			return st, kCleared
		}
		return st, kNothing // first sighting
	}
	if key == "" {
		return st, kNothing
	}
	switch {
	case st.notified:
		return st, kNothing
	case st.reapplied || onlyGhosts(fs):
		st.notified = true
		return st, kNotify
	}
	st.reapplied = true
	return st, kReapply
}

func onlyGhosts(fs []kfinding) bool {
	for _, f := range fs {
		if f.kind != kGhost {
			return false
		}
	}
	return len(fs) > 0
}

// kwatch runs for the life of `archangel watch`.
// wantedOn counts the rules for screens that should be showing a picture.
func wantedOn(want []monRule) int {
	n := 0
	for _, r := range want {
		if !r.disabled {
			n++
		}
	}
	return n
}

// allDark: every wanted-on screen is reported dpms-off, and nothing else is wrong.
func allDark(fs []kfinding, want []monRule) bool {
	n := wantedOn(want)
	if n == 0 || len(fs) != n {
		return false
	}
	for _, f := range fs {
		if f.kind != kDpmsOff {
			return false
		}
	}
	return true
}

// allLit: no wanted-on screen is reported off or dpms-off (fs from a check
// made with screensOff false).
func allLit(fs []kfinding, want []monRule) bool {
	if wantedOn(want) == 0 {
		return false
	}
	for _, f := range fs {
		if f.kind == kDpmsOff || f.kind == kOffButWanted {
			return false
		}
	}
	return true
}

func kwatch(e monEnv) {
	var st kstate
	var litSince time.Time // since when every screen has been lit while the record says off
	tick := time.NewTicker(kTick)
	for {
		select {
		case <-tick.C:
		case <-kNudge:
		}
		wait, since := kQuiet()
		for wait > 0 {
			time.Sleep(wait)
			wait, since = kQuiet()
		}
		off := screensOff()
		want, _, _ := monRules(e)
		// Dark on purpose: a re-apply modesets every output and would wake
		// them, and nothing the kernel says matters until they are back.
		if off {
			// Unless the record is stale: something woke the screens without
			// `dpms on` running (Hyprland wakes them itself on mouse
			// input; hypridle has no on-resume). A stale record mutes hotplug
			// and this check for good, so once the kernel has had every wanted
			// screen lit for two ticks running, the kernel wins.
			if !allLit(kernelCheck(e, want, false), want) {
				litSince = time.Time{}
			} else if litSince.IsZero() {
				litSince = time.Now()
			} else if time.Since(litSince) >= 2*kTick {
				os.Remove(runtimePath(dpmsRecord))
				logf("kcheck: record said off but the kernel has had every screen on for %s: record dropped", 2*kTick)
				monSettleApplyUnless(e, "archangel watch wake", screensOff)
				litSince = time.Time{}
			}
			continue
		}
		litSince = time.Time{}
		fs := kernelCheck(e, want, off)
		// Every wanted screen dark at once and we did not do it: something
		// else turned them off (a dispatch that did not go through archangel).
		// That is power saving, not a fault. Re-applying would wake them.
		if allDark(fs, want) {
			continue
		}
		var act kact
		st, act = kdecide(st, fs, since)
		switch act {
		case kReapply:
			logf("kcheck: %s: re-applying once", kkey(fs))
			monApply(e) // touches kLast, so the re-check comes after the grace
		case kNotify:
			title, body := kformat(fs)
			logf("kcheck: %s: still wrong, notifying", kkey(fs))
			exec.Command("notify-send", "-u", "critical", title, body).Run()
		case kCleared:
			logf("kcheck: cleared")
		}
	}
}
