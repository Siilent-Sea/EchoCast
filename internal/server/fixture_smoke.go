//go:build m2smoke

package server

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"time"

	"github.com/gorilla/websocket"
)

// WithSmokeFixture is available solely in a smoke-tagged test executable.
func WithSmokeFixture(cfg Config, endpoint string) (Config, error) {
	if endpoint == "" {
		return cfg, nil
	}
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme != "http" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || u.Port() == "" {
		return cfg, fmt.Errorf("invalid smoke endpoint")
	}
	ip, err := netip.ParseAddr(u.Hostname())
	if err != nil || !ip.IsLoopback() {
		return cfg, fmt.Errorf("smoke endpoint must be loopback")
	}
	t := &http.Transport{DialContext: (&net.Dialer{Timeout: 2 * time.Second}).DialContext, ResponseHeaderTimeout: 5 * time.Second}
	proxy := smokeTransport{u, t}
	cfg.smokeAPI, cfg.smokeMedia, cfg.smokeArchive = proxy, proxy, proxy
	dial := websocket.Dialer{HandshakeTimeout: 4 * time.Second}
	cfg.chatDial = func(ctx context.Context, _ string, h http.Header) (*websocket.Conn, *http.Response, error) {
		return dial.DialContext(ctx, "ws://"+u.Host+"/fixture-chat", h)
	}
	return cfg, nil
}

type smokeTransport struct {
	base      *url.URL
	transport *http.Transport
}

func (t smokeTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	clone := req.Clone(req.Context())
	clone.URL.Scheme = t.base.Scheme
	clone.URL.Host = t.base.Host
	clone.Host = t.base.Host
	clone.Header.Set("X-Fixture-Upstream", req.URL.Hostname())
	res, err := t.transport.RoundTrip(clone)
	if res != nil {
		res.Request = req
	}
	return res, err
}
