package server

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha1"
	"crypto/sha512"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"echocast/internal/ffmpeg"
)

type mediaInstallArtifact struct {
	spec ffmpeg.Package
	data []byte
}

func fakeTools(t *testing.T, malicious bool) [2]mediaInstallArtifact {
	t.Helper()
	var result [2]mediaInstallArtifact
	for idx, tool := range []string{"ffmpeg", "ffprobe"} {
		text := []byte("#!/bin/sh\nprintf '" + tool + " version fixture\\n'\n")
		entry := "package/bin/" + tool
		var buf bytes.Buffer
		zip := gzip.NewWriter(&buf)
		writer := tar.NewWriter(zip)
		if err := writer.WriteHeader(&tar.Header{Name: entry, Mode: 0755, Size: int64(len(text)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := writer.Write(text); err != nil {
			t.Fatal(err)
		}
		if malicious && idx == 1 {
			if err := writer.WriteHeader(&tar.Header{Name: "package/bin/../../escape", Mode: 0644, Typeflag: tar.TypeReg}); err != nil {
				t.Fatal(err)
			}
		}
		if err := writer.Close(); err != nil {
			t.Fatal(err)
		}
		if err := zip.Close(); err != nil {
			t.Fatal(err)
		}
		data := bytes.Clone(buf.Bytes())
		digest := sha512.Sum512(data)
		result[idx] = mediaInstallArtifact{data: data, spec: ffmpeg.Package{
			Tool: tool, Name: "@fixture/" + tool, Version: "1.0.0", Entry: entry, BinaryBytes: int64(len(text)), ArchiveBytes: int64(len(data)),
			Integrity: "sha512-" + base64.StdEncoding.EncodeToString(digest[:]), SHA1: fmt.Sprintf("%x", sha1.Sum(data)),
		}}
	}
	return result
}
func fixtureInstall(t *testing.T, artifacts [2]mediaInstallArtifact, httpBehavior func(*http.Request, []byte) ([]byte, error)) ffmpeg.InstallOptions {
	var options ffmpeg.InstallOptions
	options.Packages = [2]ffmpeg.Package{artifacts[0].spec, artifacts[1].spec}
	options.Transport = fixtureTransport(func(req *http.Request) (*http.Response, error) {
		var archive mediaInstallArtifact
		if strings.Contains(req.URL.Path, "ffprobe") {
			archive = artifacts[1]
		} else {
			archive = artifacts[0]
		}
		host := req.URL.Hostname()
		if host != "registry.npmmirror.com" && host != "registry.npmjs.org" {
			t.Errorf("unexpected mirror %s", host)
		}
		tarball := "https://" + host + "/" + archive.spec.Name + "/-/" + archive.spec.Tool + ".tgz"
		blob := archive.data
		if !strings.HasSuffix(req.URL.Path, ".tgz") {
			blob, _ = json.Marshal(map[string]any{"name": archive.spec.Name, "version": archive.spec.Version, "dist": map[string]string{
				"tarball": tarball, "integrity": archive.spec.Integrity, "shasum": archive.spec.SHA1,
			}})
		} else if httpBehavior != nil {
			var err error
			blob, err = httpBehavior(req, blob)
			if err != nil {
				return nil, err
			}
		}
		return &http.Response{StatusCode: 200, Header: make(http.Header), ContentLength: int64(len(blob)), Body: io.NopCloser(bytes.NewReader(blob)), Request: req}, nil
	})
	return options
}
func awaitInstall(t *testing.T, s *Server, want string) toolInstallResponse {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
		status := jsonResponse[toolInstallResponse](t, runRequest(s, "GET", api+"/ffmpeg/install/status", "localhost", "127.0.0.1:8000", nil, nil), 200)
		if status.Stage == want {
			return status
		}
		if status.Stage == "error" || status.Stage == "done" || status.Stage == "canceled" {
			t.Fatalf("want stage %s, got %+v", want, status)
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s: %+v", want, s.installer.Status())
	return toolInstallResponse{}
}

func TestInstallerLiveCapabilitiesAndOwnerBoundary(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("version fixture uses /bin/sh")
	}
	t.Setenv("PATH", "")
	p := fakeTools(t, false)
	var blocked atomic.Bool
	blocked.Store(true)
	entered := make(chan struct{}, 2)
	opts := fixtureInstall(t, p, func(r *http.Request, data []byte) ([]byte, error) {
		if !blocked.Load() {
			return data, nil
		}
		entered <- struct{}{}
		<-r.Context().Done()
		return nil, r.Context().Err()
	})
	s := localFixture(t, Config{LAN: true, LanControl: true, AllowedHosts: []string{"studio.lan"}, toolInstallOptions: opts}, nil)
	const local = "127.0.0.1:8000"
	base := api + "/ffmpeg/install"
	for _, row := range []struct{ method, path string }{{"GET", "/status"}, {"POST", ""}, {"POST", "/cancel"}} {
		for _, header := range []map[string]string{nil, {"Cookie": "echocast_lan=" + s.lanSession, "X-EchoCast-CSRF": s.lanCSRF, "Origin": "http://studio.lan:9000"}} {
			result := runRequest(s, row.method, base+row.path, "studio.lan:9000", "192.168.10.4:45000", header, nil)
			if result.Code != 403 {
				t.Fatalf("non-owner %s %s got %d", row.method, row.path, result.Code)
			}
		}
	}
	caps := func(host, peer string, headers map[string]string) map[string]any {
		return jsonResponse[map[string]any](t, runRequest(s, "GET", api+"/capabilities", host, peer, headers, nil), 200)
	}
	before := caps("localhost", local, nil)
	if before["ffmpeg"] != false || before["ffprobe"] != false {
		t.Fatalf("non-isolated initial tools: %+v", before)
	}
	if v := runRequest(s, "POST", base, "localhost", local, map[string]string{"Origin": "http://localhost"}, nil); v.Code != 403 {
		t.Fatalf("missing CSRF: %d", v.Code)
	}
	if v := runRequest(s, "POST", base, "localhost", local, map[string]string{"Origin": "https://untrusted.invalid", "X-EchoCast-CSRF": s.csrf}, nil); v.Code != 403 {
		t.Fatalf("foreign origin: %d", v.Code)
	}
	if v := runRequest(s, "POST", base, "localhost", local, nil, map[string]string{"mirror": "https://example.org"}); v.Code != 400 {
		t.Fatalf("invalid mirror: %d", v.Code)
	}
	first := jsonResponse[toolInstallResponse](t, runRequest(s, "POST", base, "localhost", local, nil, nil), 202)
	if first.Mirror != ffmpeg.NPMMirror || first.TotalBytes <= 0 || first.Stage != "resolving" {
		t.Fatalf("default: %+v", first)
	}
	for n := 0; n < 2; n++ {
		select {
		case <-entered:
		case <-time.After(time.Second):
			t.Fatal("parallel fixture downloads not reached")
		}
	}
	conflict := jsonResponse[toolInstallResponse](t, runRequest(s, "POST", base, "localhost", local, nil, map[string]string{"mirror": "npmjs"}), 409)
	if conflict.ID != first.ID || conflict.Stage != "downloading" {
		t.Fatalf("conflict: %+v", conflict)
	}
	jsonResponse[toolInstallResponse](t, runRequest(s, "POST", base+"/cancel", "localhost", local, nil, nil), 200)
	awaitInstall(t, s, "canceled")
	if entries, err := os.ReadDir(filepath.Join(s.cfg.DataDir, "bin")); err != nil || len(entries) != 0 {
		t.Fatalf("canceled files remained: %v %v", entries, err)
	}

	// Let the retry use real extraction and supervised version checks.
	blocked.Store(false)
	jsonResponse[toolInstallResponse](t, runRequest(s, "POST", base, "localhost", local, nil, map[string]string{"mirror": "npmjs"}), 202)
	done := awaitInstall(t, s, "done")
	if done.Mirror != ffmpeg.NPMJS || done.DownloadedBytes != done.TotalBytes || done.FFmpeg.Source != "managed" || done.FFprobe.Source != "managed" {
		t.Fatalf("complete: %+v", done)
	}
	after := caps("localhost", local, nil)
	if after["ffmpeg"] != true || after["ffprobe"] != true {
		t.Fatalf("capabilities did not update automatically: %+v", after)
	}
	for _, tool := range []ffmpeg.Tool{done.FFmpeg, done.FFprobe} {
		out, err := exec.Command(tool.Path, "-version").Output()
		if err != nil || !bytes.Contains(out, []byte("version fixture")) {
			t.Fatalf("tool %s not executable: %v", tool.Path, err)
		}
	}
	peer := caps("studio.lan:9000", "192.168.10.4:45000", map[string]string{"Cookie": "echocast_lan=" + s.lanSession})
	if peer["media_tools"] != nil || peer["ffmpeg"] != true {
		t.Fatalf("LAN path disclosure or wrong flags: %+v", peer)
	}
}

func TestInstallerRejectsBadArtifactsWithoutOverwriting(t *testing.T) {
	for _, mode := range []string{"checksum", "tar-slip"} {
		t.Run(mode, func(t *testing.T) {
			p := fakeTools(t, mode == "tar-slip")
			opts := fixtureInstall(t, p, func(r *http.Request, data []byte) ([]byte, error) {
				if mode == "checksum" && strings.Contains(r.URL.Path, "ffprobe") {
					data = bytes.Clone(data)
					data[len(data)-1] ^= 16
				}
				return data, nil
			})
			s := localFixture(t, Config{toolInstallOptions: opts}, nil)
			bin := filepath.Join(s.cfg.DataDir, "bin")
			if err := os.Mkdir(bin, 0700); err != nil {
				t.Fatal(err)
			}
			names := []string{"ffmpeg", "ffprobe"}
			if runtime.GOOS == "windows" {
				names = []string{"ffmpeg.exe", "ffprobe.exe"}
			}
			for _, name := range names {
				if err := os.WriteFile(filepath.Join(bin, name), []byte("original"), 0755); err != nil {
					t.Fatal(err)
				}
			}
			jsonResponse[toolInstallResponse](t, runRequest(s, "POST", api+"/ffmpeg/install", "localhost", "127.0.0.1:8000", nil, nil), 202)
			got := awaitInstall(t, s, "error")
			want := "install_integrity"
			if mode == "tar-slip" {
				want = "install_archive"
			}
			if got.Error != want {
				t.Fatalf("got %s want %s", got.Error, want)
			}
			entries, err := os.ReadDir(bin)
			if err != nil || len(entries) != 2 {
				t.Fatalf("unexpected staged files: %v %v", entries, err)
			}
			for _, name := range names {
				if out, err := os.ReadFile(filepath.Join(bin, name)); err != nil || string(out) != "original" {
					t.Fatalf("overwrote prior %s", name)
				}
			}
		})
	}
}
