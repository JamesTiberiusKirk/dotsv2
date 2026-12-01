package main

// KVM: the monitors are cabled to several machines at once, and each machine
// tells the monitors which one to show (DDC/CI, VCP feature 0x60).
//
// This file is the config types, the pure decisions (target resolution, the
// blank state machine, the state-file lines), the ddcutil calls, the
// daemon's 5s poll and the `mon input` commands. The i2c traffic
// itself goes through the one worker in extbright.go, so an input switch never
// shares a bus with a brightness write.

import (
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"gopkg.in/yaml.v3"
)

const vcpInput = "60"

// inputPollEvery is how often the daemon reads every configured monitor's input.
var inputPollEvery = 5 * time.Second

// a read that fails this many polls in a row stops counting as "still where we
// last saw it" (see tracked)
const inputFailsMax = 3

// ---- config ----

// MCCS names for VCP 0x60. A raw 0x.. value is accepted too.
var inputNames = map[string]int{
	"VGA-1": 0x01, "VGA-2": 0x02, "DVI-1": 0x03, "DVI-2": 0x04,
	"DisplayPort-1": 0x0f, "DisplayPort-2": 0x10, "HDMI-1": 0x11, "HDMI-2": 0x12,
}

func parseInputName(s string) (int, error) {
	if v, ok := inputNames[s]; ok {
		return v, nil
	}
	if h, ok := strings.CutPrefix(s, "0x"); ok {
		if v, err := strconv.ParseUint(h, 16, 8); err == nil && v > 0 {
			return int(v), nil
		}
	}
	return 0, fmt.Errorf("unknown input %q (want DisplayPort-1, DisplayPort-2, HDMI-1, HDMI-2, DVI-1, DVI-2, VGA-1, VGA-2 or a raw 0x.. value)", s)
}

// inputSrc is one machine's input on one monitor.
type inputSrc struct {
	Host string
	Val  int
}

// CfgMonInputs is one monitor (by identity) and the hosts it can show, in
// config order.
type CfgMonInputs struct {
	ID    string
	Hosts []inputSrc
}

// CfgInputs is mon.inputs. A Go map would lose the order the file lists
// monitors and hosts in, and `next` and the `inputs` state line depend on it,
// so UnmarshalYAML walks the yaml.Node pairs into slices instead.
type CfgInputs []CfgMonInputs

func (c *CfgInputs) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind != yaml.MappingNode {
		return fmt.Errorf("line %d: mon.inputs must map monitor identities to hosts", n.Line)
	}
	var out CfgInputs
	for i := 0; i+1 < len(n.Content); i += 2 {
		k, v := n.Content[i], n.Content[i+1]
		if v.Kind != yaml.MappingNode {
			return fmt.Errorf("line %d: mon.inputs.%s must map hosts to inputs", v.Line, k.Value)
		}
		m := CfgMonInputs{ID: k.Value}
		for j := 0; j+1 < len(v.Content); j += 2 {
			hk, hv := v.Content[j], v.Content[j+1]
			if hv.Kind != yaml.ScalarNode {
				return fmt.Errorf("line %d: mon.inputs.%s.%s must be an input name", hv.Line, k.Value, hk.Value)
			}
			val, err := parseInputName(hv.Value)
			if err != nil {
				return fmt.Errorf("line %d: mon.inputs.%s.%s: %v", hv.Line, k.Value, hk.Value, err)
			}
			m.Hosts = append(m.Hosts, inputSrc{hk.Value, val})
		}
		out = append(out, m)
	}
	*c = out
	return nil
}

func (c CfgInputs) forID(id string) *CfgMonInputs {
	for i := range c {
		if c[i].ID == id {
			return &c[i]
		}
	}
	return nil
}

// hostVal is the VCP value that makes monitor id show host.
func (c CfgInputs) hostVal(id, host string) (int, bool) {
	if m := c.forID(id); m != nil {
		for _, h := range m.Hosts {
			if h.Host == host {
				return h.Val, true
			}
		}
	}
	return 0, false
}

// valHost is the host a monitor shows when it reports val.
func (c CfgInputs) valHost(id string, val int) (string, bool) {
	if m := c.forID(id); m != nil {
		for _, h := range m.Hosts {
			if h.Val == val {
				return h.Host, true
			}
		}
	}
	return "", false
}

// hosts is every host named anywhere, first-seen order.
func (c CfgInputs) hosts() []string {
	var out []string
	seen := map[string]bool{}
	for _, m := range c {
		for _, h := range m.Hosts {
			if !seen[h.Host] {
				seen[h.Host] = true
				out = append(out, h.Host)
			}
		}
	}
	return out
}

// ---- monitors and targets ----

// inMon is a connected monitor that has a mon.inputs entry.
type inMon struct{ conn, id string }

func inputMons(e monEnv) []inMon {
	var out []inMon
	for _, o := range monOutputs(e) {
		if !strings.HasPrefix(o.conn, "eDP") && e.conf().Mon.Inputs.forID(o.id) != nil {
			out = append(out, inMon{o.conn, o.id})
		}
	}
	return out
}

// inPair is one switch to make.
type inPair struct {
	conn, id, host string
	val            int
}

// resolveInputTargets turns "<connector|all> <host>" into the switches to make.
// A monitor with no entry for host is skipped with a note, not an error. A host
// no monitor knows, or a connector that is not a connected configured monitor,
// is an error.
func resolveInputTargets(c *Config, mons []inMon, target, host string) (pairs []inPair, notes []string, err error) {
	known := c.Mon.Inputs.hosts()
	if !contains(known, host) {
		return nil, nil, fmt.Errorf("mon input: unknown host %q (configured: %s)", host, strings.Join(known, ", "))
	}
	sel := mons
	if target != "all" {
		sel = nil
		for _, m := range mons {
			if m.conn == target {
				sel = []inMon{m}
			}
		}
		if sel == nil {
			return nil, nil, fmt.Errorf("mon input: %s is not a connected monitor with inputs configured", target)
		}
	}
	for _, m := range sel {
		v, ok := c.Mon.Inputs.hostVal(m.id, host)
		if !ok {
			notes = append(notes, fmt.Sprintf("%s (%s): no input configured for %s, skipped", m.conn, m.id, host))
			continue
		}
		pairs = append(pairs, inPair{m.conn, m.id, host, v})
	}
	return pairs, notes, nil
}

func contains(s []string, v string) bool {
	for _, x := range s {
		if x == v {
			return true
		}
	}
	return false
}

// nextHost is the host after this one, wrapping, in the order of the first
// configured monitor that lists this host. A host that no monitor lists gets
// the first host of the first monitor. "" when nothing is configured.
func nextHost(c *Config, this string) string {
	for _, m := range c.Mon.Inputs {
		for i, h := range m.Hosts {
			if h.Host == this {
				return m.Hosts[(i+1)%len(m.Hosts)].Host
			}
		}
	}
	if len(c.Mon.Inputs) > 0 && len(c.Mon.Inputs[0].Hosts) > 0 {
		return c.Mon.Inputs[0].Hosts[0].Host
	}
	return ""
}

// ---- ddcutil ----

// parseInputVCP reads the sl byte out of a getvcp 60 answer:
//
//	VCP code 0x60 (Input Source                  ): DisplayPort-1 (sl=0x0f)
func parseInputVCP(out string) (int, bool) {
	_, rest, ok := strings.Cut(out, "sl=0x")
	if !ok {
		return 0, false
	}
	n := 0
	for n < len(rest) && strings.IndexByte("0123456789abcdefABCDEF", rest[n]) >= 0 {
		n++
	}
	v, err := strconv.ParseUint(rest[:n], 16, 8)
	if err != nil {
		return 0, false
	}
	return int(v), true
}

func ddcInputGet(bus int) (int, bool) {
	out, err := ddc(ddcCallMax, "--bus", strconv.Itoa(bus), "getvcp", vcpInput)
	if err != nil {
		return 0, false
	}
	return parseInputVCP(string(out))
}

// ddcInputSet is the one place an input is written: the same flags as ddcSet.
func ddcInputSet(bus, val int) error {
	_, err := ddc(ddcCallMax, "--bus", strconv.Itoa(bus), "--skip-ddc-checks",
		"setvcp", "--noverify", vcpInput, fmt.Sprintf("0x%02x", val))
	return err
}

// ---- the blank state machine ----

type blankAct int

const (
	blankNothing blankAct = iota
	blankOff
	blankOn
)

// blankAfter is how long every screen must have been away before this machine
// blanks. A switch is written blind (--noverify): when the other machine is
// asleep the monitor finds no signal there and comes back by itself within a
// few seconds, and blanking at once would leave it with no picture anywhere.
var blankAfter = 8 * time.Second

// blankDecide is pure. blanked is whether this machine blanked its screens for
// this reason last time; src is connector -> the host that monitor shows, for
// the monitors that have mon.inputs ("?" or "" = could not tell); wanted is the
// connectors this machine wants lit.
//
//   - blank (off) when every wanted screen is KNOWN to show another host;
//   - un-blank (on) when at least one wanted screen is KNOWN to be ours. A
//     wanted connector with no entry in src (an internal panel, a monitor with
//     no mon.inputs) is always ours, so a laptop with its own panel never blanks;
//   - a screen that cannot be read decides nothing either way: a monitor in
//     standby reads flaky, and waking this machine on that would light the
//     screens of an unattended machine (and flap, since lit screens read fine).
//
// It fires only on a change of state: off on entering it, on on leaving.
func blankDecide(blanked bool, src map[string]string, this string, wanted []string) (bool, blankAct) {
	ours, away := 0, 0
	for _, c := range wanted {
		h, kvm := src[c]
		switch {
		case !kvm || h == this:
			ours++
		case isAwayHost(h, this):
			away++
		}
	}
	switch {
	case !blanked && len(wanted) > 0 && away == len(wanted):
		return true, blankOff
	case blanked && ours > 0:
		return false, blankOn
	}
	return blanked, blankNothing
}

func isAwayHost(h, this string) bool { return h != "" && h != "?" && h != this }

// ---- the state-file lines ----

// inputLines are the KVM lines of the state file (see plan-kvm.md, contract).
func inputLines(c *Config, host string, outs []monOutput, src map[string]string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "host %s\n", host)
	labels := make([]string, 0, len(c.Mon.InputLabels))
	for h := range c.Mon.InputLabels {
		labels = append(labels, h)
	}
	sort.Strings(labels)
	for _, h := range labels {
		fmt.Fprintf(&b, "inputlabel %s %s\n", h, c.Mon.InputLabels[h])
	}
	outs = append([]monOutput(nil), outs...)
	sort.Slice(outs, func(i, j int) bool { return outs[i].conn < outs[j].conn })
	for _, o := range outs {
		m := c.Mon.Inputs.forID(o.id)
		if m == nil || strings.HasPrefix(o.conn, "eDP") {
			continue
		}
		hs := make([]string, len(m.Hosts))
		for i, h := range m.Hosts {
			hs[i] = h.Host
		}
		cur := src[o.conn]
		if cur == "" {
			cur = "?"
		}
		fmt.Fprintf(&b, "inputs %s %s\ninput %s %s\n", o.conn, strings.Join(hs, ","), o.conn, cur)
	}
	return b.String()
}

// ---- the daemon half (runs on the worker in extbright.go) ----

// kvmState is what the daemon knows about the monitors' inputs.
type kvmState struct {
	src   map[string]string // connector -> host, "?" when unknown (published)
	known map[string]string // connector -> last host a read gave us
	fails map[string]int    // connector -> failed reads in a row
}

// inputSources is a copy of what is published.
func (s *extServer) inputSources() map[string]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[string]string, len(s.kvm.src))
	for k, v := range s.kvm.src {
		out[k] = v
	}
	return out
}

// tracked is what the blanking acts on. A failed read is published as "?" at
// once, but for inputFailsMax polls the last good answer still holds, so one
// dropped DDC read does not hold up a blank.
func (s *extServer) tracked(conn string) string {
	if s.kvm.fails[conn] >= inputFailsMax {
		return "?"
	}
	return s.kvm.known[conn]
}

// pollInputs reads VCP 0x60 of every connected monitor that has config. Only
// ever runs on the worker goroutine. A failed or unparseable read is "?" and
// changes nothing else.
// pollPaused: no input polling while the screens are off for idling. A monitor
// in standby should be left alone: a DDC read every 5s can keep it from resting
// (the MSI is an OLED and does its panel care in standby), and its answers there
// are flaky anyway. The exception is when this machine blanked them itself
// because every screen went to another machine: then they are awake, showing
// that machine, and polling is the only way to notice them coming back.
func pollPaused(screensOff, blankedForKVM bool) bool {
	return screensOff && !blankedForKVM
}

// kvmDark reports whether this machine blanked its screens because they are
// all away. followUp holds fmu while a dpms change settles (seconds); the
// worker must not wait on that, so a busy lock reads as "yes, keep polling".
func (s *extServer) kvmDark() bool {
	if !s.fmu.TryLock() {
		return true
	}
	defer s.fmu.Unlock()
	return s.blanked
}

// force is a person asking (`mon input status|toggle`): read even then.
func (s *extServer) pollInputs(e monEnv, force bool) {
	if !force && pollPaused(screensOff(), s.kvmDark()) {
		return // keep the last known sources; polling resumes when the screens are back
	}
	mons := inputMons(e)
	type res struct {
		val int
		ok  bool
	}
	got := make([]res, len(mons))
	var wg sync.WaitGroup
	for i, m := range mons {
		s.mu.Lock()
		bus, ok := s.bus[m.conn]
		s.mu.Unlock()
		if !ok {
			continue
		}
		wg.Add(1)
		go func(i, bus int) {
			defer wg.Done()
			got[i].val, got[i].ok = ddcInputGet(bus)
		}(i, bus)
	}
	wg.Wait()
	s.mu.Lock()
	defer s.mu.Unlock()
	old := s.kvm
	s.kvm = kvmState{map[string]string{}, map[string]string{}, map[string]int{}}
	for i, m := range mons {
		s.kvm.known[m.conn], s.kvm.fails[m.conn] = old.known[m.conn], old.fails[m.conn]
		if !got[i].ok {
			s.kvm.src[m.conn] = "?"
			s.kvm.fails[m.conn]++
			continue
		}
		h, ok := e.conf().Mon.Inputs.valHost(m.id, got[i].val)
		if !ok {
			h = "?" // it shows an input no host is configured for
		}
		s.kvm.src[m.conn], s.kvm.known[m.conn], s.kvm.fails[m.conn] = h, h, 0
	}
}

// writeInputs switches monitors, one goroutine per bus, and records what it
// wrote (a failed read-back later corrects it).
func (s *extServer) writeInputs(e monEnv, want map[string]string) {
	ids := map[string]string{}
	for _, o := range monOutputs(e) {
		ids[o.conn] = o.id
	}
	var wg sync.WaitGroup
	for conn, host := range want {
		val, ok := e.conf().Mon.Inputs.hostVal(ids[conn], host)
		if !ok {
			logf("input: %s has no input for %s", conn, host)
			continue
		}
		bus, ok := s.busFor(conn)
		if !ok {
			logf("input: no bus for %s", conn)
			continue
		}
		wg.Add(1)
		go func(conn, host string, bus, val int) {
			defer wg.Done()
			if err := ddcInputSet(bus, val); err != nil {
				logf("input: set %s=%s: %v", conn, host, err)
				return
			}
			s.mu.Lock()
			if s.kvm.src == nil {
				s.kvm = kvmState{map[string]string{}, map[string]string{}, map[string]int{}}
			}
			s.kvm.src[conn], s.kvm.known[conn], s.kvm.fails[conn] = host, host, 0
			s.mu.Unlock()
		}(conn, host, bus, val)
	}
	wg.Wait()
}

// Seams for the tests.
var (
	dpmsFn       = dpmsDo
	screensOffFn = screensOff
)

// followUp acts on what the inputs say: blanks this machine when every screen
// has been away for blankAfter, un-blanks when one is back. Once per
// transition. Serialised; the worker runs it off its own goroutine because an
// un-blank settles for seconds.
func (s *extServer) followUp(e monEnv) {
	s.fmu.Lock()
	defer s.fmu.Unlock()
	// Something else lit the screens again (a key press wakes them, and the
	// kernel check then drops the record): our blank is gone. Forget it, so
	// the screens are blanked again below instead of staying lit for nobody,
	// and a later return does not re-apply a layout that is already up.
	if s.blanked && !screensOffFn() {
		logf("input: the screens were woken while every one is away")
		s.blanked, s.awaySince = false, time.Time{}
	}
	s.mu.Lock()
	src := map[string]string{}
	for _, m := range inputMons(e) {
		src[m.conn] = s.tracked(m.conn)
	}
	s.mu.Unlock()
	rules, _, _ := monRules(e)
	var wanted []string
	for _, r := range rules {
		if !r.disabled {
			wanted = append(wanted, r.output)
		}
	}
	next, act := blankDecide(s.blanked, src, e.host, wanted)
	switch act {
	case blankOff:
		if s.awaySince.IsZero() {
			s.awaySince = time.Now()
		}
		if time.Since(s.awaySince) < blankAfter {
			return // not yet: a later poll gets here again
		}
		logf("input: every screen shows another machine: blanking")
	case blankOn:
		logf("input: a screen is back on this machine: un-blanking")
	default:
		if !s.blanked {
			s.awaySince = time.Time{}
		}
		return
	}
	action := map[blankAct]string{blankOff: "off", blankOn: "on"}[act]
	if err := dpmsFn(e, action); err != nil {
		logf("input: dpms %s: %v", action, err)
		return // stay in the old state: the next poll tries again
	}
	s.blanked, s.awaySince = next, time.Time{}
}

// ---- commands ----

func inputCmd(a []string) error {
	e := realMonEnv()
	switch {
	case at(a, 0) == "status" && len(a) == 1:
		return inputStatus(e)
	case at(a, 0) == "here" && len(a) == 1:
		return inputSwitch(e, "all", e.host)
	case at(a, 0) == "next" && len(a) == 1:
		h := nextHost(e.conf(), e.host)
		if h == "" {
			return fmt.Errorf("mon input: no inputs configured")
		}
		return inputSwitch(e, "all", h)
	case at(a, 0) == "toggle" && len(a) == 1:
		h := nextHost(e.conf(), e.host)
		if h == "" {
			return fmt.Errorf("mon input: no inputs configured")
		}
		var conns []string
		for _, m := range inputMons(e) {
			conns = append(conns, m.conn)
		}
		return inputSwitch(e, "all", toggleTarget(inputCurrent(e), conns, e.host, h))
	case len(a) == 2:
		return inputSwitch(e, a[0], a[1])
	}
	return fmt.Errorf("mon input: want status | here | next | toggle | <connector|all> <host>")
}

// inputSwitch sends the switches: to the daemon's worker when it is up, else
// straight to ddcutil.
func inputSwitch(e monEnv, target, host string) error {
	pairs, notes, err := resolveInputTargets(e.conf(), inputMons(e), target, host)
	for _, n := range notes {
		fmt.Fprintln(os.Stderr, "archangel:", n)
	}
	if err != nil || len(pairs) == 0 {
		return err
	}
	var direct []inPair
	for _, p := range pairs {
		if extSend(fmt.Sprintf("input %s %s", p.conn, p.host)) != nil {
			direct = append(direct, p)
		}
	}
	if len(direct) == 0 {
		return nil
	}
	mons, err := ddcDetect()
	if err != nil {
		return err
	}
	bus := map[string]int{}
	for _, m := range mons {
		bus[m.conn] = m.bus
	}
	var errs []string
	for _, p := range direct {
		b, ok := bus[p.conn]
		if !ok {
			errs = append(errs, "no DDC bus for "+p.conn)
			continue
		}
		if err := ddcInputSet(b, p.val); err != nil {
			errs = append(errs, fmt.Sprintf("%s: %v", p.conn, err))
		}
	}
	if len(errs) > 0 {
		return fmt.Errorf("mon input: %s", strings.Join(errs, "; "))
	}
	return nil
}

// inputCurrent is what each configured monitor shows now (connector -> host):
// a fresh read, made by the daemon's worker when it is up (its 5s poll can be
// stale, and is paused while the screens idle), else straight off the
// monitors. A monitor that could not be read is "?" or missing.
func inputCurrent(e monEnv) map[string]string {
	mons := inputMons(e)
	cur := map[string]string{}
	if out, ok := extQuery("inputnow"); ok {
		for _, l := range strings.Split(out, "\n") {
			if f := strings.Fields(l); len(f) == 2 {
				cur[f[0]] = f[1]
			}
		}
	} else if det, err := ddcDetect(); err == nil {
		for _, d := range det {
			for _, m := range mons {
				if m.conn == d.conn {
					if v, ok := ddcInputGet(d.bus); ok {
						if h, ok := e.conf().Mon.Inputs.valHost(m.id, v); ok {
							cur[m.conn] = h
						}
					}
				}
			}
		}
	}
	return cur
}

// toggleTarget picks the host for `mon input toggle`: away when every screen
// is here, here otherwise (a screen that could not be read counts as away, so
// a doubt always pulls the screens back).
func toggleTarget(cur map[string]string, conns []string, this, next string) string {
	for _, c := range conns {
		if cur[c] != this {
			return this
		}
	}
	return next
}

// inputStatus prints "<connector> <identity> <host|?>" per configured monitor.
func inputStatus(e monEnv) error {
	cur := inputCurrent(e)
	for _, m := range inputMons(e) {
		h := cur[m.conn]
		if h == "" || h == "?" {
			h = "?"
		}
		fmt.Printf("%s %s %s\n", m.conn, m.id, h)
	}
	return nil
}
