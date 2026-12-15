{
  description = "ent: self-hostable cloud sandboxes for coding agents";

  inputs.nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";

  outputs = { self, nixpkgs }:
    let
      systems = [ "x86_64-linux" "aarch64-linux" "x86_64-darwin" "aarch64-darwin" ];
      forEachSystem = build: nixpkgs.lib.genAttrs systems (system: build nixpkgs.legacyPackages.${system});
    in
    {
      packages = forEachSystem (pkgs: rec {
        ent = pkgs.callPackage ./deploy/nixos/package.nix {
          version = self.shortRev or self.dirtyShortRev or "dev";
        };
        default = ent;
      });

      nixosModules.worker = import ./deploy/nixos/worker.nix self;
      nixosModules.default = self.nixosModules.worker;
    };
}
