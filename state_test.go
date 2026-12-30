package main

import (
	"maps"
	"net/netip"
	"slices"
	"testing"
)

func TestDescribe(t *testing.T) {
	// The upstream delegation belongs to the DHCPv6 client. A downstream
	// address is an independent observation on a different link.
	links, err := parseLinks([]byte(`{"Interfaces":[
      {"Name":"wan","Index":4,"OperationalState":"routable","CarrierState":"carrier",
       "AdministrativeState":"configured","OnlineState":"online","IPv4AddressState":"routable",
       "Addresses":[{"Address":[192,0,2,15],"PrefixLength":24,"Flags":128}],
       "DHCPv6Client":{"Prefixes":[{"Prefix":[32,1,13,184,18,52,171,0,0,0,0,0,0,0,0,0],"PrefixLength":56}]}},
      {"Name":"down","Index":6,"OperationalState":"routable","IPv6AddressState":"routable",
       "Addresses":[
         {"Address":[32,1,13,184,18,52,171,2,0,0,0,0,0,0,0,1],"PrefixLength":64,"ConfigSource":"DHCP-PD",
          "Scope":0,"Flags":256,"PreferredLifetimeUSec":45163176,"ConfigState":"configured"},
         {"Address":[32,1,13,184,0,0,0,2,0,0,0,0,0,0,0,1],"PrefixLength":64,"Flags":32,"PreferredLifetimeUSec":0}
       ]}
    ]}`))
	if err != nil {
		t.Fatal(err)
	}
	wan, down := links["wan"], links["down"]
	if wan.index != 4 || wan.values["IPV4_ADDRS"] != "192.0.2.15/24" ||
		wan.values["PD_ADDRS"] != "2001:db8:1234:ab00::/56" ||
		wan.values["DYNAMIC_IPV6_ADDRS"] != "" ||
		wan.values["ADMINISTRATIVE_STATE"] != "configured" || wan.values["CARRIER_STATE"] != "carrier" ||
		wan.values["ONLINE_STATE"] != "online" || wan.values["IPV4_ADDRESS_STATE"] != "routable" {
		t.Errorf("upstream: %+v", wan)
	}
	if down.index != 6 || down.values["DYNAMIC_IPV6_ADDRS"] != "2001:db8:1234:ab02::1/64" ||
		down.values["PD_ADDRS"] != "" || down.values["IPV6_ADDRESS_STATE"] != "routable" {
		t.Errorf("downstream: %+v", down)
	}
}

func TestUsableAddresses(t *testing.T) {
	ip := func(s string) []byte { return netip.MustParseAddr(s).AsSlice() }
	a, b := ip("2001:db8:a::1"), ip("2001:db8:b::1")
	var zero, older, newer uint64 = 0, 100, 200
	l := link{OperationalState: "routable", Addresses: []address{
		{Address: a, PrefixLength: 64, PreferredLifetimeUSec: &older},
		{Address: b, PrefixLength: 64, PreferredLifetimeUSec: &newer},
		{Address: b, PrefixLength: 64, PreferredLifetimeUSec: &newer},
		{Address: ip("2001:db8:c::1"), PrefixLength: 64, Flags: permanent},
		{Address: ip("10.3.4.5"), PrefixLength: 24},
		{Address: ip("169.254.2.3"), PrefixLength: 16},
		{Address: ip("fd01::1"), PrefixLength: 64},
		{Address: ip("fe80::1"), PrefixLength: 64},
		{Address: ip("::1"), PrefixLength: 128},
	}}
	for _, bad := range []address{
		{Flags: tentative}, {Flags: dadFailed}, {Flags: deprecated}, {PreferredLifetimeUSec: &zero},
		{ConfigState: "configuring"}, {ConfigState: "configured,removing"}, {Scope: 253},
	} {
		bad.Address, bad.PrefixLength = ip("2001:db8:bad::1"), 64
		l.Addresses = append(l.Addresses, bad)
	}
	read := func() map[string]string {
		t.Helper()
		v, err := l.properties()
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	got := read()
	if got["IPV4_ADDRS"] != "" || got["IPV6_ADDRS"] != "2001:db8:a::1/64 2001:db8:b::1/64 2001:db8:c::1/64" ||
		got["DYNAMIC_IPV6_ADDRS"] != "2001:db8:b::1/64 2001:db8:a::1/64" {
		t.Fatalf("unexpected address set: %v", got)
	}
	slices.Reverse(l.Addresses)
	newer += 10
	if !maps.Equal(read(), got) {
		t.Fatal("reordering and renewal must be silent")
	}
	older += 200
	if read()["DYNAMIC_IPV6_ADDRS"] != "2001:db8:a::1/64 2001:db8:b::1/64" {
		t.Fatal("a different preferred prefix must change the order")
	}
}

func TestInvalidReports(t *testing.T) {
	for _, s := range []string{
		`{`, `{}`, `{"Interfaces":null}`, `{"Interfaces":[{}]}`,
		`{"Interfaces":[{"Index":1,"Name":"wan","Addresses":[{"Address":[0],"PrefixLength":32}]}]}`,
		`{"Interfaces":[{"Index":1,"Name":"wan","Addresses":[{"Address":[1,2,3,4],"PrefixLength":33}]}]}`,
		`{"Interfaces":[{"Index":1,"Name":"wan","DHCPv6Client":{"Prefixes":[{"Prefix":[1,2,3,4],"PrefixLength":24}]}}]}`,
	} {
		if _, err := parseLinks([]byte(s)); err == nil {
			t.Errorf("accepted %s", s)
		}
	}
	if v, err := parseLinks([]byte(`{"Interfaces":[]}`)); err != nil || len(v) != 0 {
		t.Errorf("empty snapshot: %v, %v", v, err)
	}
}
