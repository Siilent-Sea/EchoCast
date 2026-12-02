package server

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"echocast/internal/media"
	"github.com/gorilla/websocket"
)

func TestFLVAndNestedHLSWireRoutes(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "video.flv")
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, ffmpeg, "-nostdin", "-v", "error", "-f", "lavfi", "-i", "color=c=teal:s=48x48:r=10:d=0.5",
		"-f", "lavfi", "-i", "sine=frequency=330:sample_rate=16000:d=0.5", "-c:v", "libx264", "-pix_fmt", "yuv420p", "-c:a", "aac", "-f", "flv", path)
	if err := cmd.Run(); err != nil {
		t.Fatal("generate FLV:", err)
	}
	fixture, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	s := localFixture(t, Config{}, fixtureTransport(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/video.flv":
			return fragResponse(r, "video/x-flv", fixture), nil
		case "/master.m3u8":
			return fragResponse(r, "application/vnd.apple.mpegurl", []byte("#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=1000\nvariant.m3u8?signature=example\n")), nil
		case "/variant.m3u8":
			return fragResponse(r, "application/vnd.apple.mpegurl", []byte("#EXTM3U\n#EXT-X-MAP:URI=\"init.mp4\"\n#EXTINF:1,\nsegment.m4s\n")), nil
		case "/init.mp4", "/segment.m4s":
			return fragResponse(r, "video/mp4", []byte("synthetic segment")), nil
		default:
			return nil, fmt.Errorf("unexpected fixture path %s", r.URL.Path)
		}
	}))
	ts := httptest.NewServer(s)
	defer ts.Close()
	for _, purpose := range []media.Purpose{media.FLV, media.HLS} {
		endpoint := "video.flv"
		if purpose == media.HLS {
			endpoint = "master.m3u8"
		}
		remote, _ := url.Parse("https://fixture.bilivideo.com/" + endpoint)
		handle, err := s.Broker.Mint(media.Resource{URL: remote, Purpose: purpose})
		if err != nil {
			t.Fatal(err)
		}
		if purpose == media.HLS {
			read := func(handle string) string {
				res, err := ts.Client().Get(ts.URL + handle)
				if err != nil {
					t.Fatal(err)
				}
				defer res.Body.Close()
				body, err := io.ReadAll(res.Body)
				if err != nil || res.StatusCode != 200 || res.Header.Get("Set-Cookie") != "" {
					t.Fatalf("HLS http=%d %v", res.StatusCode, err)
				}
				return string(body)
			}
			playlist := read(handle)
			if strings.Contains(playlist, "signature=") {
				t.Fatal("signed URL leaked")
			}
			nested := regexp.MustCompile(`/api/v1/proxy/hls/[a-f0-9]+`).FindString(playlist)
			if nested == "" {
				t.Fatal("master did not broker variant")
			}
			variants := regexp.MustCompile(`/api/v1/proxy/media/[a-f0-9]+`).FindAllString(read(nested), -1)
			if len(variants) != 2 {
				t.Fatalf("expected map and segment, got %d handles", len(variants))
			}
			for _, handle := range variants {
				if read(handle) != "synthetic segment" {
					t.Fatal("changed fragment")
				}
			}
			continue
		}
		reach := "ws" + strings.TrimPrefix(ts.URL, "http") + handle
		ws, response, err := websocket.DefaultDialer.Dial(reach, http.Header{"Origin": {ts.URL}})
		if err != nil {
			t.Fatal(err)
		}
		defer ws.Close()
		if response.StatusCode != 101 {
			t.Fatalf("FLV websocket status=%d", response.StatusCode)
		}
		ws.SetReadDeadline(time.Now().Add(time.Second))
		var normalized bytes.Buffer
		for {
			typ, data, err := ws.ReadMessage()
			if websocket.IsCloseError(err, 1011) {
				break
			}
			if err != nil || typ != websocket.BinaryMessage {
				t.Fatalf("FLV frame type=%d err=%v", typ, err)
			}
			normalized.Write(data)
		}
		if !bytes.HasPrefix(normalized.Bytes(), []byte("FLV")) || normalized.Len() != len(fixture) {
			t.Fatalf("invalid relay length=%d/%d", normalized.Len(), len(fixture))
		}
	}
}
func fragResponse(r *http.Request, mime string, body []byte) *http.Response {
	return &http.Response{Request: r, StatusCode: 200, Header: http.Header{"Content-Type": {mime}, "Set-Cookie": {"fixture=test-only"}}, ContentLength: int64(len(body)), Body: io.NopCloser(bytes.NewReader(body))}
}
