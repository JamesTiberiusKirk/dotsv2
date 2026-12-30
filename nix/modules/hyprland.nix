{ pkgs, lib, ... }:
let
  hyprglass = pkgs.callPackage ../pkgs/hyprglass.nix { };
  dynCursors = pkgs.hyprlandPlugins.hypr-dynamic-cursors;

  # The dots call `hyprpm reload` (.config/hypr/scripts/load-plugins.sh).
  # On NixOS the plugins are prebuilt, so reload just loads them.
  hyprpmShim = pkgs.writeShellScriptBin "hyprpm" ''
    case "''${1:-}" in
      reload)
        for so in ${hyprglass}/lib/libhyprglass.so ${dynCursors}/lib/libhypr-dynamic-cursors.so; do
          ${pkgs.hyprland}/bin/hyprctl plugin load "$so" >/dev/null 2>&1 || true
        done
        ;;
      # same layout as the real hyprpm, dots-link reads it
      list) printf 'Plugin %s\nenabled: true\n' hyprglass dynamic-cursors ;;
      *) echo "hyprpm shim: only 'reload' and 'list' exist on NixOS" >&2; exit 1 ;;
    esac
  '';

  # The dots call elogind's `loginctl suspend|hibernate|reboot|poweroff`.
  # systemd keeps those verbs in systemctl, so pass them on.
  loginctlShim = pkgs.writeShellScriptBin "loginctl" ''
    case "''${1:-}" in
      suspend|hibernate|hybrid-sleep|suspend-then-hibernate|reboot|poweroff|halt)
        exec ${pkgs.systemd}/bin/systemctl "$@" ;;
      *) exec ${pkgs.systemd}/bin/loginctl "$@" ;;
    esac
  '';
in
{
  programs.hyprland.enable = true;

  xdg.portal = {
    enable = true;
    extraPortals = [ pkgs.xdg-desktop-portal-gtk ];
  };

  # The dots start their own hypridle (-c ~/.local/state/idle/hypridle.conf).
  # The packaged user unit has no config and fails, so mask it.
  systemd.user.services.hypridle.enable = false;
  environment.sessionVariables.NIXOS_OZONE_WL = "1";

  # Lets `gsettings` find the desktop schemas (theme-apply sets dark mode and
  # the GTK theme through it).
  programs.dconf.enable = true;
  environment.sessionVariables.XDG_DATA_DIRS = [
    "${pkgs.gsettings-desktop-schemas}/share/gsettings-schemas/${pkgs.gsettings-desktop-schemas.name}"
  ];

  environment.systemPackages = [
    (lib.hiPrio hyprpmShim)
    (lib.hiPrio loginctlShim)
    pkgs.gtk3 # gtk-launch, the launcher starts every app with it
    hyprglass
    dynCursors
  ];
}
