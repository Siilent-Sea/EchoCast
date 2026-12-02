package server

import (
	"bytes"
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"echocast/internal/exporter"
	"echocast/internal/segments"
	"echocast/internal/store"
)

func TestClipAndPreviewProductionRoutes(t *testing.T) {
	ff, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Fatal(err)
	}
	scratch := t.TempDir()
	output := filepath.Join(scratch, "media")
	if err := os.Mkdir(output, 0700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	fixture := filepath.Join(output, "fixture.mp4")
	args := []string{"-nostdin", "-v", "error", "-f", "lavfi", "-i", "testsrc2=s=96x64:r=20:d=4", "-f", "lavfi", "-i", "sine=frequency=1000:d=4",
		"-g", "20", "-keyint_min", "20", "-sc_threshold", "0", "-c:v", "libx264", "-pix_fmt", "yuv420p", "-c:a", "aac", "-movflags", "faststart", fixture}
	if b, e := exec.CommandContext(ctx, ff, args...).CombinedOutput(); e != nil {
		t.Fatalf("fixture: %v %s", e, b)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := localFixture(t, Config{DataDir: filepath.Join(scratch, "profile"), LocalURL: "http://" + listener.Addr().String()}, nil)
	relay := &http.Server{Handler: s}
	go relay.Serve(listener)
	defer relay.Close()
	request := func(method, route string, body any) *httptest.ResponseRecorder {
		return runRequest(s, method, api+route, "localhost", "127.0.0.1:8100", nil, body)
	}
	cfg := jsonResponse[Settings](t, request("PATCH", "/settings", map[string]any{"expected_revision": 0, "roots": []store.RootGrant{{Path: output, Permissions: []string{"list", "read-media", "create-output"}}}}), 200)
	root := cfg.Roots[0].ID
	opened := jsonResponse[struct {
		Ref segments.MediaRef `json:"media_ref"`
	}](t, request("POST", "/fs/open", map[string]string{"root_id": root, "rel": "fixture.mp4"}), 200)
	_, err = s.annotations.Put(opened.Ref, 0, []segments.Candidate{{
		ID: "example", Interval: segments.Interval{Start: 1350, End: 2750}, Track: "chapter", Kind: "song", Title: "Fixture", Source: "manual", Confidence: 1,
	}}, nil, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"fast", "accurate"} {
		result := jsonResponse[struct{ Outcomes []exporter.Outcome }](t, request("POST", "/export/clips", map[string]any{
			"root_id": root, "dir_rel": ".", "media_ref": opened.Ref, "mode": mode, "clips": []map[string]string{{"candidate_id": "example", "name": "../CON<>"}},
		}), 200)
		if len(result.Outcomes) != 1 {
			t.Fatal(result)
		}
		outcome := result.Outcomes[0]
		if outcome.Error != "" || outcome.Video != "h264" || outcome.Audio != "aac" || outcome.Width != 96 || outcome.Height != 64 ||
			strings.ContainsAny(outcome.Name, "/<>") || outcome.Start > 1350 || outcome.Duration < 1100 {
			t.Fatalf("%s export: %+v", mode, outcome)
		}
		if mode == "accurate" && outcome.Start != 1350 || mode == "fast" && outcome.Start != 1000 {
			t.Fatalf("%s timestamp: %+v", mode, outcome)
		}
	}
	files, _ := os.ReadDir(output)
	if len(files) != 3 {
		t.Fatalf("files after two atomic exports=%v", files)
	}
	for _, aspect := range []string{"16:9", "3:4"} {
		preview := jsonResponse[struct {
			ID            string `json:"preview_id"`
			Src           string
			Width, Height int
		}](t, request("POST", "/export/cover-preview", map[string]any{"media_ref": opened.Ref, "time_ms": 1300, "aspect": aspect}), 200)
		ratio := float64(preview.Width) / float64(preview.Height)
		if aspect == "3:4" && ratio != .75 || aspect == "16:9" && ratio < 1.7 {
			t.Fatalf("incorrect aspect %v", preview)
		}
		if files, _ := os.ReadDir(output); len(files) != 3 && aspect == "16:9" {
			t.Fatal("preview wrote to disk")
		}
		image := runRequest(s, "GET", preview.Src, "localhost", "127.0.0.1:8100", nil, nil)
		if image.Code != 200 || !bytes.HasPrefix(image.Body.Bytes(), []byte{0xff, 0xd8}) {
			t.Fatal("preview invalid JPEG")
		}
		saved := jsonResponse[map[string]string](t, request("POST", "/export/cover-commit", map[string]any{"root_id": root, "preview_id": preview.ID, "name": "cover"}), 201)
		raw, err := os.ReadFile(filepath.Join(output, saved["name"]))
		if err != nil || !bytes.Equal(raw, image.Body.Bytes()) {
			t.Fatalf("saved cover differs %v", err)
		}
		used := request("POST", "/export/cover-commit", map[string]any{"root_id": root, "preview_id": preview.ID, "name": "cover"})
		if used.Code != 404 {
			t.Fatalf("reused preview status %d", used.Code)
		}
	}
	for _, name := range []string{"cover.jpg", "cover (2).jpg"} {
		if _, err := os.Stat(filepath.Join(output, name)); err != nil {
			t.Fatal(fmt.Sprintf("missing collision-safe %s: %v", name, err))
		}
	}
}
