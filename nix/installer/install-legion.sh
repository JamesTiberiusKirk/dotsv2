# install-legion [host]   host is legion (default) or legion-vm
# Wipes ONE drive, found by its ID, after checks and a typed YES.
# Everything before the YES only reads.

host=${1:-legion}
cfg=/etc/legion-install
log=/var/log/install-legion.log
user=darthvader
uid=1000
gid=100

exec > >(tee -a "$log") 2>&1

die() { printf '\nSTOP: %s\nNothing was written by this run.\n' "$*" >&2; exit 1; }
say() { printf '\n== %s\n' "$*"; }

wrote=0
dev=

# Leave the machine ready for a rerun: unmount /mnt, swap off on the target only.
# TERM every process that still has /mnt as cwd, root or an open file
# (a killed nixos-install leaves its nix copy running). Not this script.
stop_mnt_users() {
  local p pid l t
  for p in /proc/[0-9]*; do
    pid=${p#/proc/}
    [ "$pid" = "$$" ] && continue
    for l in "$p/cwd" "$p/root" "$p"/fd/*; do
      t=$(readlink "$l" 2>/dev/null) || continue
      case "$t" in
        /mnt|/mnt/*) kill -TERM "$pid" 2>/dev/null || true; break ;;
      esac
    done
  done
}

cleanup() {
  for _ in $(seq 1 30); do
    umount -R /mnt 2>/dev/null || true
    mountpoint -q /mnt || break
    stop_mnt_users
    sleep 1
  done
  if [ -n "$dev" ]; then
    swapon --noheadings --raw --show=NAME 2>/dev/null | grep -F "$dev" | while read -r s; do
      swapoff "$s" 2>/dev/null || true
    done || true
  fi
}
on_exit() {
  rc=$?
  if [ "$rc" -ne 0 ] && [ "$wrote" -eq 1 ]; then
    cleanup
    printf '\nFAILED (exit %s) after the wipe started, so the drive may be half written.\n' "$rc" >&2
    if mountpoint -q /mnt; then
      printf '/mnt is still mounted: run "umount -R /mnt", then the same command again. Log: %s\n' "$log" >&2
    else
      printf 'The target is unmounted. Run the same command again to start over. Log: %s\n' "$log" >&2
    fi
  fi
}
# a signal must end in a nonzero exit so on_exit sees a failure (bash gives $?=0 otherwise)
trap 'exit 143' TERM INT HUP
trap on_exit EXIT

[ "$(id -u)" -eq 0 ] || die "run as root (sudo install-legion)"
[ -r "$cfg/$host.env" ] || die "unknown host '$host'"
# shellcheck disable=SC1090
. "$cfg/$host.env"
[ -d /sys/firmware/efi ] || die "not booted in UEFI mode"

say "Drives in this machine"
lsblk -o NAME,SIZE,MODEL,SERIAL,FSTYPE,MOUNTPOINTS

say "Target for host '$host'"
echo "ID: $DISK_ID"
[ -e "$DISK_ID" ] || die "target drive ID not found"
dev=$(readlink -f "$DISK_ID")
[ "$(lsblk -dno TYPE "$dev")" = disk ] || die "target is not a whole disk"

model=$(lsblk -dno MODEL "$dev")
[[ "$model" == *"$MODEL"* ]] || die "target model is '$model', expected it to contain '$MODEL'"

if lsblk -nr -o FSTYPE "$dev" | grep -qiE 'ntfs|bitlocker'; then
  die "target holds NTFS or BitLocker, looks like a Windows drive"
fi
if lsblk -nr -o MOUNTPOINTS "$dev" | grep -q .; then
  die "something on the target is mounted or used as swap"
fi

size=$(lsblk -dno SIZE "$dev")
say "Target is OK"
echo "$DISK_ID"
echo "  model: $model   size: $size   now at: $dev"
echo
echo "Everything on this drive will be ERASED."
printf 'Type YES to continue: '
read -r answer || answer=
[ "$answer" = YES ] || die "answer was not YES"

printf 'Password for %s: ' "$user" >&2
read -r -s pw1 || pw1=
echo >&2
printf 'Again: ' >&2
read -r -s pw2 || pw2=
echo >&2
[ -n "$pw1" ] || die "empty password"
[ "$pw1" = "$pw2" ] || die "passwords differ"

wrote=1
say "Partition, format, mount (disko)"
"$DISKO"
mountpoint -q /mnt || { echo "disko did not mount /mnt" >&2; exit 1; }

say "Install system"
nixos-install --system "$TOPLEVEL" --no-root-passwd --no-channel-copy --root /mnt

say "Set password"
home=/mnt/home/$user
if ! grep -q "^$user:" /mnt/etc/shadow; then
  echo "user $user missing from the installed system" >&2; exit 1
fi
printf '%s:%s\n' "$user" "$pw1" | chpasswd --root /mnt
unset pw1 pw2

say "Dots and links"
mkdir -p "$home"
# keep modes (scripts need their exec bit), drop store ownership
cp -a --no-preserve=ownership "$cfg/dots/." "$home/.dots"
chmod -R u+rwX "$home/.dots"
while IFS= read -r line; do
  entry=$(echo "$line" | sed 's/^[[:space:]]*//; s/[[:space:]]*$//')
  case "$entry" in ''|'#'*|system/*|'service '*) continue ;; esac
  if [ ! -e "$home/.dots/$entry" ]; then
    echo "skip (not in dots): $entry"; continue
  fi
  mkdir -p "$(dirname "$home/$entry")"
  if [ -e "$home/$entry" ] || [ -L "$home/$entry" ]; then
    echo "skip (exists): $entry"; continue
  fi
  ln -s "/home/$user/.dots/$entry" "$home/$entry"
done < "$home/.dots/hosts/legion"
chown -R -h "$uid:$gid" "$home"

say "Unmount"
sync
cleanup

say "Done"
echo "Installed '$host'. Remove the USB stick and reboot."
echo "Log: $log"
