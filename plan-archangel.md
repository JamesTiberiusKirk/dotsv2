# archangel: one host daemon (plan, 2026-12-01)

Supersedes `plan-hostd.md`. Same goal (one program watching over the machine),
updated for what changed since: `monitors.lua` already made screen rules
single-owner, and `duo watch` already runs one per session behind a lock.

## Why now
- Brightness is dead off binstar. `duo` installs and runs only there and assumes
  a laptop panel, so deathstar (two DDC monitors, no panel) has no slider and no
  working brightness keys.
- Display handling is spread over `monitors.lua`, `monitor-layout.sh`,
  `monitor-watch.sh` (python, despite the name) and `scripts/idle`, with comments
  describing how they avoid fighting each other.

## Decisions (agreed)
1. **Name:** `archangel`. Code in `~/.dots/archangel/`, binary in `~/go/bin`.
2. **Scope:** everything `duo` does, made universal, plus hotplug, screen power
   (DPMS) and the kernel "is the screen really on" check.
3. **Not tied to monitors.** It is the host daemon; display is its first tenant.
   Sections are compiled in, no plugin system.
4. **Monitor rules:** `.config/hypr/monitors.lua` stays the thing Hyprland runs,
   but only as a shim: it runs `archangel mon conf --hypr` and loads the output.
   - `mon conf` is a pure calculation: kernel files and state files in, rules
     out. It never talks to the daemon and never calls `hyprctl` (Hyprland is
     busy while `monitors.lua` runs; either would deadlock).
   - Binary missing or erroring: shim falls back to preferred mode, auto position.
5. **Command tree:** broad domains at the root, features under them.
   ```
   archangel watch | status
   archangel mon conf [--hypr] | save | scale <out> <n>
   archangel mon bright up|down|set <n> [<out>] | sync on|off
   archangel mon rotate | autorotate | layout <preset> | screen on|off
   archangel input kbd backlight <0-3>
   ```
6. **Sections switch on by config, picked by hostname.** No hardware guessing.
7. **Config:** YAML (`gopkg.in/yaml.v3`, the first dependency).
   - `.config/archangel/common.yaml` loads first, `<hostname>.yaml` on top.
   - Host wins. Maps merge key by key, lists are replaced whole.
   - No file for a host: only `mon` runs.
8. **Talking to the daemon:** commands in over a unix socket, state out as a
   file rewritten only on change (quickshell watches it). Both in the user's
   runtime dir.
9. **No root, ever.** Runs as the user, one per Hyprland session. More access
   means a narrow udev rule or group in `system/etc/udev/rules.d/`, never a root
   daemon. Whatever truly needs root stays out (audio driver reload before sleep).
   State file holds only what the shell shows. No secrets.
10. **Full Duo parity** is a requirement. Measured code is carried over, not
    rewritten: keyboard handshake and Fn reader (`kbd.go`), accelerometer axis
    map (`sensors.go`), dock detection, rotation.

## Config sketch
`common.yaml`
```yaml
sections: [mon]
```
`binstar.yaml`
```yaml
sections: [mon, input]
mon:
  panels: [eDP-1, eDP-2]
  autorotate: true
  rules:
    - off: eDP-2
      while_usb: "0b05:1bf2"   # Duo keyboard docked
input:
  duo_kbd: true
```
Key names are a sketch; they get fixed in stage 1.

## How this gets built
- Implementation is done by Sonnet agents, one task card each. The session that
  owns this plan writes the briefs, reviews every diff, applies it to the live
  repo, and does the live switch-over and checks on deathstar itself.
- An agent never works in `~/.dots`. That tree is live: Hyprland and quickshell
  reload its files on save. Each agent gets a private copy of the repo, works
  and tests there, and hands back one patch.
- An agent never runs anything that changes this machine: no `hyprctl
  dispatch|eval|reload|keyword`, no DPMS, no `ddcutil setvcp`, no `go install`
  or `make install`, no sudo, no git commit or push. Reads are fine.
- Every card ends in checks that run without a human: `go vet`, `go test`,
  `gofmt -l`, plus the card's own.
- binstar is not tested until card E. Its facts come from the repo.

## Stages (each leaves every machine working)
Order revised 2026-12-01 after an independent review: hosts share one repo, so
nothing shared may depend on a binary a host does not have, and the rename is last.

1. **Brightness on deathstar, inside `duo`. DONE.** (`81f3c16`)
2. **`duo` safe on every Linux host. DONE, uncommitted.**
   - `duo/brightness.go` finds the panels (`findPanels`) instead of assuming the Duo's.
   - `install.sh` installs it everywhere; `base.lua` starts `duo watch` for every host.
   - dellstar and legion: static `hl.monitor` lines became `monDefaults`
     (`duo/monconf.go`, mirrored in `monitors-legacy.lua`); their host lua now
     `dofile`s `monitors.lua`.
3. **`duo mon conf [--hypr]`. DONE, uncommitted.**
   - `duo/monconf.go`: the rules, pure. `monitors.lua`: a shim with a 2s cap and
     an "ok" sentinel; `monitors-legacy.lua` is the fallback and the reference.
   - `duo/monconf_test.go`: Go and legacy Lua agree on 22 fake machines (every
     Duo case) and on the machine it runs on; the shim falls back when duo is
     missing, fails, is cut short, prints bad Lua, or hangs.

### Card A: layout and hotplug in Go (stage 4). DONE, live on deathstar, uncommitted
Applied 2026-12-01: `duo/monlayout.go`, `duo/hotplug.go`. `duo mon apply --settle`
is the old no-argument script (wait, apply, stuck check) and is what startup,
idle, the lid bind and powersave call; plain `apply` is the bare re-run. Not yet
seen live: a real plug event, and the wake path.

Replace `.config/hypr/scripts/monitor-layout.sh` (new path only: the block that
runs when the host lua mentions `monitors.lua`) and `monitor-watch.sh`.
- CLI, pure file edits plus one re-run of the shim: `duo mon save`,
  `duo mon scale <out> <n>`, `duo mon apply`.
  - `save`: same exclusions as the script (powersave refresh kept out, the
    built-in panels' line kept while rotated, mirrored or dark, unlit outputs
    keep their line).
  - `scale`: same neighbour shift (outputs chained to the right or bottom edge
    move by the size change), and eDP-1/eDP-2 scale as a pair.
  - Serialised with the layouts `.lock`, as today. `mon conf` still never takes it.
- Daemon: a goroutine on Hyprland's event socket (`.socket2.sock`) for
  `monitoradded`/`monitorremoved`, 0.5s debounce, then: wait until the kernel's
  connected set holds still 3s (max 15s), re-run the shim, repaint the wallpaper
  (`~/.scripts/menu/common/wallpaper.sh --current`), and the stuck-monitor
  snapshot the script does. Ignored while any output has DPMS off.
- Callers move in the same patch: `base.lua` (two start lines), `binds.lua`
  (lid switch), `scripts/idle`, `.scripts/powersave`, `common/Sys.qml` (scale),
  `common/Menu.qml` (save), `quickshell-lcars/Cmds.js`. Both scripts deleted.
- Where a caller cannot assume the binary (a host that has not rebuilt), it
  keeps working: the shim already falls back; a missing `duo` is a no-op, not an error.
- Checks: unit tests for the save and scale file transforms against the
  script's behaviour on the same input (run the script's awk on fixtures), for
  the debounce and settle logic with a fake clock, and for event parsing.

### Card B: config (part of stage 6, independent). DONE, applied, nothing reads it yet
New files only: `duo/config.go`, `duo/config_test.go`,
`.config/archangel/common.yaml`, `.config/archangel/binstar.yaml`.
- `common.yaml` then `<hostname>.yaml`, host wins, maps merge key by key, lists
  replaced whole. A section is on when its key is present (no `sections:` list).
- Hostname: `$HOSTNAME`, then `/etc/hostname`.
- A missing file is not an error. A broken one is: return it, with the file and
  line, and let the caller decide (the daemon will keep the last good config).
- Holds what is hard-coded today: `monDefaults`, the rotation table, the Duo
  keyboard's USB ids, the brightness step. Nothing reads it yet; card E wires it.
- Checks: merge cases, missing and broken files, and that the two yaml files
  load into the same values the Go constants have today.

### Card C: the kernel check (part of stage 5, independent). DONE, applied, nothing calls it yet
New files only: `duo/kcheck.go`, `duo/kcheck_test.go`.
- Pure: the rules `monRules` returns plus a sysfs root in, a list of findings out.
  Reads `/sys/class/drm/card*-<out>/{status,enabled,dpms}`, never hyprctl.
- Findings: wanted on but kernel has it disabled or dpms Off; wanted off but
  enabled; ghost (`disconnected` + `enabled`). Each with the known fix as text.
- Nothing calls it yet; card D wires it.
- Checks: table tests over fake sysfs trees, including the 2026-09-22 ghost.

### Card D: screen power and wiring the check (stage 5). DONE, live on deathstar, uncommitted
Applied 2026-12-01: `duo/dpms.go`, `duo/kwatch.go`. Added on review: the check
never re-applies when every wanted screen is dark at once (someone else turned
them off), and a record that says off while the kernel has had every screen on
for two ticks is dropped (Hyprland wakes screens on input by itself). Seen live:
off and on through the daemon, kernel and record agreeing. Not yet seen live: a
real fault, wake from suspend.

- `duo mon dpms on|off` through the daemon; `scripts/idle` generates hypridle
  lines that call it instead of `hyprctl dispatch` plus the layout script.
- After every apply and every 5s: run card C's check, re-apply once, re-check,
  then one `notify-send`. No retry loop until something changes.

### Card E: rename and cutover (stage 6, last, after A to D)
Split in two so the mechanical half can be checked by grep and tests alone:
- **E1, rename only. DONE, live on deathstar, uncommitted.** State moved from
  `~/.local/state/duo` to `archangel` on first start; old binary removed.
  Was: **E1, rename only.** Directory, module, binary, state and socket paths (with a
  one-time move of old state), every caller. CLI syntax unchanged.
- **E2, on top of E1. DONE, live on deathstar, uncommitted.** Changed on review:
  a broken config fails only `mon conf` (so the shim falls back); the daemon and
  every other command warn and run on the built-in defaults.
  Was: **E2, on top of E1.** The command tree from decision 5 and card B's config
  wired in, replacing the hard-coded tables.
`monitors-legacy.lua` stays until every host runs archangel: it is the fallback
for a host that pulled but has not rebuilt, and the tests' reference.

- `duo/` becomes `archangel/`; command tree from decision 5; card B's config
  wired in; state and socket paths renamed with a one-time move of old state.
- Callers: `binds.lua`, `Sys.qml`, `Bar.qml`, `ControlCenter.qml`, `Menu.qml`,
  `monitors.lua`, `.gitignore`, `Makefile`, `install.sh`, `base.lua`.
- `monitors-legacy.lua`, `duo/` and `plan-hostd.md` deleted.
- The binstar checklist below is run on the machine.

## Config notes from the review
- Enable a section by its key being present, not by a `sections:` list: with
  "lists replaced whole", a section added to common never reaches a host that
  has its own list.
- Say what a config error does (keep the last good layout, notify).
- `.config/archangel` must be in each `hosts/*` manifest or it is never linked.
- One hostname source (`$HOSTNAME`, then `/etc/hostname`).
- Homes needed for `monitors.lua`'s `DEFAULTS` and `ROTATION` tables.
- CLI the tree must still cover: `screen auto|toggle|status`,
  `brightness get|ext|refresh`, `kbd handshake`, `orientation`, targets
  `top|bottom|all`. `mon screen on|off` means the eDP-2 latch, not DPMS.

## binstar
- For now everything about binstar comes from this repo: `duo/`, `hosts/binstar.md`,
  `hosts/binstar-hardware-pass.md`, `.config/hypr/hosts/binstar.lua`.
- To be revisited later, on the machine. Until then binstar stays on `duo`, and
  rollback is one start line in `.config/hypr/hosts/binstar.lua`.
- Cutover checklist:
  - bottom panel off while the keyboard is docked, back on when lifted
  - manual sub screen on/off stays latched until dock or undock
  - layout presets: stacked, mirror, mirror-flip, top-only
  - rotation and auto-rotate
  - keyboard: handshake, Fn keys, backlight levels, blank on sleep, re-init on wake
  - brightness: both panels, lock together, externals, OSD
  - the bar and display page show all of the above

## Later tenants (not in this plan)
- `input`: custom-firmware bluetooth keyboards (battery, layer, profile).
- `power`: `.scripts/powersave`, the idle ladder.

## Open
- Exact YAML key names (stage 1).
- Freeing a ghost output without restarting Hyprland (carried from `plan-hostd.md`).
