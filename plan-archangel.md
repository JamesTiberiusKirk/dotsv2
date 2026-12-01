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

## Stages (each leaves every machine working)
Order revised 2026-12-01 after an independent review: binstar and deathstar
share one repo, so nothing shared may depend on a binary a host does not have,
and the rename moves to the end.

1. **Brightness on deathstar, inside `duo` as it is. DONE 2026-12-01.**
   - `duo/brightness.go`: no internal panel means the locked path, keys and
     `all` drive the externals. `duo/extbright.go`: no stepping from a failed read.
   - `common/Sys.qml`: `duoDaemon` (binary installed) picks the state file, not
     the hostname. `DisplayPopout.qml`: lock toggle follows it.
   - `install.sh`, `Makefile`, `hosts/deathstar.lua`: installed and started on deathstar.
2. **Binary on every Linux host** (dellstar, legion too), before any shared
   file depends on it. Their static `hl.monitor` lines move to saved layouts.
3. **`mon conf --hypr`.** `monitors.lua` logic moves to Go.
   - Shim: `timeout`, exit-status check, `pcall(load())`, and a last-good cache
     in the runtime dir so one failure cannot reset a good layout or hang Hyprland.
   - `mon conf` keeps writing `$XDG_RUNTIME_DIR/hypr-monitors` (read by
     `monitor-layout.sh` and LCARS `Cmds.js`) and never takes the layouts `.lock`.
   - Gate: old Lua and new command print the same rules. Needs an injectable
     root and fixture EDIDs, since deathstar has no eDP, lid or dock. EDID
     identity strings are the layout filenames: they must match byte for byte.
4. **Hotplug and layout.** Replaces `monitor-layout.sh` and `monitor-watch.sh`.
   Every caller moves in the same stage: `base.lua`, `binds.lua` (lid),
   `scripts/idle`, `.scripts/powersave`, `Sys.qml` (scale), `Menu.qml` (save),
   `quickshell-lcars/Cmds.js`, `menu/deathstar/kvm-toggle.sh`.
   Carried behaviour: 3s hotplug settle, ignore hotplug while screens are dark,
   neighbour shift on scale, save exclusions, stuck-monitor snapshot.
5. **Screen power and the kernel check.** `scripts/idle` asks the daemon for
   DPMS; sysfs check after every apply and on a timer, one retry, one notification.
6. **Rename to `archangel` and binstar cutover, together, last.** New command
   tree and YAML config land here. Callers to rename: `binds.lua`, `Sys.qml`,
   `Bar.qml`, `ControlCenter.qml`, `Menu.qml`, `monitors.lua`,
   `monitor-layout.sh`, `.gitignore`, `duo/lidlog.sh`, `Makefile`, `install.sh`.
   Then `duo/` and `plan-hostd.md` are deleted.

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
