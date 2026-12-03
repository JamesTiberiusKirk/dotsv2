package main

import (
	"fmt"
	"io"
	"net"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"
)

const (
	idMSI  = "CND-MPG322UX24"
	idAcer = "ACR-VG271U-116146ca"
)

// ---- config ----

func TestKVMConfigRealFile(t *testing.T) {
	want := CfgInputs{
		{idMSI, []inputSrc{{"deathstar", 0x0f}, {"binstar", 0x10}}},
		{idAcer, []inputSrc{{"deathstar", 0x12}, {"binstar", 0x11}}},
	}
	for _, host := range []string{"deathstar", "binstar"} {
		c := mustLoad(t, realCfgDir(), host)
		if !reflect.DeepEqual(c.Mon.Inputs, want) {
			t.Errorf("%s inputs: %+v", host, c.Mon.Inputs)
		}
		if !reflect.DeepEqual(c.Mon.InputLabels, map[string]string{"deathstar": "pc", "binstar": "laptop"}) {
			t.Errorf("%s labels: %v", host, c.Mon.InputLabels)
		}
	}
}

func TestKVMConfigOrderAndRaw(t *testing.T) {
	d := t.TempDir()
	writeCfg(t, d, "common.yaml", "mon:\n  inputs:\n    B:\n      zeta: 0x1b\n      alpha: HDMI-1\n      mid: DVI-2\n    A:\n      x: VGA-1\n")
	c := mustLoad(t, d, "h")
	want := CfgInputs{{"B", []inputSrc{{"zeta", 0x1b}, {"alpha", 0x11}, {"mid", 0x04}}}, {"A", []inputSrc{{"x", 1}}}}
	if !reflect.DeepEqual(c.Mon.Inputs, want) {
		t.Errorf("got %+v", c.Mon.Inputs)
	}
	if got := nextHost(c, "alpha"); got != "mid" {
		t.Errorf("next after alpha: %s", got)
	}
	// a host file adds a host to a monitor: after the common ones
	writeCfg(t, d, "h.yaml", "mon:\n  inputs:\n    B:\n      late: HDMI-2\n")
	c = mustLoad(t, d, "h")
	if hs := c.Mon.Inputs.hosts(); !reflect.DeepEqual(hs, []string{"zeta", "alpha", "mid", "late", "x"}) {
		t.Errorf("hosts %v", hs)
	}
}

func TestKVMConfigErrors(t *testing.T) {
	cases := []struct{ name, common, host, file, frag string }{
		{"bad input name", "mon:\n  inputs:\n    A:\n      h: HDMI-9\n", "", "common.yaml", "HDMI-9"},
		{"bad raw", "mon:\n  inputs:\n    A:\n      h: 0xzz\n", "", "common.yaml", "0xzz"},
		{"raw too big", "mon:\n  inputs:\n    A:\n      h: 0x1ff\n", "", "common.yaml", "0x1ff"},
		{"bad name in host file", "mon:\n  input_labels:\n    a: b\n", "mon:\n  inputs:\n    A:\n      h: nope\n", "h.yaml", "nope"},
		{"release mode is gone: the key is unknown", "mon:\n  when_away: keep\n", "", "common.yaml", "when_away"},
		{"inputs not a map", "mon:\n  inputs: [a]\n", "", "common.yaml", "mon.inputs"},
	}
	for _, tc := range cases {
		d := t.TempDir()
		if tc.common != "" {
			writeCfg(t, d, "common.yaml", tc.common)
		}
		if tc.host != "" {
			writeCfg(t, d, "h.yaml", tc.host)
		}
		_, err := loadConfig(d, "h")
		if err == nil || !strings.Contains(err.Error(), tc.file) || !strings.Contains(err.Error(), "line") || !strings.Contains(err.Error(), tc.frag) {
			t.Errorf("%s: %v", tc.name, err)
		}
	}
}

// ---- ddcutil output ----

func TestParseInputVCP(t *testing.T) {
	cases := []struct {
		in   string
		want int
		ok   bool
	}{
		{"VCP code 0x60 (Input Source                  ): DisplayPort-1 (sl=0x0f)\n", 0x0f, true},
		{"VCP code 0x60 (Input Source                  ): HDMI-2 (sl=0x12)\n", 0x12, true},
		{"VCP code 0x60 (Input Source): Unknown value (sl=0x1B)", 0x1b, true},
		{"Display not found\n", 0, false},
		{"DDC communication failed (sl=)\n", 0, false},
		{"VCP code 0x60 (Input Source): x (sl=0x1ff)", 0, false},
		{"", 0, false},
	}
	for _, c := range cases {
		got, ok := parseInputVCP(c.in)
		if got != c.want || ok != c.ok {
			t.Errorf("%q: got %d %v", c.in, got, ok)
		}
	}
}

// ---- pure decisions ----

func TestResolveInputTargets(t *testing.T) {
	c := mustLoad(t, realCfgDir(), "deathstar")
	mons := []inMon{{"DP-2", idMSI}, {"DP-1", idAcer}}
	conns := func(ps []inPair) string {
		var s []string
		for _, p := range ps {
			s = append(s, fmt.Sprintf("%s=%s:%#x", p.conn, p.host, p.val))
		}
		return strings.Join(s, " ")
	}
	cases := []struct {
		name, target, host, want string
		notes                    int
		err                      string
	}{
		{"all binstar", "all", "binstar", "DP-2=binstar:0x10 DP-1=binstar:0x11", 0, ""},
		{"all deathstar", "all", "deathstar", "DP-2=deathstar:0xf DP-1=deathstar:0x12", 0, ""},
		{"one connector", "DP-1", "binstar", "DP-1=binstar:0x11", 0, ""},
		{"unknown host", "all", "mac", "", 0, "unknown host"},
		{"unknown connector", "DP-9", "binstar", "", 0, "DP-9"},
	}
	for _, tc := range cases {
		ps, notes, err := resolveInputTargets(c, mons, tc.target, tc.host)
		if tc.err != "" {
			if err == nil || !strings.Contains(err.Error(), tc.err) {
				t.Errorf("%s: err %v", tc.name, err)
			}
			continue
		}
		if err != nil || conns(ps) != tc.want || len(notes) != tc.notes {
			t.Errorf("%s: %q %v %v", tc.name, conns(ps), notes, err)
		}
	}
	// a monitor with no entry for the host is skipped, the rest still go
	d := t.TempDir()
	writeCfg(t, d, "common.yaml", "mon:\n  inputs:\n    A:\n      pc: HDMI-1\n      mac: HDMI-2\n    B:\n      pc: DVI-1\n")
	c2 := mustLoad(t, d, "h")
	ps, notes, err := resolveInputTargets(c2, []inMon{{"X-1", "A"}, {"X-2", "B"}}, "all", "mac")
	if err != nil || conns(ps) != "X-1=mac:0x12" || len(notes) != 1 || !strings.Contains(notes[0], "X-2") {
		t.Errorf("skip: %q %v %v", conns(ps), notes, err)
	}
	ps, notes, err = resolveInputTargets(c2, []inMon{{"X-1", "A"}, {"X-2", "B"}}, "X-2", "mac")
	if err != nil || len(ps) != 0 || len(notes) != 1 {
		t.Errorf("skip single: %v %v %v", ps, notes, err)
	}
}

func TestNextHost(t *testing.T) {
	mk := func(body string) *Config {
		d := t.TempDir()
		writeCfg(t, d, "common.yaml", body)
		return mustLoad(t, d, "h")
	}
	two := mk("mon:\n  inputs:\n    A:\n      deathstar: HDMI-1\n      binstar: HDMI-2\n")
	three := mk("mon:\n  inputs:\n    A:\n      deathstar: HDMI-1\n      binstar: HDMI-2\n      mac: DVI-1\n")
	cases := []struct {
		c          *Config
		this, want string
	}{
		{two, "deathstar", "binstar"},
		{two, "binstar", "deathstar"},
		{three, "deathstar", "binstar"},
		{three, "binstar", "mac"},
		{three, "mac", "deathstar"},
		{three, "stranger", "deathstar"},
		{mk("mon:\n"), "x", ""},
	}
	for _, tc := range cases {
		if got := nextHost(tc.c, tc.this); got != tc.want {
			t.Errorf("next after %s: %q, want %q", tc.this, got, tc.want)
		}
	}
	// the first monitor that lists this host sets the order
	c := mk("mon:\n  inputs:\n    A:\n      mac: HDMI-1\n      pc: HDMI-2\n    B:\n      pc: DVI-1\n      lap: DVI-2\n")
	if got := nextHost(c, "pc"); got != "mac" {
		t.Errorf("got %s", got)
	}
}

func TestInputLinesExact(t *testing.T) {
	c := mustLoad(t, realCfgDir(), "deathstar")
	outs := []monOutput{{"DP-2", idMSI}, {"DP-1", idAcer}, {"eDP-1", "eDP-1"}, {"HDMI-A-1", "XXX-other"}}
	got := inputLines(c, "deathstar", outs, map[string]string{"DP-1": "binstar", "DP-2": "?"})
	want := "host deathstar\n" +
		"inputlabel binstar laptop\n" +
		"inputlabel deathstar pc\n" +
		"inputs DP-1 deathstar,binstar\n" +
		"input DP-1 binstar\n" +
		"inputs DP-2 deathstar,binstar\n" +
		"input DP-2 ?\n"
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
	// no reading yet: unknown
	if got := inputLines(c, "deathstar", outs[:1], nil); !strings.HasSuffix(got, "inputs DP-2 deathstar,binstar\ninput DP-2 ?\n") || strings.Contains(got, "away") {
		t.Errorf("no src: %q", got)
	}
}

// ---- rig: a fake deathstar with two monitors, fake ddcutil and hyprctl ----

type kvmRig struct {
	m   *fakeMachine
	dir string
}

func newKVMRig(t *testing.T) *kvmRig {
	m := newMachine(t, "deathstar")
	m.connector("DP-1", "connected", edid("ACR", "VG271U", "", 0x116146ca))
	m.connector("DP-2", "connected", edid("CND", "MPG322UX24", "", 0))
	bin := t.TempDir()
	r := &kvmRig{m: m, dir: bin}
	m.write(bin+"/detect", "Display 1\n   I2C bus:  /dev/i2c-2\n   DRM_connector:           card1-DP-1\n\nDisplay 2\n   I2C bus:  /dev/i2c-3\n   DRM_connector:           card1-DP-2\n")
	r.val(2, "12") // Acer shows deathstar (HDMI-2)
	r.val(3, "0f") // MSI shows deathstar (DisplayPort-1)
	m.write(bin+"/ddcutil", `#!/bin/sh
D=`+bin+`
case "$*" in
detect) cat $D/detect; exit 0 ;;
*getvcp*) f=$D/val-$2; [ -f $f ] || exit 1
  echo "VCP code 0x60 (Input Source                  ): X (sl=0x$(cat $f))"; exit 0 ;;
esac
echo "start $*" >> $D/ord
echo "$*" >> $D/calls
sleep 0.2
echo "end $*" >> $D/ord
`)
	m.write(bin+"/hyprctl", "#!/bin/sh\necho \"hyprctl $1\" >> "+bin+"/calls\ncase \"$1\" in eval) echo ok ;; esac\n")
	os.Chmod(bin+"/ddcutil", 0755)
	os.Chmod(bin+"/hyprctl", 0755)
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	t.Setenv("MONITORS_ROOT", m.env.root)
	t.Setenv("XDG_STATE_HOME", m.env.state)
	t.Setenv("XDG_RUNTIME_DIR", m.env.run)
	t.Setenv("HOSTNAME", "deathstar")
	t.Setenv("HYPRLAND_INSTANCE_SIGNATURE", "") // no daemon can be reached
	setCfg(m.env.cfg)
	t.Cleanup(func() { setCfg(nil) })
	return r
}

func (r *kvmRig) val(bus int, hex string) { r.m.write(fmt.Sprintf("%s/val-%d", r.dir, bus), hex+"\n") }
func (r *kvmRig) unval(bus int)           { os.Remove(fmt.Sprintf("%s/val-%d", r.dir, bus)) }
func (r *kvmRig) calls() []string {
	b, _ := os.ReadFile(r.dir + "/calls")
	return strings.Fields(strings.ReplaceAll(strings.TrimSpace(string(b)), "\n", "|"))
}
func (r *kvmRig) lines() []string {
	b, _ := os.ReadFile(r.dir + "/calls")
	if len(b) == 0 {
		return nil
	}
	return strings.Split(strings.TrimSpace(string(b)), "\n")
}

func TestKVMDirectSwitch(t *testing.T) {
	r := newKVMRig(t)
	if err := inputCmd([]string{"DP-1", "binstar"}); err != nil {
		t.Fatal(err)
	}
	if got := r.lines(); !reflect.DeepEqual(got, []string{"--bus 2 --skip-ddc-checks setvcp --noverify 60 0x11"}) {
		t.Errorf("calls: %q", got)
	}
}

func TestKVMDirectHereAndNext(t *testing.T) {
	r := newKVMRig(t)
	if err := inputCmd([]string{"here"}); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"--bus 2 --skip-ddc-checks setvcp --noverify 60 0x12",
		"--bus 3 --skip-ddc-checks setvcp --noverify 60 0x0f",
	}
	if got := r.lines(); !reflect.DeepEqual(got, want) {
		t.Errorf("here: %q", got)
	}
	os.Remove(r.dir + "/calls")
	if err := inputCmd([]string{"next"}); err != nil {
		t.Fatal(err)
	}
	want = []string{
		"--bus 2 --skip-ddc-checks setvcp --noverify 60 0x11",
		"--bus 3 --skip-ddc-checks setvcp --noverify 60 0x10",
	}
	if got := r.lines(); !reflect.DeepEqual(got, want) {
		t.Errorf("next: %q", got)
	}
	if err := inputCmd([]string{"all", "mac"}); err == nil {
		t.Error("an unknown host must be an error")
	}
	if err := inputCmd([]string{"DP-1"}); err == nil {
		t.Error("missing host must be an error")
	}
}

// ---- polling and the follow-up ----

func newPollServer(r *kvmRig) *extServer {
	s := newExtServer()
	s.bus = map[string]int{"DP-1": 2, "DP-2": 3}
	s.inline = true
	return s
}

func TestKVMPoll(t *testing.T) {
	r := newKVMRig(t)
	s := newPollServer(r)
	e := r.m.env
	s.pollInputs(e, false)
	if got := s.inputSources(); !reflect.DeepEqual(got, map[string]string{"DP-1": "deathstar", "DP-2": "deathstar"}) {
		t.Errorf("poll: %v", got)
	}
	r.val(2, "11")
	r.val(3, "10")
	s.pollInputs(e, false)
	if got := s.inputSources(); !reflect.DeepEqual(got, map[string]string{"DP-1": "binstar", "DP-2": "binstar"}) {
		t.Errorf("poll: %v", got)
	}
	// an unreadable monitor publishes "?" but the last answer holds for a while
	r.unval(3)
	for i := 1; i <= inputFailsMax; i++ {
		s.pollInputs(e, false)
		if s.inputSources()["DP-2"] != "?" {
			t.Errorf("fail %d: published %v", i, s.inputSources())
		}
		want := "binstar"
		if i == inputFailsMax {
			want = "?"
		}
		if s.tracked("DP-2") != want {
			t.Errorf("fail %d: tracked %q, want %q", i, s.tracked("DP-2"), want)
		}
	}
	// an input no host is configured for is "?", and not sticky
	r.val(3, "1b")
	s.pollInputs(e, false)
	if s.inputSources()["DP-2"] != "?" || s.tracked("DP-2") != "?" {
		t.Errorf("unmatched: %v %q", s.inputSources(), s.tracked("DP-2"))
	}
	// a monitor with no bus yet is "?" too, and nothing was written
	delete(s.bus, "DP-1")
	s.pollInputs(e, false)
	if s.inputSources()["DP-1"] != "?" {
		t.Errorf("no bus: %v", s.inputSources())
	}
	if len(r.lines()) != 0 {
		t.Errorf("a poll wrote: %q", r.lines())
	}
}

// ---- rules ----

// ---- the socket and the worker ----

func TestKVMRequestParsing(t *testing.T) {
	s := newExtServer()
	send := func(line string) {
		a, b := net.Pipe()
		done := make(chan struct{})
		go func() { s.handle(b); close(done) }()
		fmt.Fprintln(a, line)
		a.Close()
		<-done
	}
	for _, l := range []string{"input DP-1", "input", "input DP-1 binstar extra", "poll", "inputstatus"} {
		send(l)
	}
	send("input DP-1 binstar")
	var got []extReq
	for len(s.reqs) > 0 {
		got = append(got, <-s.reqs)
	}
	want := []extReq{{conn: "DP-1", host: "binstar"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("queued %+v, want %+v", got, want)
	}
}

// an input switch and a brightness write on the same bus both go through the
// one worker, so they never overlap
func TestKVMInputSharesTheWorkerQueue(t *testing.T) {
	r := newKVMRig(t)
	s := newPollServer(r)
	s.set["DP-2"] = 10
	done := make(chan struct{})
	go func() { s.worker(); close(done) }()
	send := func(line string) {
		a, b := net.Pipe()
		d := make(chan struct{})
		go func() { s.handle(b); close(d) }()
		fmt.Fprintln(a, line)
		a.Close()
		<-d
	}
	send("set DP-2 60")
	send("input DP-2 binstar")
	send("set DP-2 70")
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) && s.inputSources()["DP-2"] != "binstar" {
		time.Sleep(20 * time.Millisecond)
	}
	// let a trailing brightness batch finish too
	time.Sleep(700 * time.Millisecond)
	close(s.reqs)
	<-done
	b, _ := os.ReadFile(r.dir + "/ord")
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	sawInput := false
	for i, l := range lines {
		wantKind := "start"
		if i%2 == 1 {
			wantKind = "end"
		}
		if !strings.HasPrefix(l, wantKind+" ") {
			t.Fatalf("writes on bus 3 overlapped: %q", lines)
		}
		if strings.HasPrefix(l, "start") && strings.Contains(l, "setvcp --noverify 60 0x10") {
			sawInput = true
		}
	}
	if !sawInput || len(lines) < 4 {
		t.Errorf("input write missing or too few writes: %q", lines)
	}
}

func TestKVMRoutesAndUsage(t *testing.T) {
	for _, k := range []string{"mon input"} {
		if r := routes[k]; r == nil || !r.notify {
			t.Errorf("%s: missing or not notifying", k)
		}
	}
	_, stderr, code := runMain(t, nil)
	if code != 2 {
		t.Fatalf("exit %d", code)
	}
	for _, w := range []string{"mon input status", "mon input <connector|all> <host>", "mon input here", "mon input next", "mon input toggle"} {
		if !strings.Contains(stderr, w) {
			t.Errorf("usage lacks %q", w)
		}
	}
}

func TestKVMPollPausedWhileIdleDark(t *testing.T) {
	for _, c := range []struct {
		off, kvm, want bool
		why            string
	}{
		{false, false, false, "screens on: poll"},
		{true, false, true, "idle-dark: leave the monitors alone"},
		{true, true, false, "dark because every screen is away: keep polling to notice them return"},
		{false, true, false, "screens on: poll"},
	} {
		if got := pollPaused(c.off, c.kvm); got != c.want {
			t.Errorf("%s: pollPaused(%v, %v) = %v", c.why, c.off, c.kvm, got)
		}
	}
}

func TestKVMToggleTarget(t *testing.T) {
	conns := []string{"DP-1", "DP-2"}
	for _, c := range []struct {
		cur  map[string]string
		want string
	}{
		{map[string]string{"DP-1": "a", "DP-2": "a"}, "b"}, // all here: send away
		{map[string]string{"DP-1": "b", "DP-2": "b"}, "a"}, // all away: pull
		{map[string]string{"DP-1": "a", "DP-2": "b"}, "a"}, // split: pull
		{map[string]string{"DP-1": "a"}, "a"},              // one unread: pull
		{map[string]string{"DP-1": "a", "DP-2": "?"}, "a"},
	} {
		if got := toggleTarget(c.cur, conns, "a", "b"); got != c.want {
			t.Errorf("toggleTarget(%v) = %q, want %q", c.cur, got, c.want)
		}
	}
}

func TestBlankDecide(t *testing.T) {
	both := []string{"DP-1", "DP-2"}
	away := map[string]string{"DP-1": "binstar", "DP-2": "binstar"}
	cases := []struct {
		name    string
		blanked bool
		src     map[string]string
		wanted  []string
		next    bool
		act     blankAct
	}{
		{"one of two away", false, map[string]string{"DP-1": "binstar", "DP-2": "deathstar"}, both, false, blankNothing},
		{"both away", false, away, both, true, blankOff},
		{"both away, already blanked: no refire", true, away, both, true, blankNothing},
		{"both away then one back", true, map[string]string{"DP-1": "deathstar", "DP-2": "binstar"}, both, false, blankOn},
		{"still lit, nothing changes", false, map[string]string{"DP-1": "deathstar", "DP-2": "deathstar"}, both, false, blankNothing},
		{"unknown never blanks", false, map[string]string{"DP-1": "binstar", "DP-2": "?"}, both, false, blankNothing},
		{"never read never blanks", false, map[string]string{"DP-1": "binstar", "DP-2": ""}, both, false, blankNothing},
		// the monitors went to standby with the other machine: reads fail
		{"unknown does not un-blank", true, map[string]string{"DP-1": "binstar", "DP-2": "?"}, both, true, blankNothing},
		{"all unknown does not un-blank", true, map[string]string{"DP-1": "?", "DP-2": "?"}, both, true, blankNothing},
		// they dropped off the bus entirely (standby drops HPD): nothing wanted
		{"nothing connected does not un-blank", true, away, nil, true, blankNothing},
		{"nothing wanted on never blanks", false, away, nil, false, blankNothing},
		{"laptop panel is ours: never blanks", false, away, []string{"eDP-1", "DP-1", "DP-2"}, false, blankNothing},
		{"a screen with no inputs is ours: un-blanks", true, away, []string{"HDMI-A-1", "DP-1", "DP-2"}, false, blankOn},
	}
	for _, tc := range cases {
		next, act := blankDecide(tc.blanked, tc.src, "deathstar", tc.wanted)
		if next != tc.next || act != tc.act {
			t.Errorf("%s: got (%v, %v), want (%v, %v)", tc.name, next, act, tc.next, tc.act)
		}
	}
}

// followRig fakes the screens: dpms off sets the record, dpms on clears it.
func followRig(t *testing.T) (r *kvmRig, s *extServer, log *[]string, dark *bool, step func(acer, msi string)) {
	r = newKVMRig(t)
	s = newPollServer(r)
	log, dark = new([]string), new(bool)
	oldD, oldS, oldA := dpmsFn, screensOffFn, blankAfter
	dpmsFn = func(_ monEnv, a string) error { *log = append(*log, "dpms "+a); *dark = a == "off"; return nil }
	screensOffFn = func() bool { return *dark }
	blankAfter = 0
	t.Cleanup(func() { dpmsFn, screensOffFn, blankAfter = oldD, oldS, oldA })
	step = func(acer, msi string) {
		for bus, v := range map[int]string{2: acer, 3: msi} {
			if v == "" {
				r.unval(bus)
			} else {
				r.val(bus, v)
			}
		}
		s.pollInputs(r.m.env, true)
		s.followUp(r.m.env)
	}
	return
}

func TestKVMFollowUpBlanksOncePerTransition(t *testing.T) {
	r, s, log, _, step := followRig(t)
	step("12", "0f") // both ours
	step("11", "0f") // one away: nothing
	if len(*log) != 0 {
		t.Fatalf("one away: %v", *log)
	}
	step("11", "10") // both away: blank
	step("11", "10")
	step("11", "10")
	if !reflect.DeepEqual(*log, []string{"dpms off"}) {
		t.Fatalf("both away: %v", *log)
	}
	// the other machine sleeps, the monitors stop answering: stay blanked,
	// however long (this used to wake the screens after three failed reads)
	for i := 0; i < inputFailsMax+2; i++ {
		step("", "")
	}
	if !reflect.DeepEqual(*log, []string{"dpms off"}) {
		t.Fatalf("unreadable monitors woke the screens: %v", *log)
	}
	step("11", "0f") // one back
	s.followUp(r.m.env)
	if !reflect.DeepEqual(*log, []string{"dpms off", "dpms on"}) {
		t.Fatalf("one back: %v", *log)
	}
	// a failed dpms leaves the state alone so the next poll retries
	dpmsFn = func(monEnv, string) error { *log = append(*log, "dpms fail"); return fmt.Errorf("no hyprland") }
	*log = nil
	step("11", "10")
	step("11", "10")
	if !reflect.DeepEqual(*log, []string{"dpms fail", "dpms fail"}) {
		t.Errorf("retry: %v", *log)
	}
}

// A switch to a machine that is asleep bounces back within seconds: the blank
// waits blankAfter, and a bounce inside it means no blank at all.
func TestKVMFollowUpWaitsBeforeBlanking(t *testing.T) {
	_, _, log, _, step := followRig(t)
	blankAfter = time.Hour
	step("11", "10")
	step("11", "10")
	if len(*log) != 0 {
		t.Fatalf("blanked before the wait was over: %v", *log)
	}
	step("12", "0f") // bounced back: the wait starts over
	blankAfter = 0
	step("12", "0f")
	if len(*log) != 0 {
		t.Fatalf("blanked with the screens here: %v", *log)
	}
	step("11", "10")
	if !reflect.DeepEqual(*log, []string{"dpms off"}) {
		t.Fatalf("got %v", *log)
	}
}

// A key press wakes the screens behind our back: blank again, and the later
// return un-blanks exactly once.
func TestKVMFollowUpReblanksWhenWoken(t *testing.T) {
	_, _, log, dark, step := followRig(t)
	step("11", "10")
	*dark = false // woken by something else, record dropped
	step("11", "10")
	if !reflect.DeepEqual(*log, []string{"dpms off", "dpms off"}) {
		t.Fatalf("not blanked again: %v", *log)
	}
	*dark = false
	step("12", "0f") // woken and back here in one go: nothing left to do
	if !reflect.DeepEqual(*log, []string{"dpms off", "dpms off"}) {
		t.Fatalf("un-blanked screens that were already on: %v", *log)
	}
}

// `inputnow` waits for a fresh read by the worker, even while the screens idle.
func TestKVMInputNowRequest(t *testing.T) {
	r := newKVMRig(t)
	s := newPollServer(r)
	old := screensOffFn
	screensOffFn = func() bool { return false }
	defer func() { screensOffFn = old }()
	s.kvm.src = map[string]string{"DP-1": "deathstar", "DP-2": "deathstar"} // stale
	r.val(2, "11")
	r.m.write(r.m.env.run+"/"+dpmsRecord, "") // idle-dark: the 5s poll is paused
	done := make(chan struct{})
	go func() { s.worker(); close(done) }()
	a, b := net.Pipe()
	go s.handle(b)
	fmt.Fprintln(a, "inputnow")
	buf, _ := io.ReadAll(a)
	a.Close()
	close(s.reqs)
	<-done
	if string(buf) != "DP-1 binstar\nDP-2 deathstar\n" {
		t.Errorf("got %q", buf)
	}
}
