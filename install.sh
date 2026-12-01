#!/bin/bash
# Converge this machine: packages, dots-link, services, snapshots.
# Run as your user from ~/.dots — install-system.sh runs it in the chroot,
# and it's idempotent, so rerun any time to repair/update.
set -euo pipefail

DOTS=$(dirname "$(readlink -f "$0")")
LISTS=$DOTS/.config/installed_packages
HOST=$(cat /etc/hostname)

[ "$(id -u)" != 0 ] || { echo "run as your user, not root"; exit 1; }

# `./install.sh extra-pkgs` — heavy optional stuff (extras.txt), on demand only
[ "${1-}" != extra-pkgs ] || exec yay -S --needed $(grep -v '^#' "$LISTS/extras.txt")

# ---- yay (built from AUR; makepkg refuses root, hence the user check above) ----
if ! command -v yay >/dev/null; then
  t=$(mktemp -d)
  git clone https://aur.archlinux.org/yay-bin.git "$t"
  (cd "$t" && makepkg -si --noconfirm)
  rm -rf "$t"
fi

# ---- Arch repos on top of Artix (discord, httpie, etc. live there) ----
if ! grep -q '^\[extra\]' /etc/pacman.conf; then
  sudo pacman -S --needed --noconfirm artix-archlinux-support
  grep -q 'geo.mirror.pkgbuild.com' /etc/pacman.d/mirrorlist-arch 2>/dev/null \
    || echo 'Server = https://geo.mirror.pkgbuild.com/$repo/os/$arch' | sudo tee -a /etc/pacman.d/mirrorlist-arch >/dev/null
  printf '\n[extra]\nInclude = /etc/pacman.d/mirrorlist-arch\n\n[multilib]\nInclude = /etc/pacman.d/mirrorlist-arch\n' | sudo tee -a /etc/pacman.conf >/dev/null
  sudo pacman-key --populate archlinux
  sudo pacman -Sy
fi

# ---- makepkg: build in RAM, all cores, skip package compression ----
sudo mkdir -p /etc/makepkg.conf.d
printf 'BUILDDIR=/tmp/makepkg\nMAKEFLAGS="-j$(nproc)"\nPKGEXT=".pkg.tar"\n' | sudo tee /etc/makepkg.conf.d/speed.conf >/dev/null

# ---- packages: common + fonts + per-host (pacman ones already done in chroot, --needed skips them) ----
files=$(ls "$LISTS/common.txt" "$LISTS/fonts.txt" "$LISTS/$HOST.txt" 2>/dev/null || true)
all=$(sort -u $files)
# only what is not satisfied yet, counting "provides": deathstar runs wezterm-git
# in place of wezterm, and asking pacman for wezterm again would offer to
# remove it (pacman -T prints the unsatisfied ones and exits non-zero)
all=$(pacman -T $all 2>/dev/null || true)
# repo packages first via pacman (one reliable batch), then AUR one at a time —
# yay aborts a whole transaction over one unresolvable AUR dep, and `yay -S -`
# (stdin mode) reopens /dev/tty which dies in a chroot, so: args only.
repo=$(echo "$all" | while read -r p; do pacman -Si "$p" >/dev/null 2>&1 && echo "$p"; done)
aur=$(comm -23 <(echo "$all") <(echo "$repo"))
# interactive by default so conflicts can be resolved at the prompt;
# install-system.sh sets DOTS_NOCONFIRM=1 for the unattended chroot run
[ -z "$repo" ] || sudo pacman -S --needed ${DOTS_NOCONFIRM:+--noconfirm} $repo
failed=
for p in $aur; do
  yay -S --needed --noconfirm "$p" || failed="$failed $p"
done
[ -z "$failed" ] || echo "WARN: AUR packages failed:$failed — rerun install.sh later"
# local PKGBUILDs: the same lists dots-link converges against, so a host-only
# entry stays host-only. Not every directory under pkgbuilds/ — one left behind
# after being dropped from a list should stop being built, not keep building.
# Names sort, so a build that another one depends on goes first.
builds=$(cat "$LISTS/pkgbuilds-common.txt" "$LISTS/pkgbuilds-$HOST.txt" 2>/dev/null \
  | sed 's/#.*//' | tr -d '[:blank:]' | grep . | sort -u || true)
for b in $builds; do
  d="$DOTS/pkgbuilds/$b"
  [ -f "$d/PKGBUILD" ] || { echo "WARN: $b listed but $d/PKGBUILD is missing"; continue; }
  (cd "$d" && makepkg -si --needed ${DOTS_NOCONFIRM:+--noconfirm}) || echo "WARN: $b failed"
done

# ---- login shell: zsh (arrives with the package pass; useradd left bash) ----
[ "$(getent passwd "$USER" | cut -d: -f7)" = /usr/bin/zsh ] || sudo chsh -s /usr/bin/zsh "$USER"

# ---- groups: video = backlight sysfs, input = hidraw (archangel's kbd handshake), docker = socket ----
for g in video input docker; do
  getent group "$g" >/dev/null || continue   # pkg missing -> group missing, don't abort
  id -nG "$USER" | grep -qw "$g" || sudo usermod -aG "$g" "$USER"
done

# ---- dots-link: build + link this host's manifest (go comes from the package pass) ----
export PATH=$PATH:$HOME/go/bin
(cd "$DOTS" && make install)
# archangel: the host daemon (brightness and monitor rules everywhere, the Duo's own
# hardware on binstar). Every host: shared hypr and quickshell files call it.
# not fatal: the keys and the dots-link sync below matter more, and sync builds it again
(cd "$DOTS" && make install-archangel) || echo "WARN: archangel did not build; run 'make install-archangel' in $DOTS later"
# DOTS_HOST: in the install chroot the kernel hostname is still the live ISO's
# ---- ssh: authorized_keys from GitHub ----
# sshd here is keys-only (see system/etc/runit/sv/sshd/run), so this file is the
# only way in. GitHub stays the single source of truth: revoke a key there and
# it's gone on the next converge. Never truncate on a failed fetch — an empty
# authorized_keys locks this host out of ssh entirely.
keys=$(curl -fsS https://github.com/JamesTiberiusKirk.keys) && [ -n "$keys" ] && {
  install -dm 0700 "$HOME/.ssh"
  printf '%s\n' "$keys" > "$HOME/.ssh/authorized_keys"
  chmod 600 "$HOME/.ssh/authorized_keys"
} || echo "WARN: could not fetch GitHub ssh keys — left ~/.ssh/authorized_keys as is"

DOTS_HOST=$HOST dots-link sync --remote --yes

# ---- first theme, if none applied yet: hyprland.lua requires the generated
# colors.lua, which only theme-apply writes (all its outputs are gitignored)
if [ ! -f "$DOTS/.config/hypr/colors.lua" ]; then
  "$DOTS/.scripts/theme-apply" dark \
    || echo "WARN: theme-apply failed — run ~/.scripts/theme-apply before starting Hyprland"
fi

# ---- system files (udev, elogind, runit sv) are host-scoped `system/` entries
# in hosts/$HOST, installed by the dots-link sync above ----
# package-shipped runit services (bluetoothd, cronie, ...) are `service` lines in hosts/*
# docker-runit ships the sv dir; link it but leave it down — start with `sv up docker`
if [ -d /etc/runit/sv/docker ]; then
  sudo touch /etc/runit/sv/docker/down
  sudo ln -sfn /etc/runit/sv/docker /etc/runit/runsvdir/default/
fi

# ---- keyd: the daemon only reads /etc/keyd, so link the repo config in ----
if [ -d /etc/keyd ] || sudo mkdir -p /etc/keyd; then
  sudo ln -sfn "$DOTS/.config/keyd/default.conf" /etc/keyd/default.conf
  sudo keyd reload 2>/dev/null || true
fi

# ---- DNS: stop tailscale mistaking Artix for a systemd box ----
# Arch's filesystem package ships `resolve` (systemd-resolved's NSS module) in
# the hosts line. Artix has no systemd, libnss_resolve.so does not exist, and the
# entry is dead — but tailscale reads it, concludes resolved is running, talks to
# a D-Bus name nobody owns, and MagicDNS silently never applies. Idempotent, so
# existing hosts pick it up on the next converge.
if grep -q '^hosts:.*resolve' /etc/nsswitch.conf; then
  sudo sed -i 's/^hosts:.*/hosts: files dns/' /etc/nsswitch.conf
  restart_net=1
fi
# and hand resolv.conf to openresolv so NetworkManager and tailscale arbitrate
# through it rather than overwriting each other's file
if [ ! -f /etc/NetworkManager/conf.d/rc-manager.conf ]; then
  sudo mkdir -p /etc/NetworkManager/conf.d
  printf '[main]\nrc-manager=resolvconf\n' | sudo tee /etc/NetworkManager/conf.d/rc-manager.conf >/dev/null
  restart_net=1
fi
# quickshell's NetworkManager client does not survive an NM restart, so this is
# deliberately left to the next reboot rather than bouncing the service here
[ -z "${restart_net:-}" ] || echo "note: DNS config changed — reboot (or restart NetworkManager + tailscale) to apply"

# ---- pam_gnome_keyring: auto-unlock the secret keyring at login (must be named "login") ----
grep -q pam_gnome_keyring.so /etc/pam.d/login || sudo sed -i \
  -e '/^session.*include.*system-local-login/a session  optional  pam_gnome_keyring.so auto_start' \
  -e '/^auth.*requisite.*pam_nologin.so/a auth     optional  pam_gnome_keyring.so' \
  /etc/pam.d/login
grep -q pam_gnome_keyring.so /etc/pam.d/passwd || sudo sed -i \
  '/^password.*include.*system-auth/a password optional  pam_gnome_keyring.so' \
  /etc/pam.d/passwd

# ---- snapper + bootable snapshots (omarchy-style, no btrfs quotas) ----
# snapper needs btrfs: skipped where root is something else (deathstar, ext4)
if [ "$(findmnt -no FSTYPE /)" = btrfs ]; then
  yay -S --needed --noconfirm snapper snap-pac limine-snapper-sync || true
  if ! sudo snapper list-configs 2>/dev/null | grep -q root; then
    sudo umount /.snapshots 2>/dev/null || true
    sudo rmdir /.snapshots 2>/dev/null || true  # create-config makes the subvol itself, dies if the dir exists
    sudo snapper --no-dbus create-config /
    # snapper recreates /.snapshots as a plain subvol; put our @snapshots back
    sudo btrfs subvolume delete /.snapshots 2>/dev/null || true
    sudo mkdir -p /.snapshots && sudo mount /.snapshots
    sudo snapper --no-dbus set-config QGROUP=  # ponytail: no quotas — omarchy #3922 hourly-freeze regression
  fi
fi

# ---- hyprland plugins (best effort — needs hyprland headers/session) ----
# Skipped on binstar for the same reason hypr/scripts/load-plugins.sh bails
# there: hyprglass stops layer surfaces (the quickshell bar) rendering at all on
# an output with a transform, so the bar vanishes when archangel(1) rotates to
# portrait. Without this guard a plain install.sh rerun re-enables and loads it.
if [ "$HOST" != binstar ] && command -v hyprpm >/dev/null; then
  hyprpm add https://github.com/hyprnux/hyprglass || true
  hyprpm enable hyprglass || true
fi

echo "done. log out/in (or reboot) for shell + services to settle."
