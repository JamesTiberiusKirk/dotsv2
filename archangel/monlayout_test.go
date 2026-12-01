package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The awk program of the old layout shell script, byte for byte, as the
// reference for the neighbour shift. Run with: awk -F, -v OFS=, -v id=<id> -v s=<scale> '<this>' file
const legacyScaleAwk = `
{
    line[NR] = $0
    split($2, m, "[x@]"); split($3, p, "x")
    w = m[1]; h = m[2]
    if ($5 % 2) { t = w; w = h; h = t } # 90/270: logical size swaps
    X[NR] = p[1]; Y[NR] = p[2]; W[NR] = int(w / $4 + 0.5); H[NR] = int(h / $4 + 0.5)
    if ($1 == id) { k = NR; dx = int(w / s + 0.5) - W[NR]; dy = int(h / s + 0.5) - H[NR] }
}
END {
    mx[k] = my[k] = 1
    do {
        grew = 0
        for (i = 1; i <= NR; i++) for (j = 1; j <= NR; j++) {
            if (!mx[i] && mx[j] && X[i] == X[j] + W[j] && Y[i] < Y[j] + H[j] && Y[j] < Y[i] + H[i]) mx[i] = grew = 1
            if (!my[i] && my[j] && Y[i] == Y[j] + H[j] && X[i] < X[j] + W[j] && X[j] < X[i] + W[i]) my[i] = grew = 1
        }
    } while (grew)
    for (i = 1; i <= NR; i++) {
        $0 = line[i]
        if (i == k) $4 = s
        else $3 = (X[i] + (mx[i] ? dx : 0)) "x" (Y[i] + (my[i] ? dy : 0))
        print
    }
}`

func runLegacyAwk(t *testing.T, content, id, scale string) string {
	t.Helper()
	f := filepath.Join(t.TempDir(), "layout")
	if err := os.WriteFile(f, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("awk", "-F,", "-v", "OFS=,", "-v", "id="+id, "-v", "s="+scale, legacyScaleAwk, f).Output()
	if err != nil {
		t.Fatalf("awk: %v", err)
	}
	return string(out)
}

func TestShiftScaleMatchesLegacyAwk(t *testing.T) {
	if _, err := exec.LookPath("awk"); err != nil {
		t.Skip("no awk")
	}
	cases := []struct {
		name, file, id, scale string
	}{
		{"single output", "A,2560x1440@60,0x0,1,0\n", "A", "1.25"},
		{"two side by side, scale the left one", "A,2560x1440@60,0x0,1,0\nB,1920x1080@60,2560x0,1,0\n", "A", "2"},
		{"two side by side, scale the right one", "A,2560x1440@60,0x0,1,0\nB,1920x1080@60,2560x0,1,0\n", "B", "1.5"},
		{"three chained", "A,2560x1440@60,0x0,1,0\nB,1920x1080@60,2560x0,1,0\nC,1920x1080@60,4480x0,1,0\n", "A", "1.25"},
		{"three chained, middle", "A,2560x1440@60,0x0,1,0\nB,1920x1080@60,2560x0,1,0\nC,1920x1080@60,4480x0,1,0\n", "B", "1.5"},
		{"stacked below", "A,2560x1440@60,0x0,1,0\nB,1920x1080@60,0x1440,1,0\n", "A", "2"},
		{"stacked below, shrinking", "A,2560x1440@60,0x0,2,0\nB,1920x1080@60,0x720,1,0\n", "A", "1"},
		{"right and below, one corner", "A,2560x1440@60,0x0,1,0\nB,1920x1080@60,2560x0,1,0\nC,1920x1080@60,0x1440,1,0\nD,1920x1080@60,2560x1440,1,0\n", "A", "2"},
		{"rotated, logical size swaps", "A,2560x1440@60,0x0,1,1\nB,1920x1080@60,1440x0,1,0\n", "A", "2"},
		{"rotated neighbour", "A,2560x1440@60,0x0,1,0\nB,2560x1440@60,2560x0,1,3\nC,1920x1080@60,3999x0,1,0\n", "A", "1.25"},
		{"not chained: a gap, and a row that does not overlap", "A,2560x1440@60,0x0,1,0\nB,1920x1080@60,3000x0,1,0\nC,1920x1080@60,2560x1440,1,0\n", "A", "2"},
		{"negative position", "A,1920x1080@60,-1920x0,1,0\nB,2560x1440@60,0x0,1,0\n", "A", "1.5"},
		{"scale kept as typed", "A,2560x1440@60,0x0,1.50,0\nB,1920x1080@60,1707x0,1,0\n", "A", "1.50"},
		{"unchanged scale", "A,2560x1440@60,0x0,1,0\nB,1920x1080@60,2560x0,1,0\n", "A", "1"},
		{"no trailing newline", "A,2560x1440@60,0x0,1,0\nB,1920x1080@60,2560x0,1,0", "A", "2"},
		{"auto position is rewritten", "A,2560x1440@60,0x0,1,0\nB,1920x1080@60,auto,1,0\n", "A", "2"},
		{"four fields, no transform", "A,2560x1440@60,0x0,1\nB,1920x1080@60,2560x0,1\n", "A", "2"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			want := runLegacyAwk(t, c.file, c.id, c.scale)
			got, err := shiftScale(layoutLines(c.file), c.id, c.scale)
			if err != nil {
				t.Fatal(err)
			}
			if joinLines(got) != want {
				t.Errorf("got:\n%swant:\n%s", joinLines(got), want)
			}
		})
	}
}

func TestScaleLayout(t *testing.T) {
	two := "eDP-1,2880x1800@120,0x0,1.5,0\neDP-2,2880x1800@120,0x1200,1.5,0\n"
	ids := map[string]string{"eDP-1": "eDP-1", "eDP-2": "eDP-2", "DP-1": "ACR-X"}
	t.Run("eDP pair scales together", func(t *testing.T) {
		// shape: awk on each target in turn, the way the script looped
		want := runLegacyAwk(t, runLegacyAwk(t, two, "eDP-1", "2"), "eDP-2", "2")
		got, err := scaleLayout(two, nil, ids, "eDP-2", "2")
		if err != nil || got != want {
			t.Errorf("got %q err %v want %q", got, err, want)
		}
	})
	t.Run("pair with the second half unplugged", func(t *testing.T) {
		got, err := scaleLayout("eDP-1,2880x1800@120,0x0,1.5,0\n", nil, map[string]string{"eDP-1": "eDP-1"}, "eDP-1", "2")
		if err != nil || got != "eDP-1,2880x1800@120,0x0,2,0\n" {
			t.Errorf("got %q err %v", got, err)
		}
	})
	t.Run("output with no saved line is taken from live", func(t *testing.T) {
		live := []hyprMon{{Name: "DP-1", Width: 2560, Height: 1440, RefreshRate: 59.95, X: 0, Y: 0, Scale: 1, Transform: 1}}
		got, err := scaleLayout("", live, ids, "DP-1", "1.25")
		if err != nil || got != "ACR-X,2560x1440@60,0x0,1.25,1\n" {
			t.Errorf("got %q err %v", got, err)
		}
	})
	t.Run("panel taken from live gets transform 0", func(t *testing.T) {
		live := []hyprMon{{Name: "eDP-1", Width: 2880, Height: 1800, RefreshRate: 120, Scale: 1.5, Transform: 2}}
		got, err := scaleLayout("", live, ids, "eDP-1", "2")
		if err != nil || got != "eDP-1,2880x1800@120,0x0,2,0\n" {
			t.Errorf("got %q err %v", got, err)
		}
	})
	t.Run("dark and never saved is skipped", func(t *testing.T) {
		got, err := scaleLayout("", nil, ids, "DP-1", "2")
		if err != nil || got != "" {
			t.Errorf("got %q err %v", got, err)
		}
	})
	t.Run("unknown output", func(t *testing.T) {
		if _, err := scaleLayout(two, nil, ids, "DP-9", "2"); err == nil {
			t.Error("want an error")
		}
	})
	t.Run("bad scale", func(t *testing.T) {
		for _, s := range []string{"", "x", "0", "-1"} {
			if _, err := scaleLayout(two, nil, ids, "eDP-1", s); err == nil {
				t.Errorf("scale %q: want an error", s)
			}
		}
	})
	t.Run("zero scale in the file", func(t *testing.T) {
		if _, err := shiftScale(layoutLines("A,2560x1440@60,0x0,0,0\n"), "A", "2"); err == nil {
			t.Error("want an error, not a division by zero")
		}
	})
}

func TestSaveLayout(t *testing.T) {
	ids := map[string]string{"eDP-1": "eDP-1", "eDP-2": "eDP-2", "DP-1": "ACR-X", "DP-2": "MSI-Y"}
	panel := hyprMon{Name: "eDP-1", Width: 2880, Height: 1800, RefreshRate: 119.98, X: 0, Y: 0, Scale: 1.5, Transform: 3}
	ext := hyprMon{Name: "DP-1", Width: 3840, Height: 2160, RefreshRate: 143.99, X: 1920, Y: 0, Scale: 1.25, Transform: 1}
	oldPanel := "eDP-1,2880x1800@120,0x0,1.5,0"
	oldExt := "ACR-X,3840x2160@60,0x0,1,0"
	cases := []struct {
		name        string
		old         string
		live        []hyprMon
		ultra, held bool
		want        string
	}{
		{"snapshot, refresh rounded, panel transform forced to 0",
			"", []hyprMon{panel, ext}, false, false,
			"eDP-1,2880x1800@120,0x0,1.5,0\nACR-X,3840x2160@144,1920x0,1.25,1\n"},
		{"powersave refresh kept out for a saved output",
			oldExt + "\n", []hyprMon{ext}, true, false,
			"ACR-X,3840x2160@60,1920x0,1.25,1\n"},
		{"powersave with no saved line records what is live",
			"", []hyprMon{ext}, true, false,
			"ACR-X,3840x2160@144,1920x0,1.25,1\n"},
		{"rotated panel keeps its old line",
			oldPanel + "\n", []hyprMon{panel, ext}, false, true,
			oldPanel + "\nACR-X,3840x2160@144,1920x0,1.25,1\n"},
		{"rotated panel with no old line gets none",
			"", []hyprMon{panel, ext}, false, true,
			"ACR-X,3840x2160@144,1920x0,1.25,1\n"},
		{"held does not touch externals",
			"", []hyprMon{ext}, false, true,
			"ACR-X,3840x2160@144,1920x0,1.25,1\n"},
		{"output not lit keeps its line",
			"eDP-2,2880x1800@120,0x1200,1.5,0\n" + oldPanel + "\n", []hyprMon{panel}, false, false,
			"eDP-1,2880x1800@120,0x0,1.5,0\neDP-2,2880x1800@120,0x1200,1.5,0\n"},
		{"unplugged monitor with a line keeps it",
			oldExt + "\n", []hyprMon{panel}, false, false,
			"eDP-1,2880x1800@120,0x0,1.5,0\n" + oldExt + "\n"},
		{"output with no identity is skipped",
			"", []hyprMon{{Name: "HDMI-A-9", Width: 1, Height: 1, Scale: 1}}, false, false, ""},
		{"fresh line replaces the old one",
			oldPanel + "\n" + oldExt + "\n", []hyprMon{ext}, false, false,
			"ACR-X,3840x2160@144,1920x0,1.25,1\n" + oldPanel + "\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := saveLayout(c.old, c.live, ids, c.ultra, c.held); got != c.want {
				t.Errorf("got:\n%swant:\n%s", got, c.want)
			}
		})
	}
}

func TestHyprMonJSON(t *testing.T) {
	// the shape of hyprctl monitors -j that the layout code relies on
	var mons []hyprMon
	js := `[{"name":"DP-1","description":"d","width":0,"height":0,"refreshRate":59.95,"x":1,"y":2,"scale":1.60,"transform":1,"disabled":false,"dpmsStatus":false},{"name":"DP-2","width":10,"height":10,"scale":1.00}]`
	if err := json.Unmarshal([]byte(js), &mons); err != nil {
		t.Fatal(err)
	}
	if mons[0].mode() != "0x0@60" || mons[0].pos() != "1x2" || mons[0].scaleText() != "1.6" {
		t.Errorf("got %s %s %s", mons[0].mode(), mons[0].pos(), mons[0].scaleText())
	}
	if !anyDark(mons) || anyDark(mons[1:]) {
		t.Error("dpmsStatus false is dark, a missing key is not")
	}
	if got := strings.Join(stuckMonitors(mons), "|"); got != "DP-1: d" {
		t.Errorf("stuck: %q", got)
	}
}

// The wrappers end to end against a fake machine and a fake hyprctl (a shell
// script on PATH that answers `monitors -j` and records `eval`). Nothing here
// can reach the real compositor.
func TestMonWrappers(t *testing.T) {
	m := newMachine(t, "deathstar")
	m.connector("DP-1", "connected", edid("ACR", "VG271U", "", 0x116146ca))
	m.connector("DP-2", "connected", edid("CND", "MPG 322U X24", "", 0))
	bin := t.TempDir()
	evals := bin + "/evals"
	m.write(bin+"/hyprctl", "#!/bin/sh\ncase \"$1\" in\nmonitors) cat "+bin+"/monitors.json ;;\neval) echo \"$2\" >> "+evals+"; echo ok ;;\nesac\n")
	os.Chmod(bin+"/hyprctl", 0755)
	m.write(bin+"/monitors.json", `[{"name":"DP-1","width":2560,"height":1440,"refreshRate":59.95,"x":0,"y":0,"scale":1.00,"transform":0},`+
		`{"name":"DP-2","width":1920,"height":1080,"refreshRate":60.0,"x":2560,"y":0,"scale":1.00,"transform":0}]`)
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	t.Setenv("MONITORS_ROOT", m.env.root)
	t.Setenv("XDG_STATE_HOME", m.env.state)
	t.Setenv("XDG_RUNTIME_DIR", m.env.run)
	t.Setenv("HOSTNAME", "deathstar")
	e := realMonEnv()
	file := layoutsDir(e) + "/ACR-VG271U-116146ca,CND-MPG322UX24"

	if err := monSave(e); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(file)
	if want := "ACR-VG271U-116146ca,2560x1440@60,0x0,1,0\nCND-MPG322UX24,1920x1080@60,2560x0,1,0\n"; string(got) != want {
		t.Fatalf("save: got %q", got)
	}
	if err := monScale(e, "DP-1", "2"); err != nil {
		t.Fatal(err)
	}
	got, _ = os.ReadFile(file)
	if want := "ACR-VG271U-116146ca,2560x1440@60,0x0,2,0\nCND-MPG322UX24,1920x1080@60,1280x0,1,0\n"; string(got) != want {
		t.Fatalf("scale: got %q", got)
	}
	if err := monApply(e); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(evals); strings.Count(string(b), "monitors.lua") != 2 {
		t.Errorf("want two evals of monitors.lua (scale, apply), got %q", b)
	}
	if err := monScale(e, "DP-9", "2"); err == nil {
		t.Error("unknown output must fail")
	}
}
