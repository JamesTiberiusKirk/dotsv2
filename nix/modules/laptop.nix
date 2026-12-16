{ ... }:
{
  services.power-profiles-daemon.enable = true;

  services.logind.settings.Login = {
    # tap opens the shell's power menu (binds.lua), holding still powers off
    HandlePowerKey = "ignore";
    HandlePowerKeyLongPress = "poweroff";
    HandleLidSwitch = "suspend";
    HandleLidSwitchExternalPower = "suspend";
  };

  # Hibernate: the swap partition and boot.resumeDevice come from disk.nix.
}
