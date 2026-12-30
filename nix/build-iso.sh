#!/bin/sh
# Build the installer ISO from the host (needs docker and the volume legion-nix).
# Result: $WORK/legion-installer.iso and .sha256. Does not touch the repo.
set -eu

here=$(cd "$(dirname "$0")" && pwd)
repo=$(dirname "$here")
WORK=${WORK:-$HOME/nixbuild}
VOLUME=${VOLUME:-legion-nix}
mkdir -p "$WORK"

# 1. Dots snapshot: clean clone of the committed state, origin on GitHub,
#    then the working nix/, plan-nixos.md, hosts/legion and .profile on top.
#    SKIP_SNAPSHOT=1 reuses an existing $WORK/dots-snapshot (copied from elsewhere).
snap=$WORK/dots-snapshot
if [ -z "${SKIP_SNAPSHOT:-}" ]; then
  rm -rf "$snap"
  git clone -q --no-hardlinks "$repo" "$snap"
  git -C "$snap" remote set-url origin "$(git -C "$repo" remote get-url origin)"
  rm -rf "$snap/nix"
  cp -a "$here" "$snap/nix"
  cp "$repo/plan-nixos.md" "$snap/plan-nixos.md"
  cp "$repo/hosts/legion" "$snap/hosts/legion"
  cp "$repo/.profile" "$snap/.profile"
fi

# 2. Build inside the nix container. nix/ is mounted read-write for flake.lock.
rm -f "$WORK/legion-installer.iso" "$WORK/legion-installer.iso.sha256"
# DOCKER_EXTRA: e.g. "--cpuset-cpus 0-2" to limit CPUs
# shellcheck disable=SC2086
docker run --rm -m 10g ${DOCKER_EXTRA:-} -v "$VOLUME":/nix -v "$here":/src -v "$WORK":/work \
  -e DOTS_SRC=/work/dots-snapshot \
  -e NIX_CONFIG="experimental-features = nix-command flakes
sandbox = false" \
  -w /src nixos/nix sh -c '
    set -eu
    out=$(nix build --impure --no-link --print-out-paths \
      "path:/src#nixosConfigurations.installer.config.system.build.isoImage")
    cp "$out"/iso/*.iso /work/legion-installer.iso
    cd /work && sha256sum legion-installer.iso > legion-installer.iso.sha256
    chown 1000:1000 /work/legion-installer.iso /work/legion-installer.iso.sha256 /src/flake.lock
  '
ls -l "$WORK/legion-installer.iso"
cat "$WORK/legion-installer.iso.sha256"
