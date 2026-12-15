self:
{ config, lib, pkgs, ... }:

let
  cfg = config.services.ent-worker;
  metadataPort = 7777;
  bridge = "ent0";
  tapPrefix = "bt";

  hostTools = with pkgs; [ coreutils iproute2 iptables nftables qemu-utils systemd util-linux ];

  entWithHostTools = pkgs.symlinkJoin {
    name = "ent-with-host-tools-${cfg.package.version}";
    paths = [ cfg.package ];
    nativeBuildInputs = [ pkgs.makeWrapper ];
    postBuild = ''
      wrapProgram $out/bin/ent --prefix PATH : ${lib.makeBinPath hostTools}
    '';
    meta.mainProgram = "ent";
  };

  units = pkgs.runCommand "ent-worker-units" { } ''
    ${lib.getExe cfg.package} worker write-units --data ${cfg.dataDir} $out/lib/systemd/system
  '';

  workerEnvironment = lib.filterAttrs (_: value: value != null) {
    ENT_RESERVED_MEMORY_MB = if cfg.reservedMemoryMB == null then null else toString cfg.reservedMemoryMB;
    ENT_RESERVED_DISK_GB = if cfg.reservedDiskGB == null then null else toString cfg.reservedDiskGB;
    ENT_SANDBOX_ALLOW_NETS = if cfg.sandboxAllowNets == [ ] then null else lib.concatStringsSep "," cfg.sandboxAllowNets;
  };
in
{
  options.services.ent-worker = {
    enable = lib.mkEnableOption "the ent worker, which runs ent sandboxes as Cloud Hypervisor microVMs on this machine";

    package = lib.mkOption {
      type = lib.types.package;
      default = self.packages.${pkgs.stdenv.hostPlatform.system}.ent;
      defaultText = lib.literalExpression "ent.packages.\${system}.ent";
      description = "The ent package whose binary runs the worker.";
    };

    dataDir = lib.mkOption {
      type = lib.types.str;
      default = "/var/lib/ent";
      description = "Where the worker keeps its identity, the hypervisor, base images and sandbox disks. Needs about 25 GB plus the sandboxes' disks.";
    };

    reservedMemoryMB = lib.mkOption {
      type = lib.types.nullOr lib.types.ints.positive;
      default = null;
      description = "Memory in MB that sandboxes never get. Defaults to 15% of the machine, at least 2 GB.";
    };

    reservedDiskGB = lib.mkOption {
      type = lib.types.nullOr lib.types.ints.positive;
      default = null;
      description = "Disk in GB under dataDir that sandboxes never get. Defaults to 5 GB.";
    };

    sandboxAllowNets = lib.mkOption {
      type = lib.types.listOf lib.types.str;
      default = [ ];
      example = [ "192.168.1.20" "192.168.50.0/24" ];
      description = "Private IPv4 addresses or CIDRs sandboxes may reach. Everything private is blocked otherwise.";
    };
  };

  config = lib.mkIf cfg.enable {
    assertions = [
      {
        assertion = pkgs.stdenv.hostPlatform.isLinux;
        message = "services.ent-worker needs Linux with KVM.";
      }
    ];

    environment.systemPackages = [ entWithHostTools ];

    systemd.packages = [ units ];

    systemd.services.ent-worker = {
      wantedBy = [ "multi-user.target" ];
      path = hostTools;
      environment = workerEnvironment;
      unitConfig.ConditionPathExists = "${cfg.dataDir}/worker.json";
    };

    systemd.paths.ent-worker = {
      wantedBy = [ "multi-user.target" ];
      pathConfig.PathExists = "${cfg.dataDir}/worker.json";
    };

    systemd.tmpfiles.rules = [ "d ${cfg.dataDir} 0700 root root -" ];

    boot.kernelModules = [ "tun" "bridge" ];
    boot.kernel.sysctl."net.ipv4.ip_forward" = 1;

    networking.firewall.interfaces.${bridge}.allowedTCPPorts = [ metadataPort ];

    networking.networkmanager.unmanaged = lib.mkIf config.networking.networkmanager.enable [
      "interface-name:${bridge}"
      "interface-name:${tapPrefix}*"
    ];

    systemd.network.networks."00-${bridge}-unmanaged" = lib.mkIf config.systemd.network.enable {
      matchConfig.Name = "${bridge} ${tapPrefix}*";
      linkConfig.Unmanaged = true;
    };
  };
}
