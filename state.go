package main

import (
	"cmp"
	"encoding/json"
	"fmt"
	"net/netip"
	"slices"
	"strings"
)

// The subset of org.freedesktop.network1.Manager.Describe that hooks can use.
// Address and Prefix are byte arrays in networkd's JSON, also on older releases.
type link struct {
	Name                string
	Index               int
	OperationalState    string
	AdministrativeState string
	CarrierState        string
	OnlineState         string
	AddressState        string
	IPv4AddressState    string
	IPv6AddressState    string

	Addresses    []address
	DHCPv6Client struct {
		Prefixes []struct {
			Prefix       []byte
			PrefixLength int
		}
	}
}

type address struct {
	Address               []byte
	PrefixLength          int
	Scope                 uint8
	Flags                 uint32
	ConfigState           string
	PreferredLifetimeUSec *uint64
}

type state struct {
	index  int
	values map[string]string
}

type snapshot map[string]state

// IFA_F_* from linux/if_addr.h, as exposed in networkd's Flags field.
const (
	dadFailed  = 0x08
	deprecated = 0x20
	tentative  = 0x40
	permanent  = 0x80
)

func (a address) usable() bool {
	if a.Scope != 0 || a.Flags&(dadFailed|deprecated|tentative) != 0 {
		return false
	}
	if a.PreferredLifetimeUSec != nil && *a.PreferredLifetimeUSec == 0 {
		return false
	}
	// networkd may still list an address while adding or removing it.
	// Older releases lack ConfigState. In that case use the kernel flags.
	if a.ConfigState == "" {
		return true
	}
	states := strings.Split(a.ConfigState, ",")
	return slices.Contains(states, "configured") && !slices.Contains(states, "removing")
}

func prefix(raw []byte, length int) (netip.Prefix, error) {
	addr, ok := netip.AddrFromSlice(raw)
	if !ok || length < 0 || length > addr.BitLen() {
		return netip.Prefix{}, fmt.Errorf("invalid prefix %v/%d", raw, length)
	}
	return netip.PrefixFrom(addr, length), nil
}

func addresses(list []string) string {
	slices.Sort(list)
	return strings.Join(slices.Compact(list), " ")
}

func (l link) properties() (map[string]string, error) {
	var ipv4, ipv6, pd, dynamic []string
	preferred := make(map[string]uint64)
	for _, a := range l.Addresses {
		if !a.usable() {
			continue
		}
		p, err := prefix(a.Address, a.PrefixLength)
		if err != nil {
			return nil, err
		}
		if !p.Addr().IsGlobalUnicast() || p.Addr().IsPrivate() {
			continue
		}
		if p.Addr().Is4() {
			ipv4 = append(ipv4, p.String())
			continue
		}
		cidr := p.String()
		ipv6 = append(ipv6, cidr)
		if a.Flags&permanent == 0 {
			dynamic = append(dynamic, cidr)
			if a.PreferredLifetimeUSec != nil {
				preferred[cidr] = *a.PreferredLifetimeUSec
			}
		}
	}
	// While two prefixes overlap, put the longest-preferred address first.
	// Compare the order, not the lifetimes themselves, across lease renewals.
	slices.SortFunc(dynamic, func(a, b string) int {
		return cmp.Or(cmp.Compare(preferred[b], preferred[a]), strings.Compare(a, b))
	})
	for _, a := range l.DHCPv6Client.Prefixes {
		p, err := prefix(a.Prefix, a.PrefixLength)
		if err != nil {
			return nil, err
		}
		if !p.Addr().Is6() {
			return nil, fmt.Errorf("expected an IPv6 delegated prefix, got %s", p)
		}
		pd = append(pd, p.Masked().String())
	}
	return map[string]string{
		"IPV4_ADDRS":           addresses(ipv4),
		"IPV6_ADDRS":           addresses(ipv6),
		"DYNAMIC_IPV6_ADDRS":   strings.Join(slices.Compact(dynamic), " "),
		"PD_ADDRS":             addresses(pd),
		"OPERATIONAL_STATE":    l.OperationalState,
		"ADMINISTRATIVE_STATE": l.AdministrativeState,
		"CARRIER_STATE":        l.CarrierState,
		"ONLINE_STATE":         l.OnlineState,
		"ADDRESS_STATE":        l.AddressState,
		"IPV4_ADDRESS_STATE":   l.IPv4AddressState,
		"IPV6_ADDRESS_STATE":   l.IPv6AddressState,
	}, nil
}

func parseLinks(data []byte) (snapshot, error) {
	var report struct{ Interfaces []link }
	if err := json.Unmarshal(data, &report); err != nil {
		return nil, err
	}
	if report.Interfaces == nil {
		return nil, fmt.Errorf("networkd returned no interface list")
	}
	links := make(snapshot, len(report.Interfaces))
	for _, l := range report.Interfaces {
		if l.Name == "" || l.Index <= 0 {
			return nil, fmt.Errorf("invalid networkd interface %q (index %d)", l.Name, l.Index)
		}
		values, err := l.properties()
		if err != nil {
			return nil, fmt.Errorf("%s: %w", l.Name, err)
		}
		links[l.Name] = state{index: l.Index, values: values}
	}
	return links, nil
}
