package main

// External-monitor brightness over DDC/CI (ddcutil, VCP feature 0x10).
//
// The internal panels are sysfs writes — instant, no coordination. External
// monitors are not: a ddcutil write is 100-300ms and two writes racing on the
// same i2c bus fail with a busy/retry error. The brightness keys auto-repeat
// (binds.lua: repeating = true) and the slider commits every 50ms while
// dragging, so a naive "write per event" both lags and corrupts.
//
// The fix is a single owner. `archangel watch` already runs one-per-session, so the
// daemon carries a goroutine that owns every external: requests arrive on a
// unix socket, land in a desired-value map, and one worker applies the latest
// value per monitor, draining anything that queued during a slow write. That
// makes it last-value-wins by construction — no cross-process flock protocol,
// no lost final value. The CLI (`archangel mon bright ...`) is a thin client that
// fires an intent at the socket and returns immediately; if no daemon is
// listening it writes ddcutil directly as a best-effort fallback.
//
// Externals are addressed by DRM connector name (DP-1, HDMI-A-1) — the same
// vocabulary Hyprland and the saved layouts use. ddcutil itself selects by
// --bus, and buses only shuffle across replug/reboot, so the connector->bus
// map is cached from one `ddcutil detect` and refreshed on demand.

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// extMon is one DDC-capable external monitor.
type extMon struct {
	conn string // DRM connector, "card1-" stripped: DP-1, HDMI-A-1
	bus  int    // /dev/i2c-N
	pct  int    // current brightness (VCP 0x10), -1 if not read
}

const vcpBrightness = "10"

func extSocketPath() (string, error) {
	dir, err := sessionDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "archangel-bright.sock"), nil
}

// extCachePath is the connector list the CLI reads to know which externals
// exist without paying for a detect (seconds) on every keypress. The daemon
// writes it; it lives in the session dir so it dies with the session.
func extCachePath() (string, error) {
	dir, err := sessionDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "archangel-externals"), nil
}

// ---- detection ----

// ddcDetect parses `ddcutil detect` into the DDC-capable externals. Invalid
// displays (the internal panels report "does not support DDC/CI") and the
// "Invalid display" blocks are skipped: only a "Display N" block with both an
// I2C bus and a DRM connector counts. The laptop panels enumerate here too and
// must not — they are driven through sysfs.
// ddc runs ddcutil with a deadline. A monitor in standby or a wedged i2c bus
// can hang it for good, and the one worker that owns every DDC call would hang
// with it: no brightness, no inputs, until the daemon is restarted.
func ddc(timeout time.Duration, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "ddcutil", args...)
	cmd.WaitDelay = time.Second
	return cmd.Output()
}

const (
	ddcDetectMax = 20 * time.Second // probes every i2c bus
	ddcCallMax   = 5 * time.Second
)

func ddcDetect() ([]extMon, error) {
	out, err := ddc(ddcDetectMax, "detect")
	if err != nil {
		return nil, fmt.Errorf("ddcutil detect: %w", err)
	}
	var mons []extMon
	var cur extMon
	valid := false
	flush := func() {
		if valid && cur.bus >= 0 && cur.conn != "" {
			mons = append(mons, cur)
		}
	}
	for _, line := range strings.Split(string(out), "\n") {
		t := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(t, "Display "):
			flush()
			cur = extMon{bus: -1, pct: -1}
			valid = true
		case strings.HasPrefix(t, "Invalid display"):
			flush()
			cur = extMon{bus: -1, pct: -1}
			valid = false // an internal panel or a non-DDC monitor
		case strings.HasPrefix(t, "I2C bus:"):
			// "I2C bus:  /dev/i2c-15"
			if i := strings.LastIndex(t, "i2c-"); i >= 0 {
				cur.bus, _ = strconv.Atoi(t[i+4:])
			}
		case strings.HasPrefix(t, "DRM_connector:"):
			// "DRM_connector:  card1-DP-1"
			f := strings.Fields(t)
			cur.conn = stripCard(f[len(f)-1])
		}
	}
	flush()
	return mons, nil
}

// stripCard turns "card1-DP-1" into "DP-1"; leaves anything else untouched.
func stripCard(s string) string {
	if i := strings.Index(s, "-"); i >= 0 && strings.HasPrefix(s, "card") {
		return s[i+1:]
	}
	return s
}

// readVCP reads a monitor's current brightness percent off its bus. Only ever
// called at detect time (daemon start, popout open), never per keypress.
func readVCP(bus int) int {
	out, err := ddc(ddcCallMax, "--bus", strconv.Itoa(bus), "getvcp", vcpBrightness)
	if err != nil {
		return -1
	}
	// "VCP code 0x10 (Brightness): current value = 97, max value = 100"
	s := string(out)
	i := strings.Index(s, "current value =")
	if i < 0 {
		return -1
	}
	f := strings.Fields(s[i+len("current value ="):])
	if len(f) == 0 {
		return -1
	}
	v, err := strconv.Atoi(strings.TrimRight(f[0], ","))
	if err != nil {
		return -1
	}
	return v
}

// ddcSet writes brightness to one monitor. --skip-ddc-checks drops ddcutil's
// "does this display speak DDC" probe on every call: the bus came from a
// detect that already proved it, and the probe was half of each write
// (measured on deathstar: 290ms -> 150ms). --noverify: no read-back either.
func ddcSet(bus, pct int) error {
	_, err := ddc(ddcCallMax, "--bus", strconv.Itoa(bus), "--skip-ddc-checks",
		"setvcp", "--noverify", vcpBrightness, strconv.Itoa(pct))
	return err
}

// ---- daemon (runs inside `archangel watch`) ----

type extServer struct {
	mu   sync.Mutex
	bus  map[string]int // connector -> i2c bus
	set  map[string]int // connector -> last percent we applied
	reqs chan extReq
	// bumped per completed refresh, published as "refreshed N": the shell may
	// rebuild its open slider rows on a fresh read, never on its own writes
	refreshes int

	kvm     kvmState   // inputs, see kvm.go (guarded by mu)
	fmu     sync.Mutex // serialises followUp
	blanked bool       // this machine blanked its screens because every one is away (fmu)
	// when every screen was first seen away, zero when not (fmu); see blankAfter
	awaySince time.Time
	inline    bool // tests: run followUp on the worker instead of its own goroutine
}

// extReq is one intent. abs >= 0 is an absolute percent; abs < 0 means step by
// `step` (+1/-1) from the monitor's current value. refresh re-detects every
// external and re-reads its brightness — queued like a write, so a detect never
// shares the i2c bus with one.
type extReq struct {
	conn    string
	abs     int
	step    int
	refresh bool
	osd     bool   // a key press: ping the OSD with the applied value
	host    string // an input switch: show this host on conn (kvm.go)
	poll    bool   // read every configured monitor's input now
	// a person asked (`mon input status|toggle`): poll even while the screens
	// idle, and close this when the read has landed
	now chan struct{}
}

// extSrv is the daemon's server, nil outside `archangel watch` (and until extServe
// has built it). The watch loop queues a refresh on it when a connector comes
// or goes; publish reads the applied values off it.
var extSrv atomic.Pointer[extServer]

func newExtServer() *extServer {
	return &extServer{
		bus:  map[string]int{},
		set:  map[string]int{},
		reqs: make(chan extReq, 64),
	}
}

// refresh re-detects, re-reads every external's brightness and rewrites the
// connector cache. Only ever runs on the worker goroutine. Rebuilt from
// scratch: an unplugged monitor drops out, and a value changed with the
// monitor's own buttons replaces the stale one the next key press would
// otherwise step from.
func (s *extServer) refresh() {
	mons, err := ddcDetect()
	if err != nil {
		logf("extbright: detect: %v", err)
		return
	}
	bus, set := map[string]int{}, map[string]int{}
	for _, m := range mons {
		bus[m.conn] = m.bus
		set[m.conn] = readVCP(m.bus)
	}
	s.mu.Lock()
	s.bus, s.set = bus, set
	s.refreshes++
	s.mu.Unlock()
	s.writeCache(mons)
}

// values is connector -> applied percent for the monitors present right now,
// plus the refresh count those values belong to.
func (s *extServer) values() (map[string]int, int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[string]int, len(s.set))
	for conn, pct := range s.set {
		if _, ok := s.bus[conn]; ok && pct >= 0 {
			out[conn] = pct
		}
	}
	return out, s.refreshes
}

func (s *extServer) writeCache(mons []extMon) {
	path, err := extCachePath()
	if err != nil {
		return
	}
	var b strings.Builder
	for _, m := range mons {
		fmt.Fprintln(&b, m.conn)
	}
	os.WriteFile(path, []byte(b.String()), 0644)
}

func (s *extServer) busFor(conn string) (int, bool) {
	s.mu.Lock()
	bus, ok := s.bus[conn]
	s.mu.Unlock()
	if !ok {
		s.refresh()
		s.mu.Lock()
		bus, ok = s.bus[conn]
		s.mu.Unlock()
	}
	return bus, ok
}

// worker owns every external write. Requests fold into `desired`; after each
// slow write it drains whatever queued so only the latest value per monitor is
// applied. Each batch writes its monitors concurrently, one goroutine per bus
// (see below), and the next batch starts only when all of them have landed.
func (s *extServer) worker() {
	desired := map[string]int{}
	refresh := false
	poll := false
	var nows []chan struct{} // callers waiting on a fresh read of the inputs
	wantIn := map[string]string{}
	osd := map[string]bool{}
	absorb := func(r extReq) {
		if r.refresh {
			refresh = true
			return
		}
		if r.now != nil {
			nows = append(nows, r.now)
			poll = true
			return
		}
		if r.poll {
			poll = true
			return
		}
		if r.host != "" {
			wantIn[r.conn] = r.host // last one wins, like a brightness value
			return
		}
		if r.osd {
			osd[r.conn] = true
		}
		if r.abs >= 0 {
			desired[r.conn] = clampPct(r.abs)
			return
		}
		cur, ok := desired[r.conn]
		if !ok {
			s.mu.Lock()
			if cur, ok = s.set[r.conn]; !ok {
				cur = -1 // a monitor the daemon has not read yet: not "0%"
			}
			s.mu.Unlock()
		}
		if cur < 0 {
			refresh = true // value unknown (failed read): re-read, do not step from -1
			return
		}
		desired[r.conn] = clampPct(cfg().Mon.Brightness.Next(cur, r.step > 0))
	}
	for r := range s.reqs {
		absorb(r)
		// drain the burst that piled up behind a slow write
		for drained := false; !drained; {
			select {
			case r2 := <-s.reqs:
				absorb(r2)
			default:
				drained = true
			}
		}
		if refresh {
			s.refresh()
			refresh = false
			poll = true // the bus map may have changed: read the inputs again
		}
		// One write per monitor, all at once: each is 150-300ms and they sit on
		// different i2c buses, so in series two locked monitors moved visibly
		// apart and the slider trailed by the sum.
		var wg sync.WaitGroup
		for conn, pct := range desired {
			s.mu.Lock()
			same := s.set[conn] == pct
			s.mu.Unlock()
			if same {
				if osd[conn] {
					osdBrightness(pct) // key pressed at a limit: still show it
				}
				continue
			}
			bus, ok := s.busFor(conn)
			if !ok {
				logf("extbright: no bus for %s", conn)
				continue
			}
			wg.Add(1)
			go func(conn string, bus, pct int, ping bool) {
				defer wg.Done()
				if err := ddcSet(bus, pct); err != nil {
					logf("extbright: set %s=%d: %v", conn, pct, err)
					return
				}
				s.mu.Lock()
				s.set[conn] = pct
				s.mu.Unlock()
				if ping {
					osdBrightness(pct)
				}
			}(conn, bus, pct, osd[conn])
		}
		wg.Wait()
		clear(desired)
		clear(osd)
		// Inputs come after the brightness batch has landed, on the same
		// goroutine: an input write never shares an i2c bus with a brightness one.
		if len(wantIn) > 0 || poll {
			e := realMonEnv()
			if len(wantIn) > 0 {
				s.writeInputs(e, wantIn)
				clear(wantIn)
			}
			if poll {
				s.pollInputs(e, len(nows) > 0)
				poll = false
				for _, c := range nows {
					close(c)
				}
				nows = nil
			}
			if s.inline {
				s.followUp(e)
			} else {
				go s.followUp(e)
			}
		}
		publish()
	}
}

// extServe accepts one-line requests on the session socket:
//
//	set <connector> <pct>
//	step <connector> up|down
//	refresh            re-detect and re-read every external (panel open)
//	dpms on|off        screen power (dpms.go); the client waits for it
//	publish            rewrite the state file now (a CLI just changed something)
//	input <connector> <host>   show that host's input on that monitor (kvm.go)
//	inputnow           read every configured monitor's input now, then answer
//	                   "<connector> <host|?>" lines and close
//
// Fire-and-forget: the client writes a line and closes. Errors are logged, not
// returned — the client has already moved on.
func extServe() {
	s := newExtServer()
	extSrv.Store(s)
	go s.worker()
	s.reqs <- extReq{refresh: true}
	if len(cfg().Mon.Inputs) > 0 {
		go func() {
			for range time.Tick(inputPollEvery) {
				select {
				case s.reqs <- extReq{poll: true}:
				default: // the queue is full: the next tick asks again
				}
			}
		}()
	}

	path, err := extSocketPath()
	if err != nil {
		logf("extbright: no socket: %v", err)
		return
	}
	os.Remove(path) // a stale socket from a crashed daemon blocks Listen
	ln, err := net.Listen("unix", path)
	if err != nil {
		logf("extbright: listen: %v", err)
		return
	}
	for {
		c, err := ln.Accept()
		if err != nil {
			logf("extbright: accept: %v", err)
			return
		}
		go s.handle(c)
	}
}

func (s *extServer) handle(c net.Conn) {
	defer c.Close()
	sc := bufio.NewScanner(c)
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) == 2 && f[0] == "dpms" {
			// the one request that is not fire-and-forget: the client waits for
			// the close, so hypridle's before_sleep_cmd does not return (and let
			// the machine sleep) before the screens are off
			if err := dpmsDo(realMonEnv(), f[1]); err != nil {
				logf("dpms: %v", err)
			}
			return
		}
		if len(f) == 1 {
			switch f[0] {
			case "inputnow":
				now := make(chan struct{})
				s.reqs <- extReq{now: now}
				select {
				case <-now:
				case <-time.After(8 * time.Second): // a wedged bus: answer with what we have
				}
				src := s.inputSources()
				conns := make([]string, 0, len(src))
				for k := range src {
					conns = append(conns, k)
				}
				sort.Strings(conns)
				for _, k := range conns {
					fmt.Fprintf(c, "%s %s\n", k, src[k])
				}
				return
			case "refresh":
				s.reqs <- extReq{refresh: true}
			case "publish":
				kTouch() // a CLI just changed screens (screen, layout): let it land
				touchpadSync()
				publish()
			}
			continue
		}
		if len(f) < 3 {
			continue
		}
		switch f[0] {
		case "input":
			if len(f) == 3 {
				s.reqs <- extReq{conn: f[1], host: f[2]}
			}
		case "set":
			if pct, err := strconv.Atoi(f[2]); err == nil {
				s.reqs <- extReq{conn: f[1], abs: pct}
			}
		case "step":
			dir := 0
			switch f[2] {
			case "up":
				dir = 1
			case "down":
				dir = -1
			}
			if dir != 0 {
				s.reqs <- extReq{conn: f[1], abs: -1, step: dir, osd: true}
			}
		}
	}
}

// ---- client (the `archangel mon bright` CLI) ----

// extSend delivers one line to the daemon. Returns an error if no daemon is
// listening, so the caller can fall back to a direct (uncoalesced) write.
func extSend(line string) error {
	path, err := extSocketPath()
	if err != nil {
		return err
	}
	c, err := net.Dial("unix", path)
	if err != nil {
		return err
	}
	defer c.Close()
	_, err = fmt.Fprintln(c, line)
	return err
}

// extAsk is extSend for a request that must finish before the caller goes on:
// it waits for the daemon to close the connection. daemon is false when nobody
// is listening (the caller then does the work itself); err is then nil.
func extAsk(line string) (daemon bool, err error) {
	path, err := extSocketPath()
	if err != nil {
		return false, nil
	}
	c, err := net.Dial("unix", path)
	if err != nil {
		return false, nil
	}
	defer c.Close()
	if _, err := fmt.Fprintln(c, line); err != nil {
		return true, err
	}
	// a settle is 15s at most; past that the daemon is stuck, not slow
	c.SetReadDeadline(time.Now().Add(60 * time.Second))
	if _, err := io.Copy(io.Discard, c); err != nil {
		return true, fmt.Errorf("daemon did not finish %q: %v", line, err)
	}
	return true, nil
}

// extQuery is extAsk for a request the daemon answers with text.
func extQuery(line string) (string, bool) {
	path, err := extSocketPath()
	if err != nil {
		return "", false
	}
	c, err := net.Dial("unix", path)
	if err != nil {
		return "", false
	}
	defer c.Close()
	if _, err := fmt.Fprintln(c, line); err != nil {
		return "", false
	}
	c.SetReadDeadline(time.Now().Add(10 * time.Second))
	b, err := io.ReadAll(c)
	return string(b), err == nil
}

// extSetPct pushes an absolute percent to one external, via the daemon when it
// is up and directly otherwise. The direct path is best-effort and unthrottled:
// it only runs with no `archangel watch`, where nothing is repeating fast anyway.
func extSetPct(conn string, pct int) {
	if extSend(fmt.Sprintf("set %s %d", conn, clampPct(pct))) == nil {
		return
	}
	extWriteDirect(conn, clampPct(pct))
}

func extStep(conn string, up bool) {
	dir := "down"
	if up {
		dir = "up"
	}
	if extSend(fmt.Sprintf("step %s %s", conn, dir)) == nil {
		return
	}
	// no daemon: read-modify-write directly
	for _, m := range extListLive() {
		if m.conn == conn {
			if m.pct < 0 {
				return // failed read: stepping from -1 would land on 1%
			}
			pct := clampPct(cfg().Mon.Brightness.Next(m.pct, up))
			extWriteDirect(conn, pct)
			osdBrightness(pct)
			return
		}
	}
}

func extWriteDirect(conn string, pct int) {
	for _, m := range extListLive() {
		if m.conn == conn {
			ddcSet(m.bus, pct)
			return
		}
	}
}

// extConnectors returns the external connector names, from the daemon's cache
// file (instant) or a live detect if the daemon has not written one. An empty
// file is an answer (no externals), not a missing one: falling through on it
// ran a seconds-long detect on every keypress and every 1s publish.
func extConnectors() []string {
	if path, err := extCachePath(); err == nil {
		if b, err := os.ReadFile(path); err == nil {
			var out []string
			for _, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
				if l = strings.TrimSpace(l); l != "" {
					out = append(out, l)
				}
			}
			return out
		}
	}
	var out []string
	for _, m := range extListLive() {
		out = append(out, m.conn)
	}
	return out
}

// extListLive is a full detect + current-brightness read. Slow (~1-2s); only
// the `ext` subcommand (popout open) and the no-daemon fallbacks call it.
func extListLive() []extMon {
	mons, err := ddcDetect()
	if err != nil {
		return nil
	}
	for i := range mons {
		mons[i].pct = readVCP(mons[i].bus)
	}
	return mons
}

func clampPct(p int) int { return min(max(p, 1), 100) }
