# greetd + tuigreet -> Hyprland, with polkit agent and keyring.
{ pkgs, ... }:
let
  # Hyprland's own start helper. Sources ~/.profile for PATH (.scripts etc).
  # The polkit agent needs a running compositor, so a background loop waits
  # for the wayland socket and then starts it.
  session = pkgs.writeShellScript "hypr-session" ''
    [ -r "$HOME/.profile" ] && . "$HOME/.profile"
    (
      for _ in $(seq 1 120); do
        sock=$(ls "$XDG_RUNTIME_DIR"/wayland-[0-9] 2>/dev/null | head -n1)
        if [ -n "$sock" ]; then
          export WAYLAND_DISPLAY=$(basename "$sock")
          exec ${pkgs.hyprpolkitagent}/libexec/hyprpolkitagent
        fi
        sleep 0.5
      done
    ) &
    # PAM starts and unlocks the keyring, but that daemon quits after 2 minutes
    # unless something claims it. This claims it.
    /run/wrappers/bin/gnome-keyring-daemon --start --components=secrets >/dev/null 2>&1 || true
    exec ${pkgs.hyprland}/bin/start-hyprland
  '';
in
{
  services.greetd = {
    enable = true;
    # keeps boot messages off the tuigreet box (tty input, no vt switching)
    useTextGreeter = true;
    settings.default_session = {
      command = "${pkgs.tuigreet}/bin/tuigreet --time --remember --cmd ${session}";
      user = "greeter";
    };
  };

  security.polkit.enable = true;
  # gives hyprlock its own PAM service
  programs.hyprlock.enable = true;
  services.gnome.gnome-keyring.enable = true;
  security.pam.services.greetd.enableGnomeKeyring = true;
}
