package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"echocast/internal/media"
	"echocast/internal/segments"
	"echocast/internal/store"
	"github.com/gorilla/websocket"
)

type fixtureTransport func(*http.Request) (*http.Response, error)

func (f fixtureTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func localFixture(t *testing.T, cfg Config, upstream http.RoundTripper) *Server {
	t.Helper()
	if cfg.DataDir == "" {
		cfg.DataDir = t.TempDir()
	}
	p, err := store.OpenProfile(cfg.DataDir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.Close() })
	cfg.DataDir = p.Dir
	s, err := newServer(cfg, fstest.MapFS{"index.html": {Data: []byte("<title>EchoCast</title>")}}, nil, upstream)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return s
}
func runRequest(s http.Handler, method, path, host, peer string, headers map[string]string, body any) *httptest.ResponseRecorder {
	var data []byte
	if body != nil {
		data, _ = json.Marshal(body)
	}
	r := httptest.NewRequest(method, "http://"+host+path, bytes.NewReader(data))
	r.RemoteAddr = peer
	for k, v := range headers {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	return w
}
func TestLoopbackOriginOwnerLANAndCSRF(t *testing.T) {
	const host = "localhost:3000"
	const local = "127.0.0.1:12345"
	const remote = "192.168.100.9:12345"
	s := localFixture(t, Config{LAN: true, LANToken: "fixture-pair-secret", ControlToken: "fixture-control", AllowedHosts: []string{"studio.lan"}}, nil)
	for _, tc := range []struct {
		name, method, path, host, peer string
		headers                        map[string]string
		want                           int
	}{
		{"host", "GET", "/api/v1/health", "evil.com", local, nil, 403},
		{"origin", "POST", "/api/v1/auth/logout", host, local, map[string]string{"Origin": "https://evil.invalid"}, 403},
		{"ws origin", "GET", "/api/v1/ws/events", host, local, map[string]string{"Origin": "http://evil.invalid", "Upgrade": "websocket", "Connection": "upgrade"}, 403},
		{"unpaired", "GET", "/api/v1/channels", "studio.lan", remote, nil, 401},
		{"local csrf", "POST", "/api/v1/auth/logout", host, local, map[string]string{"Origin": "http://" + host}, 403},
		{"false control", "POST", "/api/v1/lifecycle/shutdown", host, local, map[string]string{"X-EchoCast-Control-Token": "wrong"}, 403},
		{"browser without origin", "POST", "/api/v1/auth/logout", host, local, map[string]string{"Sec-Fetch-Site": "same-origin"}, 403},
		{"open proxy", "GET", "/api/v1/proxy/media?url=https://bad.invalid", host, local, nil, 403},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resp := runRequest(s, tc.method, tc.path, tc.host, tc.peer, tc.headers, nil)
			if resp.Code != tc.want || resp.Header().Get("Access-Control-Allow-Origin") != "" {
				t.Fatalf("status=%d body=%s", resp.Code, resp.Body)
			}
		})
	}
	unlocked := runRequest(s, "POST", "/api/v1/auth/lan-unlock", "studio.lan", remote, map[string]string{"Origin": "http://studio.lan"}, map[string]string{"token": "fixture-pair-secret"})
	cookies := unlocked.Result().Cookies()
	if unlocked.Code != 200 || len(cookies) != 1 || !cookies[0].HttpOnly || cookies[0].SameSite != http.SameSiteLaxMode {
		t.Fatalf("pairing status=%d", unlocked.Code)
	}
	hdr := map[string]string{"Cookie": cookies[0].Name + "=" + cookies[0].Value, "Origin": "http://studio.lan", "X-Forwarded-For": "127.0.0.1", "X-EchoCast-CSRF": s.lanCSRF}
	if resp := runRequest(s, "GET", "/api/v1/channels", "studio.lan", remote, hdr, nil); resp.Code != 200 || strings.TrimSpace(resp.Body.String()) != "[]" {
		t.Fatalf("paired read status=%d", resp.Code)
	}
	for _, p := range []struct{ method, path string }{
		{"GET", "/fs/roots"}, {"GET", "/fs/list"}, {"POST", "/lifecycle/shutdown"}, {"POST", "/auth/qr/generate"}, {"GET", "/auth/qr/poll"},
		{"POST", "/auth/csrf"}, {"POST", "/auth/logout"}, {"PATCH", "/settings"},
	} {
		resp := runRequest(s, p.method, api+p.path, "studio.lan", remote, hdr, map[string]any{"expected_revision": 0, "ffmpeg_path": "/none"})
		if resp.Code != 403 {
			t.Errorf("%s %s got %d", p.method, p.path, resp.Code)
		}
	}
}
func TestMediaRevocationRedirectAndDiagnosticRedaction(t *testing.T) {
	s := localFixture(t, Config{}, fixtureTransport(func(req *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 302, Header: http.Header{"Location": {"https://127.0.0.1/private"}}, Body: io.NopCloser(strings.NewReader("")), Request: req}, nil
	}))
	u, _ := url.Parse("https://edge.bilivideo.com/resource?sign=synthetic-secret")
	r := media.Resource{URL: u, Purpose: media.Media, Generation: s.Bili.Generation()}
	redirected, err := s.Broker.Mint(r)
	if err != nil {
		t.Fatal(err)
	}
	if resp := runRequest(s, "GET", redirected, "localhost", "127.0.0.1:1234", nil, nil); resp.Code != 403 {
		t.Fatalf("redirect status=%d", resp.Code)
	}
	bad, _ := url.Parse("https://bilivideo.com.bad.invalid/resource")
	if _, err := s.Broker.Mint(media.Resource{URL: bad, Purpose: media.Media}); !errors.Is(err, media.ErrPolicy) {
		t.Fatalf("untrusted policy: %v", err)
	}
	if err := s.Bili.Change("synthetic-session-secret", "synthetic-csrf-secret", 0); err != nil {
		t.Fatal(err)
	}
	handle, err := s.Broker.Mint(media.Resource{Purpose: media.MPD, Manifest: "<MPD/>", Generation: s.Bili.Generation()})
	if err != nil {
		t.Fatal(err)
	}
	if resp := runRequest(s, "GET", handle, "localhost", "127.0.0.1:1234", nil, nil); resp.Code != 200 {
		t.Fatalf("original handle status=%d", resp.Code)
	}
	resp := runRequest(s, "POST", api+"/diagnostics/report", "localhost", "127.0.0.1:1234", map[string]string{"Authorization": "Bearer synthetic-header-secret", "Cookie": "private=synthetic-cookie-secret", "X-EchoCast-CSRF": s.csrf},
		diagnosticInput{View: "radio", Theme: "dark", Locale: "zh-Hans", Width: 800, Height: 600,
			Feedback: "SESSDATA=synthetic-embedded\nhttps://edge.bilivideo.com/sample?key=synthetic-signed\n/Users/synthetic-home/report"})
	if resp.Code != 200 || strings.Contains(resp.Body.String(), "synthetic-") || strings.Contains(resp.Body.String(), s.cfg.DataDir) {
		t.Fatalf("diagnostics failure status=%d", resp.Code)
	}
	preview := jsonResponse[struct {
		ID      string            `json:"preview_id"`
		Payload diagnosticPayload `json:"payload"`
	}](t, resp, 200)
	saved := jsonResponse[map[string]string](t, runRequest(s, "POST", api+"/diagnostics/report", "localhost", "127.0.0.1:1234", nil, diagnosticInput{Save: true, Preview: preview.ID}), 201)
	blob, err := os.ReadFile(filepath.Join(s.cfg.DataDir, "feedback", saved["file"]))
	if err != nil {
		t.Fatal(err)
	}
	want, _ := json.MarshalIndent(preview.Payload, "", "  ")
	if !bytes.Equal(blob, want) {
		t.Fatal("saved payload differs from the approved preview")
	}
	out := runRequest(s, "POST", api+"/auth/logout", "localhost", "127.0.0.1:1234", nil, nil)
	if out.Code != 204 || s.Bili.Generation() != 2 {
		t.Fatalf("logout status=%d generation=%d", out.Code, s.Bili.Generation())
	}
	if resp := runRequest(s, "GET", handle, "localhost", "127.0.0.1:1234", nil, nil); resp.Code != 404 {
		t.Fatalf("revoked handle status=%d", resp.Code)
	}
}
func TestEventUpgradeAndPresenceLease(t *testing.T) {
	stopped := make(chan struct{}, 1)
	s := localFixture(t, Config{AutoExit: true, Shutdown: func() { stopped <- struct{}{} }}, nil)
	ts := httptest.NewServer(s)
	defer ts.Close()
	endpoint := "ws" + strings.TrimPrefix(ts.URL, "http") + api + "/ws/events"
	conn, response, err := websocket.DefaultDialer.Dial(endpoint, http.Header{"Origin": {ts.URL}})
	if err != nil || response.StatusCode != 101 {
		t.Fatalf("upgrade: %v", err)
	}
	defer conn.Close()
	conn.SetReadDeadline(time.Now().Add(time.Second))
	var first message
	if err := conn.ReadJSON(&first); err != nil || first.Topic != "presence" {
		t.Fatalf("presence: %+v %v", first, err)
	}
	s.events.mu.Lock()
	s.events.arm(20 * time.Millisecond)
	s.events.mu.Unlock()
	select {
	case <-stopped:
		t.Fatal("auto-exit with active socket")
	case <-time.After(40 * time.Millisecond):
	}
	conn.Close()
	deadline := time.Now().Add(time.Second)
	for {
		s.events.mu.Lock()
		empty := len(s.events.clients) == 0
		if empty {
			s.events.arm(10 * time.Millisecond)
		}
		s.events.mu.Unlock()
		if empty {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("socket lease persists after close")
		}
		time.Sleep(5 * time.Millisecond)
	}
	select {
	case <-stopped:
	case <-time.After(time.Second):
		t.Fatal("no auto-exit after presence expired")
	}
}
func jsonResponse[T any](t *testing.T, res *httptest.ResponseRecorder, want int) T {
	t.Helper()
	var out T
	if res.Code != want {
		t.Fatalf("expected %d got %d: %s", want, res.Code, res.Body)
	}
	if err := json.Unmarshal(res.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out
}
func TestProductionJobAPIWithSyntheticAudio(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Fatal("M1 FFmpeg fixture requires ffmpeg on PATH")
	}
	parent := t.TempDir()
	source := filepath.Join(parent, "media")
	if err := os.Mkdir(source, 0700); err != nil {
		t.Fatal(err)
	}
	fixture := filepath.Join(source, "tone.wav")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, ffmpeg, "-nostdin", "-v", "error", "-f", "lavfi", "-i", "anullsrc=r=16000:cl=mono:d=1.5",
		"-f", "lavfi", "-i", "sine=f=440:r=16000:d=1", "-filter_complex", "[0:a][1:a]concat=n=2:v=0:a=1", "-c:a", "pcm_s16le", fixture)
	if err := cmd.Run(); err != nil {
		t.Fatal("synthetic fixture:", err)
	}
	probe := net.ListenConfig{}
	listener, err := probe.Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	base := "http://" + listener.Addr().String()
	s := localFixture(t, Config{DataDir: filepath.Join(parent, "profile"), LocalURL: base}, nil)
	httpServer := &http.Server{Handler: s}
	go httpServer.Serve(listener)
	defer httpServer.Close()
	request := func(method, path string, body any) *httptest.ResponseRecorder {
		return runRequest(s, method, api+path, "localhost", "127.0.0.1:6666", nil, body)
	}
	cfg := jsonResponse[Settings](t, request("PATCH", "/settings", map[string]any{"expected_revision": 0, "roots": []store.RootGrant{{Path: source, Permissions: []string{"list", "read-media"}}}}), 200)
	opened := jsonResponse[struct {
		Ref segments.MediaRef `json:"media_ref"`
		Key string            `json:"annotation_key"`
	}](t, request("POST", "/fs/open", map[string]string{"root_id": cfg.Roots[0].ID, "rel": "tone.wav"}), 200)
	job := jsonResponse[segments.Job](t, request("POST", "/segments/jobs", segments.Request{Ref: opened.Ref, Preset: "custom", Params: segments.Parameters{Noise: -40, Silence: .5}}), 202)
	until := time.Now().Add(10 * time.Second)
	for job.Phase != "completed" {
		if time.Now().After(until) || job.Phase == "failed" || job.Phase == "canceled" {
			t.Fatalf("analysis phase=%s error=%s", job.Phase, job.Error)
		}
		time.Sleep(15 * time.Millisecond)
		job = jsonResponse[segments.Job](t, request("GET", "/segments/jobs/"+job.ID, nil), 200)
	}
	if job.Progress != 100 || len(job.Run.Candidates) != 1 || job.Run.Candidates[0].Start != 0 || job.Run.Candidates[0].End < 1450 || job.Run.Candidates[0].End > 1550 {
		t.Fatalf("unexpected silencedetect result: %+v", job.Run)
	}
	ref, _ := json.Marshal(opened.Ref)
	path := "/annotations/" + opened.Key
	q := "?" + url.Values{"media_ref": {string(ref)}}.Encode()
	body := map[string]any{"run_id": job.Run.ID, "base_revision": 0, "decisions": []segments.Decision{{ID: job.Run.Candidates[0].ID, Action: "accept"}}}
	set := jsonResponse[segments.AnnotationSet](t, request("POST", path+"/apply"+q, body), 200)
	if set.Revision != 1 || len(set.Chapters) != 1 {
		t.Fatal(fmt.Sprintf("apply result: %+v", set))
	}
	if resp := request("POST", path+"/apply"+q, body); resp.Code != 409 {
		t.Fatalf("stale Apply status=%d", resp.Code)
	}
}
