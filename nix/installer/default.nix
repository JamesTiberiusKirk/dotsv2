# Installer ISO: minimal installation CD plus the prebuilt legion systems,
# a dots copy and `install-legion`. Built by ../build-iso.sh (needs --impure
# and DOTS_SRC, the dots snapshot made by that script).
{ config, lib, pkgs, modulesPath, hosts, ... }:
let
  dotsDir = builtins.getEnv "DOTS_SRC";
  dotsSrc = assert lib.assertMsg (dotsDir != "") "DOTS_SRC is empty, run build-iso.sh"; builtins.path {
    path = /. + dotsDir;
    name = "dots";
  };

  # One small env file per host, read by install-legion.
  hostEnv = name: h: pkgs.writeText "${name}.env" ''
    DISK_ID=${lib.escapeShellArg h.config.legion.install.diskId}
    MODEL=${lib.escapeShellArg h.config.legion.install.model}
    TOPLEVEL=${h.config.system.build.toplevel}
    DISKO=${h.config.system.build.diskoScript}
  '';

  install-legion = pkgs.writeShellApplication {
    name = "install-legion";
    runtimeInputs = with pkgs; [
      coreutils util-linux gnugrep gawk gnused findutils shadow
      config.system.build.nixos-install
    ];
    excludeShellChecks = [ "SC2154" "SC2153" ];
    text = builtins.readFile ./install-legion.sh;
  };
in
{
  imports = [ "${modulesPath}/installer/cd-dvd/installation-cd-minimal.nix" ];

  networking.hostName = "legion-installer";
  image.fileName = "legion-installer.iso";
  isoImage.squashfsCompression = "zstd -Xcompression-level 3";
  isoImage.makeEfiBootable = true;
  isoImage.makeUsbBootable = true;
  nixpkgs.hostPlatform = "x86_64-linux";

  environment.systemPackages = [ install-legion pkgs.git ];

  environment.etc = {
    "legion-install/dots".source = dotsSrc;
  } // lib.mapAttrs' (n: h: lib.nameValuePair "legion-install/${n}.env" { source = hostEnv n h; }) hosts;

  # Remote help: key only, same key as the installed system.
  services.openssh = {
    enable = true;
    openFirewall = true;
    settings = {
      PasswordAuthentication = lib.mkForce false;
      KbdInteractiveAuthentication = false;
      PermitRootLogin = lib.mkForce "prohibit-password";
    };
  };
  users.users.root.openssh.authorizedKeys.keys = [ (builtins.readFile ../ssh/binstar.pub) ];
  users.users.nixos.openssh.authorizedKeys.keys = [ (builtins.readFile ../ssh/binstar.pub) ];

  nix.settings.experimental-features = [ "nix-command" "flakes" ];
  system.stateVersion = "27.05";
}
