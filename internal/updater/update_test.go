package updater

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"echocast/internal/store"
)

type fixture func(*http.Request) (*http.Response, error)

func (f fixture) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestVerifiedDownloadAndRollback(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	target := filepath.Join(root, "echocast")
	original := "current version"
	newer := "higher version"
	if err := os.WriteFile(target, []byte(original), 0700); err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256([]byte(newer))
	asset := Asset{OS: runtime.GOOS, Arch: runtime.GOARCH, URL: ReleasePage + "/download/v1.1.0/echo-bin", Bytes: int64(len(newer)), SHA256: hex.EncodeToString(digest[:])}
	m := Manifest{Schema: 1, Version: "1.1.0", Published: time.Now().UTC().Format(time.RFC3339), Notes: []string{"Fixes"}, Assets: []Asset{asset}}
	signed, err := Encode(m, priv)
	if err != nil {
		t.Fatal(err)
	}
	wire, _ := json.Marshal(signed)
	supplied := newer
	hit := 0
	service := New(filepath.Join(root, "updates"), pub, fixture(func(r *http.Request) (*http.Response, error) {
		if r.Header.Get("Cookie") != "" || r.Header.Get("Authorization") != "" {
			t.Fatal("update provider received local credentials")
		}
		hit++
		body := supplied
		if strings.HasSuffix(r.URL.Path, "version.json") {
			body = string(wire)
		}
		return &http.Response{StatusCode: 200, Header: make(http.Header), ContentLength: int64(len(body)), Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
	}))
	raw, _, _, err := service.Check(context.Background(), Transfer{})
	if err != nil {
		t.Fatal(err)
	}
	supplied = strings.ToUpper(newer)
	if _, err := service.Stage(context.Background(), raw, "1.0.0", target, Transfer{}); !errors.Is(err, ErrIntegrity) {
		t.Fatalf("tampered same-size payload: %v", err)
	}
	if after, _ := os.ReadFile(target); string(after) != original {
		t.Fatal("active binary changed during download")
	}
	lock, err := store.Lock(filepath.Join(service.Dir, ".update.lock"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.Stage(context.Background(), raw, "1.0.0", target, Transfer{}); !errors.Is(err, store.ErrLocked) {
		t.Fatalf("OS lock was bypassed: %v", err)
	}
	lock.Close()
	supplied = newer
	id, err := service.Stage(context.Background(), raw, "1.0.0", target, Transfer{})
	if err != nil {
		t.Fatal(err)
	}
	defer service.Remove(id)
	ticket, manifest, verified, err := service.Ticket(id)
	if err != nil || manifest.Version != "1.1.0" {
		t.Fatalf("ticket %v", err)
	}
	if err := os.WriteFile(ticket.Staged, []byte("wrong"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := Swap(ticket, verified, nil); !errors.Is(err, ErrIntegrity) {
		t.Fatalf("post-stage tamper not detected: %v", err)
	}
	if err := os.WriteFile(ticket.Staged, []byte(newer), 0600); err != nil {
		t.Fatal(err)
	}
	readiness := errors.New("new service not ready")
	if err := Swap(ticket, verified, func() error {
		binary, _ := os.ReadFile(target)
		if string(binary) != newer {
			t.Fatal("new binary not visible during boot")
		}
		return readiness
	}); !errors.Is(err, readiness) {
		t.Fatalf("rollback: %v", err)
	}
	if after, _ := os.ReadFile(target); string(after) != original {
		t.Fatal("failed restart did not restore old executable")
	}
	if err := Swap(ticket, verified, func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	if after, _ := os.ReadFile(target); string(after) != newer {
		t.Fatal("verified binary not committed")
	}
	unsigned := raw
	unsigned.Signature = ""
	if _, err := Verify(unsigned, pub); !errors.Is(err, ErrSignature) {
		t.Fatalf("unsigned accepted %v", err)
	}
	tampered := raw
	tampered.Raw = []byte(strings.Replace(string(raw.Raw), "1.1.0", "1.2.0", 1))
	if _, err := Verify(tampered, pub); !errors.Is(err, ErrSignature) {
		t.Fatalf("modified manifest accepted %v", err)
	}
	m.Assets[0].URL = "https://github.com.evil.invalid/releases/bin"
	remote, _ := Encode(m, priv)
	if _, err := Verify(remote, pub); !errors.Is(err, ErrSignature) {
		t.Fatal("trusted signing key did not constrain the artifact origin")
	}
	if hit != 5 {
		t.Fatalf("unexpected wire interactions: %d", hit)
	}
}
