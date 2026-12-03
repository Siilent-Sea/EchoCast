package server

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"echocast/internal/profiledata"
	"echocast/internal/recorder"
	"echocast/internal/store"
	"echocast/internal/updater"
)

func awaitUpdatePhase(t *testing.T, s *Server, phase string) updateProgress {
	t.Helper()
	var status updateProgress
	for until := time.Now().Add(3 * time.Second); time.Now().Before(until); {
		status = jsonResponse[updateProgress](t, runRequest(s, "GET", api+"/updates/status", "localhost", "127.0.0.1:8000", nil, nil), 200)
		if status.Phase == phase {
			return status
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("expected %q, got %+v", phase, status)
	return status
}

func TestUpdateProgressCancellationRetryAndOwner(t *testing.T) {
	applied, shutdown := make(chan string, 1), make(chan struct{}, 1)
	s := localFixture(t, Config{InstanceID: "instance", LAN: true, LanNoAuth: true, LanControl: true, AllowedHosts: []string{"fixture.lan"},
		ApplyUpdate: func(id string) error { applied <- id; return nil }, Shutdown: func() { shutdown <- struct{}{} }}, nil)
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	const payload = "test binary"
	digest := sha256.Sum256([]byte(payload))
	raw, err := updater.Encode(updater.Manifest{Schema: 1, Version: "99.0.0", Published: "2026-01-01T00:00:00Z",
		Assets: []updater.Asset{{OS: runtime.GOOS, Arch: runtime.GOARCH, Bytes: int64(len(payload)),
			URL: updater.ReleasePage + "/download/v99.0.0/test", SHA256: hex.EncodeToString(digest[:])}}}, priv)
	if err != nil {
		t.Fatal(err)
	}
	wire, err := json.Marshal(raw)
	if err != nil {
		t.Fatal(err)
	}
	var allowDownload atomic.Bool
	s.updater = updater.New(filepath.Join(s.cfg.DataDir, "cache", "updates"), pub, fixtureTransport(func(r *http.Request) (*http.Response, error) {
		body := string(wire)
		if !strings.HasSuffix(r.URL.Path, "/version.json") {
			if !allowDownload.Load() {
				<-r.Context().Done()
				return nil, r.Context().Err()
			}
			body = payload
		}
		return &http.Response{StatusCode: 200, ContentLength: int64(len(body)), Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
	}))
	request := func(method, route string, body any) *http.Response {
		return runRequest(s, method, api+route, "localhost", "127.0.0.1:8000", nil, body).Result()
	}
	start := map[string]string{"version": "99.0.0"}
	for _, action := range []struct{ method, route string }{{"POST", "/updates/install"}, {"GET", "/updates/status"}, {"POST", "/updates/cancel"}, {"POST", "/desktop/migrate-profile"}} {
		if w := runRequest(s, action.method, api+action.route, "fixture.lan", "192.168.1.2:9300", nil, start); w.Code != 403 {
			t.Fatalf("LAN %s HTTP %d", action.route, w.Code)
		}
	}
	invalid := runRequest(s, "PATCH", api+"/settings", "localhost", "127.0.0.1:8000", nil, map[string]any{"expected_revision": 0, "update_mirror": "https://mirror.example/?secret=x"})
	if invalid.Code != 400 || strings.Contains(invalid.Body.String(), "secret") {
		t.Fatalf("invalid mirror response: %s", invalid.Body)
	}
	if response := request("POST", "/updates/install", start); response.StatusCode != 202 {
		t.Fatalf("install HTTP %d", response.StatusCode)
	}
	status := awaitUpdatePhase(t, s, "downloading")
	if status.Version != "99.0.0" || status.InstanceID != "instance" || status.Source != "gh-proxy.org" || status.Total != int64(len(payload)) {
		t.Fatalf("unexpected progress %+v", status)
	}
	if response := request("POST", "/updates/install", start); response.StatusCode != 409 {
		t.Fatalf("duplicate install HTTP %d", response.StatusCode)
	}
	if response := request("POST", "/updates/cancel", nil); response.StatusCode != 202 {
		t.Fatalf("cancel HTTP %d", response.StatusCode)
	}
	awaitUpdatePhase(t, s, "cancelled")
	allowDownload.Store(true)
	if response := request("POST", "/updates/install", start); response.StatusCode != 202 {
		t.Fatalf("retry HTTP %d", response.StatusCode)
	}
	awaitUpdatePhase(t, s, "restarting")
	select {
	case <-shutdown:
	case <-time.After(time.Second):
		t.Fatal("verified update did not request shutdown")
	}
	id := <-applied
	defer s.updater.Remove(id)
	if _, _, asset, err := s.updater.Ticket(id); err != nil || asset.SHA256 != hex.EncodeToString(digest[:]) {
		t.Fatalf("unverified ticket: %v", err)
	}
	if response := request("POST", "/updates/cancel", nil); response.StatusCode != 409 {
		t.Fatalf("restart cancellation HTTP %d", response.StatusCode)
	}
}

func TestProfileMigrationOwnerAndLifecycle(t *testing.T) {
	legacy, parent := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(legacy, "config.json"), []byte(`{"schema_version":1,"shortcut_seed":1}`), 0600); err != nil {
		t.Fatal(err)
	}
	// Inject only legacy marker discovery. The migration endpoint rechecks the
	// real destination and delegates copying until after service shutdown.
	hooks := profiledata.Hooks{Platform: "windows", Home: t.TempDir(), Getenv: func(string) string { return "" },
		Executable: func() (string, error) { return filepath.Join(parent, "EchoCast.exe"), nil },
		Lstat: func(name string) (os.FileInfo, error) {
			if filepath.Base(name) == "config.json" {
				return os.Lstat(filepath.Join(legacy, "config.json"))
			}
			return os.Lstat(name)
		},
		Writable: profiledata.Writable}
	selection := profiledata.Resolve("", hooks)
	selection.Path = legacy
	var migrated string
	var shutdown bool
	s := localFixture(t, Config{DataDir: legacy, Profile: selection, MigrateProfile: func(target string) { migrated = target },
		Shutdown: func() { shutdown = true }, LAN: true, LanNoAuth: true, AllowedHosts: []string{"fixture.lan"}}, nil)
	local := runRequest(s, "GET", api+"/capabilities", "localhost", "127.0.0.1:8000", nil, nil)
	remote := runRequest(s, "GET", api+"/capabilities", "fixture.lan", "192.168.1.2:9300", nil, nil)
	if !strings.Contains(local.Body.String(), "legacy_preserved") || strings.Contains(remote.Body.String(), "data_profile") {
		t.Fatal("profile metadata owner gate missing")
	}
	if w := runRequest(s, "POST", api+"/desktop/migrate-profile", "localhost", "127.0.0.1:8000", map[string]string{"Origin": "http://localhost"}, nil); w.Code != 403 {
		t.Fatalf("missing CSRF HTTP %d", w.Code)
	}
	manager := recorder.New(context.Background(), recorder.Dependencies{
		Settings: func() (recorder.Settings, []recorder.Room) { return recorder.Defaults(), nil },
		Root:     func(string) (store.RootGrant, bool) { return store.RootGrant{Path: parent}, true },
		Disk:     func(string) (string, uint64, error) { return "fixture", 10 << 30, nil },
		Resolve: func(ctx context.Context, _ recorder.Room, _ int) (recorder.Source, error) {
			<-ctx.Done()
			return recorder.Source{}, ctx.Err()
		},
	})
	defer manager.Close()
	if err := manager.Start(recorder.Room{ID: "123"}, false); err != nil {
		t.Fatal(err)
	}
	guarded := &Server{cfg: s.cfg, recorder: manager}
	refused := httptest.NewRecorder()
	guarded.migrateProfile(refused, nil)
	if refused.Code != 409 || !strings.Contains(refused.Body.String(), "update_recording_active") || migrated != "" || shutdown {
		t.Fatalf("migration with a recording: HTTP %d, %s", refused.Code, refused.Body)
	}
	w := runRequest(s, "POST", api+"/desktop/migrate-profile", "localhost", "127.0.0.1:8000", nil, nil)
	if w.Code != 202 || migrated != filepath.Join(parent, "data") || !shutdown {
		t.Fatalf("migration HTTP %d (scheduled %q, stopped %t)", w.Code, migrated, shutdown)
	}
}
