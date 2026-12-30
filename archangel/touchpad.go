package main

// Touchpad mode: the Zenbook Duo's bottom panel is a touchscreen, and while the
// mode is on it only works as a touchpad. The daemon grabs the panel's evdev
// node so Hyprland never sees the raw touches, and replays them through a
// uinput touchpad. The mode is the runtime flag file touchpadFile; monRules
// turns the panel on and parks it (monconf.go), `mon touchpad` sets it.

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

// The bottom panel's touchscreen. Its pen and touchpad siblings have other names.
const touchNodeName = "ELAN9009:00 04F3:4448"

// Event types and codes from linux/input-event-codes.h.
const (
	evSyn = 0x00
	evKey = 0x01
	evAbs = 0x03

	synReport  = 0x00
	synDropped = 0x03

	absX         = 0x00
	absY         = 0x01
	absMTSlot    = 0x2f
	absMTPosX    = 0x35
	absMTPosY    = 0x36
	absMTTrackID = 0x39
	btnLeft      = 0x110
	btnTouch     = 0x14a

	touchSlots = 5
)

// BTN_TOOL_* by finger count: toolBtn[1] is one finger.
var toolBtn = [touchSlots + 1]uint16{0, 0x145, 0x14d, 0x14e, 0x14f, 0x148}

// uinput and evdev ioctls, from the kernel headers (_IOW/_IOR/_IO values).
const (
	uiSetEvBit   = 0x40045564
	uiSetKeyBit  = 0x40045565
	uiSetAbsBit  = 0x40045567
	uiSetPropBit = 0x4004556e
	uiDevSetup   = 0x405c5503
	uiAbsSetup   = 0x401c5504
	uiDevCreate  = 0x5501
	uiDevDestroy = 0x5502
	eviocGrab    = 0x40044590
)

// eviocGAbs is EVIOCGABS(code): the absinfo of one axis.
func eviocGAbs(code uint16) uintptr { return 0x80184540 + uintptr(code) }

// uinputSetup, absInfo and uinputAbsSetup are the kernel structs of the same
// names; the ioctls take them by pointer, so their sizes are the ABI.
type uinputSetup struct {
	bustype, vendor, product, version uint16
	name                              [80]byte
	ffEffectsMax                      uint32
}

type absInfo struct {
	value, min, max, fuzz, flat, resolution int32
}

type uinputAbsSetup struct {
	code uint16
	_    uint16
	info absInfo
}

// inputEvent is struct input_event on a 64 bit kernel.
type inputEvent struct {
	sec, usec int64
	typ, code uint16
	value     int32
}

const inputEventSize = 24

func decodeEvent(b []byte) inputEvent {
	le := binary.LittleEndian
	return inputEvent{
		sec:   int64(le.Uint64(b[0:])),
		usec:  int64(le.Uint64(b[8:])),
		typ:   le.Uint16(b[16:]),
		code:  le.Uint16(b[18:]),
		value: int32(le.Uint32(b[20:])),
	}
}

// appendEvent writes one event with a zero timestamp: the kernel stamps it.
func appendEvent(b []byte, ev inputEvent) []byte {
	var e [inputEventSize]byte
	le := binary.LittleEndian
	le.PutUint16(e[16:], ev.typ)
	le.PutUint16(e[18:], ev.code)
	le.PutUint32(e[20:], uint32(ev.value))
	return append(b, e[:]...)
}

// touchArea is where a touch starts to be forwarded: bottom middle, 5 px (of
// the 1125 the panel has at scale 1.6) off the bottom edge, about
// 150 x 95 mm. touchExitZone is the spot whose quick tap leaves the mode: just
// right of the area, bottoms level.
// Fractions of the panel, origin top left.
var (
	touchArea     = zone{0.25, 0.4956, 0.50, 0.50}
	touchExitZone = zone{0.76, 0.8956, 0.06, 0.10}
)

// touchExitMs is how quick the exit tap must be, by the events' own clock.
const touchExitMs = 500

type zone struct{ x, y, w, h float64 }

// touchLimits are the panel's axis ranges, so a zone can be found from a raw
// position.
type touchLimits struct{ minX, maxX, minY, maxY int32 }

func (l touchLimits) in(z zone, x, y int32) bool {
	sx, sy := float64(l.maxX-l.minX), float64(l.maxY-l.minY)
	if sx <= 0 || sy <= 0 {
		return false
	}
	px, py := float64(x-l.minX)/sx, float64(y-l.minY)/sy
	return px >= z.x && px <= z.x+z.w && py >= z.y && py <= z.y+z.h
}

// touchzonesLine is the state line the shell draws the area and the exit
// corner from. Empty without two panels.
func touchzonesLine() string {
	if len(cfg().Mon.Panels) != 2 {
		return ""
	}
	a, c := touchArea, touchExitZone
	return fmt.Sprintf("touchzones %g %g %g %g %g %g %g %g\n", a.x, a.y, a.w, a.h, c.x, c.y, c.w, c.h)
}

// touchInit is the state of the panel when the pump starts: the slot it is
// writing to, and per slot the last position and tracking id. A finger already
// down is one of these, and is ignored until it lifts.
type touchInit struct {
	slot int
	x, y [touchSlots]int32
	id   [touchSlots]int32
}

// tpSlot is one source slot. x and y persist across touches: the kernel omits
// an axis whose value did not change.
type tpSlot struct {
	id, x, y int32
	emX, emY int32 // position last sent to the touchpad
	accepted bool  // a touch in the area: forwarded until it lifts
	corner   bool  // a touch in the exit corner: may be an exit tap
	downMs   int64
}

// touchTrans turns the panel's events into touchpad events. It does not pass
// the touches through: a touch is forwarded only if it starts in the area, and
// the BTN_TOUCH and BTN_TOOL_* bits are made from the forwarded touches.
// Pure: no file descriptors, so the tests drive it with events.
type touchTrans struct {
	lim      touchLimits
	slot     int // input slot, -1 outside 0..4
	sl       [touchSlots]tpSlot
	idSeen   [touchSlots]bool  // a tracking id arrived in this frame
	nextID   [touchSlots]int32 // ... and its value
	nowMs    int64             // time of the last event
	outSlot  int               // slot the uinput device is on (0 when created)
	tool     int               // finger count of the BTN_TOOL_* now pressed
	touching bool              // BTN_TOUCH now pressed
	absSet   bool
	absX     int32
	absY     int32
	exitTap  bool
}

func newTouchTrans(lim touchLimits, init touchInit) *touchTrans {
	t := &touchTrans{lim: lim, slot: init.slot}
	if t.slot < 0 || t.slot >= touchSlots {
		t.slot = -1
	}
	for s := range t.sl {
		t.sl[s] = tpSlot{id: init.id[s], x: init.x[s], y: init.y[s], emX: init.x[s], emY: init.y[s]}
	}
	return t
}

// feed takes one input event. At SYN_REPORT it returns the events of the
// frames that end there (more than one when a touch changed without a lift),
// or nothing. dropped is set on SYN_DROPPED: the caller ends the pump. exit is
// set when a quick tap in the exit corner just ended.
func (t *touchTrans) feed(ev inputEvent) (out []inputEvent, dropped, exit bool) {
	t.nowMs = ev.sec*1000 + ev.usec/1000
	switch ev.typ {
	case evSyn:
		switch ev.code {
		case synDropped:
			return nil, true, false
		case synReport:
			out, exit = t.frame()
			return out, false, exit
		}
	case evAbs:
		switch ev.code {
		case absMTSlot:
			t.slot = -1
			if ev.value >= 0 && ev.value < touchSlots {
				t.slot = int(ev.value)
			}
		case absMTTrackID:
			if t.slot >= 0 {
				t.idSeen[t.slot] = true
				t.nextID[t.slot] = ev.value
			}
		case absMTPosX:
			if t.slot >= 0 {
				t.sl[t.slot].x = ev.value
			}
		case absMTPosY:
			if t.slot >= 0 {
				t.sl[t.slot].y = ev.value
			}
		}
	}
	return nil, false, false
}

// frame decides what each slot's changes mean. A tracking id that differs from
// the slot's last one is a new touch, and a change without a -1 in between is
// a lift (its own frame) then a new touch.
func (t *touchTrans) frame() ([]inputEvent, bool) {
	var out []inputEvent
	for s := range t.sl {
		sl := &t.sl[s]
		if t.idSeen[s] {
			t.idSeen[s] = false
			newID, old := t.nextID[s], sl.id
			if old >= 0 && newID != old {
				out = t.lift(s, out)
				out = t.endFrame(out)
			}
			sl.id = newID
			if newID >= 0 && newID != old {
				out = t.down(s, out)
			}
		}
		if sl.accepted && (sl.x != sl.emX || sl.y != sl.emY) {
			out = t.useSlot(out, s)
			if sl.x != sl.emX {
				out = append(out, inputEvent{typ: evAbs, code: absMTPosX, value: sl.x})
				sl.emX = sl.x
			}
			if sl.y != sl.emY {
				out = append(out, inputEvent{typ: evAbs, code: absMTPosY, value: sl.y})
				sl.emY = sl.y
			}
		}
	}
	exit := t.exitTap
	t.exitTap = false
	return t.endFrame(out), exit
}

func (t *touchTrans) useSlot(out []inputEvent, s int) []inputEvent {
	if t.outSlot != s {
		out = append(out, inputEvent{typ: evAbs, code: absMTSlot, value: int32(s)})
		t.outSlot = s
	}
	return out
}

// down classifies a new touch by where it started.
func (t *touchTrans) down(s int, out []inputEvent) []inputEvent {
	sl := &t.sl[s]
	switch {
	case t.lim.in(touchArea, sl.x, sl.y):
		sl.accepted = true
		out = t.useSlot(out, s)
		out = append(out,
			inputEvent{typ: evAbs, code: absMTTrackID, value: sl.id},
			inputEvent{typ: evAbs, code: absMTPosX, value: sl.x},
			inputEvent{typ: evAbs, code: absMTPosY, value: sl.y})
		sl.emX, sl.emY = sl.x, sl.y
	case t.lim.in(touchExitZone, sl.x, sl.y):
		sl.corner = true
		sl.downMs = t.nowMs
	}
	return out
}

// lift ends a touch. A corner touch that lifts still in the corner, quickly,
// with no forwarded finger down, is an exit tap.
func (t *touchTrans) lift(s int, out []inputEvent) []inputEvent {
	sl := &t.sl[s]
	if sl.accepted {
		sl.accepted = false
		out = t.useSlot(out, s)
		out = append(out, inputEvent{typ: evAbs, code: absMTTrackID, value: -1})
	}
	if sl.corner {
		sl.corner = false
		if t.lim.in(touchExitZone, sl.x, sl.y) && t.nowMs-sl.downMs <= touchExitMs && t.accepted() == 0 {
			t.exitTap = true
		}
	}
	return out
}

func (t *touchTrans) accepted() int {
	n := 0
	for i := range t.sl {
		if t.sl[i].accepted {
			n++
		}
	}
	return n
}

// endFrame closes one frame: the ABS_X/ABS_Y of the lowest forwarded slot, then
// BTN_TOUCH and BTN_TOOL_* from the forwarded count. Nothing to say, no frame.
func (t *touchTrans) endFrame(out []inputEvent) []inputEvent {
	// events after the last SYN belong to a frame still open
	open := len(out) > 0 && out[len(out)-1].typ != evSyn
	before := len(out)
	for s := range t.sl {
		if sl := &t.sl[s]; sl.accepted {
			if !t.absSet || t.absX != sl.x || t.absY != sl.y {
				out = append(out,
					inputEvent{typ: evAbs, code: absX, value: sl.x},
					inputEvent{typ: evAbs, code: absY, value: sl.y})
				t.absSet, t.absX, t.absY = true, sl.x, sl.y
			}
			break
		}
	}
	n := t.accepted()
	if touch := n > 0; touch != t.touching {
		out = append(out, inputEvent{typ: evKey, code: btnTouch, value: boolInt(touch)})
		t.touching = touch
	}
	if n != t.tool {
		if t.tool > 0 {
			out = append(out, inputEvent{typ: evKey, code: toolBtn[t.tool], value: 0})
		}
		if n > 0 {
			out = append(out, inputEvent{typ: evKey, code: toolBtn[n], value: 1})
		}
		t.tool = n
	}
	if !open && len(out) == before {
		return out
	}
	return append(out, inputEvent{typ: evSyn, code: synReport})
}

func boolInt(b bool) int32 {
	if b {
		return 1
	}
	return 0
}

// touchPump owns one grabbed touchscreen and the uinput touchpad it feeds.
type touchPump struct {
	src, dst *os.File
	done     chan struct{}
}

func findTouchNode() (string, error) {
	names, _ := filepath.Glob("/sys/class/input/event*/device/name")
	for _, n := range names {
		if read(n) == touchNodeName {
			return "/dev/input/" + filepath.Base(filepath.Dir(filepath.Dir(n))), nil
		}
	}
	return "", fmt.Errorf("no input node named %q", touchNodeName)
}

// startTouchPump opens the panel and /dev/uinput, creates the touchpad, then
// grabs the panel. uinput goes first: if it fails the panel is still usable.
// Closing both files ungrabs and destroys the device, so a crashed daemon
// hands the touchscreen back.
func startTouchPump() (*touchPump, error) {
	node, err := findTouchNode()
	if err != nil {
		return nil, err
	}
	src, err := os.OpenFile(node, os.O_RDWR|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	dst, err := os.OpenFile("/dev/uinput", os.O_RDWR|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if err != nil {
		src.Close()
		return nil, err
	}
	p := &touchPump{src: src, dst: dst, done: make(chan struct{})}
	lim, err := p.createDevice()
	var init touchInit
	if err == nil {
		init, err = readTouchInit(src)
	}
	if err == nil {
		err = ioctlCall(src, eviocGrab, nil, 1)
	}
	if err != nil {
		p.close()
		return nil, err
	}
	go p.run(newTouchTrans(lim, init))
	return p, nil
}

// readTouchInit reads where the panel is now: the slot, and per slot the
// position and tracking id. Those touches are not new (see touchInit).
func readTouchInit(src *os.File) (touchInit, error) {
	var ti touchInit
	var slotInfo absInfo
	if err := ioctlCall(src, eviocGAbs(absMTSlot), unsafe.Pointer(&slotInfo), 0); err != nil {
		return ti, err
	}
	ti.slot = int(slotInfo.value)
	for code, dst := range map[uint16]*[touchSlots]int32{absMTPosX: &ti.x, absMTPosY: &ti.y, absMTTrackID: &ti.id} {
		vals, err := readMTSlots(src, code)
		if err != nil {
			return ti, err
		}
		*dst = vals
	}
	return ti, nil
}

// readMTSlots is EVIOCGMTSLOTS for one axis: the code, then one value per slot.
func readMTSlots(f *os.File, code uint16) ([touchSlots]int32, error) {
	var buf [1 + touchSlots]int32
	buf[0] = int32(code)
	var vals [touchSlots]int32
	err := ioctlCall(f, 0x8018450a, unsafe.Pointer(&buf[0]), 0)
	copy(vals[:], buf[1:])
	return vals, err
}

// touchExit runs when the exit tap is seen, on its own goroutine: it ends the
// mode, which waits for this pump to end. Set in init, not at declaration,
// because the call graph reaches the variable again and Go would refuse the
// initialization cycle.
var touchExit func()

func init() {
	touchExit = func() {
		if err := touchpadCmd("off"); err != nil {
			logf("touchpad: exit tap: %v", err)
		}
		touchpadSync()
		publish()
	}
}

// createDevice sets up the uinput touchpad with the panel's axis ranges and
// returns the X and Y ranges, which the translator uses for the zones.
func (p *touchPump) createDevice() (touchLimits, error) {
	var err error
	set := func(req uintptr, ptr unsafe.Pointer, v uintptr) {
		if err == nil {
			err = ioctlCall(p.dst, req, ptr, v)
		}
	}
	set(uiSetEvBit, nil, evSyn)
	set(uiSetEvBit, nil, evKey)
	set(uiSetEvBit, nil, evAbs)
	for _, k := range append([]uint16{btnLeft, btnTouch}, toolBtn[1:]...) {
		set(uiSetKeyBit, nil, uintptr(k))
	}
	set(uiSetPropBit, nil, 0) // INPUT_PROP_POINTER
	set(uiSetPropBit, nil, 2) // INPUT_PROP_BUTTONPAD

	var lim touchLimits
	for _, code := range []uint16{absX, absY, absMTPosX, absMTPosY, absMTSlot, absMTTrackID} {
		info := absInfo{max: 65535}
		switch code {
		case absMTSlot:
			info = absInfo{max: touchSlots - 1}
		case absX, absY, absMTPosX, absMTPosY:
			var src absInfo
			if err == nil {
				err = ioctlCall(p.src, eviocGAbs(code), unsafe.Pointer(&src), 0)
			}
			info = absInfo{min: src.min, max: src.max, resolution: src.resolution}
			switch code {
			case absX:
				lim.minX, lim.maxX = src.min, src.max
			case absY:
				lim.minY, lim.maxY = src.min, src.max
			}
		}
		setup := uinputAbsSetup{code: code, info: info}
		set(uiSetAbsBit, nil, uintptr(code))
		set(uiAbsSetup, unsafe.Pointer(&setup), 0)
	}
	dev := uinputSetup{bustype: 0x18, vendor: 0x04f3, product: 0x4448}
	copy(dev.name[:], "archangel touchpad")
	set(uiDevSetup, unsafe.Pointer(&dev), 0)
	set(uiDevCreate, nil, 0)
	return lim, err
}

// ioctlCall runs one ioctl on f's descriptor, through the poller so the file
// stays non-blocking. ptr or v is the argument, by pointer or by value.
func ioctlCall(f *os.File, req uintptr, ptr unsafe.Pointer, v uintptr) error {
	rc, err := f.SyscallConn()
	if err != nil {
		return err
	}
	var errno syscall.Errno
	err = rc.Control(func(fd uintptr) {
		if ptr != nil {
			_, _, errno = syscall.Syscall(syscall.SYS_IOCTL, fd, req, uintptr(ptr))
		} else {
			_, _, errno = syscall.Syscall(syscall.SYS_IOCTL, fd, req, v)
		}
	})
	if err != nil {
		return err
	}
	if errno != 0 {
		return errno
	}
	return nil
}

func (p *touchPump) run(t *touchTrans) {
	defer close(p.done)
	defer p.close()
	buf := make([]byte, inputEventSize*64)
	exited := false // the exit tap fires once per pump
	for {
		n, err := p.src.Read(buf)
		if err != nil {
			return // stop() closed the panel, or the device went away
		}
		for i := 0; i+inputEventSize <= n; i += inputEventSize {
			frame, dropped, exit := t.feed(decodeEvent(buf[i:]))
			if dropped {
				// Resyncing a touch stream by hand is not worth it: a dropped
				// event is rare, and a fresh pump starts from the current state.
				logf("touchpad: SYN_DROPPED, restarting the pump")
				return
			}
			if exit && !exited {
				exited = true
				go touchExit()
			}
			if len(frame) == 0 {
				continue
			}
			var out []byte
			for _, ev := range frame {
				out = appendEvent(out, ev)
			}
			if _, err := p.dst.Write(out); err != nil {
				logf("touchpad: write: %v", err)
				return
			}
		}
	}
}

// finished reports whether the pump has ended on its own (device error or
// SYN_DROPPED), as opposed to running.
func (p *touchPump) finished() bool {
	select {
	case <-p.done:
		return true
	default:
		return false
	}
}

// stop closes the panel, which unblocks the read, and waits for the pump to
// close the uinput device too.
func (p *touchPump) stop() {
	p.src.Close()
	<-p.done
}

func (p *touchPump) close() {
	ioctlCall(p.dst, uiDevDestroy, nil, 0)
	p.dst.Close()
	p.src.Close()
}

// The pump is owned by the daemon. touchpadSync runs from the watch tick and
// from the extbright publish request, so both go through one mutex.
var (
	tpMu      sync.Mutex
	tpCur     *touchPump
	tpErrLast string
)

// touchpadSync makes the pump match the mode: running while the flag file
// exists, stopped when it does not. A pump that ended by itself is started
// again on the next call; a start failure is logged once per message.
func touchpadSync() {
	tpMu.Lock()
	defer tpMu.Unlock()
	if tpCur != nil && tpCur.finished() {
		tpCur.stop()
		tpCur = nil
		logf("touchpad: input ended, will restart")
	}
	if !touchpadOn() {
		if tpCur != nil {
			tpCur.stop()
			tpCur = nil
			logf("touchpad: stopped")
		}
		return
	}
	if tpCur != nil {
		return
	}
	p, err := startTouchPump()
	if err != nil {
		if msg := err.Error(); msg != tpErrLast {
			tpErrLast = msg
			logf("touchpad: start: %v", err)
		}
		return
	}
	tpErrLast = ""
	tpCur = p
	logf("touchpad: started")
}

// ---- the mode: flag file, CLI ----

// touchpadAt reports whether the flag file exists under a runtime dir. monRules
// passes its env's dir, so the tests can fake it.
func touchpadAt(run string) bool {
	_, err := os.Stat(filepath.Join(run, "archangel", "touchpad"))
	return err == nil
}

func touchpadOn() bool { return touchpadAt(realMonEnv().run) }

// touchpadClear leaves the mode. While the panel is still lit, so before the
// caller re-applies the rules: Hyprland remembers the workspace a panel had.
func touchpadClear() {
	if !touchpadOn() {
		return
	}
	os.Remove(filepath.Join(realMonEnv().run, "archangel", "touchpad"))
	if p := cfg().Mon.Panels; len(p) == 2 {
		unparkBottom(p[0], p[1])
	}
}

// unparkBottom puts an ordinary empty workspace back on the bottom panel.
func unparkBottom(top, bottom string) {
	wss, err := touchWorkspaces()
	if err != nil {
		logf("touchpad: %v", err)
		return
	}
	for _, ws := range wss {
		if ws.Name != "touchpad" || ws.Monitor != bottom {
			continue
		}
		prev := touchFocused()
		if prev == "" {
			prev = top
		}
		touchDo(fmt.Sprintf(`hl.dsp.focus({ monitor = %q })`, bottom))
		touchDo(`hl.dsp.focus({ workspace = "empty" })`)
		touchDo(fmt.Sprintf(`hl.dsp.focus({ monitor = %q })`, prev))
	}
}

// Seams for the tests: the Hyprland side of touchpadEnable and parkBottom.
var (
	touchFocused    = focusedMonitor
	touchLive       = func() ([]hyprMon, error) { return liveMonitors(false) }
	touchWorkspaces = hyprWorkspaces
	touchDispatch   = hyprDispatch
)

// touchpadCmd is `archangel mon touchpad on|off|toggle|status`.
func touchpadCmd(action string) error {
	if action == "status" {
		fmt.Println(onOff(touchpadOn()))
		return nil
	}
	want := action
	if action == "toggle" {
		want = onOff(!touchpadOn())
	}
	switch want {
	case "on":
		return touchpadEnable()
	case "off":
		touchpadClear()
		logf("manual: mon touchpad off")
		return applyMonitors()
	}
	return fmt.Errorf("mon touchpad: want on|off|toggle|status, got %q", action)
}

func touchpadEnable() error {
	c := cfg()
	if len(c.Mon.Panels) != 2 {
		return fmt.Errorf("mon touchpad: this host has no two panels (mon.panels in its config)")
	}
	if docked() {
		return fmt.Errorf("mon touchpad: the keyboard is on the screen")
	}
	prev := touchFocused() // before the apply moves focus anywhere
	if err := runtimeWrite("touchpad", "on\n"); err != nil {
		return err
	}
	if err := applyMonitors(); err != nil {
		touchpadClear()
		return err
	}
	logf("manual: mon touchpad on")
	parkBottom(c.Mon.Panels[0], c.Mon.Panels[1], prev)
	return nil
}

// parkBottom readies the panel for use as a touchpad. Hyprland gives a newly
// enabled output an ordinary workspace, so number keys would land on a black
// screen: move the bottom's occupied workspaces to the top panel, then put focus
// back where it was. Failures are logged; the mode itself is already on.
func parkBottom(top, bottom, prev string) {
	deadline := time.Now().Add(3 * time.Second)
	for !touchLit(bottom) {
		if time.Now().After(deadline) {
			logf("touchpad: %s did not come up, not parked", bottom)
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	if wss, err := touchWorkspaces(); err != nil {
		logf("touchpad: workspaces: %v", err)
	} else {
		for _, ws := range wss {
			if ws.Monitor == bottom && ws.Windows > 0 && ws.ID > 0 {
				touchDo(fmt.Sprintf(`hl.dsp.workspace.move({ workspace = %d, monitor = %q })`, ws.ID, top))
			}
		}
	}
	if prev == "" || prev == bottom {
		prev = top
	}
	touchDo(fmt.Sprintf(`hl.dsp.focus({ monitor = %q })`, bottom))
	touchDo(`hl.dsp.focus({ workspace = "name:touchpad" })`)
	touchDo(fmt.Sprintf(`hl.dsp.focus({ monitor = %q })`, prev))
}

func touchDo(lua string) {
	if err := touchDispatch(lua); err != nil {
		logf("touchpad: %v", err)
	}
}

func touchLit(name string) bool {
	mons, err := touchLive()
	if err != nil {
		return false
	}
	for _, m := range mons {
		if m.Name == name {
			return true
		}
	}
	return false
}

type hyprWs struct {
	ID      int    `json:"id"`
	Name    string `json:"name"`
	Monitor string `json:"monitor"`
	Windows int    `json:"windows"`
}

func hyprWorkspaces() ([]hyprWs, error) {
	out, err := exec.Command("hyprctl", "workspaces", "-j").Output()
	if err != nil {
		return nil, fmt.Errorf("hyprctl workspaces: %w", err)
	}
	var wss []hyprWs
	if err := json.Unmarshal(out, &wss); err != nil {
		return nil, fmt.Errorf("hyprctl workspaces: %w", err)
	}
	return wss, nil
}

// hyprDispatch sends one Lua dispatcher call, as dpmsDispatch does: hyprctl
// exits 0 on a call Hyprland refused, and the text says so.
func hyprDispatch(lua string) error {
	out, err := exec.Command("hyprctl", "dispatch", lua).CombinedOutput()
	if err != nil || strings.HasPrefix(string(out), "error") {
		return fmt.Errorf("hyprctl dispatch %s: %v %s", lua, err, strings.TrimSpace(string(out)))
	}
	return nil
}
