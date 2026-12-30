# Test twin of legion for QEMU: same modules, no nvidia, QEMU NVMe target.
{ ... }:
{
  imports = [
    ./hardware-configuration.nix
    ../../modules/base.nix
  ];

  legion.install = {
    diskId = "/dev/disk/by-id/nvme-QEMU_NVMe_Ctrl_VMTARGET0001";
    model = "QEMU NVMe";
  };

  # same name as legion so the hypr host overlay (hosts/legion.lua) loads
  networking.hostName = "legion";
}
