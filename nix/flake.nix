{
  description = "darthvader NixOS flake: legion + installer ISO";

  inputs = {
    nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";
    disko.url = "github:nix-community/disko";
    disko.inputs.nixpkgs.follows = "nixpkgs";
  };

  outputs = { self, nixpkgs, disko, ... }@inputs:
    let
      system = "x86_64-linux";
      mkHost = name: nixpkgs.lib.nixosSystem {
        inherit system;
        specialArgs = { inherit inputs; };
        modules = [ disko.nixosModules.disko ./hosts/${name} ];
      };
      hosts = {
        legion = mkHost "legion";
        legion-vm = mkHost "legion-vm";
      };
      # plain-nix hosts: nix/plain/<host>.nix is `pkgs: [ ... ]`
      plainDir = ./plain;
      plainHosts =
        if builtins.pathExists plainDir
        then nixpkgs.lib.mapAttrs' (f: _: nixpkgs.lib.nameValuePair (nixpkgs.lib.removeSuffix ".nix" f) f)
          (nixpkgs.lib.filterAttrs (f: t: t == "regular" && nixpkgs.lib.hasSuffix ".nix" f) (builtins.readDir plainDir))
        else { };
      plainSystems = [ "x86_64-linux" "aarch64-linux" "aarch64-darwin" ];
    in
    {
      packages = nixpkgs.lib.genAttrs plainSystems (sys:
        let pkgs = nixpkgs.legacyPackages.${sys}; in
        builtins.mapAttrs (host: f: pkgs.buildEnv {
          name = host;
          paths = import (plainDir + "/${f}") pkgs;
        }) plainHosts);

      nixosConfigurations = hosts // {
        # needs --impure and DOTS_SRC set, see build-iso.sh
        installer = nixpkgs.lib.nixosSystem {
          inherit system;
          specialArgs = { inherit inputs hosts; };
          modules = [ ./installer ];
        };
      };
    };
}
