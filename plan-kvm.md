# archangel KVM: switch monitor inputs between machines (plan, 2026-12-01)

Two (later three) machines are cabled to the same monitors at once. archangel
tells the monitors which machine to show. No hardware KVM box.
Replaces `.scripts/menu/deathstar/kvm-toggle.sh` (deleted).

## Measured on 2026-12-01 (deathstar + binstar, both monitors)
- Both monitors take "input source" over DDC, VCP feature `0x60`, the channel
  archangel already uses for brightness (`archangel/extbright.go`).
- Switch command: about 90ms. `ddcutil --bus N --skip-ddc-checks setvcp --noverify 60 0x..`
- A monitor answers DDC on an input it is NOT showing. Seen from both sides:
  binstar read the Acer's input while it showed deathstar, and deathstar read
  and switched both monitors back while they showed binstar. So every machine
  can both push the screens away and pull them back, alone.
- The kernel and Hyprland notice nothing: the output stays
  `connected/enabled/On`, same position, no window moves, no plug event.
- The MSI's USB hub follows its video input. Mouse receiver and webcam left
  deathstar within 5s of the switch and were back about 6s after the return.
- Keyboard is bluetooth, switched by hand. Not archangel's job.

Input map (VCP 0x60 values):

| monitor (identity)            | deathstar           | binstar             | other inputs          |
|-------------------------------|---------------------|---------------------|-----------------------|
| MSI `CND-MPG322UX24`          | DisplayPort-1 `0x0f`| DisplayPort-2 `0x10`| HDMI-1 `0x11`, HDMI-2 `0x12` |
| Acer `ACR-VG271U-116146ca`    | HDMI-2 `0x12`       | HDMI-1 `0x11`       | DisplayPort-1 `0x0f`  |

On deathstar the MSI is i2c bus 3 (connector DP-2), the Acer bus 2 (DP-1). Bus
numbers shuffle; the code must keep using the connector to bus map it has.

## Decisions (agreed)
1. **Sources are named by hostname**, so "here" needs no setting. Labels are
   only what the shell shows.
   ```yaml
   # .config/archangel/common.yaml (keyed by monitor identity, so it is the
   # same on every machine)
   mon:
     inputs:
       CND-MPG322UX24:
         deathstar: DisplayPort-1
         binstar: DisplayPort-2
       ACR-VG271U-116146ca:
         deathstar: HDMI-2
         binstar: HDMI-1
     input_labels:
       deathstar: pc
       binstar: laptop
   ```
   Input names are the MCCS ones (`DisplayPort-1`, `DisplayPort-2`, `HDMI-1`,
   `HDMI-2`, `DVI-1`, `DVI-2`, `VGA-1`), or a raw value like `0x1b`.
2. **Commands**
   ```
   archangel mon input status
   archangel mon input <connector|all> <host>
   archangel mon input here        every screen to this machine
   archangel mon input next        every screen to the next host in config order
   archangel mon input toggle      away when every screen is here, else back here
   ```
3. **No "give space away" (release) mode.** It was built, then dropped on
   review (2026-12-01) before it ever ran live: with every screen away it left
   a desktop with zero outputs, and a desktop has no panel to give the space
   to. A monitor showing another machine always stays in this machine's layout.
4. **Blank when nothing is left to look at.** When every screen this machine
   wants on is KNOWN to show another machine, and has for 8s, `dpms off` once.
   When one is KNOWN to be back, `dpms on` (which settles and applies).
   - A monitor that cannot be read decides nothing. In standby they read flaky,
     and treating that as "came back" lit the screens of an idle machine.
   - The 8s wait: a switch is written blind, and a monitor sent to a sleeping
     machine comes back by itself within seconds.
   - If something wakes the screens while they are away (a key press), they
     are blanked again.
5. **The daemon watches the inputs**, because another machine can pull a screen
   without this one doing anything. It reads VCP 0x60 of every configured,
   connected monitor every 5s, through the same worker that serialises
   brightness writes, and publishes the result. Not while the screens idle
   (a monitor in standby is left alone). `mon input status` and `toggle` ask
   the worker for a fresh read instead of trusting the last poll.
6. **Shell**: in the display page's monitors tab, under each monitor's scale
   row, a segmented selector `[ pc | laptop ]`; an `all` row at the bottom. A monitor with no inputs configured
   gets no selector.
7. **Keys and menu**: one key, `SUPER + SHIFT + I`, runs `mon input toggle`.
   Run menu entries for "bring here", "send to next" and one per host, so the
   feature survives a deleted bind.
8. The work Mac is out of scope for now: it has no archangel. It becomes one
   more line per monitor in the config once it has a way to send VCP 0x60.

## The contract between the daemon and the shell
New lines in `$XDG_RUNTIME_DIR/archangel/state`, appended after the existing
ones (the shell parses by first word and ignores words it does not know):
```
host <this hostname>
inputlabel <host> <label>              one per configured label
inputs <connector> <host>,<host>,...   hosts this monitor can show, config order
input <connector> <host>               what it shows now; `?` if unknown or unreadable
```
`inputs` and `input` appear only for connected externals that have an entry in
`mon.inputs`. Connector-keyed because the monitors tab rows are connectors.

## How this gets built
The cards below are the build instructions as they were handed out. Where they
mention `release`, `when_away`, `mon away` or two keys, the decisions above
win: that was removed or changed after review.

Same rules as `plan-archangel.md` ("How this gets built"): Sonnet agents, one
card each, each in a private copy of the repo, never in `~/.dots`; no
`hyprctl dispatch|eval|reload|keyword`, no DPMS, no `ddcutil setvcp`, no
`go install`, no sudo, no commits. The owning session reviews each patch,
applies it, and does every live test itself, with the user watching the screens.
K1 and K2 touch disjoint files and can run at the same time, because the state
format above is fixed.

### Card K1: the daemon and CLI (Go and YAML only). DONE, applied, live on deathstar, uncommitted
Read side seen live: `mon input status` and the state lines match the monitors.
Added on review: no input polling while the screens are idle-dark (a monitor in
standby is left alone); polling continues when they are dark because every
screen is away. No switch has been sent through archangel yet.

Files: `archangel/*.go`, `.config/archangel/common.yaml`. No QML, no Lua.
- Config (`config.go`): `mon.inputs` (identity -> host -> input), `mon.input_labels`,
  `mon.when_away` (`keep`|`release`, anything else is a config error). An input
  name table to VCP values plus raw `0x..`; an unknown name is a config error
  naming the file and line. Add the block from decision 1 to `common.yaml`.
- Request path: new lines on the existing daemon socket (`extbright.go`
  `handle`), executed by the existing worker so an input switch never shares an
  i2c bus with a brightness write. With no daemon the CLI does it directly, as
  `extSetPct` falls back to `extWriteDirect`.
- Reading: `ddcutil --bus N getvcp 60`, parse `sl=0x..`. Writing: one function,
  same flags as `ddcSet` (`--skip-ddc-checks`, `--noverify`).
- Poll every 5s inside the worker (a queued request like `refresh`), only for
  monitors with config. A failed read publishes `?` and never switches anything.
- `mon input here|next|<connector|all> <host>|status` and
  `mon away keep|release|status`, added to the `routes` table in `main.go`, to
  `usage()`, and to the set of commands that poke the daemon.
  - `here`: the host is `cfgHostname()`. A monitor with no entry for the target
    host is skipped with one stderr line, not an error for the whole command.
  - `next`: the host after this one in the first configured monitor's order,
    wrapping.
  - Order for a pull in `release` mode: clear the away mark and apply (so the
    output is enabled again) BEFORE sending the switch.
- `when_away`: state file `when-away` in the state dir overrides the YAML.
- `release` in the rules: the daemon writes
  `$XDG_RUNTIME_DIR/archangel/away` (one identity per line, monitors currently
  showing another host). `monRules` (pure, reads files only) turns those into
  `disabled` rules when the mode is `release`. `mon conf` must not run ddcutil.
- Blanking: on the transition to "every wanted-on screen is away", call the
  existing `dpmsDo(e, "off")`; on the transition back, `dpmsDo(e, "on")`. Once
  per transition, never on every poll. In `release` mode a released monitor is
  not "wanted on", so a laptop with its own panels never blanks.
- `publish.go`: the lines from the contract above.
- Tests: config parsing and errors; the name table; `here`/`next`/explicit
  target resolution as pure functions; the poll result to state lines; the
  away-file to `disabled` rule in `monRules` (keep vs release); the blank
  transition logic as a pure state machine (keep with one of two away, keep
  with all away, release, coming back, repeated polls do not re-fire); request
  parsing; the direct path with a fake `ddcutil` on PATH recording its
  arguments (same trick as the fake `hyprctl` in `monlayout_test.go`).
  The legacy-Lua parity tests must still pass: with no `away` file and
  `keep`, the rules are byte for byte what they are today.

### Card K2: the shell, binds and menu (QML and Lua only). DONE, applied, loads cleanly, uncommitted
Not clicked yet: the selector rows, the `all` row, the switch, the two keys,
the menu entries. Note for whoever applies QML next: the first reload after
adding the new inline component failed with "SourceRow is not a type" and the
same file loaded on a later reload; `touch shell.qml` forces a clean one.

Files: `.config/quickshell/common/Sys.qml`,
`.config/quickshell/bar/popouts/DisplayPopout.qml`,
`.config/quickshell/common/Menu.qml`, `.config/hypr/binds.lua`. No Go.
- `Sys.qml` `applyDuoState`: parse `host`, `away`, `inputlabel`, `inputs`,
  `input` into properties. Same care as the brightness rows: do not reassign a
  list the tab's Repeater is built from unless its contents changed (see the
  comments around `monitors` / `monScales` and `brightnessRows`), or an open
  panel loses its delegates mid-click.
- Functions that run the CLI: set one monitor's input, set all, set away mode.
  After a click, show the clicked segment at once (local echo), then let the
  next state update correct it, the way the scale pills do.
- `DisplayPopout.qml`, monitors tab: under each scale row whose connector has
  an `inputs` line, a segmented selector with one segment per host, labelled
  by `inputlabel` or the hostname, the current one lit. Reuse the scale pills'
  look and keyboard handling (arrows or h/l move a cursor, Return applies).
  Then an `all` row (lit only when every monitor agrees), then a `ToggleRow`
  "give space away" bound to the away mode. None of it shows when no monitor
  has inputs.
- `Menu.qml`: rows `display/screens/bring here`, `display/screens/send to next`,
  and `display/screens/to <label>` per host, only when inputs exist.
- `binds.lua`: `SUPER + I` and `SUPER + SHIFT + I` through `reg()`, with
  descriptions, in the group that holds the other display binds.
- Checks: `luac -p` on the Lua. No QML checker exists: re-read every changed
  line, keep braces balanced, and list each binding expression in the report
  so the reviewer can read them.

### Card K3: live (owning session, with the user)
- Apply K1, install, restart the daemon. `mon input status` matches the monitors.
- Acer away and back; MSI away and back (mouse and webcam follow); `here` and
  `next`; both away blanks deathstar, pulling back restores the layout.
- `release` on deathstar with one monitor away: windows move to the other
  screen, and come back on return. Does DDC still reach a monitor whose output
  Hyprland has disabled? If not, the "enable before switching" order in K1 is
  what saves the pull, and that gets confirmed here.
- Apply K2: selector, `all` row, switch, both keys, the menu entries.
- The other end: binstar needs today's archangel first (its cutover and
  checklist in `plan-archangel.md`), then the same checks from its side.

## Open
- Does the monitor's own input auto-select fight a switch when one machine
  sleeps? Not seen yet.
- Whether to blank a single away monitor in `keep` mode (per-output DPMS).
- The work Mac.

## Later ideas (not now)
- Switch on pointer movement: the daemon knows where each monitor points, so
  the pointer entering a screen that shows another machine could pull it here,
  or pushing the pointer off an edge could send that screen away. One catch to
  design around: the mouse hangs off the MSI's USB hub, so once the MSI is away
  the pointer is no longer on this machine to move.
