package media

import (
	"bufio"
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"time"

	_ "golang.org/x/crypto/x509roots/fallback"
)

var ErrPolicy = errors.New("media destination forbidden")
var domains = []string{"bilivideo.com", "bilivideo.cn", "hdslb.com", "bilibili.com", "akamaized.net", "szbdyd.com"}

func Validate(u *url.URL) error {
	if u == nil || u.Scheme != "https" || u.User != nil || u.Opaque != "" || u.Fragment != "" {
		return ErrPolicy
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	for _, domain := range domains {
		if host == domain || strings.HasSuffix(host, "."+domain) {
			return nil
		}
	}
	return ErrPolicy
}

var blocked = []netip.Prefix{
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("64:ff9b::/96"),
	netip.MustParsePrefix("64:ff9b:1::/48"),
	netip.MustParsePrefix("2002::/16"),
}

func public(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsGlobalUnicast() || ip.IsPrivate() {
		return false
	}
	for _, p := range blocked {
		if p.Contains(ip) {
			return false
		}
	}
	return true
}

type pinnedAddresses struct {
	primary  []string
	fallback []string
}

func resolved(ctx context.Context, address string) (pinnedAddresses, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return pinnedAddresses{}, ErrPolicy
	}
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return pinnedAddresses{}, err
	}
	return pinAddresses(host, port, ips)
}

func pinAddresses(host, port string, ips []netip.Addr) (pinnedAddresses, error) {
	if len(ips) == 0 {
		return pinnedAddresses{}, ErrPolicy
	}
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	preferIPv4 := host == "passport.bilibili.com" || host == "api.bilibili.com" ||
		host == "api.live.bilibili.com" ||
		host == "bilivideo.com" || strings.HasSuffix(host, ".bilivideo.com") ||
		host == "bilivideo.cn" || strings.HasSuffix(host, ".bilivideo.cn")
	var result pinnedAddresses
	for _, ip := range ips {
		ip = ip.Unmap()
		if !public(ip) {
			return pinnedAddresses{}, ErrPolicy
		}
		address := net.JoinHostPort(ip.String(), port)
		if preferIPv4 && ip.Is6() {
			result.fallback = append(result.fallback, address)
		} else {
			result.primary = append(result.primary, address)
		}
	}
	return result, nil
}

func (p pinnedAddresses) connect(ctx context.Context, open func(context.Context, string) (net.Conn, error)) (net.Conn, error) {
	try := func(attempt context.Context, addresses []string) (net.Conn, error) {
		var last error
		for i, address := range addresses {
			if err := attempt.Err(); err != nil {
				return nil, err
			}
			perCtx := attempt
			var perCancel context.CancelFunc
			if remaining := len(addresses) - i; remaining > 1 {
				if deadline, ok := attempt.Deadline(); ok {
					if slice := time.Until(deadline) / time.Duration(remaining); slice > 0 {
						perCtx, perCancel = context.WithTimeout(attempt, slice)
					}
				}
			}
			conn, err := open(perCtx, address)
			if perCancel != nil {
				perCancel()
			}
			if err == nil {
				return conn, nil
			}
			last = err
		}
		return nil, last
	}
	if len(p.fallback) == 0 {
		return try(ctx, p.primary)
	}
	if len(p.primary) > 0 {
		// Keep time for the other family if IPv4 is present but unreachable.
		budget := 1500 * time.Millisecond
		if deadline, ok := ctx.Deadline(); ok {
			budget = min(budget, time.Until(deadline)/2)
		}
		first, cancel := context.WithTimeout(ctx, budget)
		conn, err := try(first, p.primary)
		cancel()
		if err == nil {
			return conn, nil
		}
	}
	return try(ctx, p.fallback)
}

func dialResolved(ctx context.Context, network string, destinations pinnedAddresses) (net.Conn, error) {
	dial := net.Dialer{Timeout: 3 * time.Second}
	return destinations.connect(ctx, func(ctx context.Context, address string) (net.Conn, error) {
		return dial.DialContext(ctx, network, address)
	})
}
func DialContext(ctx context.Context, network, address string) (net.Conn, error) {
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	ips, err := resolved(ctx, address)
	if err != nil {
		return nil, err
	}
	return dialResolved(ctx, network, ips)
}
func NewDialer() func(context.Context, string, string) (net.Conn, error) {
	var mu sync.Mutex
	proxyUntil := map[string]time.Time{}
	return func(ctx context.Context, network, address string) (net.Conn, error) {
		lookup, cancel := context.WithTimeout(ctx, 3*time.Second)
		destinations, err := resolved(lookup, address)
		cancel()
		if err != nil {
			return nil, err
		}
		req := &http.Request{URL: &url.URL{Scheme: "https", Host: address}}
		proxy, _ := http.ProxyFromEnvironment(req)
		usable := proxy != nil && (proxy.Scheme == "http" || proxy.Scheme == "https")
		mu.Lock()
		preferProxy := usable && time.Now().Before(proxyUntil[address])
		mu.Unlock()
		direct := func() (net.Conn, error) {
			lookup, cancel := context.WithTimeout(ctx, 3*time.Second)
			defer cancel()
			return dialResolved(lookup, network, destinations)
		}
		fallback := func() (net.Conn, error) {
			lookup, cancel := context.WithTimeout(ctx, 4*time.Second)
			defer cancel()
			conn, err := destinations.connect(lookup, func(attempt context.Context, destination string) (net.Conn, error) {
				return proxyTunnel(attempt, proxy, destination)
			})
			if err == nil {
				mu.Lock()
				if len(proxyUntil) > 256 {
					clear(proxyUntil)
				}
				proxyUntil[address] = time.Now().Add(3 * time.Minute)
				mu.Unlock()
			}
			return conn, err
		}
		if preferProxy {
			if conn, err := fallback(); err == nil {
				return conn, nil
			}
			mu.Lock()
			delete(proxyUntil, address)
			mu.Unlock()
			return direct()
		}
		conn, err := direct()
		if err == nil || !usable || ctx.Err() != nil {
			return conn, err
		}
		return fallback()
	}
}

type bufferedConn struct {
	net.Conn
	reader *bufio.Reader
}

func (c bufferedConn) Read(p []byte) (int, error) { return c.reader.Read(p) }
func proxyTunnel(ctx context.Context, proxy *url.URL, destination string) (net.Conn, error) {
	port := proxy.Port()
	if port == "" {
		port = "80"
		if proxy.Scheme == "https" {
			port = "443"
		}
	}
	var dial net.Dialer
	conn, err := dial.DialContext(ctx, "tcp", net.JoinHostPort(proxy.Hostname(), port))
	if err != nil {
		return nil, err
	}
	original := conn
	stop := context.AfterFunc(ctx, func() { original.Close() })
	defer stop()
	success := false
	defer func() {
		if !success {
			original.Close()
		}
	}()
	if deadline, ok := ctx.Deadline(); ok {
		conn.SetDeadline(deadline)
	}
	if proxy.Scheme == "https" {
		secure := tls.Client(conn, &tls.Config{ServerName: proxy.Hostname(), MinVersion: tls.VersionTLS12})
		if err := secure.HandshakeContext(ctx); err != nil {
			return nil, err
		}
		conn = secure
	}
	// The CONNECT target is the validated numeric address. The caller still
	// performs TLS with the original hostname after the tunnel is established.
	req := &http.Request{Method: http.MethodConnect, URL: &url.URL{Opaque: destination}, Host: destination, Header: make(http.Header)}
	if proxy.User != nil {
		password, _ := proxy.User.Password()
		req.SetBasicAuth(proxy.User.Username(), password)
		req.Header.Set("Proxy-Authorization", req.Header.Get("Authorization"))
		req.Header.Del("Authorization")
	}
	if err := req.Write(conn); err != nil {
		return nil, err
	}
	reader := bufio.NewReaderSize(conn, 4096)
	// A bounded reader prevents an invalid proxy response from consuming
	// unbounded memory before the tunnel's own TLS handshake.
	response, err := http.ReadResponse(bufio.NewReader(&limitedHeader{reader: reader, remaining: 16384}), req)
	if err != nil {
		return nil, err
	}
	if response.StatusCode != 200 {
		return nil, errors.New("configured proxy rejected destination")
	}
	conn.SetDeadline(time.Time{})
	success = true
	return bufferedConn{conn, reader}, nil
}

type limitedHeader struct {
	reader    *bufio.Reader
	remaining int
}

func (l *limitedHeader) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if l.remaining == 0 {
		return 0, errors.New("proxy response header exceeds limit")
	}
	// Read one byte at a time at this outer layer so tunnel bytes remain in
	// the reusable buffered connection for the TLS handshake.
	value, err := l.reader.ReadByte()
	if err != nil {
		return 0, err
	}
	l.remaining--
	p[0] = value
	return 1, nil
}
func NewTransport() *http.Transport {
	return &http.Transport{DialContext: NewDialer(), ForceAttemptHTTP2: true, DisableCompression: true,
		TLSHandshakeTimeout: 6 * time.Second, ResponseHeaderTimeout: 12 * time.Second, IdleConnTimeout: 60 * time.Second, MaxIdleConns: 80, MaxIdleConnsPerHost: 12}
}
func Client(transport http.RoundTripper) *http.Client {
	if transport == nil {
		transport = NewTransport()
	}
	return &http.Client{Transport: transport, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) > 5 {
			return ErrPolicy
		}
		if err := Validate(req.URL); err != nil {
			return err
		}
		req.Header.Del("Cookie")
		req.Header.Del("Authorization")
		req.Header.Set("Referer", via[0].Header.Get("Referer"))
		return nil
	}}
}

func validatePurpose(u *url.URL, p Purpose) error {
	if p != WeiboImage {
		return Validate(u)
	}
	if u == nil || u.Scheme != "https" || u.User != nil || u.Opaque != "" || u.Fragment != "" {
		return ErrPolicy
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if host == "sinaimg.cn" || strings.HasSuffix(host, ".sinaimg.cn") {
		return nil
	}
	return ErrPolicy
}
func weiboClient(transport http.RoundTripper) *http.Client {
	if transport == nil {
		transport = NewTransport()
	}
	return &http.Client{Transport: transport, Timeout: 10 * time.Second, CheckRedirect: func(r *http.Request, via []*http.Request) error {
		if len(via) > 5 {
			return ErrPolicy
		}
		if err := validatePurpose(r.URL, WeiboImage); err != nil {
			return err
		}
		r.Header.Del("Cookie")
		r.Header.Del("Authorization")
		r.Header.Set("Referer", "https://weibo.com/")
		return nil
	}}
}
