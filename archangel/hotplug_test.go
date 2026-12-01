package main

import (
	"testing"
	"time"
)

func TestIsMonitorEvent(t *testing.T) {
	for line, want := range map[string]bool{
		"monitoradded>>DP-1":                       true,
		"monitoraddedv2>>3,DP-1,ACR VG271U":        true,
		"monitorremoved>>DP-1":                     true,
		"monitorremovedv2>>3,DP-1,ACR VG271U":      true,
		"monitorremoved":                           true,
		"monitoraddedfoo>>x":                       false,
		"focusedmon>>DP-1,1":                       false,
		"activewindow>>monitoradded>>x":            false,
		"":                                         false,
		"configreloaded>>":                         false,
		"workspace>>monitorremoved":                false,
		"openwindow>>1,1,kitty,monitoradded>>here": false,
	} {
		if got := isMonitorEvent(line); got != want {
			t.Errorf("%q: got %v want %v", line, got, want)
		}
	}
}

func TestDebounce(t *testing.T) {
	t0 := time.Unix(1000, 0)
	at := func(ms int) time.Time { return t0.Add(time.Duration(ms) * time.Millisecond) }
	d := debounce{window: 500 * time.Millisecond}
	if _, ok := d.wait(at(0)); ok || d.fire(at(0)) {
		t.Fatal("nothing pending yet")
	}
	// a burst: added, addedv2, then the apply's own removed/added
	d.event(at(0))
	d.event(at(100))
	d.event(at(450))
	if w, ok := d.wait(at(500)); !ok || w != 450*time.Millisecond {
		t.Errorf("wait: %v %v", w, ok)
	}
	if d.fire(at(900)) {
		t.Error("fired 450ms after the last event")
	}
	if !d.fire(at(950)) {
		t.Error("did not fire 500ms after the last event")
	}
	if d.fire(at(2000)) {
		t.Error("one burst, one reaction")
	}
	d.event(at(3000))
	if !d.fire(at(3500)) {
		t.Error("a later burst fires again")
	}
}

func TestSettled(t *testing.T) {
	// feed returns the samples in order, then repeats the last
	run := func(samples ...string) (int, bool, time.Duration) {
		i := 0
		sample := func() string {
			s := samples[min(i, len(samples)-1)]
			i++
			return s
		}
		var slept time.Duration
		n, ok := settled(sample, func(d time.Duration) { slept += d }, settleStill, settleMax)
		return n, ok, slept
	}
	if n, ok, slept := run("a"); n != 3 || !ok || slept != 3*time.Second {
		t.Errorf("stable at once: %d %v %v", n, ok, slept)
	}
	// initial a, then b (reset), c (reset), c c c: stable on the 5th second
	if n, ok, _ := run("a", "b", "c", "c", "c", "c"); n != 5 || !ok {
		t.Errorf("flapping then stable: %d %v", n, ok)
	}
	// back and forth forever: gives up at the cap
	flap := make([]string, 40)
	for i := range flap {
		flap[i] = string(rune('a' + i%2))
	}
	if n, ok, slept := run(flap...); n != settleMax || ok || slept != settleMax*time.Second {
		t.Errorf("never stable: %d %v %v", n, ok, slept)
	}
	// two still samples is not enough
	if n, ok, _ := run("a", "a", "a", "b", "b", "b", "b"); n != 6 || !ok {
		t.Errorf("run of 2 then change: %d %v", n, ok)
	}
}

func TestConnectedSet(t *testing.T) {
	m := newMachine(t, "x")
	m.connector("DP-1", "connected", nil)
	m.connector("DP-2", "disconnected", nil)
	a := connectedSet(m.env.root)
	m.connector("DP-2", "connected", nil)
	if b := connectedSet(m.env.root); a == b || a == "" {
		t.Errorf("a plug must change the sample: %q %q", a, b)
	}
}

func TestTailLines(t *testing.T) {
	m := newMachine(t, "x")
	p := m.env.run + "/log"
	m.write(p, "1\n2\n3\n4\n")
	if got := tailLines(p, 2); got != "3\n4\n" {
		t.Errorf("got %q", got)
	}
	if got := tailLines(p, 10); got != "1\n2\n3\n4\n" {
		t.Errorf("got %q", got)
	}
	if got := tailLines(p+"x", 2); got != "" {
		t.Errorf("got %q", got)
	}
}
