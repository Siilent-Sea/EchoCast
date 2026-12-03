package updater

import (
	"context"
	"crypto/ed25519"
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

	"echocast/internal/media"
)

func signedFixture(t *testing.T, version, binary string) (ed25519.PublicKey, Envelope, string) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256([]byte(binary))
	asset := Asset{OS: runtime.GOOS, Arch: runtime.GOARCH, URL: ReleasePage + "/download/v" + version + "/echo-bin",
		Bytes: int64(len(binary)), SHA256: hex.EncodeToString(digest[:])}
	raw, err := Encode(Manifest{Schema: 1, Version: version, Published: "2026-01-01T00:00:00Z", Assets: []Asset{asset}}, priv)
	if err != nil {
		t.Fatal(err)
	}
	wire, err := json.Marshal(raw)
	if err != nil {
		t.Fatal(err)
	}
	return pub, raw, string(wire)
}

func wireResponse(r *http.Request, payload string) *http.Response {
	return &http.Response{StatusCode: 200, ContentLength: int64(len(payload)), Header: make(http.Header),
		Body: io.NopCloser(strings.NewReader(payload)), Request: r}
}

func TestCheckFallsBackAfterTimeoutAndTamperedManifest(t *testing.T) {
	pub, _, wire := signedFixture(t, "1.2.0", "good")
	mirror := "https://mirror.example/echocast"
	var attempts []string
	service := New(t.TempDir(), pub, fixture(func(r *http.Request) (*http.Response, error) {
		attempts = append(attempts, r.URL.Host)
		switch r.URL.Host {
		case "mirror.example":
			if r.URL.String() != mirror+"/latest/download/version.json" {
				t.Fatalf("unexpected mirror route %s", r.URL.Path)
			}
			<-r.Context().Done()
			return nil, r.Context().Err()
		case "gh-proxy.org":
			return wireResponse(r, strings.Replace(wire, "1.2.0", "9.2.0", 1)), nil
		case "gh-proxy.com":
			return wireResponse(r, strings.Repeat("x", indexLimit+1)), nil
		default:
			return wireResponse(r, wire), nil
		}
	}))
	service.checkTimeout = 20 * time.Millisecond
	_, m, source, err := service.Check(context.Background(), Transfer{Mirror: mirror, Current: "1.0.0"})
	if err != nil || m.Version != "1.2.0" || source != "GitHub" {
		t.Fatalf("fallback manifest %q from %q: %v", m.Version, source, err)
	}
	if got := strings.Join(attempts, ","); got != "mirror.example,gh-proxy.org,gh-proxy.com,github.com" {
		t.Fatalf("unexpected attempts: %s", got)
	}
}

type stalledBody struct{ ctx context.Context }

func (b stalledBody) Read([]byte) (int, error) {
	<-b.ctx.Done()
	return 0, b.ctx.Err()
}
func (stalledBody) Close() error { return nil }

func TestStageFallsBackAfterStallAndWrongDigest(t *testing.T) {
	pub, raw, _ := signedFixture(t, "1.2.0", "good")
	var phases []Progress
	service := New(t.TempDir(), pub, fixture(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Host {
		case "gh-proxy.org":
			return &http.Response{StatusCode: 200, ContentLength: 4, Body: stalledBody{r.Context()}, Header: make(http.Header)}, nil
		case "gh-proxy.com":
			return wireResponse(r, "even"), nil
		default:
			return wireResponse(r, "good"), nil
		}
	}))
	service.stallTimeout = 20 * time.Millisecond
	id, err := service.Stage(context.Background(), raw, "1.0.0", filepath.Join(t.TempDir(), "EchoCast"),
		Transfer{Report: func(p Progress) { phases = append(phases, p) }})
	if err != nil {
		t.Fatal(err)
	}
	defer service.Remove(id)
	last := phases[len(phases)-1]
	if last.Phase != "verifying_binary" || last.Source != "GitHub" || last.Bytes != 4 || last.Total != 4 {
		t.Fatalf("last progress: %+v", last)
	}
	if downloads, _ := filepath.Glob(filepath.Join(service.Dir, "download-*")); len(downloads) != 1 {
		t.Fatalf("leftover partial downloads: %v", downloads)
	}
}

func TestUpdateRedirectAndPrivateDestinationPolicy(t *testing.T) {
	blocked := []string{
		"http://gh-proxy.org/https://github.com/Siilent-Sea/EchoCast/releases/download/v1.0.0/version.json",
		"https://127.0.0.1/version.json", "https://gh-proxy.org/https://169.254.169.254/version.json",
		"https://gh-proxy.org/https://github.com/other/repo/releases/download/v1.0.0/version.json",
		"https://gh-proxy.org/https://github.com/Siilent-Sea/EchoCast/releases/download/v1.0.0/%76ersion.json",
		"https://gh-proxy.org/https://release-assets.githubusercontent.com/github-production-release-asset/123/1fe79de7-5d54-4610-b3df-34c68966bc6b",
		"https://gh-proxy.org.evil.example/version.json",
	}
	for _, redirect := range blocked {
		t.Run(redirect, func(t *testing.T) {
			src := sources(IndexURL, Transfer{})[0]
			service := New(t.TempDir(), nil, fixture(func(r *http.Request) (*http.Response, error) {
				if r.URL.String() != src.address {
					t.Fatal("forbidden redirect reached transport")
				}
				res := wireResponse(r, "")
				res.StatusCode = http.StatusFound
				res.Header.Set("Location", redirect)
				return res, nil
			}))
			if _, err := service.read(context.Background(), src); !errors.Is(err, ErrAddress) {
				t.Fatalf("redirect error %v", err)
			}
		})
	}
	for _, raw := range []string{"https://127.0.0.1/x", "https://a.example:444/x", "https://u:p@a.example/x", "https://a.example/x?k=secret", "https://a.example/a/../x", "https://a.example/x#"} {
		if _, err := MirrorPrefix(raw); !errors.Is(err, ErrAddress) {
			t.Fatalf("invalid prefix accepted: %s", raw)
		}
	}
	for _, address := range []string{"127.0.0.1:443", "169.254.169.254:443", "[::1]:443", "192.168.0.1:443"} {
		if _, err := media.NewTransport().DialContext(context.Background(), "tcp", address); !errors.Is(err, media.ErrPolicy) {
			t.Fatalf("private destination accepted: %s (%v)", address, err)
		}
	}
}

func TestCancelledDownloadDoesNotStageOrFallThrough(t *testing.T) {
	pub, raw, _ := signedFixture(t, "1.2.0", "good")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	service := New(t.TempDir(), pub, fixture(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "gh-proxy.org" {
			t.Fatal("cancelled download fell through")
		}
		cancel()
		return nil, r.Context().Err()
	}))
	if _, err := service.Stage(ctx, raw, "1.0.0", filepath.Join(t.TempDir(), "EchoCast"), Transfer{}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(service.Dir)
	if err != nil || len(entries) != 1 || entries[0].Name() != ".update.lock" {
		t.Fatalf("cancelled update left files: %v %v", entries, err)
	}
}
