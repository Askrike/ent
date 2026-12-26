{
  description = "ent: self-hostable cloud sandboxes for coding agents";

  inputs.nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";

  outputs = { self, nixpkgs }:
    let
      systems = [ "x86_64-linux" "aarch64-linux" "x86_64-darwin" "aarch64-darwin" ];
      forEachSystem = build: nixpkgs.lib.genAttrs systems (system: build nixpkgs.legacyPackages.${system});

      workerModuleCheck = pkgs:
        let
          machine = nixpkgs.lib.nixosSystem {
            modules = [
              self.nixosModules.worker
              {
                nixpkgs.hostPlatform = pkgs.stdenv.hostPlatform.system;
                boot.loader.grub.enable = false;
                fileSystems."/" = { device = "none"; fsType = "tmpfs"; };
                system.stateVersion = nixpkgs.lib.trivial.release;
                services.ent-worker.enable = true;
              }
            ];
          };
        in
        pkgs.runCommand "ent-worker-module-check"
          {
            evaluatedSystem = builtins.unsafeDiscardStringContext machine.config.system.build.toplevel.drvPath;
            systemdUnits = machine.config.environment.etc."systemd/system".source;
          } ''
          test -e "$systemdUnits/ent-worker.service"
          test -e "$systemdUnits/multi-user.target.wants/ent-worker.service"
          touch "$out"
        '';
    in
    {
      packages = forEachSystem (pkgs: rec {
        ent = pkgs.callPackage ./deploy/nixos/package.nix {
          version = self.shortRev or self.dirtyShortRev or "dev";
        };
        default = ent;
      });

      checks = forEachSystem (pkgs:
        { ent = self.packages.${pkgs.stdenv.hostPlatform.system}.ent; }
        // nixpkgs.lib.optionalAttrs pkgs.stdenv.hostPlatform.isLinux {
          worker-module = workerModuleCheck pkgs;
        });

      nixosModules.worker = import ./deploy/nixos/worker.nix self;
      nixosModules.default = self.nixosModules.worker;
    };
}
