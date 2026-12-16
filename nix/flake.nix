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
    in
    {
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
