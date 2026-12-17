// Package netguard pins outbound HTTP and SMTP connections to checked addresses.
package netguard

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"time"
)

var ErrPrivate = errors.New("private or non-public destination blocked")

var special = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"), netip.MustParsePrefix("192.0.2.0/24"), netip.MustParsePrefix("192.88.99.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"), netip.MustParsePrefix("198.51.100.0/24"), netip.MustParsePrefix("203.0.113.0/24"), netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("2001::/23"), netip.MustParsePrefix("2001:db8::/32"), netip.MustParsePrefix("2002::/16"), netip.MustParsePrefix("3fff::/20"),
}

// IsPublic excludes special-use ranges that IsGlobalUnicast alone admits.
// IPv6 is restricted to global unicast allocations in 2000::/3.
func IsPublic(ip netip.Addr) bool {
	if ip.Zone() != "" {
		return false
	}
	ip = ip.Unmap()
	if !ip.IsGlobalUnicast() || ip.IsPrivate() || (ip.Is6() && ip.As16()[0]>>5 != 1) {
		return false
	}
	for _, prefix := range special {
		if prefix.Contains(ip) {
			return false
		}
	}
	return true
}

// PublicAddresses validates the entire DNS answer before returning any address.
func PublicAddresses(ips []netip.Addr) ([]netip.Addr, error) { return candidates("tcp", ips, false) }

const dialTimeout = 5 * time.Second

func Dial(ctx context.Context, network, address string, allowPrivate bool) (net.Conn, error) {
	ctx, cancel := context.WithTimeout(ctx, dialTimeout)
	defer cancel()
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	var ips []netip.Addr
	if ip, parseErr := netip.ParseAddr(host); parseErr == nil {
		ips = []netip.Addr{ip}
	} else {
		ips, err = net.DefaultResolver.LookupNetIP(ctx, "ip", host)
		if err != nil {
			return nil, err
		}
	}
	dialer := net.Dialer{Timeout: dialTimeout}
	return dialResolved(ctx, network, port, ips, allowPrivate, dialer.DialContext)
}

func candidates(network string, ips []netip.Addr, allowPrivate bool) ([]netip.Addr, error) {
	var v4, v6 []netip.Addr
	for _, ip := range ips {
		if !allowPrivate && !IsPublic(ip) {
			return nil, ErrPrivate
		}
		ip = ip.Unmap()
		if ip.Is4() {
			v4 = append(v4, ip)
		} else {
			v6 = append(v6, ip)
		}
	}
	// Check the entire DNS answer before excluding either family.
	switch network {
	case "tcp4":
		v6 = nil
	case "tcp6":
		v4 = nil
	}
	switch {
	case len(v4)+len(v6) == 0:
		return nil, errors.New("no destination addresses")
	case len(v4) == 0:
		return v6, nil
	case len(v6) == 0:
		return v4, nil
	}
	// Preserve the resolver's first choice and the order within each family.
	primary, alternate := v4, v6
	if ips[0].Unmap().Is6() {
		primary, alternate = v6, v4
	}
	ordered := make([]netip.Addr, 0, len(v4)+len(v6))
	for len(primary) > 0 && len(alternate) > 0 {
		ordered = append(ordered, primary[0], alternate[0])
		primary, alternate = primary[1:], alternate[1:]
	}
	ordered = append(ordered, primary...)
	return append(ordered, alternate...), nil
}

type dialFunc func(context.Context, string, string) (net.Conn, error)

func dialResolved(ctx context.Context, network, port string, ips []netip.Addr, allowPrivate bool, dial dialFunc) (net.Conn, error) {
	addrs, err := candidates(network, ips, allowPrivate)
	if err != nil {
		return nil, err
	}
	if len(addrs) == 1 {
		return dial(ctx, network, net.JoinHostPort(addrs[0].String(), port))
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	type result struct {
		conn net.Conn
		err  error
	}
	// An unbuffered send transfers ownership only if the caller is still waiting.
	results := make(chan result)
	attempt := func(ip netip.Addr) {
		conn, err := dial(ctx, network, net.JoinHostPort(ip.String(), port))
		select {
		case results <- result{conn, err}:
		case <-ctx.Done():
			if conn != nil {
				conn.Close()
			}
		}
	}

	pending := 0
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if len(addrs) > 0 {
			go attempt(addrs[0])
			addrs = addrs[1:]
			pending++
		}
		// A failure advances immediately. Shorten the stagger for long lists
		// or a tight caller deadline so later addresses also get a chance.
		var next <-chan time.Time
		if len(addrs) > 0 {
			delay := 250 * time.Millisecond
			if deadline, ok := ctx.Deadline(); ok {
				delay = min(delay, time.Until(deadline)/time.Duration(len(addrs)+1))
			}
			next = time.After(delay)
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-next:
		case r := <-results:
			pending--
			if r.err == nil || pending == 0 && len(addrs) == 0 {
				return r.conn, r.err
			}
		}
	}
}
