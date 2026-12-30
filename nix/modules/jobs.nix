# Housekeeping jobs. The dots UI (quickshell Jobs.qml, LCARS Systems.qml) lists
# /etc/cron.{hourly,weekly}/job-*, reads /var/lib/jobs/<name>.status written by
# /usr/local/bin/job, and runs the job script for "run now". So the scripts and
# the wrapper keep the Arch paths; systemd timers replace cronie.
# Dropped vs binstar: pacman-cache, yay-cache. nix-gc takes their place.
{ ... }:
let
  hourly = [ "disk-usage" "snapper" "go-cache" ];
  weekly = [ "docker-cache" "nix-gc" ];
  jobFile = sched: name: {
    "cron.${sched}/job-${name}" = {
      source = ../files/jobs/job-${name};
      mode = "0755";
    };
  };
  jobUnit = sched: name: {
    "job-${name}" = {
      description = "Job ${name}";
      serviceConfig = {
        Type = "oneshot";
        ExecStart = "/etc/cron.${sched}/job-${name}";
      };
    };
  };
  jobTimer = sched: name: {
    "job-${name}" = {
      wantedBy = [ "timers.target" ];
      timerConfig = {
        OnCalendar = sched;
        Persistent = true;
        RandomizedDelaySec = "5min";
      };
    };
  };
  all = map (n: { s = "hourly"; inherit n; }) hourly ++ map (n: { s = "weekly"; inherit n; }) weekly;
  merge = f: builtins.foldl' (a: j: a // f j.s j.n) { } all;
in
{
  security.polkit.extraConfig = builtins.readFile ../files/jobs/49-dots-jobs.rules;
  environment.etc = merge jobFile;
  systemd.services = merge jobUnit;
  systemd.timers = merge jobTimer;
  systemd.tmpfiles.rules = [
    "d /var/lib/jobs 0755 root root -"
    "d /usr/local/bin 0755 root root -"
    "L+ /usr/local/bin/job - - - - ${../files/jobs/job}"
  ];
}
