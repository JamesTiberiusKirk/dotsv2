{ pkgs, lib, ... }:
{
  # Replaces system/etc/runit/sv/*

  # Same file the Arch hosts use, copied into nix/files.
  services.keyd.enable = true;
  environment.etc."keyd/default.conf".source = ../files/keyd-default.conf;

  services.tailscale.enable = true;

  # Key only. Port 22 open on the LAN for now.
  services.openssh = {
    enable = true;
    openFirewall = true;
    settings = {
      PasswordAuthentication = false;
      KbdInteractiveAuthentication = false;
      PermitRootLogin = "no";
    };
  };

  services.earlyoom = {
    enable = true;
    freeMemThreshold = 4;
    freeMemKillThreshold = 2;
    freeSwapThreshold = 100;
    freeSwapKillThreshold = 100;
    extraArgs = [
      "-r" "3600" "-p"
      "--prefer" "^(brave|chrome|gopls)$"
      "--avoid" "^(Hyprland|qs|pipewire|pipewire-pulse|wireplumber|Xwayland|gtmux|wezterm-gui|dbus-daemon|systemd|sshd|dockerd|containerd)$"
    ];
  };

  # ntpd is not ported: systemd-timesyncd is the default.
  # Cron jobs: see jobs.nix.
  # The quickshell bar reads battery and AC state through UPower.
  services.upower.enable = true;
  services.gvfs.enable = true;

  # VPN. The module turns on systemd-resolved for its DNS handling.
  services.mullvad-vpn = {
    enable = true;
    gui.enable = true;
  };

  # Snapshots of / (@ subvolume), same limits as /etc/snapper/configs/root on
  # binstar. The built-in cleanup timer is masked: the same cleanup runs from
  # the `snapper` job in jobs.nix so the bar shows its status.
  # Timeline keeps at most 10 hourly + 10 daily + 10 monthly + 10 yearly.
  services.snapper = {
    snapshotInterval = "hourly";
    snapshotRootOnBoot = false;
    configs.root = {
      SUBVOLUME = "/";
      FSTYPE = "btrfs";
      SPACE_LIMIT = "0.5";
      FREE_LIMIT = "0.2";
      BACKGROUND_COMPARISON = true;
      NUMBER_CLEANUP = true;
      NUMBER_MIN_AGE = 3600;
      NUMBER_LIMIT = "50";
      NUMBER_LIMIT_IMPORTANT = "10";
      TIMELINE_CREATE = true;
      TIMELINE_CLEANUP = true;
      TIMELINE_MIN_AGE = 3600;
      TIMELINE_LIMIT_HOURLY = "10";
      TIMELINE_LIMIT_DAILY = "10";
      TIMELINE_LIMIT_WEEKLY = "0";
      TIMELINE_LIMIT_MONTHLY = "10";
      TIMELINE_LIMIT_QUARTERLY = "0";
      TIMELINE_LIMIT_YEARLY = "10";
      EMPTY_PRE_POST_CLEANUP = true;
      EMPTY_PRE_POST_MIN_AGE = 3600;
    };
  };
  systemd.timers.snapper-cleanup.wantedBy = lib.mkForce [ ];

  # sched_ext scheduler, as on binstar (system/etc/runit/sv/scx). Favours
  # tasks that wake often and run short. If it dies the kernel falls back to
  # the stock scheduler. --autopower follows power-profiles-daemon.
  systemd.services.scx = {
    description = "sched_ext scheduler scx_lavd";
    wantedBy = [ "multi-user.target" ];
    serviceConfig = {
      ExecStart = "${pkgs.scx.rustscheds}/bin/scx_lavd --autopower";
      Restart = "always";
    };
  };

  # Keeps the desktop usable when a browser or AI agents go wild, port of
  # system/etc/runit/sv/resguard. Groups /browser (brave, 10G + 4G swap) and
  # /agents (claude, codex, gopls, 14G + 8G swap); past the swap cap the
  # kernel kills inside that group only. Also turns on the MGLRU thrash guard.
  systemd.services.resguard = {
    description = "cgroup memory caps for browser and agents";
    wantedBy = [ "multi-user.target" ];
    path = with pkgs; [ coreutils gnugrep procps ];
    serviceConfig.Restart = "always";
    script = ''
      echo 1000 >/sys/kernel/mm/lru_gen/min_ttl_ms || true
      R=/sys/fs/cgroup
      echo "+memory +cpu" >$R/cgroup.subtree_control || true
      grp() { mkdir -p $R/$1; echo $2 >$R/$1/memory.max; echo $3 >$R/$1/memory.swap.max; echo $4 >$R/$1/cpu.weight; }
      grp browser 10G 4G 100
      grp agents  14G 8G 50
      # name-based polling every 2s; a fork can run uncapped for up to 2s
      while :; do
        for r in 'browser brave' 'agents claude|codex|gopls'; do
          g=''${r%% *}
          for p in $(pgrep -x "''${r#* }"); do
            grep -q "^0::/$g\$" /proc/$p/cgroup 2>/dev/null || echo $p 2>/dev/null >$R/$g/cgroup.procs || true # process may be gone
          done
        done
        sleep 2
      done
    '';
  };

  hardware.bluetooth.enable = true;
  services.blueman.enable = true;

  # archangel uses ddcutil. Needs the i2c group (set in common.nix).
  hardware.i2c.enable = true;

  # Runtime PM on for PCI, from system/etc/udev/rules.d/92-runtime-pm.rules.
  # USB is left at the kernel default on purpose (Logitech receivers).
  services.udev.extraRules = ''
    ACTION!="remove", SUBSYSTEM=="pci", ATTR{power/control}="auto"

    # brightness without root, same as Arch's 90-brightnessctl.rules: archangel
    # writes the screen (video group), keyboard lights go to the input group
    ACTION=="add", SUBSYSTEM=="backlight", RUN+="${pkgs.coreutils}/bin/chgrp video /sys/class/backlight/%k/brightness", RUN+="${pkgs.coreutils}/bin/chmod g+w /sys/class/backlight/%k/brightness"
    ACTION=="add", SUBSYSTEM=="leds", RUN+="${pkgs.coreutils}/bin/chgrp input /sys/class/leds/%k/brightness", RUN+="${pkgs.coreutils}/bin/chmod g+w /sys/class/leds/%k/brightness"
  '';

  # archangel + dots-link need building once per user (go install).
  # Runs at first login, retries until the network is up.
  systemd.user.services.dots-go-install = {
    description = "go install archangel and dots-link";
    wantedBy = [ "default.target" ];
    unitConfig.ConditionPathExists = [ "%h/.dots/archangel" "!%h/go/bin/archangel" ];
    path = with pkgs; [ go git gcc ];
    serviceConfig = {
      Type = "oneshot";
      Restart = "on-failure";
      RestartSec = 30;
      ExecStart = pkgs.writeShellScript "dots-go-install" ''
        set -e
        cd "$HOME/.dots/archangel" && go install .
        cd "$HOME/.dots/dots-link" && go install .
      '';
    };
  };
}
