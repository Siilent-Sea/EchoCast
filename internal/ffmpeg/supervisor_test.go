package ffmpeg

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestInteractiveShutdownWritesPlayableTrailer(t *testing.T) {
	binary, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Fatal(err)
	}
	probe, err := exec.LookPath("ffprobe")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "recording.wav")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	supervisor := New(ctx)
	defer supervisor.Close()
	complete := make(chan error, 1)
	go func() {
		_, err := supervisor.RunInteractiveRecorder(ctx, binary, []string{
			"-v", "error", "-re", "-f", "lavfi", "-i", "sine=frequency=440:sample_rate=8000", "-c:a", "pcm_s16le", "-flush_packets", "1", path,
		})
		complete <- err
	}()
	deadline := time.Now().Add(4 * time.Second)
	for {
		stat, err := os.Stat(path)
		if err == nil && stat.Size() >= 4096 && supervisor.Active() == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("could not observe an active writing FFmpeg process")
		}
		time.Sleep(20 * time.Millisecond)
	}
	supervisor.Close()
	if err := <-complete; err != nil {
		t.Fatalf("interactive q did not finalize: %v", err)
	}
	if supervisor.Active() != 0 {
		t.Fatal("FFmpeg still tracked after close")
	}
	result, err := New(ctx).RunProbe(ctx, probe, []string{"-v", "error", "-show_entries", "format=duration", "-of", "default=nw=1", path}, nil)
	if err != nil || len(result.Stdout) < 10 {
		t.Fatalf("unreadable trailer: %v", err)
	}
	if _, err := supervisor.RunCancellable(ctx, binary, []string{"-version"}, nil, nil, nil); err == nil {
		t.Fatal("supervisor re-opened after Close")
	}
}
