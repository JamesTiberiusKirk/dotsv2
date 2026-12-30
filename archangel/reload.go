package main

// Self-update: when the installed binary changes (dots-link sync, make
// install-archangel, install.sh), the running daemon replaces itself with it.
// Done here and not by the installers, so every way of installing is covered.

import (
	"os"
	"os/exec"
	"sync/atomic"
	"syscall"
	"time"
)

type binStamp struct {
	mtime time.Time
	size  int64
	ino   uint64
}

func stampOf(path string) (binStamp, bool) {
	st, err := os.Stat(path)
	if err != nil {
		return binStamp{}, false
	}
	s := binStamp{mtime: st.ModTime(), size: st.Size()}
	if sys, ok := st.Sys().(*syscall.Stat_t); ok {
		s.ino = sys.Ino
	}
	return s, true
}

// binWatch decides when a new binary is ready: it differs from the one running
// and has looked the same on two ticks, so a half-written file is never run.
type binWatch struct {
	running, last binStamp
}

func (w *binWatch) ready(now binStamp, ok bool) bool {
	if !ok { // mid-install: the file is briefly gone
		w.last = binStamp{}
		return false
	}
	settled := now == w.last
	w.last = now
	return settled && now != w.running
}

// sleepMon is the dbus-monitor child of watchSleep. An exec keeps our pid, so
// it would live on as a leftover child of the new process unless killed first.
var sleepMon atomic.Pointer[os.Process]

// reloadSelf runs the new binary in place of this process. It returns only if
// that did not happen; retry says whether the next tick should ask again.
// Everything the daemon knows is in files, and its lock, sockets and the
// touchpad's grab close on exec, so the new one starts clean.
func reloadSelf(exe string) (retry bool) {
	// dark on purpose: starting up re-applies the monitor rules, wait for light
	if screensOff() {
		return true
	}
	// never in the middle of a screen change
	if !dpmsMu.TryLock() {
		return true
	}
	defer dpmsMu.Unlock()
	if err := exec.Command(exe, "mon", "dpms", "status").Run(); err != nil {
		logf("update: the new binary does not run (%v), keeping the old one", err)
		return false
	}
	logf("update: new binary installed, restarting")
	if p := sleepMon.Load(); p != nil {
		p.Kill()
		time.Sleep(100 * time.Millisecond) // watchSleep reaps it
	}
	logf("update: exec failed: %v", syscall.Exec(exe, os.Args, os.Environ()))
	return false
}
