# nix/ (NixOS flake: legion, legion-vm, installer ISO)

- Hosts: `hosts/legion` (real), `hosts/legion-vm` (QEMU twin, no nvidia). Shared modules in `modules/base.nix`.
- Disk layout: `modules/disk.nix` (disko), target drive by ID in each host's `legion.install`.
- Build the ISO: `./build-iso.sh` (docker, volume `legion-nix`, result in `~/nixbuild`).
- On the booted stick: `sudo install-legion` (host legion) or `install-legion legion-vm` (VM only).
- Plugins: hyprglass derivation in `pkgs/`, `hyprpm` shim loads them for `load-plugins.sh`.
- Not ported: resguard, cron jobs, scx, heavy packages (see `modules/packages.nix`).
- Rebuild on the installed machine: `sudo nixos-rebuild switch --flake path:/home/darthvader/.dots/nix#legion`  (`path:` is needed because `nix/` is untracked in git, and a plain git flake ref cannot see untracked files).
