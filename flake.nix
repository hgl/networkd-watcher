{
  inputs.nixpkgs.url = "github:NixOS/nixpkgs/nixpkgs-unstable";

  outputs =
    { self, nixpkgs, ... }:
    let
      inherit (nixpkgs) lib;
      forDevSystems = lib.genAttrs [
        "aarch64-darwin"
        "aarch64-linux"
        "x86_64-linux"
      ];
    in
    {
      nixosModules = {
        networkd-watcher = ./modules/networkd-watcher.nix;
        default = self.nixosModules.networkd-watcher;
      };
      packages =
        lib.genAttrs (builtins.filter (lib.hasSuffix "-linux") lib.systems.flakeExposed)
          (system: {
            networkd-watcher = nixpkgs.legacyPackages.${system}.callPackage ./pkgs/networkd-watcher.nix { };
            default = self.packages.${system}.networkd-watcher;
          });
      checks = forDevSystems (system: {
        watcher = import ./tests/watcher.nix nixpkgs.legacyPackages.${system};
      });
      overlays.default = final: _: {
        networkd-watcher = final.callPackage ./pkgs/networkd-watcher.nix { };
      };
      formatter = forDevSystems (system: nixpkgs.legacyPackages.${system}.nixfmt);
      devShells = forDevSystems (system: {
        default =
          let
            pkgs = nixpkgs.legacyPackages.${system};
          in
          pkgs.mkShellNoCC { packages = [ pkgs.go ]; };
      });
    };
}
