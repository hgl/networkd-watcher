pkgs:
pkgs.testers.runNixOSTest {
  name = "networkd-watcher";
  nodes.machine = { pkgs, ... }: {
    imports = [ ../modules/networkd-watcher.nix ];
    virtualisation.vlans = [ ];
    networking.useDHCP = false;
    boot.kernelModules = [ "veth" ];
    environment.systemPackages = [ pkgs.ethtool ];
    systemd.network = {
      enable = true;
      wait-online.enable = false;
      networks."10-uplink" = {
        matchConfig.Name = "uplink";
        networkConfig = {
          DHCP = "no";
          IPv6AcceptRA = false;
          LinkLocalAddressing = "no";
          KeepConfiguration = "yes";
        };
        address = [ "192.0.2.1/24" ];
      };
    };

    services.networkd-watcher = {
      enable = true;
      rules = {
        prefixes = {
          interfaces = [ "uplink" ];
          properties = [ "DYNAMIC_IPV6_ADDRS" ];
          script = pkgs.writeShellScript "record-address" ''
            echo "$IFINDEX:$DYNAMIC_IPV6_ADDRS" >> /run/addresses
          '';
        };
        offloads = {
          interfaces = [ "uplink" ];
          properties = [ "OPERATIONAL_STATE" ];
          script = pkgs.writeShellScript "enable-offloads" ''
            set -eu
            if [ "$OPERATIONAL_STATE" = routable ]; then
              ${pkgs.ethtool}/bin/ethtool -K "$IFACE" rx-udp-gro-forwarding on rx-gro-list off
            fi
            echo "$IFINDEX:$OPERATIONAL_STATE" >> /run/states
          '';
        };
        retry = {
          interfaces = [ "lo" ];
          properties = [ "CARRIER_STATE" ];
          script = pkgs.writeShellScript "fail-once" ''
            if ! test -e /run/tried; then
              touch /run/tried
              exit 1
            fi
            test -z "''${OLD_CARRIER_STATE+x}" && touch /run/recovered
          '';
        };
      };
    };
  };

  testScript = ''
    machine.start()
    machine.wait_for_unit("networkd-watcher.service")
    machine.wait_until_succeeds("grep -Fx 0: /run/addresses", timeout=10)
    machine.wait_until_succeeds("grep -Fx 0: /run/states", timeout=10)
    pid = machine.succeed("systemctl show --value -p MainPID networkd-watcher")

    def create_link() -> str:
        machine.succeed("ip link add uplink type veth peer name peer", "ip link set peer up")
        index = machine.succeed("cat /sys/class/net/uplink/ifindex").strip()
        machine.wait_until_succeeds(f"tail -1 /run/states | grep -Fx '{index}:routable'", timeout=15)
        machine.succeed("ethtool -k uplink | grep 'rx-udp-gro-forwarding: on'",
                        "ethtool -k uplink | grep 'rx-gro-list: off'")
        return index

    def latest(addresses: str) -> None:
        machine.wait_until_succeeds(f"tail -1 /run/addresses | grep -Fx '{index}:{addresses}'", timeout=8)

    first = "2001:db8:a::1/64"
    second = "2001:db8:b::1/64"

    with subtest("A late interface becomes routable and an independent failing hook retries"):
        index = create_link()
        machine.wait_until_succeeds("test -e /run/recovered", timeout=10)
        machine.succeed(f"ip -6 addr add {first} dev uplink preferred_lft 500 valid_lft 700 nodad")
        latest(first)

    with subtest("Renumbering and deprecation while the link stays routable"):
        states = machine.succeed("cat /run/states")
        machine.succeed(f"ip -6 addr add {second} dev uplink preferred_lft 700 valid_lft 900 nodad")
        latest(f"{second} {first}")
        machine.succeed(f"ip -6 addr change {second} dev uplink preferred_lft 0 valid_lft 900 nodad")
        latest(first)
        machine.succeed(f"ip -6 addr del {first} dev uplink")
        latest("")
        assert states == machine.succeed("cat /run/states")

    with subtest("Networkd downtime preserves the last state and recovery picks up changes"):
        machine.succeed(f"ip -6 addr add {first} dev uplink preferred_lft 400 valid_lft 700 nodad")
        latest(first)
        machine.succeed("systemctl stop 'systemd-networkd*.socket' systemd-networkd.service",
                        f"ip -6 addr del {first} dev uplink")
        machine.wait_until_succeeds("journalctl -b -u networkd-watcher | grep 'reading networkd state'", timeout=8)
        machine.fail("systemctl is-active systemd-networkd")
        latest(first)
        machine.succeed("systemctl start systemd-networkd")
        machine.wait_for_unit("systemd-networkd.service")
        latest("")

    with subtest("Link removal and recreation under the same name"):
        machine.succeed("ip link del uplink")
        machine.wait_until_succeeds("tail -1 /run/addresses | grep -Fx 0:", timeout=8)
        machine.wait_until_succeeds("tail -1 /run/states | grep -Fx 0:", timeout=8)
        assert create_link() != index
        assert pid == machine.succeed("systemctl show --value -p MainPID networkd-watcher")
  '';
}
