package netguard

import (
	"context"
	"errors"
	"io"
	"net"
	"net/netip"
	"slices"
	"testing"
	"time"
)

func TestDialRejectsNonPublic(t *testing.T) {
	for _, host := range []string{
		"10.1.2.3", "172.16.0.1", "192.168.1.1", "fd00::1",
		"127.0.0.1", "::1", "::ffff:127.0.0.1", "169.254.169.254", "fe80::1",
		"192.0.2.1", "2001:db8::1", "240.0.0.1", "198.18.0.1", "203.0.113.1", "2606:4700::1%zone", "100.64.0.0", "100.127.255.255", "0.1.2.3", "0.0.0.0", "::", "ff02::1",
	} {
		conn, err := Dial(t.Context(), "tcp", net.JoinHostPort(host, "443"), false)
		if conn != nil {
			conn.Close()
		}
		if !errors.Is(err, ErrPrivate) {
			t.Errorf("Dial(%s) = %v, want ErrPrivate", host, err)
		}
	}
}

func TestCandidates(t *testing.T) {
	a, b := netip.MustParseAddr("8.8.8.1"), netip.MustParseAddr("8.8.8.2")
	x, y := netip.MustParseAddr("2606:4700::1"), netip.MustParseAddr("2606:4700::2")
	ips := []netip.Addr{x, y, netip.MustParseAddr("::ffff:8.8.8.1"), b}
	for network, want := range map[string][]netip.Addr{
		"tcp": {x, a, y, b}, "tcp4": {a, b}, "tcp6": {x, y},
	} {
		if got, err := candidates(network, ips, false); err != nil || !slices.Equal(got, want) {
			t.Errorf("%s candidates = %v, %v, want %v", network, got, err, want)
		}
	}
	if _, err := candidates("tcp", nil, true); err == nil {
		t.Error("accepted an empty address list")
	}
	if _, err := candidates("tcp6", []netip.Addr{a}, true); err == nil {
		t.Error("accepted only IPv4 for tcp6")
	}
	// An unsafe answer blocks even a public address in the requested family.
	if _, err := candidates("tcp4", []netip.Addr{a, netip.IPv6Loopback()}, false); !errors.Is(err, ErrPrivate) {
		t.Errorf("mixed answer = %v, want ErrPrivate", err)
	}
}

func TestDialFallbackClosesLateWinner(t *testing.T) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	_, port, err := net.SplitHostPort(listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	// Model IPv6 stalling until the IPv4 connection wins, then succeeding
	// concurrently with cancellation. Its peer must see the losing socket close.
	late, peer := net.Pipe()
	defer late.Close()
	defer peer.Close()
	dial := func(ctx context.Context, network, address string) (net.Conn, error) {
		if address == net.JoinHostPort("::1", port) {
			<-ctx.Done()
			return late, nil
		}
		return (&net.Dialer{}).DialContext(ctx, network, address)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	ips := []netip.Addr{netip.IPv6Loopback(), netip.MustParseAddr("127.0.0.1")}
	start := time.Now()
	conn, err := dialResolved(ctx, "tcp", port, ips, true, dial)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if elapsed := time.Since(start); elapsed >= 2*time.Second {
		t.Fatalf("fallback took %v", elapsed)
	}
	if conn.RemoteAddr().String() != listener.Addr().String() {
		t.Fatalf("unexpected winner %v", conn.RemoteAddr())
	}
	if _, err := conn.Write([]byte("ok")); err != nil {
		t.Fatalf("winning connection is unusable: %v", err)
	}
	if err := peer.SetReadDeadline(time.Now().Add(time.Second)); err != nil && !errors.Is(err, io.ErrClosedPipe) {
		t.Fatal(err)
	}
	if _, err := peer.Read(make([]byte, 1)); err != io.EOF {
		t.Fatalf("late connection was not closed: %v", err)
	}
}
