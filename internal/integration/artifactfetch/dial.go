// Copyright 2026 Arctel.net
// SPDX-License-Identifier: AGPL-3.0-only

// Package artifactfetch validates public network targets and downloads deployment artifacts.
package artifactfetch

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"net/url"
	"strings"
	"unicode"

	"golang.org/x/net/idna"
)

var (
	// ErrBlockedTarget identifies a target rejected by the public network policy.
	ErrBlockedTarget  = errors.New("artifact request target is not a public address")
	errResolveTarget  = errors.New("could not resolve artifact target")
	errDialTarget     = errors.New("could not connect to artifact target")
	publicIPv6Prefix  = netip.MustParsePrefix("2000::/3")
	nonPublicPrefixes = []netip.Prefix{
		netip.MustParsePrefix("0.0.0.0/8"),
		netip.MustParsePrefix("10.0.0.0/8"),
		netip.MustParsePrefix("100.64.0.0/10"),
		netip.MustParsePrefix("127.0.0.0/8"),
		netip.MustParsePrefix("169.254.0.0/16"),
		netip.MustParsePrefix("172.16.0.0/12"),
		netip.MustParsePrefix("192.0.0.0/24"),
		netip.MustParsePrefix("192.0.2.0/24"),
		netip.MustParsePrefix("192.88.99.0/24"), // deprecated 6to4 relay anycast
		netip.MustParsePrefix("192.168.0.0/16"),
		netip.MustParsePrefix("198.18.0.0/15"),
		netip.MustParsePrefix("198.51.100.0/24"),
		netip.MustParsePrefix("203.0.113.0/24"),
		netip.MustParsePrefix("224.0.0.0/4"),
		netip.MustParsePrefix("240.0.0.0/4"),
		netip.MustParsePrefix("::/128"),
		netip.MustParsePrefix("::1/128"),
		netip.MustParsePrefix("::ffff:0:0/96"),
		netip.MustParsePrefix("64:ff9b::/96"),
		netip.MustParsePrefix("100::/64"),
		netip.MustParsePrefix("2001::/32"),
		netip.MustParsePrefix("2001:db8::/32"),
		netip.MustParsePrefix("2002::/16"),
		netip.MustParsePrefix("3fff::/20"),
		netip.MustParsePrefix("fc00::/7"),
		netip.MustParsePrefix("fe80::/10"),
		netip.MustParsePrefix("ff00::/8"),
	}
)

// Resolver resolves hosts for public artifact downloads.
type Resolver interface {
	LookupNetIP(context.Context, string, string) ([]netip.Addr, error)
}

// ValidateTarget checks the request URL and rejects targets with non-public addresses.
func ValidateTarget(ctx context.Context, target *url.URL, targetResolver Resolver, allowHTTP bool) error {
	if target == nil || target.User != nil || target.Fragment != "" || target.Opaque != "" || target.Hostname() == "" {
		return ErrBlockedTarget
	}
	isHTTPS := strings.EqualFold(target.Scheme, "https")
	isAllowedHTTP := allowHTTP && strings.EqualFold(target.Scheme, "http")
	if !isHTTPS && !isAllowedHTTP {
		return ErrBlockedTarget
	}
	_, err := resolvePublicIPs(ctx, targetResolver, target.Hostname())
	return err
}

// PublicDialer connects to a validated address without repeating an unchecked DNS lookup.
func PublicDialer(
	targetResolver Resolver,
	directDial func(context.Context, string, string) (net.Conn, error),
) func(context.Context, string, string) (net.Conn, error) {
	return func(ctx context.Context, network string, address string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(address)
		if err != nil {
			return nil, errResolveTarget
		}
		addresses, err := resolvePublicIPs(ctx, targetResolver, host)
		if err != nil {
			return nil, err
		}
		for _, resolved := range addresses {
			if !ipMatchesNetwork(resolved, network) {
				continue
			}
			connection, dialErr := directDial(ctx, network, net.JoinHostPort(resolved.String(), port))
			if dialErr == nil {
				return connection, nil
			}
		}
		return nil, errDialTarget
	}
}

func resolvePublicIPs(ctx context.Context, targetResolver Resolver, host string) ([]netip.Addr, error) {
	if strings.Contains(host, "%") {
		return nil, ErrBlockedTarget
	}
	// Resolve internationalized hosts in the same form as net/http's transport.
	if strings.IndexFunc(host, func(r rune) bool { return r > unicode.MaxASCII }) >= 0 {
		var err error
		host, err = idna.Lookup.ToASCII(host)
		if err != nil {
			return nil, errResolveTarget
		}
	}
	if literal, err := netip.ParseAddr(host); err == nil {
		if !isPublicIP(literal) {
			return nil, ErrBlockedTarget
		}
		return []netip.Addr{literal}, nil
	}
	if targetResolver == nil {
		return nil, errResolveTarget
	}
	addresses, err := targetResolver.LookupNetIP(ctx, "ip", host)
	if err != nil || len(addresses) == 0 {
		return nil, errResolveTarget
	}
	for _, address := range addresses {
		if !isPublicIP(address) {
			return nil, ErrBlockedTarget
		}
	}
	return addresses, nil
}

func isPublicIP(address netip.Addr) bool {
	if !address.IsValid() || address.Zone() != "" {
		return false
	}
	address = address.Unmap()
	if !address.IsGlobalUnicast() {
		return false
	}
	if address.Is6() && !publicIPv6Prefix.Contains(address) {
		return false
	}
	for _, prefix := range nonPublicPrefixes {
		if prefix.Contains(address) {
			return false
		}
	}
	return true
}

func ipMatchesNetwork(address netip.Addr, network string) bool {
	switch network {
	case "tcp4":
		return address.Unmap().Is4()
	case "tcp6":
		return address.Unmap().Is6()
	default:
		return true
	}
}
