package server

import (
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"echocast/internal/media"
	"echocast/internal/store"
)

func TestKeepaliveEndpointOwnerStatusAndRedaction(t *testing.T) {
	const (
		host      = "localhost:3500"
		loopback  = "127.0.0.1:8000"
		peer      = "192.168.7.4:44321"
		lan       = "studio.lan:3500"
		route     = api + "/auth/keepalive/check"
		token     = "synthetic-private-original-token"
		nextToken = "synthetic-private-next-token"
		htmlCSRF  = "synthetic-private-html-csrf"
	)
	profile, err := store.OpenProfile(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer profile.Close()
	logPath := filepath.Join(profile.Dir, "logs", "server.log")
	file, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	var state atomic.Int32
	upstream := fixtureTransport(func(r *http.Request) (*http.Response, error) {
		status := 200
		cookie := r.Header.Get("Cookie")
		var body string
		h := make(http.Header)
		switch path := r.URL.Path; {
		case path == "/x/passport-login/web/cookie/info":
			switch state.Load() {
			case 0:
				body = `{"code":0,"data":{"refresh":true,"timestamp":1700000000123}}`
			case 1:
				status, body = 503, "refresh_token="+nextToken+" refresh_csrf="+htmlCSRF
			case 2:
				body = `{"code":-101,"message":"` + nextToken + `"}`
			}
		case strings.HasPrefix(path, "/correspond/1/"):
			body = `<div id="1-name">` + htmlCSRF + `</div>`
		case path == "/x/passport-login/web/cookie/refresh":
			h.Add("Set-Cookie", "SESSDATA=synthetic-next-session")
			h.Add("Set-Cookie", "bili_jct=synthetic-next-jct")
			body = `{"code":0,"data":{"refresh_token":"` + nextToken + `"}}`
		case path == "/x/passport-login/web/confirm/refresh":
			return nil, &url.Error{Op: "POST", URL: "https://passport.bilibili.com/?refresh_token=" + token + "&refresh_csrf=" + htmlCSRF, Err: io.ErrUnexpectedEOF}
		case path == "/x/web-interface/nav":
			if strings.Contains(cookie, "SESSDATA=synthetic-next-session") {
				body = `{"code":0,"data":{"isLogin":true,"mid":7007,"uname":"Current fixture"}}`
			} else {
				body = `{"code":0,"data":{"isLogin":true,"mid":7007,"uname":"Previous nav cache"}}`
			}
		default:
			t.Errorf("unexpected cookie fixture path %s", path)
			status = 500
		}
		return &http.Response{StatusCode: status, Header: h, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
	})
	s, err := newServer(Config{DataDir: profile.Dir, LAN: true, LanControl: true, AllowedHosts: []string{lan},
		Logger: log.New(file, "", log.Ldate|log.Ltime|log.LUTC)}, fstest.MapFS{}, upstream, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.Bili.Cred.Edit(func(a *store.Credentials) error {
		a.Session, a.CSRF, a.RefreshToken, a.Buvid3 = "synthetic-session", "synthetic-jct", token, "fixture-device"
		a.AccountGen = 4
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	deny := func(reqHost, remote string, headers map[string]string) {
		t.Helper()
		if out := runRequest(s, "POST", route, reqHost, remote, headers, nil); out.Code != 403 {
			t.Fatalf("keepalive guard returned %d", out.Code)
		}
	}
	lanHeaders := map[string]string{"Cookie": "echocast_lan=" + s.lanSession, "Origin": "http://" + lan, "X-EchoCast-CSRF": s.lanCSRF}
	deny(lan, peer, nil)
	deny(lan, peer, lanHeaders)
	deny(host, peer, map[string]string{"X-Forwarded-For": "127.0.0.1"})
	deny(host, loopback, map[string]string{"Origin": "https://untrusted.invalid", "X-EchoCast-CSRF": s.csrf})
	deny(host, loopback, map[string]string{"Origin": "http://" + host})
	assertRedacted := func(data string) {
		t.Helper()
		for _, secret := range []string{token, nextToken, htmlCSRF, "refresh_token", "refresh_csrf", "synthetic-private-encoded"} {
			if strings.Contains(data, secret) {
				t.Fatal("refresh credential appeared in exported output")
			}
		}
	}
	statusAPI := func(method, path string) map[string]any {
		t.Helper()
		res := runRequest(s, method, path, host, loopback, map[string]string{"Origin": "http://" + host, "X-EchoCast-CSRF": s.csrf}, nil)
		assertRedacted(res.Body.String())
		return jsonResponse[map[string]any](t, res, 200)
	}
	before := statusAPI("GET", api+"/auth/status")
	if before["keepalive_enabled"] != true || before["last_refresh_check_at"] != nil || before["name"] != "Previous nav cache" || before["session_expired"] != false {
		t.Fatal("wrong initial keepalive state")
	}
	handle, err := s.Broker.Mint(media.Resource{Purpose: media.MPD, Manifest: "<MPD/>", Generation: s.Bili.Generation()})
	if err != nil {
		t.Fatal(err)
	}
	rotated := statusAPI("POST", route)
	if rotated["logged_in"] != true || rotated["keepalive_enabled"] != true || rotated["name"] != "Current fixture" || rotated["account_gen"] != before["account_gen"] {
		t.Fatal("rotation did not invalidate cached nav or changed the account generation")
	}
	for _, field := range []string{"last_refresh_check_at", "last_refreshed_at"} {
		text, _ := rotated[field].(string)
		if _, err := time.Parse(time.RFC3339, text); err != nil {
			t.Fatalf("%s is not an RFC3339 timestamp", field)
		}
	}
	if res := runRequest(s, "GET", handle, lan, peer, lanHeaders, nil); res.Code != 200 {
		t.Fatalf("rotation invalidated a paired viewer's media handle: %d", res.Code)
	}
	logs, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	assertRedacted(string(logs))
	if !strings.Contains(string(logs), "bilibili_keepalive_confirm_failed") {
		t.Fatal("confirmation failure did not emit a safe warning")
	}
	state.Store(1)
	failed := runRequest(s, "POST", route, host, loopback, nil, nil)
	if failed.Code != 502 {
		t.Fatalf("transient keepalive returned %d", failed.Code)
	}
	assertRedacted(failed.Body.String())
	state.Store(2)
	expired := statusAPI("POST", route)
	if expired["logged_in"] != false || expired["session_expired"] != true || expired["keepalive_enabled"] != false || expired["last_refreshed_at"] != rotated["last_refreshed_at"] {
		t.Fatal("wrong expired status")
	}

	reply := runRequest(s, "POST", api+"/diagnostics/report", host, loopback, nil, diagnosticInput{
		View: "settings", Theme: "dark", Locale: "zh-Hans", Width: 800, Height: 600,
		Feedback: `{"refresh_token":"` + token + `","refresh_csrf":"` + htmlCSRF + `"}` + "\n" + nextToken + "\nrefresh%5fcsrf%3Dsynthetic-private-encoded",
	})
	assertRedacted(reply.Body.String())
	id := jsonResponse[struct {
		ID string `json:"preview_id"`
	}](t, reply, 200).ID
	saved := jsonResponse[map[string]string](t, runRequest(s, "POST", api+"/diagnostics/report", host, loopback, nil, diagnosticInput{Save: true, Preview: id}), 201)
	bundle, err := os.ReadFile(filepath.Join(profile.Dir, "feedback", saved["file"]))
	if err != nil {
		t.Fatal(err)
	}
	assertRedacted(string(bundle))
	if out := runRequest(s, "POST", api+"/auth/logout", host, loopback, nil, nil); out.Code != 204 {
		t.Fatalf("logout returned %d", out.Code)
	}
	after := statusAPI("GET", api+"/auth/status")
	if after["keepalive_enabled"] != false || after["session_expired"] != false || after["last_refreshed_at"] != nil || after["last_refresh_check_at"] != nil {
		t.Fatal("logout retained keepalive status")
	}
}
