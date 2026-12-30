# networkd-watcher

Run a local command when a Linux interface changes. Use it to update a VPN
address pool, refresh DNS records, or configure a link when it becomes routable.
The daemon reads [systemd-networkd](https://www.freedesktop.org/software/systemd/man/latest/org.freedesktop.network1.html)
over the system bus and listens for kernel link and address notifications.

## NixOS

Import the flake's `nixosModules.default` alongside your networkd configuration.
This example records the current dynamic IPv6 addresses on a downstream link.

```nix
{ pkgs, ... }:
{
  systemd.network.enable = true;
  services.networkd-watcher = {
    enable = true;
    rules.record-addresses = {
      interfaces = [ "vpn0" ];
      properties = [ "DYNAMIC_IPV6_ADDRS" ];
      script = pkgs.writeShellScript "record-addresses" ''
        printf '%s\n' "$DYNAMIC_IPV6_ADDRS" > "/run/$IFACE.addresses"
      '';
    };
  };
}
```

The module runs hooks as root. Use trusted executables, absolute paths to
dependencies, and a rule directory writable only by the administrator.
Only pass addresses to commands as data. Hooks should be safe to repeat.

## Command line

Build on Linux with `go build .` or `nix build`. Run
`networkd-watcher /etc/networkd-watcher` in the foreground. The directory
contains pairs of files with matching names. For example, `notify.json`
selects the interfaces and properties for the executable `notify`.

```json
{
  "interfaces": ["eth0", "eth1"],
  "properties": ["OPERATIONAL_STATE", "IPV6_ADDRS"]
}
```

```sh
#!/bin/sh
printf '%s (%s) %s %s\n' "$IFACE" "$IFINDEX" "$OPERATIONAL_STATE" "$IPV6_ADDRS"
```

Make `notify` executable. Restart the daemon after changing the rules.
Invalid JSON, unknown properties and missing executables cause startup to fail.

## What a hook receives

A hook runs once for each configured interface after the first successful
snapshot. It runs again when a selected value or the interface index changes.
All selected values are provided together, even when only one changes.

* `IFACE` is the configured name. `IFINDEX` is the kernel interface index.
  An absent or deleted link has index `0` and empty property values.
* `OLD_<PROPERTY>` holds the previous value successfully delivered to this
  hook for this interface. It is absent on the first invocation.
* Address lists are space-separated CIDRs. An empty string means that the
  link currently has no matching addresses.

| Property | Meaning |
| --- | --- |
| `IPV4_ADDRS`, `IPV6_ADDRS` | Usable global-scope unicast addresses, excluding RFC 1918 and IPv6 unique-local addresses. |
| `DYNAMIC_IPV6_ADDRS` | IPv6 addresses without the kernel's permanent flag, longest preferred lifetime first. |
| `PD_ADDRS` | Delegated IPv6 prefixes in the upstream DHCPv6 lease. |
| `OPERATIONAL_STATE` | Networkd's link state, such as `routable` or `no-carrier`. |
| `ADMINISTRATIVE_STATE` | Configuration progress, such as `configuring` or `configured`. |
| `CARRIER_STATE`, `ONLINE_STATE` | Carrier and online status as reported by networkd. |
| `ADDRESS_STATE`, `IPV4_ADDRESS_STATE`, `IPV6_ADDRESS_STATE` | Aggregate address reachability, overall or per family. |

Address lists exclude tentative, deprecated and duplicate-address detection
failures. They do not establish public reachability. To allocate a VPN pool,
watch the downstream interface for a usable address. The upstream delegation
can arrive before networkd assigns a subnet to that link.

## How updates work

Networkd [emits D-Bus property changes](https://github.com/systemd/systemd/blob/v262.2/src/network/networkd-link.c#L2184-L2222)
when the aggregate link state changes. Replacing one IPv6 prefix with another
can leave the state `routable` throughout. The watcher also listens to the
[link and address events used by networkd](https://github.com/systemd/systemd/blob/v262.2/src/network/networkd-manager.c#L397-L425),
including address lifetime updates. It batches notifications for 100 ms,
then reads `org.freedesktop.network1.Manager.Describe`. A periodic read once
per minute covers missed notifications. A failed read preserves the last
state and triggers another read after two seconds.

Each rule runs serially across its interfaces. Rules run independently.
While a hook runs, only the latest snapshot is retained. A failed hook is
retried after five seconds with the latest data. Each attempt has a
five-minute timeout. These semantics suit commands that reconcile current
state. Short-lived intermediate transitions may be coalesced.

## Link settings and Tailscale

For the fixed [Tailscale UDP offload settings](https://tailscale.com/docs/reference/best-practices/performance),
[systemd.link](https://www.freedesktop.org/software/systemd/man/latest/systemd.link.html#GenericReceiveOffloadUDPForwarding=)
supports both options since systemd 260 on compatible devices.

```nix
systemd.network.links."10-uplink" = {
  matchConfig.OriginalName = "enp1s0";
  linkConfig = {
    GenericReceiveOffloadUDPForwarding = true;
    GenericReceiveOffloadList = false;
  };
};
```

If a command needs to run when the interface becomes routable, see the
`OPERATIONAL_STATE` hook in the [VM test](tests/watcher.nix). Use one
approach per interface. A matching `.link` file takes precedence over later
files, so merge these settings into an existing matching file if necessary.

## Migration and tests

The project was previously called `networkd-ipmon`. Change the executable
name and NixOS service to `networkd-watcher`. Rules using `IPV4_ADDRS`,
`IPV6_ADDRS` or `PD_ADDRS` still work. The older `watch` key is accepted as
an alias for `properties`. Hooks should handle a missing interface on startup
and expect the full set of selected properties on every invocation.

Run `go test -race ./...` and `go vet ./...` for local checks. Run
`nix flake check` with a Linux VM builder to exercise real networkd events,
hook retries, interface replacement and a networkd restart. The integration
tests use systemd 262.2.
