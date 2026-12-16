# VMs (replaces qemu-full, libvirt, virt-manager, edk2-ovmf on binstar).
{ pkgs, ... }:
{
  virtualisation.libvirtd = {
    enable = true;
    qemu = {
      package = pkgs.qemu;
      swtpm.enable = true;
    };
  };
  programs.virt-manager.enable = true;
  environment.systemPackages = with pkgs; [ virt-viewer ];
}
