# Which drive the installer may wipe for this host. Used by disk.nix and
# by install-legion (model is a substring check).
{ lib, ... }:
{
  options.legion.install = {
    diskId = lib.mkOption {
      type = lib.types.str;
      description = "Target drive, /dev/disk/by-id path.";
    };
    model = lib.mkOption {
      type = lib.types.str;
      description = "Substring the target drive model must contain.";
    };
  };
}
