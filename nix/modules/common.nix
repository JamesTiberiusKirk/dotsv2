{ pkgs, ... }:
{
  nix.settings.experimental-features = [ "nix-command" "flakes" ];
  nixpkgs.config.allowUnfree = true;

  users.users.darthvader = {
    isNormalUser = true;
    uid = 1000;
    shell = pkgs.zsh;
    extraGroups = [ "wheel" "video" "audio" "input" "i2c" "networkmanager" "docker" "libvirtd" "kvm" ];
    openssh.authorizedKeys.keys = [ (builtins.readFile ../ssh/binstar.pub) ];
  };
  # No password here on purpose. install-legion sets it at install time.
  programs.zsh.enable = true;

  time.timeZone = "Europe/London";
  i18n.defaultLocale = "en_GB.UTF-8";

  networking.networkmanager.enable = true;

  # Dots scripts use /bin/bash, /usr/bin/python3 and prebuilt binaries.
  programs.nix-ld.enable = true;
  services.envfs.enable = true;

  security.rtkit.enable = true;
  services.pipewire = {
    enable = true;
    alsa.enable = true;
    alsa.support32Bit = true;
    pulse.enable = true;
    wireplumber.enable = true;
  };

  virtualisation.docker.enable = true;
  # Garbage collection runs from modules/jobs.nix (weekly job). This only
  # hardlinks identical files in the store.
  nix.settings.auto-optimise-store = true;
}
