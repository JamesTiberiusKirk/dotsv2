package main

import (
	"testing"
	"time"
)

func TestKdecide(t *testing.T) {
	late := kGrace + time.Second
	wrong := []kfinding{{conn: "DP-1", kind: kOffButWanted}}
	other := []kfinding{{conn: "DP-2", kind: kDpmsOff}}
	ghost := []kfinding{{conn: "DP-3", kind: kGhost}}
	both := append(append([]kfinding{}, ghost...), wrong...)

	raw := func(t *testing.T, st kstate, fs []kfinding, since time.Duration, want kact) kstate {
		t.Helper()
		st, got := kdecide(st, fs, since)
		if got != want {
			t.Fatalf("got action %d want %d (state %+v)", got, want, st)
		}
		return st
	}
	// step is a finding on its second sighting: the first one never acts
	step := func(t *testing.T, st kstate, fs []kfinding, since time.Duration, want kact) kstate {
		t.Helper()
		if since >= kGrace && kkey(fs) != st.key && kkey(fs) != "" {
			st, _ = kdecide(st, fs, since)
		}
		st, got := kdecide(st, fs, since)
		if got != want {
			t.Fatalf("got action %d want %d (state %+v)", got, want, st)
		}
		return st
	}

	t.Run("no findings is quiet", func(t *testing.T) {
		step(t, kstate{}, nil, late, kNothing)
	})
	t.Run("one re-apply, one notify, then silence", func(t *testing.T) {
		st := step(t, kstate{}, wrong, late, kReapply)
		st = step(t, st, wrong, late, kNotify)
		st = step(t, st, wrong, late, kNothing)
		step(t, st, wrong, late, kNothing)
	})
	t.Run("a changed finding gets a fresh re-apply", func(t *testing.T) {
		st := step(t, kstate{}, wrong, late, kReapply)
		st = step(t, st, wrong, late, kNotify)
		st = step(t, st, other, late, kReapply)
		step(t, st, other, late, kNotify)
	})
	t.Run("a re-apply that works is logged as cleared, no notify", func(t *testing.T) {
		st := step(t, kstate{}, wrong, late, kReapply)
		st = step(t, st, nil, late, kCleared)
		step(t, st, nil, late, kNothing)
	})
	t.Run("cleared after a notify too", func(t *testing.T) {
		st := step(t, kstate{}, wrong, late, kReapply)
		st = step(t, st, wrong, late, kNotify)
		step(t, st, nil, late, kCleared)
	})
	t.Run("ghost only: notify once, never re-apply", func(t *testing.T) {
		st := step(t, kstate{}, ghost, late, kNotify)
		st = step(t, st, ghost, late, kNothing)
		step(t, st, ghost, late, kNothing)
	})
	t.Run("ghost plus a real finding does re-apply", func(t *testing.T) {
		st := step(t, kstate{}, both, late, kReapply)
		step(t, st, both, late, kNotify)
	})
	t.Run("a finding seen once does nothing", func(t *testing.T) {
		st := raw(t, kstate{}, wrong, late, kNothing)
		st = raw(t, st, nil, late, kNothing) // gone again: not even "cleared"
		st = raw(t, st, ghost, late, kNothing)
		st = raw(t, st, wrong, late, kNothing) // a different one each time
		raw(t, st, wrong, late, kReapply)
	})
	t.Run("nothing inside the grace, state untouched", func(t *testing.T) {
		st := step(t, kstate{}, wrong, kGrace-time.Millisecond, kNothing)
		if st != (kstate{}) {
			t.Errorf("state moved: %+v", st)
		}
		st = step(t, kstate{key: "x"}, nil, 0, kNothing)
		if st.key != "x" {
			t.Errorf("state moved: %+v", st)
		}
	})
	t.Run("the grace is shorter than the tick", func(t *testing.T) {
		if kGrace >= kTick {
			t.Error("the tick after a re-apply must land outside the grace")
		}
	})
}

func TestAllDarkAndAllLit(t *testing.T) {
	want := []monRule{{output: "DP-1"}, {output: "DP-2"}, {output: "eDP-2", disabled: true}}
	dark := []kfinding{{conn: "DP-1", kind: kDpmsOff}, {conn: "DP-2", kind: kDpmsOff}}
	if !allDark(dark, want) {
		t.Error("both wanted screens dpms-off must count as dark on purpose")
	}
	if allDark(dark[:1], want) {
		t.Error("one dark screen of two is a fault, not power saving")
	}
	if allDark([]kfinding{{conn: "DP-1", kind: kDpmsOff}, {conn: "DP-2", kind: kOffButWanted}}, want) {
		t.Error("a kernel-disabled screen is never power saving")
	}
	if allDark(nil, nil) || allLit(nil, nil) {
		t.Error("no wanted screens: neither dark nor lit")
	}
	if !allLit(nil, want) || !allLit([]kfinding{{conn: "HDMI-A-1", kind: kGhost}}, want) {
		t.Error("no off findings must count as lit")
	}
	if allLit(dark[:1], want) {
		t.Error("one dark screen is not all lit")
	}
}
