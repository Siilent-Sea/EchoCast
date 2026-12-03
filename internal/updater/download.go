package updater

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"echocast/internal/store"
)

func (s *Service) Stage(ctx context.Context, raw Envelope, current, target string, opts Transfer) (string, error) {
	m, err := Verify(raw, s.key)
	if err != nil {
		return "", err
	}
	if !m.Newer(current) {
		return "", ErrVersion
	}
	asset, err := m.Asset(runtime.GOOS, runtime.GOARCH)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(s.Dir, 0700); err != nil {
		return "", err
	}
	lock, err := store.Lock(filepath.Join(s.Dir, ".update.lock"))
	if err != nil {
		return "", err
	}
	defer lock.Close()
	var last error
	for _, src := range sources(asset.URL, opts) {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		staged, err := s.download(ctx, src, asset, opts)
		if err != nil {
			if last == nil || errors.Is(err, ErrIntegrity) {
				last = err
			}
			continue
		}
		id := store.ID()
		ticket := Ticket{Manifest: raw, Target: target, Staged: staged}
		if err := store.Atomic(filepath.Join(s.Dir, id+".json"), ticket); err != nil {
			os.Remove(staged)
			return "", err
		}
		return id, nil
	}
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	return "", last
}

func (s *Service) download(ctx context.Context, src source, asset Asset, opts Transfer) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	opts.report(Progress{Phase: "downloading", Source: src.label, Total: asset.Bytes})
	res, err := s.read(ctx, src)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	if res.ContentLength >= 0 && res.ContentLength != asset.Bytes {
		return "", ErrIntegrity
	}
	file, err := os.CreateTemp(s.Dir, "download-")
	if err != nil {
		return "", err
	}
	keep := false
	defer func() {
		file.Close()
		if !keep {
			os.Remove(file.Name())
		}
	}()
	progress := &downloadProgress{Reader: res.Body, cancel: cancel, stallTimeout: s.stallTimeout,
		report: opts.report, value: Progress{Phase: "downloading", Source: src.label, Total: asset.Bytes}}
	if err := copyVerified(file, progress, asset, func(n int64) {
		opts.report(Progress{Phase: "verifying_binary", Source: src.label, Bytes: n, Total: asset.Bytes})
	}); err != nil {
		return "", err
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if err := file.Close(); err != nil {
		return "", err
	}
	keep = true
	return file.Name(), nil
}

type downloadProgress struct {
	io.Reader
	cancel       context.CancelFunc
	stallTimeout time.Duration
	report       func(Progress)
	value        Progress
	last         time.Time
}

func (p *downloadProgress) Read(buf []byte) (int, error) {
	timer := time.AfterFunc(p.stallTimeout, p.cancel)
	n, err := p.Reader.Read(buf)
	timer.Stop()
	p.value.Bytes += int64(n)
	if time.Since(p.last) >= 150*time.Millisecond {
		p.value.Bytes = min(p.value.Bytes, p.value.Total)
		p.report(p.value)
		p.last = time.Now()
	}
	return n, err
}

func copyVerified(out *os.File, in io.Reader, asset Asset, verify func(int64)) error {
	digest := sha256.New()
	n, err := io.Copy(io.MultiWriter(out, digest), io.LimitReader(in, asset.Bytes+1))
	if err != nil {
		return err
	}
	if verify != nil {
		verify(min(n, asset.Bytes))
	}
	if n != asset.Bytes || hex.EncodeToString(digest.Sum(nil)) != strings.ToLower(asset.SHA256) {
		return ErrIntegrity
	}
	return out.Sync()
}
