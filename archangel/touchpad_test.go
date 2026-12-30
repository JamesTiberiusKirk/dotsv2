package main

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
	"unsafe"
)

func tev(typ, code uint16, value int32) inputEvent {
	return inputEvent{typ: typ, code: code, value: value}
}

// tAt is an event at a time in ms, by the events' own clock.
func tAt(ms int64, typ, code uint16, value int32) inputEvent {
	return inputEvent{sec: ms / 1000, usec: (ms % 1000) * 1000, typ: typ, code: code, value: value}
}

func tsynAt(ms int64) inputEvent { return tAt(ms, evSyn, synReport, 0) }

var tsyn = tsynAt(0)

// Panel of 1000 x 1000 units: area is x 250..750, y 496..995; the exit corner
// is x 760..820, y 896..996.
var tlim = touchLimits{0, 1000, 0, 1000}

func newT() *touchTrans {
	var init touchInit
	for s := range init.id {
		init.id[s] = -1
	}
	return newTouchTrans(tlim, init)
}

// feedAll runs events through the translator and returns what it wrote, as
// "type:code=value" strings, in order, and whether an exit tap was seen.
func feedAll(t *touchTrans, evs ...inputEvent) (flat []string, exit bool) {
	for _, e := range evs {
		out, _, x := t.feed(e)
		exit = exit || x
		for _, o := range out {
			flat = append(flat, fmt.Sprintf("%d:%#x=%d", o.typ, o.code, o.value))
		}
	}
	return flat, exit
}

func sameEvents(t *testing.T, got, want []string) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got  %v\nwant %v", got, want)
	}
}

func TestTouchTransOneFinger(t *testing.T) {
	tr := newT()
	got, _ := feedAll(tr,
		tev(evAbs, absMTSlot, 0), tev(evAbs, absMTTrackID, 5),
		tev(evAbs, absMTPosX, 500), tev(evAbs, absMTPosY, 600), tsyn)
	sameEvents(t, got, []string{"3:0x39=5", "3:0x35=500", "3:0x36=600", "3:0x0=500", "3:0x1=600", "1:0x14a=1", "1:0x145=1", "0:0x0=0"})

	got, _ = feedAll(tr, tev(evAbs, absMTPosX, 510), tev(evAbs, absMTPosY, 610), tsyn)
	sameEvents(t, got, []string{"3:0x35=510", "3:0x36=610", "3:0x0=510", "3:0x1=610", "0:0x0=0"})

	got, _ = feedAll(tr, tev(evAbs, absMTTrackID, -1), tsyn)
	sameEvents(t, got, []string{"3:0x39=-1", "1:0x14a=0", "1:0x145=0", "0:0x0=0"})
}

// One finger to two and back: each change releases the old BTN_TOOL_* and
// presses the new one, in the frame that made the change.
func TestTouchTransFingerCountSwitchesTool(t *testing.T) {
	tr := newT()
	feedAll(tr, tev(evAbs, absMTTrackID, 5), tev(evAbs, absMTPosX, 500), tev(evAbs, absMTPosY, 600), tsyn)

	got, _ := feedAll(tr, tev(evAbs, absMTSlot, 1), tev(evAbs, absMTTrackID, 6),
		tev(evAbs, absMTPosX, 600), tev(evAbs, absMTPosY, 700), tsyn)
	sameEvents(t, got, []string{"3:0x2f=1", "3:0x39=6", "3:0x35=600", "3:0x36=700", "1:0x145=0", "1:0x14d=1", "0:0x0=0"})

	got, _ = feedAll(tr, tev(evAbs, absMTSlot, 1), tev(evAbs, absMTTrackID, -1), tsyn)
	sameEvents(t, got, []string{"3:0x39=-1", "1:0x14d=0", "1:0x145=1", "0:0x0=0"})
}

func TestTouchTransDroppedAndSlots(t *testing.T) {
	tr := newT()
	// events the touchpad does not carry, alone in a frame: nothing is written
	got, _ := feedAll(tr, tev(4, 4, 1), tev(evAbs, 0x37, 0), tev(evKey, btnLeft, 1), tsyn)
	sameEvents(t, got, nil)

	// SYN_DROPPED is reported, so the caller ends the pump
	if _, dropped, _ := tr.feed(tev(evSyn, synDropped, 0)); !dropped {
		t.Error("SYN_DROPPED not reported")
	}

	// a slot outside 0..4 drops its events until a valid slot comes back
	got, _ = feedAll(tr, tev(evAbs, absMTSlot, 7), tev(evAbs, absMTTrackID, 3),
		tev(evAbs, absMTPosX, 500), tev(evAbs, absMTPosY, 600), tsyn)
	sameEvents(t, got, nil)
	got, _ = feedAll(tr, tev(evAbs, absMTSlot, 2), tev(evAbs, absMTTrackID, 4),
		tev(evAbs, absMTPosX, 500), tev(evAbs, absMTPosY, 600), tsyn)
	sameEvents(t, got, []string{"3:0x2f=2", "3:0x39=4", "3:0x35=500", "3:0x36=600", "3:0x0=500", "3:0x1=600", "1:0x14a=1", "1:0x145=1", "0:0x0=0"})
}

// A touch that starts in the area keeps going when it slides out of it.
func TestTouchTransSlideOutKeepsGoing(t *testing.T) {
	tr := newT()
	feedAll(tr, tev(evAbs, absMTTrackID, 5), tev(evAbs, absMTPosX, 500), tev(evAbs, absMTPosY, 600), tsyn)
	got, _ := feedAll(tr, tev(evAbs, absMTPosX, 100), tev(evAbs, absMTPosY, 100), tsyn)
	sameEvents(t, got, []string{"3:0x35=100", "3:0x36=100", "3:0x0=100", "3:0x1=100", "0:0x0=0"})
}

// A touch that starts outside the area stays ignored, even when it slides in.
func TestTouchTransStartOutsideIgnored(t *testing.T) {
	tr := newT()
	got, _ := feedAll(tr, tev(evAbs, absMTTrackID, 5), tev(evAbs, absMTPosX, 100), tev(evAbs, absMTPosY, 100), tsyn)
	sameEvents(t, got, nil)
	got, _ = feedAll(tr, tev(evAbs, absMTPosX, 500), tev(evAbs, absMTPosY, 600), tsyn)
	sameEvents(t, got, nil)
	got, _ = feedAll(tr, tev(evAbs, absMTTrackID, -1), tsyn)
	sameEvents(t, got, nil)
}

// A palm outside the area next to one finger inside is one finger.
func TestTouchTransPalmIsNotAFinger(t *testing.T) {
	tr := newT()
	got, _ := feedAll(tr, tev(evAbs, absMTSlot, 0), tev(evAbs, absMTTrackID, 3),
		tev(evAbs, absMTPosX, 100), tev(evAbs, absMTPosY, 100), tsyn)
	sameEvents(t, got, nil)
	got, _ = feedAll(tr, tev(evAbs, absMTSlot, 1), tev(evAbs, absMTTrackID, 4),
		tev(evAbs, absMTPosX, 500), tev(evAbs, absMTPosY, 600), tsyn)
	sameEvents(t, got, []string{"3:0x2f=1", "3:0x39=4", "3:0x35=500", "3:0x36=600", "3:0x0=500", "3:0x1=600", "1:0x14a=1", "1:0x145=1", "0:0x0=0"})
}

// The kernel omits an axis that did not change: a new touch in the same slot
// at the same x is still classified by the x it kept.
func TestTouchTransPersistedPosition(t *testing.T) {
	tr := newT()
	feedAll(tr, tev(evAbs, absMTTrackID, 5), tev(evAbs, absMTPosX, 500), tev(evAbs, absMTPosY, 600), tsyn)
	feedAll(tr, tev(evAbs, absMTTrackID, -1), tsyn)
	got, _ := feedAll(tr, tev(evAbs, absMTTrackID, 6), tsyn)
	sameEvents(t, got, []string{"3:0x39=6", "3:0x35=500", "3:0x36=600", "1:0x14a=1", "1:0x145=1", "0:0x0=0"})
}

// A tracking id that changes without a -1 is a lift, in its own frame, then a
// new touch in the same slot.
func TestTouchTransIDChangeWithoutLift(t *testing.T) {
	tr := newT()
	feedAll(tr, tev(evAbs, absMTTrackID, 5), tev(evAbs, absMTPosX, 500), tev(evAbs, absMTPosY, 600), tsyn)
	got, _ := feedAll(tr, tev(evAbs, absMTTrackID, 6), tev(evAbs, absMTPosX, 600), tev(evAbs, absMTPosY, 700), tsyn)
	sameEvents(t, got, []string{
		"3:0x39=-1", "1:0x14a=0", "1:0x145=0", "0:0x0=0",
		"3:0x39=6", "3:0x35=600", "3:0x36=700", "3:0x0=600", "3:0x1=700", "1:0x14a=1", "1:0x145=1", "0:0x0=0",
	})
}

// A finger down when the pump starts is ignored until it lifts.
func TestTouchTransFingerAlreadyDown(t *testing.T) {
	var init touchInit
	for s := range init.id {
		init.id[s] = -1
	}
	init.id[0], init.x[0], init.y[0] = 7, 500, 600
	tr := newTouchTrans(tlim, init)
	got, _ := feedAll(tr, tev(evAbs, absMTSlot, 0), tev(evAbs, absMTTrackID, 7), tev(evAbs, absMTPosX, 510), tsyn)
	sameEvents(t, got, nil)
	got, _ = feedAll(tr, tev(evAbs, absMTTrackID, -1), tsyn)
	sameEvents(t, got, nil)
	got, _ = feedAll(tr, tev(evAbs, absMTTrackID, 8), tsyn)
	sameEvents(t, got, []string{"3:0x39=8", "3:0x35=510", "3:0x36=600", "3:0x0=510", "3:0x1=600", "1:0x14a=1", "1:0x145=1", "0:0x0=0"})
}

func TestTouchTransExitTap(t *testing.T) {
	corner := func(lift int64, moveTo ...int32) bool {
		tr := newT()
		feedAll(tr, tev(evAbs, absMTTrackID, 5), tev(evAbs, absMTPosX, 790), tev(evAbs, absMTPosY, 950), tsynAt(1000))
		if len(moveTo) == 2 {
			feedAll(tr, tev(evAbs, absMTPosX, moveTo[0]), tev(evAbs, absMTPosY, moveTo[1]), tsynAt(1100))
		}
		_, exit := feedAll(tr, tev(evAbs, absMTTrackID, -1), tsynAt(lift))
		return exit
	}
	if !corner(1300) {
		t.Error("quick tap in the corner: no exit")
	}
	if corner(1700) {
		t.Error("slow tap: exit")
	}
	if corner(1300, 500, 600) {
		t.Error("tap that slid out of the corner: exit")
	}

	// with a forwarded finger down the corner tap does nothing
	tr := newT()
	feedAll(tr, tev(evAbs, absMTSlot, 0), tev(evAbs, absMTTrackID, 5), tev(evAbs, absMTPosX, 500), tev(evAbs, absMTPosY, 600), tsynAt(0))
	feedAll(tr, tev(evAbs, absMTSlot, 1), tev(evAbs, absMTTrackID, 6), tev(evAbs, absMTPosX, 790), tev(evAbs, absMTPosY, 950), tsynAt(0))
	feedAll(tr, tev(evAbs, absMTSlot, 1), tev(evAbs, absMTTrackID, -1), tsynAt(200))
	if _, exit := feedAll(tr, tev(evAbs, absMTSlot, 0), tev(evAbs, absMTTrackID, -1), tsynAt(200)); exit {
		t.Error("exit tap with a forwarded finger down")
	}
}

func TestTouchpadZonesLine(t *testing.T) {
	defer setCfg(nil)
	c, _ := loadConfig(realCfgDir(), "binstar")
	setCfg(c)
	if got, want := touchzonesLine(), "touchzones 0.25 0.4956 0.5 0.5 0.76 0.8956 0.06 0.1\n"; got != want {
		t.Errorf("touchzones: %q, want %q", got, want)
	}
	c, _ = loadConfig(t.TempDir(), "nohost")
	setCfg(c)
	if got := touchzonesLine(); got != "" {
		t.Errorf("no panels: %q", got)
	}
}

func TestTouchpadStructSizes(t *testing.T) {
	for name, c := range map[string]struct{ got, want uintptr }{
		"uinput_setup":     {unsafe.Sizeof(uinputSetup{}), 92},
		"uinput_abs_setup": {unsafe.Sizeof(uinputAbsSetup{}), 28},
		"input_absinfo":    {unsafe.Sizeof(absInfo{}), 24},
		"input_event":      {unsafe.Sizeof(inputEvent{}), 24},
	} {
		if c.got != c.want {
			t.Errorf("%s is %d bytes, want %d", name, c.got, c.want)
		}
	}
	b := appendEvent(nil, tev(evAbs, absMTTrackID, -1))
	if len(b) != inputEventSize {
		t.Fatalf("encoded event is %d bytes", len(b))
	}
	if e := decodeEvent(b); e.typ != evAbs || e.code != absMTTrackID || e.value != -1 {
		t.Errorf("round trip: %+v", e)
	}
}

// Touchpad mode, fake machine: the bottom panel is on at 60Hz, unmirrored and
// parked, whatever the latch says; without the flag file the latch still holds.
func TestTouchpadMonRules(t *testing.T) {
	m := newMachine(t, "binstar")
	m.connector("eDP-1", "connected", nil)
	m.connector("eDP-2", "connected", nil)
	m.write(m.env.state+"/archangel/screen-override", "off\n")
	bottom := func() string {
		rules, _, _ := monRules(m.env)
		for _, r := range rules {
			if r.output == "eDP-2" {
				return r.plain()
			}
		}
		return ""
	}
	if got := bottom(); got != "disabled=true output=eDP-2" {
		t.Fatalf("latched off, no touchpad: %q", got)
	}
	m.write(m.env.run+"/archangel/touchpad", "on\n")
	m.write(m.env.run+"/archangel/mode", "mirror")
	want := "disabled=false mirror=none mode=2880x1800@60 output=eDP-2 position=0x10000 scale=1.5 transform=0"
	if got := bottom(); got != want {
		t.Errorf("touchpad on:\ngot  %q\nwant %q", got, want)
	}
	m.write(m.env.run+"/archangel/rotation", "left-up")
	if got := bottom(); got != want {
		t.Errorf("touchpad on, rotated:\ngot  %q\nwant %q", got, want)
	}
}

func TestTouchpadUnknownArg(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	err := touchpadCmd("frob")
	if want := `mon touchpad: want on|off|toggle|status, got "frob"`; err == nil || err.Error() != want {
		t.Errorf("err %v, want %q", err, want)
	}
	if touchpadOn() {
		t.Error("an unknown argument wrote the flag")
	}
}

// Without two panels in the config `on` refuses, before anything is written.
func TestTouchpadNeedsPanels(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	c, _ := loadConfig(t.TempDir(), "nohost")
	setCfg(c)
	defer setCfg(nil)
	if err := touchpadCmd("on"); err == nil || !strings.Contains(err.Error(), "mon.panels") {
		t.Errorf("err %v", err)
	}
	if touchpadOn() {
		t.Error("flag written without panels")
	}
}

// A dock change leaves touchpad mode; a steady keyboard does not.
func TestTouchpadDockChangeClears(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	c, _ := loadConfig(t.TempDir(), "nohost")
	setCfg(c)
	defer setCfg(nil)
	oldD, oldK := applyDockFn, applyKbdFn
	applyDockFn, applyKbdFn = func(bool) {}, func(bool) {}
	defer func() { applyDockFn, applyKbdFn = oldD, oldK }()

	runtimeWrite("touchpad", "on\n")
	kbdPoll(false, false)
	if !touchpadOn() {
		t.Fatal("no dock change, but the mode went off")
	}
	kbdPoll(true, false) // docked was true, the keyboard is not docked now
	if touchpadOn() {
		t.Error("dock change left touchpad mode on")
	}
}

// The bottom screen is parked after the apply: its occupied workspaces go to
// the top panel, then focus goes bottom, the touchpad workspace, and back.
func TestTouchpadParkOrder(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	var got []string
	oldD, oldL, oldW := touchDispatch, touchLive, touchWorkspaces
	defer func() { touchDispatch, touchLive, touchWorkspaces = oldD, oldL, oldW }()
	touchDispatch = func(lua string) error { got = append(got, lua); return nil }
	touchLive = func() ([]hyprMon, error) { return []hyprMon{{Name: "eDP-1"}, {Name: "eDP-2"}}, nil }
	touchWorkspaces = func() ([]hyprWs, error) {
		return []hyprWs{
			{ID: 3, Monitor: "eDP-2", Windows: 2},
			{ID: 4, Monitor: "eDP-2", Windows: 0},
			{ID: 5, Monitor: "eDP-1", Windows: 1},
			{ID: -99, Monitor: "eDP-2", Windows: 1},
		}, nil
	}
	parkBottom("eDP-1", "eDP-2", "")
	sameEvents(t, got, []string{
		`hl.dsp.workspace.move({ workspace = 3, monitor = "eDP-1" })`,
		`hl.dsp.focus({ monitor = "eDP-2" })`,
		`hl.dsp.focus({ workspace = "name:touchpad" })`,
		`hl.dsp.focus({ monitor = "eDP-1" })`,
	})
}

// Leaving the mode swaps the touchpad workspace for an ordinary empty one, and
// does nothing when the bottom panel is not showing it.
func TestTouchpadUnpark(t *testing.T) {
	var got []string
	oldD, oldF, oldW := touchDispatch, touchFocused, touchWorkspaces
	defer func() { touchDispatch, touchFocused, touchWorkspaces = oldD, oldF, oldW }()
	touchDispatch = func(lua string) error { got = append(got, lua); return nil }
	touchFocused = func() string { return "DP-1" }
	wss := []hyprWs{{ID: 3, Name: "3", Monitor: "eDP-2"}}
	touchWorkspaces = func() ([]hyprWs, error) { return wss, nil }
	unparkBottom("eDP-1", "eDP-2")
	if len(got) != 0 {
		t.Errorf("not parked, but dispatched %v", got)
	}
	wss = []hyprWs{{ID: -1337, Name: "touchpad", Monitor: "eDP-2"}}
	unparkBottom("eDP-1", "eDP-2")
	sameEvents(t, got, []string{
		`hl.dsp.focus({ monitor = "eDP-2" })`,
		`hl.dsp.focus({ workspace = "empty" })`,
		`hl.dsp.focus({ monitor = "DP-1" })`,
	})
}
