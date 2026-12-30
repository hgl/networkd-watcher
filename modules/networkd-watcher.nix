{
  config,
  pkgs,
  lib,
  ...
}:
let
  cfg = config.services.networkd-watcher;
  rulesDir = pkgs.linkFarm "networkd-watcher-rules" (
    lib.concatLists (
      lib.mapAttrsToList (name: rule: [
        {
          name = "${name}.json";
          path = pkgs.writeText "${name}.json" (builtins.toJSON { inherit (rule) interfaces properties; });
        }
        {
          inherit name;
          path = rule.script;
        }
      ]) cfg.rules
    )
  );
in
{
  options.services.networkd-watcher = {
    enable = lib.mkEnableOption "networkd-watcher";
    package = lib.mkOption {
      type = lib.types.package;
      default = pkgs.callPackage ../pkgs/networkd-watcher.nix { };
      defaultText = lib.literalExpression "pkgs.callPackage ../pkgs/networkd-watcher.nix { }";
      description = "The networkd-watcher package to use.";
    };
    rules = lib.mkOption {
      default = { };
      type = lib.types.attrsOf (
        lib.types.submodule {
          options = {
            interfaces = lib.mkOption {
              type = lib.types.nonEmptyListOf lib.types.nonEmptyStr;
              description = "Interface names to monitor, including links that appear after startup.";
            };
            properties = lib.mkOption {
              type = lib.types.nonEmptyListOf (
                lib.types.enum [
                  "IPV4_ADDRS"
                  "IPV6_ADDRS"
                  "DYNAMIC_IPV6_ADDRS"
                  "PD_ADDRS"
                  "OPERATIONAL_STATE"
                  "ADMINISTRATIVE_STATE"
                  "CARRIER_STATE"
                  "ONLINE_STATE"
                  "ADDRESS_STATE"
                  "IPV4_ADDRESS_STATE"
                  "IPV6_ADDRESS_STATE"
                ]
              );
              description = "Properties to watch and pass to the hook.";
            };
            script = lib.mkOption {
              type = lib.types.path;
              description = "Executable to run once per interface on startup and when its watched state changes.";
            };
          };
        }
      );
      description = "Named networkd-watcher hooks.";
    };
  };

  config = lib.mkIf cfg.enable {
    assertions = [
      {
        assertion = cfg.rules != { };
        message = "networkd-watcher needs at least one rule.";
      }
    ];
    systemd.services.networkd-watcher = {
      description = "Dispatch systemd-networkd link and address changes";
      wants = [ "systemd-networkd.service" ];
      after = [
        "dbus.service"
        "systemd-networkd.service"
      ];
      wantedBy = [ "multi-user.target" ];
      serviceConfig = {
        ExecStart = "${cfg.package}/bin/networkd-watcher ${rulesDir}";
        Restart = "on-failure";
        RestartSec = 2;
        NoNewPrivileges = true;
      };
    };
  };
}
