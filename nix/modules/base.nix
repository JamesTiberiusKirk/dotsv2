# Everything shared by legion and legion-vm. Host files add disk id,
# hardware config and (legion only) nvidia.
{ ... }:
{
  imports = [
    ./install-target.nix
    ./disk.nix
    ./common.nix
    ./boot.nix
    ./packages.nix
    ./hyprland.nix
    ./login.nix
    ./gaming.nix
    ./laptop.nix
    ./services.nix
    ./virtualisation.nix
    ./jobs.nix
  ];
}
