package server

import (
	"crypto/subtle"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"

	"github.com/gorilla/websocket"
)

func hostName(authority string) string {
	if host, _, err := net.SplitHostPort(authority); err == nil {
		authority = host
	}
	return strings.ToLower(strings.Trim(authority, "[]"))
}
func loopHost(host string) bool { return host == "localhost" || host == "127.0.0.1" || host == "::1" }
func owner(r *http.Request) bool {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return false
	}
	ip, err := netip.ParseAddr(host)
	return err == nil && ip.Unmap().IsLoopback() && loopHost(hostName(r.Host))
}
func allowedHosts(cfg Config) map[string]bool {
	allowed := map[string]bool{"localhost": true, "127.0.0.1": true, "::1": true}
	if cfg.LAN {
		ips, _ := net.InterfaceAddrs()
		for _, addr := range ips {
			if prefix, err := netip.ParsePrefix(addr.String()); err == nil {
				allowed[prefix.Addr().String()] = true
			}
		}
		for _, host := range cfg.AllowedHosts {
			allowed[hostName(strings.TrimSpace(host))] = true
		}
	}
	return allowed
}
func equal(a, b string) bool {
	return a != "" && b != "" && subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}
func (s *Server) authorize(w http.ResponseWriter, r *http.Request, next http.Handler) {
	p := strings.TrimPrefix(r.URL.Path, api)
	local := owner(r)
	upgrade := websocket.IsWebSocketUpgrade(r)
	mut := r.Method != "GET" && r.Method != "HEAD" && r.Method != "OPTIONS"
	hostOnly := strings.HasPrefix(p, "/ffmpeg/install") || strings.HasPrefix(p, "/fs/") || strings.HasPrefix(p, "/auth/qr/") || strings.HasPrefix(p, "/auth/weibo/") ||
		strings.HasPrefix(p, "/analytics/viewer/") || strings.HasPrefix(p, "/desktop/") || (strings.HasPrefix(p, "/updates/") && p != "/updates/check") || strings.HasPrefix(p, "/export/") || p == "/recorder/open-folder" || p == "/auth/csrf" || p == "/auth/logout" || p == "/auth/keepalive/check" || p == "/lifecycle/shutdown"
	if hostOnly && !local {
		problem(w, 403, "owner_required")
		return
	}
	control := local && p == "/lifecycle/shutdown" && equal(r.Header.Get("X-EchoCast-Control-Token"), s.cfg.ControlToken)
	if r.Header.Get("X-EchoCast-Control-Token") != "" && !control {
		problem(w, 403, "control_forbidden")
		return
	}
	if p == "/lifecycle/shutdown" && !control && r.Header.Get("Origin") == "" {
		problem(w, 403, "control_required")
		return
	}
	isBrowser := r.Header.Get("Origin") != "" || r.Header.Get("Sec-Fetch-Site") != ""
	if p == "/auth/qr/poll" && r.Header.Get("Sec-Fetch-Site") == "cross-site" {
		problem(w, 403, "origin_forbidden")
		return
	}
	if mut || upgrade || p == "/auth/qr/poll" && r.Header.Get("Origin") != "" {
		origin := r.Header.Get("Origin")
		if origin == "" {
			if upgrade || (!control && (!local || isBrowser)) {
				problem(w, 403, "origin_required")
				return
			}
		} else {
			scheme := "http"
			if r.TLS != nil || s.cfg.Secure && !local {
				scheme = "https"
			}
			u, err := url.Parse(origin)
			if err != nil || u.Scheme != scheme || !strings.EqualFold(u.Host, r.Host) || u.Path != "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
				problem(w, 403, "origin_forbidden")
				return
			}
		}
	}
	if p == "/health" || p == "/auth/lan-unlock" {
		next.ServeHTTP(w, r)
		return
	}
	cookie, err := r.Cookie("echocast_lan")
	paired := err == nil && equal(cookie.Value, s.lanSession)
	if !local && !paired && !(s.cfg.LAN && s.cfg.LanNoAuth) {
		problem(w, 401, "lan_pairing_required")
		return
	}
	if mut && !control {
		if !local && !s.cfg.LanControl && p != "/radio/random" && p != "/diagnostics/report" {
			problem(w, 403, "lan_read_only")
			return
		}
		if isBrowser || paired || r.Header.Get("Cookie") != "" {
			expected := s.csrf
			if !local {
				expected = s.lanCSRF
			}
			if !equal(r.Header.Get("X-EchoCast-CSRF"), expected) {
				problem(w, 403, "csrf_forbidden")
				return
			}
		}
	}
	if (p == "/proxy/media" || p == "/proxy/image") && r.URL.Query().Has("url") {
		problem(w, 403, "destination_forbidden")
		return
	}
	next.ServeHTTP(w, r)
}
func (s *Server) unlock(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Token string `json:"token"`
	}
	if !input(w, r, &req) {
		return
	}
	if !s.cfg.LAN || !equal(req.Token, s.cfg.LANToken) {
		problem(w, 401, "lan_pairing_failed")
		return
	}
	http.SetCookie(w, &http.Cookie{Name: "echocast_lan", Value: s.lanSession, Path: "/", HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: s.cfg.Secure || r.TLS != nil})
	write(w, 200, map[string]string{"csrf": s.lanCSRF})
}
