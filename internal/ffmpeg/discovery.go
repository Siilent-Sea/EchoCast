package ffmpeg

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

type Tool struct {
	Path   string `json:"path"`
	Source string `json:"source"`
}

type Tools struct {
	FFmpeg  Tool `json:"ffmpeg"`
	FFprobe Tool `json:"ffprobe"`
}

func binaryName(tool string) string {
	if runtime.GOOS == "windows" {
		return tool + ".exe"
	}
	return tool
}

// ProbeVersion always runs through the application supervisor.
func (s *Supervisor) ProbeVersion(ctx context.Context, tool, path string) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	result, err := s.RunProbe(ctx, path, []string{"-version"}, nil)
	if err != nil {
		return err
	}
	if !strings.HasPrefix(result.Stdout, tool+" version ") {
		return errors.New("unexpected media tool version output")
	}
	return nil
}

// Discover gives a valid owner override precedence over managed and PATH copies.
func (s *Supervisor) Discover(ctx context.Context, dataDir, customFFmpeg, customFFprobe string) Tools {
	probe := func(tool, custom string) Tool {
		if custom != "" && s.ProbeVersion(ctx, tool, custom) == nil {
			return Tool{custom, "custom"}
		}
		if path := managedPath(dataDir, tool); path != "" && s.ProbeVersion(ctx, tool, path) == nil {
			return Tool{path, "managed"}
		}
		if path, err := exec.LookPath(tool); err == nil {
			if absolute, err := filepath.Abs(path); err == nil && s.ProbeVersion(ctx, tool, absolute) == nil {
				return Tool{absolute, "path"}
			}
		}
		return Tool{Source: "missing"}
	}
	var tools Tools
	var group sync.WaitGroup
	group.Go(func() { tools.FFmpeg = probe("ffmpeg", customFFmpeg) })
	group.Go(func() { tools.FFprobe = probe("ffprobe", customFFprobe) })
	group.Wait()
	return tools
}

func managedPath(dataDir, tool string) string {
	dir := filepath.Join(dataDir, "bin")
	if stat, err := os.Lstat(dir); err != nil || !stat.IsDir() {
		return ""
	}
	path := filepath.Join(dir, binaryName(tool))
	if stat, err := os.Lstat(path); err == nil && stat.Mode().IsRegular() {
		return path
	}
	return ""
}
