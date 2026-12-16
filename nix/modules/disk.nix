# Disk layout (disko). Device by ID only, nvme0/nvme1 names can swap.
{ config, ... }:
let
  mountOpts = [ "compress=zstd" "noatime" ];
in
{
  disko.devices.disk.main = {
    type = "disk";
    device = config.legion.install.diskId;
    content = {
      type = "gpt";
      partitions = {
        ESP = {
          size = "1G";
          type = "EF00";
          content = {
            type = "filesystem";
            format = "vfat";
            mountpoint = "/boot";
            mountOptions = [ "umask=0077" ];
          };
        };
        # 34G: RAM 32G plus room for hibernate. Also sets boot.resumeDevice.
        swap = {
          size = "34G";
          content = {
            type = "swap";
            resumeDevice = true;
          };
        };
        root = {
          size = "100%";
          content = {
            type = "btrfs";
            extraArgs = [ "-f" ];
            subvolumes = {
              "@" = { mountpoint = "/"; mountOptions = mountOpts; };
              "@home" = { mountpoint = "/home"; mountOptions = mountOpts; };
              "@nix" = { mountpoint = "/nix"; mountOptions = mountOpts; };
              "@log" = { mountpoint = "/var/log"; mountOptions = mountOpts; };
              "@snapshots" = { mountpoint = "/.snapshots"; mountOptions = mountOpts; };
            };
          };
        };
      };
    };
  };

  fileSystems."/var/log".neededForBoot = true;
}
