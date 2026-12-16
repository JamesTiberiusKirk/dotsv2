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
      list) ${pkgs.hyprland}/bin/hyprctl plugin list ;;
      *) echo "hyprpm shim: only 'reload' and 'list' exist on NixOS" >&2; exit 1 ;;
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

  environment.systemPackages = [
    (lib.hiPrio hyprpmShim)
    hyprglass
    dynCursors
  ];
}
