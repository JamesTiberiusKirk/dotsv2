# NixOS trial on the Legion (plan, 2026-12-14)

Goal: find out if NixOS suits us. Pass = later move every Linux host to
NixOS, Mac gets plain Nix, servers maybe after. No machine changes until
the Legion trial is done.

## Status (2026-12-16, 14:20) - RESUME HERE
NixOS is installed and in daily use on the Legion. Wi-Fi address `.74`, cable
`.73`, login `darthvader`. Windows drive checked identical before and after.

**Done:** full package parity, launcher, power menu, keychain, dark mode, Brave
on Wayland with the profile copied over, wallpapers, Bluetooth, Wi-Fi, dots
pushed and synced.

**Waiting on the user**
- Add the Legion's new SSH key to GitHub.
- Switch to the newest build (brightness permission, fastfetch):
  `sudo nixos-rebuild switch --flake path:/home/darthvader/.dots/nix#legion`
  then `sudo udevadm trigger -c add -s backlight -s leds`.
- Choose: keep the greetd login box, or plain tty + `hyprx` (hyprx must not
  start its own pipewire on NixOS).

**Not tested yet:** sound by ear, brightness keys, suspend, hibernate, Windows
boot via F12, a Steam game, charge limit.

**Next**
- dots-link: apply nix config as part of `sync`.
- Link Pictures and Documents to OpenCloud once it has finished syncing.
- Delete `~/.dots-before-sync` and the `Brave-Browser.before-copy` profile.
- Self-hosted Brave sync (sync-lite) on the server, undecided.
- Wipe the installer stick, it holds the full dots history.

Route: stock nixpkgs unstable Hyprland 0.57.2, disko, systemd-boot, trimmed
packages, NVIDIA-only graphics. Card J replaces cards A to G.

## Fixed (agreed)
- Legion: AMD CPU + NVIDIA hybrid laptop, now Arch/systemd.
- Two drives. One Windows, **never touched**. One Linux, gets NixOS.
- Must work: gaming (Steam/Proton), suspend, hibernate.
- Flakes from day one. Flake lives in `~/.dots/nix/`.
- Shared modules + per-host files (common, nvidia, gaming, laptop).
- Dots stay plain files linked by `dots-link`. No home-manager.
- On NixOS, `dots-link` does links + git sync only. System files,
  services and packages come from the flake.

## Decisions taken without asking
- nixpkgs **unstable** (rolling like Arch; Lua Hyprland config needs a
  recent Hyprland).
- Gaming set: Steam, GE-Proton, gamemode, gamescope. Heroic/Lutris later.
- Cron jobs skipped for the trial. `hosts/legion` lists none today.
- `pkgbuilds/qt6-*` skipped for the trial (QML dev tooling only).
- `.config/installed_packages/legion.txt` ignored: stale (caja, bbswitch).
  The trial package list starts from `common.txt` + `fonts.txt`.

## Open points (to discuss, one at a time)
1. Where we test the flake before the Legion exists (Nix on binstar?).
2. Disk setup: disko (disk layout in Nix) vs manual commands.
3. Bootloader: systemd-boot vs Limine (what other hosts use).
4. Hyprland + plugins: nixpkgs vs upstream flake; hyprglass packaging.
5. Package scope: all of `common.txt` vs a small trial set.

## Legion facts (measured 2026-12-16 over ssh)
- Legion 5P 15ARH05H (82GU), Ryzen 7 4800H, RTX 2060 6GB, 32GB RAM,
  1080p 144Hz panel, UEFI.
- Profile: `nixos-hardware` `lenovo-legion-15arh05h`. It sets the bus IDs:
  AMD `PCI:6:0:0`, NVIDIA `PCI:1:0:0`.
- AMD GPU not visible to Linux: BIOS looks set to NVIDIA-only. Hybrid needs
  the BIOS switched first. Confirm the AMD bus ID then.
- **Windows drive, never touch:** Samsung 970 EVO Plus 1TB (also holds the
  689G `Shared` partition).
- **Linux drive:** LITEON CX2-8B512 512GB. 1G EFI partition (664M free) +
  btrfs (`@ @home @log @pkg @.snapshots`), 126G free.
- nvme0/nvme1 names can swap between boots. Install target by ID only:
  `/dev/disk/by-id/nvme-CX2-8B512-Q11_NVMe_LITEON_512GB_TW02345GLOH006C701LX`
- Runs Arch + i3 on X11 from the old `~/.cfg` dots repo. No `~/.dots`.
  Our Hyprland setup is untested on this NVIDIA card.
- NVIDIA driver today: 590.48.01, open module, video memory kept on suspend.
- Swap 16G. Hibernate wants about 32G.
- `ideapad_laptop` is blacklisted on Arch, which hides the battery charge
  limit. Do not copy that blacklist to NixOS.

### Arch boot trap
- Arch GRUB lives only in the fallback slot `EFI/BOOT` of the EFI partition.
- Installing systemd-boot there overwrites that slot, so Arch stops booting.
- Before any side by side install: copy Arch GRUB to its own folder and add
  a boot entry for it.

### Backups: done (2026-12-16)
- OpenCloud `Backups/legion-2026-12-16`: `blog`, `FyrmForgeDocs`, `gox`,
  old `addresses.md`.
- Already in OpenCloud before: `Documents`, Pictures.
- `fintrack`: `migration` branch pushed to GitHub.
- `Etar-Calendar`: copied to binstar `~/src/ws/Etar-Calendar`. The
  `feature/month-widget` branch is still not on GitHub.
- User does not care about the rest of the Legion's Linux drive:
  `corne-conf`, `stackr`, `serverconfig`, `test-site`, `fintrack.db`,
  `Documents.old`, Downloads, Videos, game saves.

---

## Phases
0. **Hardware dump** (you, on the Legion): read-only info command.
1. **Repo prep** (cards A, B, C): harmless on Artix, merged before install.
2. **Flake** (cards D, E, F, G): builds green before install day.
3. **Install day** (you + me, runbook H).
4. **Bring-up**: `dots-link sync`, Hyprland, quickshell, archangel.
5. **Trial checklist** (I): a week of real use, then verdict.

---

## Task cards

### A. dots-link: NixOS mode
- Detect NixOS: `/etc/NIXOS` exists.
- On NixOS skip: `system/` copies, `service` lines, package installs,
  local PKGBUILD builds, hyprpm plugins.
- Keep: links, git sync, archangel build.
- Files: `dots-link/env.go`, `dots-link/system.go`, `dots-link/pkgs.go`,
  `dots-link/sync.go`. Update `dots-link/SPEC.md`.
- One unit test for the skip logic (inject the NixOS check, no real FS).
- Done when: `go test ./...` green, behaviour on Artix unchanged.

### B. Shebangs
- `#!/bin/bash`, `#!/bin/zsh`, `#!/usr/bin/python*` to
  `#!/usr/bin/env <x>`. 13 files.
- Skip `archive/`, `pkgbuilds/`, generated files.
- Done when: `grep -rI '^#!/bin/bash' --exclude-dir={.git,archive,pkgbuilds}`
  is empty and the touched scripts still run on binstar.

### C. Hardcoded `/usr` paths (report only)
- 35 files in `.config` + `.scripts` mention `/usr/bin`, `/usr/share`,
  `/usr/lib`.
- Output: table in this file, one row per hit: file, line, used on legion
  (yes/no), breaks on NixOS (yes/no), suggested fix.
- No edits. Fixes come after review.

### D. Package mapping
- Map every entry in `common.txt` + `fonts.txt` to a nixpkgs name.
- Output: `nix/packages-map.md`: arch name, nix name, or `MISSING` /
  `NOT NEEDED` (base, base-devel, dkms, yay, pacman tools...).
- Source of truth: search.nixos.org or `nix search` (point 1 decides).

### E. Flake skeleton
```
nix/
  flake.nix          inputs: nixpkgs (unstable), nixos-hardware
  modules/
    common.nix       user, locale, network, audio, packages from D
    hyprland.nix     Hyprland, portal, plugins (point 4)
    nvidia.nix       driver (open module), modesetting,
                     powerManagement (suspend services)
    gaming.nix       steam, proton-ge, gamemode, gamescope
    laptop.nix       power profiles, lid, hibernate (resume device)
    services.nix     keyd, sshd, tailscale, earlyoom, bluetooth
                     (replaces system/etc/runit/sv/*)
  hosts/
    legion/
      default.nix    imports above + prime offload, busIds TODO
      hardware-configuration.nix   generated on install day
```
- Port the udev rule `system/etc/udev/rules.d/92-runtime-pm.rules` into
  `services.udev.extraRules`.
- archangel needs `hardware.i2c.enable` + user in `i2c` group (ddcutil).
- Bus IDs, model profile, swap size left as clearly marked TODOs.
- Done when: card G check passes.

### F. Local packages
- `wl-screenrec`, `librepods`: use nixpkgs if there, else a derivation
  in `nix/pkgs/`.
- Hyprland plugins from `.config/installed_packages/hyprpm.txt`:
  `dynamic-cursors` (nixpkgs has it), `hyprglass` (needs a derivation).
- `.config/hypr/scripts/load-plugins.sh` must load plugins from the
  Nix path on NixOS, hyprpm on Artix.

### G. Build check
- `nix/check.sh`: build every host's system (`...toplevel`), then
  `nix flake check`.
- Optional VM boot of legion via `nixos-rebuild build-vm`.
- Done when: green on whatever machine point 1 picks.

### H. Install day runbook (human, not a subagent)
1. Dump hardware (phase 0), fill the TODOs in E, rebuild G green.
2. Boot NixOS ISO. `lsblk -o NAME,SIZE,MODEL`. Name the Windows drive out
   loud. Target only the Linux drive.
3. Partition + format (point 2), generate `hardware-configuration.nix`.
4. `nixos-install --flake ~/.dots/nix#legion`.
5. Boot. Clone dots, `dots-link sync`.
6. Check the Windows drive still boots from the F12 menu.

### I. Trial checklist
- Hyprland + quickshell + archangel start, screens right.
- NVIDIA: `nvidia-smi` works, a game runs on the dGPU (offload).
- MUX/dGPU-only BIOS mode: try once.
- Suspend + wake x5 (lid and menu), game open during one.
- Hibernate + resume x3.
- Steam: one native game, one Proton game.
- Break something on purpose, roll back from the boot menu.
- Windows still boots.
- Verdict: go / no go for the other hosts.

### J. Installer USB (2026-12-16)
Goal: boot the stick, run one command, type YES, get a working Legion.

**Config fixes in `nix/`**
- Inputs: nixpkgs unstable, disko (follows nixpkgs). Commit a `flake.lock`
  to disk. Drop `nixos-hardware`: its 15ARH05H profile forces hybrid
  graphics and the AMD GPU is off in the BIOS. Drop `prime` too.
- `nix/hosts/legion/disk.nix` (disko), device by ID only:
  `/dev/disk/by-id/nvme-CX2-8B512-Q11_NVMe_LITEON_512GB_TW02345GLOH006C701LX`
  GPT: 1G EFI at `/boot`, 34G swap partition used for hibernate resume,
  rest btrfs (`@ @home @nix @log @snapshots`, zstd, noatime).
- Real `hardware-configuration.nix`: nvme, xhci_pci, ahci, usb_storage,
  sd_mod, btrfs, kvm-amd, AMD microcode, redistributable firmware.
- Access: binstar's `~/.ssh/id_ed25519.pub` authorised for darthvader, sshd
  key-only, port 22 open on the LAN for now.
- systemd-boot, 10 generations max. `stateVersion` 27.05.
- `programs.nix-ld` + `services.envfs` (scripts use `/bin/bash`, `/usr/bin`).
- keyd: use `.config/keyd/default.conf` (copy into `nix/`).
- Charge limit: keep `ideapad_laptop` available.
- Login: greetd + tuigreet starting Hyprland, plus polkit agent + keyring.
- Plugins: hyprglass derivation (v matching Hyprland 0.57.2) and
  dynamic-cursors. Load from the Nix path without editing `.config/hypr`:
  put a `hyprpm` shim on PATH whose `reload` does `hyprctl plugin load`.
- Packages: what the dots call plus daily apps. Leave out heavy or odd ones
  (texlive, freecad, dotnet, orca-slicer, displaylink, minikube, howdy...)
  and list them in a comment.

**Dots**
- The stick carries a clean clone of the repo's committed state (origin set
  to GitHub) with the working `nix/`, `plan-nixos.md`, `hosts/legion` on top.
- Installer puts it in `/home/darthvader/.dots` and makes the links listed in
  `hosts/legion` itself. `dots-link sync` is not NixOS-ready, do not run it.
- A first-login user service runs `go install` for archangel + dots-link.

**Installer command `install-legion`**
- Prints every drive. Stops unless: target ID exists, model has LITEON, no
  NTFS on it, nothing on it mounted. Never names any other drive.
- Needs a typed YES, then password (twice) before wiping.
- disko, `nixos-install` from the system already on the stick, set password,
  dots, links. Log on screen. Any failure stops it with a clear message.
- Live system runs sshd with binstar's key, for remote help.

**Proof before the stick is written**
- Full Legion system builds in Docker.
- VM run with two blank NVMe drives through a `legion-vm` test host: installs,
  boots, SSH works, links exist, second drive's checksum unchanged.
- Installer refuses when the target ID is missing or holds NTFS.
