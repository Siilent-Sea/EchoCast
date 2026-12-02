package server

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"echocast/internal/media"
	"golang.org/x/sync/singleflight"
)

type remuxEntry struct {
	path string
	size int64
	used time.Time
}
type remuxCache struct {
	mu       sync.Mutex
	entries  map[string]remuxEntry
	total    int64
	requests singleflight.Group
}

const remuxLimit int64 = 8 << 30

func (c *remuxCache) open(key string) *os.File {
	c.mu.Lock()
	defer c.mu.Unlock()
	record, ok := c.entries[key]
	if !ok {
		return nil
	}
	f, err := os.Open(record.path)
	if err != nil {
		delete(c.entries, key)
		c.total -= record.size
		return nil
	}
	record.used = time.Now()
	c.entries[key] = record
	return f
}
func (c *remuxCache) publish(key, path string, size int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = map[string]remuxEntry{}
	}
	for c.total+size > remuxLimit || len(c.entries) >= 8 {
		var oldest string
		for k, v := range c.entries {
			if oldest == "" || v.used.Before(c.entries[oldest].used) {
				oldest = k
			}
		}
		if oldest == "" {
			break
		}
		previous := c.entries[oldest]
		os.Remove(previous.path)
		c.total -= previous.size
		delete(c.entries, oldest)
	}
	c.entries[key] = remuxEntry{path, size, time.Now()}
	c.total += size
}
func (c *remuxCache) close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, entry := range c.entries {
		os.Remove(entry.path)
	}
	clear(c.entries)
	c.total = 0
}

type boundedRemux struct {
	io.Writer
	size int64
}

func (w *boundedRemux) Write(bytes []byte) (int, error) {
	if w.size+int64(len(bytes)) > remuxLimit {
		return 0, errors.New("remux size exceeded")
	}
	n, err := w.Writer.Write(bytes)
	w.size += int64(n)
	return n, err
}

func (s *Server) replayMP4(w http.ResponseWriter, r *http.Request, id string, f *os.File, idx *media.FLVIndex, start int64) {
	ff := s.ffPath()
	if ff == "" {
		problem(w, 503, "ffmpeg_unavailable")
		return
	}
	w.Header().Set("Content-Type", "video/mp4")
	w.Header().Set("Accept-Ranges", "bytes")
	if r.Method == "HEAD" {
		return
	}
	info, err := f.Stat()
	if err != nil {
		sendError(w, err)
		return
	}
	key := fmt.Sprintf("%s:%d:%d:%d", id, info.Size(), info.ModTime().UnixNano(), idx.OriginMS(start))
	if stored := s.remux.open(key); stored != nil {
		defer stored.Close()
		http.ServeContent(w, r, "replay.mp4", info.ModTime(), stored)
		return
	}
	_, err, _ = s.remux.requests.Do(key, func() (any, error) {
		if existing := s.remux.open(key); existing != nil {
			existing.Close()
			return nil, nil
		}
		// Safari issues byte ranges for progressive MP4, including an initial
		// bytes=0-1 probe. Publish a complete fragmented file before serving it.
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
		defer cancel()
		dir := filepath.Join(s.cfg.DataDir, "cache", "replay")
		if err := os.MkdirAll(dir, 0700); err != nil {
			return nil, err
		}
		file, err := os.CreateTemp(dir, "remux-")
		if err != nil {
			return nil, err
		}
		keep := false
		defer func() {
			file.Close()
			if !keep {
				os.Remove(file.Name())
			}
		}()
		pr, pw := io.Pipe()
		complete := make(chan struct{})
		go func() { defer close(complete); pw.CloseWithError(idx.Replay(pw, f, start)) }()
		buffer := &boundedRemux{Writer: file}
		args := []string{"-v", "error", "-protocol_whitelist", "pipe", "-f", "flv", "-i", "pipe:0", "-c", "copy", "-f", "mp4",
			"-movflags", "frag_keyframe+empty_moov+default_base_moof", "pipe:1"}
		_, err = s.ff.Output(ctx, ff, args, pr, buffer)
		pr.Close()
		<-complete
		if err != nil || buffer.size < 64 {
			return nil, errors.New("local remux failed")
		}
		if err = file.Sync(); err != nil {
			return nil, err
		}
		if err = file.Close(); err != nil {
			return nil, err
		}
		keep = true
		s.remux.publish(key, file.Name(), buffer.size)
		return nil, nil
	})
	if err != nil {
		sendError(w, err)
		return
	}
	stored := s.remux.open(key)
	if stored == nil {
		sendError(w, os.ErrNotExist)
		return
	}
	defer stored.Close()
	w.Header().Set("ETag", strconv.Quote(key))
	http.ServeContent(w, r, "replay.mp4", info.ModTime(), stored)
}
