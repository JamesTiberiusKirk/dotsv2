{ ... }:
{
  imports = [
    ./hardware-configuration.nix
    ../../modules/base.nix
    ../../modules/nvidia.nix
  ];

  legion.install = {
    diskId = "/dev/disk/by-id/nvme-CX2-8B512-Q11_NVMe_LITEON_512GB_TW02345GLOH006C701LX";
    model = "LITEON";
  };

  networking.hostName = "legion";

  # BIOS is NVIDIA-only (AMD GPU off), so no prime. Revisit if hybrid is switched on.
}
