package main

import (
	"strings"
	"testing"
)

// kconnector adds a connector under a card with every kernel file; an empty
// value leaves that file out.
func (m *fakeMachine) kconnector(card, conn, status, enabled, dpms string) {
	dir := m.env.root + "/sys/class/drm/" + card + "-" + conn
	m.write(dir+"/edid", "")
	for name, v := range map[string]string{"status": status, "enabled": enabled, "dpms": dpms} {
		if v != "" {
			m.write(dir+"/"+name, v+"\n")
		}
	}
}

func on(out string) monRule  { return monRule{output: out, mode: "preferred", pos: "auto", scale: "1"} }
func off(out string) monRule { return monRule{output: out, disabled: true} }

func kinds(fs []kfinding) string {
	var p []string
	for _, f := range fs {
		p = append(p, f.conn+":"+string(f.kind))
	}
	return strings.Join(p, ",")
}

func TestKernelCheck(t *testing.T) {
	type kc struct{ card, conn, status, enabled, dpms string }
	mirror := on("eDP-2")
	mirror.mirror = "eDP-1"
	cases := []struct {
		name string
		kcs  []kc
		want []monRule
		soff bool
		exp  string
	}{
		{"all good", []kc{{"card1", "eDP-1", "connected", "enabled", "On"}, {"card1", "eDP-2", "connected", "disabled", "Off"}},
			[]monRule{on("eDP-1"), off("eDP-2")}, false, ""},
		{"wanted on but disabled", []kc{{"card1", "eDP-2", "connected", "disabled", "Off"}},
			[]monRule{on("eDP-2")}, false, "eDP-2:off-but-wanted"},
		{"wanted on but disabled, screens off", []kc{{"card1", "eDP-2", "connected", "disabled", "Off"}},
			[]monRule{on("eDP-2")}, true, "eDP-2:off-but-wanted"},
		{"dpms off", []kc{{"card1", "DP-1", "connected", "enabled", "Off"}},
			[]monRule{on("DP-1")}, false, "DP-1:dpms-off"},
		{"dpms standby", []kc{{"card1", "DP-1", "connected", "enabled", "Standby"}},
			[]monRule{on("DP-1")}, false, "DP-1:dpms-off"},
		{"dpms off suppressed when screens off", []kc{{"card1", "DP-1", "connected", "enabled", "Off"}},
			[]monRule{on("DP-1")}, true, ""},
		{"wanted off but enabled", []kc{{"card1", "eDP-2", "connected", "enabled", "On"}},
			[]monRule{off("eDP-2")}, false, "eDP-2:on-but-unwanted"},
		{"ghost with rule", []kc{{"card1", "HDMI-A-1", "disconnected", "enabled", "On"}},
			[]monRule{on("HDMI-A-1")}, false, "HDMI-A-1:ghost"},
		{"ghost without rule", []kc{{"card1", "HDMI-A-1", "disconnected", "enabled", "On"}},
			nil, false, "HDMI-A-1:ghost"},
		{"ghost still reported when screens off", []kc{{"card1", "HDMI-A-1", "disconnected", "enabled", "Off"}},
			nil, true, "HDMI-A-1:ghost"},
		{"unknown status and enabled is a ghost", []kc{{"card1", "DP-3", "unknown", "enabled", "On"}},
			nil, false, "DP-3:ghost"},
		{"disconnected and disabled is fine", []kc{{"card1", "DP-3", "disconnected", "disabled", "Off"}},
			nil, false, ""},
		{"stale rule", nil, []monRule{on("DP-9")}, false, "DP-9:stale-rule"},
		{"mirror counts as wanted on", []kc{{"card1", "eDP-2", "connected", "disabled", "Off"}},
			[]monRule{mirror}, false, "eDP-2:off-but-wanted"},
		{"mirror on and fine", []kc{{"card1", "eDP-2", "connected", "enabled", "On"}},
			[]monRule{mirror}, false, ""},
		{"no dpms file", []kc{{"card1", "eDP-1", "connected", "enabled", ""}},
			[]monRule{on("eDP-1")}, false, ""},
		{"no enabled file", []kc{{"card1", "eDP-1", "connected", "", "On"}},
			[]monRule{on("eDP-1"), off("eDP-1")}, false, ""},
		{"no status file, still enabled", []kc{{"card1", "eDP-1", "", "enabled", "On"}},
			nil, false, ""},
		{"two cards, connected one is judged", []kc{
			{"card0", "DP-1", "disconnected", "disabled", "Off"},
			{"card1", "DP-1", "connected", "enabled", "On"}},
			[]monRule{on("DP-1")}, false, ""},
		{"two cards, connected one disabled", []kc{
			{"card0", "DP-1", "disconnected", "enabled", "On"},
			{"card1", "DP-1", "connected", "disabled", "Off"}},
			[]monRule{on("DP-1")}, false, "DP-1:off-but-wanted"},
		{"two cards, both connected, first wins", []kc{
			{"card0", "DP-1", "connected", "disabled", "Off"},
			{"card1", "DP-1", "connected", "enabled", "On"}},
			[]monRule{on("DP-1")}, false, "DP-1:off-but-wanted"},
		{"two cards, none connected, first judged", []kc{
			{"card0", "DP-1", "disconnected", "enabled", "On"},
			{"card1", "DP-1", "disconnected", "disabled", "Off"}},
			nil, false, "DP-1:ghost"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m := newMachine(t, "x")
			for _, k := range c.kcs {
				m.kconnector(k.card, k.conn, k.status, k.enabled, k.dpms)
			}
			fs := kernelCheck(m.env, c.want, c.soff)
			if got := kinds(fs); got != c.exp {
				t.Fatalf("got %q want %q", got, c.exp)
			}
			for _, f := range fs {
				if f.msg == "" || f.todo == "" || strings.Contains(f.msg+f.todo, "\n") {
					t.Fatalf("bad text: %+v", f)
				}
			}
		})
	}
}

func TestGhostHint(t *testing.T) {
	m := newMachine(t, "x")
	m.kconnector("card1", "HDMI-A-1", "disconnected", "enabled", "On")
	fs := kernelCheck(m.env, nil, false)
	if len(fs) != 1 || !strings.Contains(fs[0].todo, "does not free") || !strings.Contains(fs[0].todo, "restarting Hyprland") {
		t.Fatalf("%+v", fs)
	}
}

func TestKernelCheckOrderAndKey(t *testing.T) {
	build := func(order []string) []kfinding {
		m := newMachine(t, "x")
		for _, c := range order {
			m.kconnector("card1", c, "disconnected", "enabled", "On")
		}
		return kernelCheck(m.env, []monRule{on("DP-9")}, false)
	}
	a := build([]string{"HDMI-A-1", "DP-3", "DP-2"})
	b := build([]string{"DP-2", "DP-3", "HDMI-A-1"})
	if kkey(a) != kkey(b) || kinds(a) != kinds(b) {
		t.Fatalf("order differs: %q vs %q", kinds(a), kinds(b))
	}
	if want := "DP-2:ghost,DP-3:ghost,DP-9:stale-rule,HDMI-A-1:ghost"; kinds(a) != want {
		t.Fatalf("got %q want %q", kinds(a), want)
	}
	if kkey(a) == kkey(a[1:]) {
		t.Fatal("changed findings gave the same key")
	}
	if kkey(nil) != "" {
		t.Fatal("empty key expected")
	}
}

func TestKformat(t *testing.T) {
	if title, body := kformat(nil); title != "" || body != "" {
		t.Fatalf("want empty, got %q %q", title, body)
	}
	m := newMachine(t, "x")
	m.kconnector("card1", "HDMI-A-1", "disconnected", "enabled", "On")
	m.kconnector("card1", "eDP-2", "connected", "disabled", "Off")
	fs := kernelCheck(m.env, []monRule{on("eDP-2")}, false)
	title, body := kformat(fs)
	if title == "" || strings.Contains(title, "\n") || len(strings.Split(body, "\n")) != 2 {
		t.Fatalf("title %q body %q", title, body)
	}
}
