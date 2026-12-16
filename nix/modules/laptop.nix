{ ... }:
{
  services.power-profiles-daemon.enable = true;

  services.logind.settings.Login = {
    HandleLidSwitch = "suspend";
    HandleLidSwitchExternalPower = "suspend";
  };

  # Hibernate: the swap partition and boot.resumeDevice come from disk.nix.
}
