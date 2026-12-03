package recorder

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"echocast/internal/danmaku"
	"echocast/internal/media"
	"echocast/internal/store"
)

func flvTag(kind byte, ts uint32, body []byte) []byte {
	b := make([]byte, len(body)+15)
	b[0], b[3] = kind, byte(len(body))
	b[4], b[5], b[6], b[7] = byte(ts>>16), byte(ts>>8), byte(ts), byte(ts>>24)
	copy(b[11:], body)
	binary.BigEndian.PutUint32(b[len(b)-4:], uint32(len(body)+11))
	return b
}
func captureFixture() []byte {
	b := []byte("FLV\x01\x05\x00\x00\x00\x09\x00\x00\x00\x00")
	for _, tag := range [][]byte{
		flvTag(9, 0, []byte{0x17, 0, 0, 0, 0}), flvTag(8, 0, []byte{0xaf, 0}),
		flvTag(9, 1000, []byte{0x17, 1, 0, 0, 0}), flvTag(8, 1050, []byte{0xaf, 1}),
		flvTag(9, 2000, []byte{0x17, 1, 0, 0, 0}), flvTag(8, 2090, []byte{0xaf, 1}),
		flvTag(9, 2500, []byte{0x27, 1, 0, 0, 0}),
	} {
		b = append(b, tag...)
	}
	return b
}
func TestTemplateContainmentAndWebhookPolicy(t *testing.T) {
	cfg := Defaults()
	cfg.CustomTemplate = true
	cfg.Template = "{{ name }}/{{ title }}-{{ seq }}"
	path, err := RenderTemplate(cfg, Room{ID: "1", UID: "2", Name: "CON"}, "../../evil<>;\\pipe", time.Now(), 9)
	if err != nil || !strings.HasPrefix(path, "_CON/") || strings.ContainsAny(path, "<>\\") || strings.Count(path, "/") != 1 || strings.Contains(path, "..") {
		t.Fatalf("render %q %v", path, err)
	}
	cfg.Template = "../../escape"
	if _, err := RenderTemplate(cfg, Room{}, "", time.Now(), 0); !errors.Is(err, ErrSettings) {
		t.Fatalf("template: %v", err)
	}
	cfg.Webhook = "http://127.0.0.1:1/"
	if err := SendWebhook(context.Background(), cfg, "Fixture", Fragment{}); !errors.Is(err, media.ErrPolicy) {
		t.Fatalf("private webhook: %v", err)
	}
}
func TestTemplatePreservesBracesInDataAndFitsUnicodeNames(t *testing.T) {
	cfg := Defaults()
	cfg.CustomTemplate = true
	cfg.Template = "{{ name }}/{{ title }}"
	s, err := RenderTemplate(cfg, Room{Name: "an {artist}"}, strings.Repeat("📻", 70), time.Now(), 1)
	if err != nil || !strings.HasPrefix(s, "an {artist}/") {
		t.Fatalf("template rejected room metadata: %q %v", s, err)
	}
	dir := t.TempDir()
	stem := filepath.Join(dir, filepath.FromSlash(s))
	if err := os.MkdirAll(filepath.Dir(stem), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(stem+"-18446744073709551615-12345678 (9999).flv", nil, 0600); err != nil {
		t.Fatal(err)
	}
	cfg.Template = "{{ unknown }}"
	if _, err := RenderTemplate(cfg, Room{}, "", time.Now(), 1); !errors.Is(err, ErrSettings) {
		t.Fatalf("unknown variable: %v", err)
	}
}
func TestConcurrentSplitStopDiskPressureAndSidecar(t *testing.T) {
	scratch := t.TempDir()
	data := filepath.Join(scratch, "profile")
	output := filepath.Join(scratch, "output")
	for _, dir := range []string{data, output} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	doc, err := store.Open(filepath.Join(data, "index.json"), Index{Schema: 1})
	if err != nil {
		t.Fatal(err)
	}
	root := store.RootGrant{ID: "fixture", Path: output, Permissions: []string{"list", "create-output", "read-media"}}
	cfg := Defaults()
	cfg.Root = root.ID
	room := Room{ID: "1", UID: "9", Name: "Fixture"}
	var free atomic.Uint64
	free.Store(2 << 30)
	var active atomic.Int32
	var now atomic.Int64
	now.Store(time.Now().UnixNano())
	started := make(chan struct{}, 8)
	chatReady := make(chan struct{}, 8)
	m := New(context.Background(), Dependencies{
		Now: func() time.Time { return time.Unix(0, now.Load()) }, DataDir: data, Index: doc, Settings: func() (Settings, []Room) { return cfg, []Room{room} },
		Root:    func(id string) (store.RootGrant, bool) { return root, id == root.ID },
		Resolve: func(context.Context, Room, int) (Source, error) { return Source{Live: true, Title: "Test"}, nil },
		Capture: func(ctx context.Context, _ Source, w io.Writer) (string, error) {
			active.Add(1)
			defer active.Add(-1)
			if _, err := w.Write(captureFixture()); err != nil {
				return "", err
			}
			started <- struct{}{}
			<-ctx.Done()
			return "graceful_q", nil
		},
		Chat: func(string) (<-chan danmaku.Event, func(), error) {
			ch := make(chan danmaku.Event, 8)
			for i := 0; i < 4; i++ {
				ch <- danmaku.Event{Type: "DANMU_MSG", Text: "bounded <tone> &"}
			}
			chatReady <- struct{}{}
			return ch, func() {}, nil
		},
		Disk: func(string) (string, uint64, error) { return "fixture", free.Load(), nil }, Meter: 15 * time.Millisecond,
	})
	m.Run()
	defer m.Close()
	wait := func(ch <-chan struct{}) {
		t.Helper()
		select {
		case <-ch:
		case <-time.After(2 * time.Second):
			t.Fatal("recording event not reached")
		}
	}
	waitWritten := func() {
		t.Helper()
		until := time.Now().Add(2 * time.Second)
		for time.Now().Before(until) {
			for _, item := range doc.Read().Fragments {
				if item.State != "writing" {
					continue
				}
				name := filepath.Join(output, item.RelativeDir, item.SidecarName)
				if info, err := os.Stat(name); err == nil && info.Size() > 60 {
					return
				}
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatal("sidecar did not write a complete row")
	}
	if err := m.Start(room, false); err != nil {
		t.Fatal(err)
	}
	wait(started)
	wait(chatReady)
	waitWritten()
	now.Add(int64(10 * time.Second))
	if !m.Split(room.ID) {
		t.Fatal("manual split refused")
	}
	wait(started)
	wait(chatReady)
	waitWritten()
	var calls sync.WaitGroup
	for i := 0; i < 20; i++ {
		if i%2 == 0 {
			calls.Go(func() { m.Split(room.ID) })
		} else {
			calls.Go(func() { m.Stop(room.ID) })
		}
	}
	calls.Wait()
	deadline := time.Now().Add(3 * time.Second)
	for m.Hold() && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if m.Hold() || active.Load() != 0 {
		t.Fatal("concurrent split/stop left active capture")
	}
	files := m.Files()
	if len(files) < 2 || files[0].FragmentID <= files[1].FragmentID || files[0].RecordingID != files[1].RecordingID {
		t.Fatalf("fragments %v", files)
	}
	for _, item := range files[len(files)-2:] {
		bounded, err := m.Danmaku(item.ID)
		if err != nil || len(bounded) == 0 || !strings.HasPrefix(bounded[0].Position, "0.0") || bounded[0].Text != "bounded <tone> &" {
			t.Fatalf("sidecar in %s %v %v", item.ID, bounded, err)
		}
	}
	if err := m.Start(room, false); err != nil {
		t.Fatal(err)
	}
	wait(started)
	wait(chatReady)
	free.Store(1)
	deadline = time.Now().Add(3 * time.Second)
	for m.Hold() && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if m.Hold() || m.Files()[0].Reason != "disk_pressure" {
		t.Fatalf("low water mark did not finalize: %v", m.Status())
	}
	item := doc.Read().Fragments[m.Files()[0].ID]
	f, err := root.Open(data, filepath.ToSlash(filepath.Join(item.RelativeDir, item.SidecarName)), "read-media")
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
	dir, err := root.Output(data, item.RelativeDir, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := dir.WriteFile(item.SidecarName, []byte("<i><d p=\"0.3,1\">complete</d><d p=\"2,1\">partial"), 0600); err != nil {
		t.Fatal(err)
	}
	dir.Close()
	recovered, err := m.Danmaku(item.ID)
	if err != nil || len(recovered) != 1 || recovered[0].Text != "complete" {
		t.Fatalf("recovered sidecar %v %v", recovered, err)
	}
	dir, err = root.Output(data, item.RelativeDir, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := dir.WriteFile(item.SidecarName, []byte("<?xml version=\"1.0\" encoding=\"UTF-8\"?><i>\n"), 0600); err != nil {
		t.Fatal(err)
	}
	dir.Close()
	emptyTruncated, err := m.Danmaku(item.ID)
	if err != nil || len(emptyTruncated) != 0 {
		t.Fatalf("header-only truncated sidecar should return empty list, got %v %v", emptyTruncated, err)
	}
}
func TestKeyframeSeekWithTruncatedTail(t *testing.T) {
	file, err := os.Create(filepath.Join(t.TempDir(), "crash.flv"))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	raw := append(captureFixture(), flvTag(9, 3300, []byte{0x17, 1, 0, 0, 0})[:14]...)
	if _, err := file.Write(raw); err != nil {
		t.Fatal(err)
	}
	idx, err := media.IndexFLV(file, int64(len(raw)))
	if err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	if err := idx.Replay(&output, file, 1800); err != nil {
		t.Fatal(err)
	}
	b := output.Bytes()
	expectedHeader := append(bytes.Clone(raw[:13]), flvTag(9, 0, []byte{0x17, 0, 0, 0, 0})...)
	if !bytes.HasPrefix(b, expectedHeader) || idx.OriginMS(1800) != 1000 {
		t.Fatalf("offset=%d invalid header", idx.OriginMS(1800))
	}
	b = b[len(expectedHeader)+17:]
	if media.Timestamp(b) != 0 || b[11] != 0x17 || b[12] != 1 {
		t.Fatal("keyframe timestamp or framing not rebased")
	}
	if bytes.Contains(output.Bytes(), []byte{9, 0, 0, 5, 0, 12, 228}) {
		t.Fatal("partial tag copied")
	}
}

func TestHealthyReconnectsKeepUsingWorkingSource(t *testing.T) {
	data, output := t.TempDir(), t.TempDir()
	index, err := store.Open(filepath.Join(data, "recordings.json"), Index{Schema: 1})
	if err != nil {
		t.Fatal(err)
	}
	root := store.RootGrant{ID: "out", Path: output, Permissions: []string{"create-output", "read-media"}}
	room := Room{ID: "1", UID: "2", Name: "Fixture"}
	cfg := Defaults()
	cfg.Root = root.ID
	synctest.Test(t, func(t *testing.T) {
		attempts := make(chan int, 12)
		m := New(t.Context(), Dependencies{
			DataDir: data, Index: index, Root: func(string) (store.RootGrant, bool) { return root, true },
			Settings: func() (Settings, []Room) { return cfg, []Room{room} },
			Disk:     func(string) (string, uint64, error) { return "fixture", 2 << 30, nil },
			Resolve: func(ctx context.Context, _ Room, n int) (Source, error) {
				attempts <- n
				return Source{URL: fmt.Sprint(n), Live: true}, nil
			},
			Capture: func(_ context.Context, s Source, dst io.Writer) (string, error) {
				if s.URL == "0" {
					return "natural", errors.New("unavailable primary")
				}
				_, err := dst.Write(captureFixture())
				return "natural", err
			},
			Chat: func(string) (<-chan danmaku.Event, func(), error) { return nil, func() {}, nil },
		})
		defer m.Close()
		if err := m.Start(room, false); err != nil {
			t.Fatal(err)
		}
		for n := 0; n < 9; n++ {
			select {
			case attempt := <-attempts:
				if attempt != min(n, 1) {
					t.Fatalf("attempt %d used source %d", n, attempt)
				}
			case <-time.After(70 * time.Second):
				t.Fatalf("recording stopped after %d resolves: %+v", n, m.Status())
			}
		}
	})
}
