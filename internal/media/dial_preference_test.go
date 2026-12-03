package media

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"slices"
	"testing"
	"time"
)

func TestAPIDialFamilyPreference(t *testing.T) {
	v4 := netip.MustParseAddr("203.0.113.10")
	v6 := netip.MustParseAddr("2001:db8::10")
	addr4, addr6 := net.JoinHostPort(v4.String(), "443"), net.JoinHostPort(v6.String(), "443")
	mixed := []netip.Addr{v6, v4}
	for _, tc := range []struct {
		name    string
		host    string
		answers []netip.Addr
		fail    string
		want    []string
	}{
		{"passport", "passport.bilibili.com", mixed, "", []string{addr4}},
		{"profile", "api.bilibili.com", mixed, "", []string{addr4}},
		{"live api", "api.live.bilibili.com", mixed, "", []string{addr4}},
		{"media CDN com", "test.bilivideo.com", mixed, "", []string{addr4}},
		{"media CDN cn", "cn-sh-fx-01-02.bilivideo.cn", mixed, "", []string{addr4}},
		{"media CDN root", "bilivideo.com", mixed, "", []string{addr4}},
		{"dual fallback", "passport.bilibili.com", mixed, addr4, []string{addr4, addr6}},
		{"live CDN dual fallback", "test.bilivideo.com", mixed, addr4, []string{addr4, addr6}},
		{"IPv6 only", "api.bilibili.com", []netip.Addr{v6}, "", []string{addr6}},
		{"unrelated", "github.com", mixed, "", []string{addr6}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pinned, err := pinAddresses(tc.host, "443", tc.answers)
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			_, err = pinned.connect(ctx, func(attempt context.Context, address string) (net.Conn, error) {
				got = append(got, address)
				if address == tc.fail {
					full, _ := ctx.Deadline()
					first, _ := attempt.Deadline()
					if !first.Before(full) {
						t.Fatal("no time reserved for IPv6")
					}
					return nil, context.DeadlineExceeded
				}
				return nil, nil
			})
			if err != nil || !slices.Equal(got, tc.want) {
				t.Fatalf("destinations %v, err %v; want %v", got, err, tc.want)
			}
		})
	}
	for _, answers := range [][]netip.Addr{nil, {v4, netip.MustParseAddr("::1")}, {v6, netip.MustParseAddr("::ffff:127.0.0.1")}} {
		if _, err := pinAddresses("passport.bilibili.com", "443", answers); !errors.Is(err, ErrPolicy) {
			t.Fatal("invalid DNS answers accepted", answers)
		}
	}

	// Multiple IPv4 answers share the primary budget so a stalled first A record
	// still leaves time to reach a healthy second A record before falling back to IPv6.
	v4Second := netip.MustParseAddr("203.0.113.11")
	addr4Second := net.JoinHostPort(v4Second.String(), "443")
	pinned, err := pinAddresses("test.bilivideo.com", "443", []netip.Addr{v6, v4, v4Second})
	if err != nil {
		t.Fatal(err)
	}
	var tried []string
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	_, err = pinned.connect(ctx, func(attempt context.Context, address string) (net.Conn, error) {
		tried = append(tried, address)
		if address == addr4 {
			<-attempt.Done()
			return nil, attempt.Err()
		}
		return nil, nil
	})
	if err != nil || !slices.Equal(tried, []string{addr4, addr4Second}) {
		t.Fatalf("multi-A tried=%v err=%v; want [%s %s]", tried, err, addr4, addr4Second)
	}
}
