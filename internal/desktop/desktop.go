package desktop

import (
	"context"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

var ErrUnavailable = errors.New("desktop integration unavailable")

type Status struct {
	Count  int    `json:"count"`
	Notice string `json:"notice,omitempty"`
}
type Actions struct{ Open, Folder, Quit func() }
type Tray struct {
	ctx       context.Context
	exe       string
	snapshot  func() int
	actions   Actions
	mu        sync.Mutex
	cancel    context.CancelFunc
	done      chan struct{}
	available bool
	active    atomic.Bool
	closed    bool
	notices   chan string
}

func New(ctx context.Context, exe string, snapshot func() int, a Actions) *Tray {
	return &Tray{ctx: ctx, exe: exe, snapshot: snapshot, actions: a, available: supported(exe), notices: make(chan string, 8)}
}
func (t *Tray) Available() bool { return t.available }
func (t *Tray) Active() bool    { return t.active.Load() }
func (t *Tray) Notify(message string) {
	if t.Active() {
		select {
		case t.notices <- message:
		default:
		}
	}
}
func (t *Tray) Enable(enabled bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed {
		return
	}
	if !enabled {
		if t.cancel != nil {
			t.cancel()
			<-t.done
			t.cancel = nil
		}
		return
	}
	if t.cancel != nil {
		select {
		case <-t.done:
			t.cancel = nil
		default:
			return
		}
	}
	if !t.available {
		return
	}
	ctx, cancel := context.WithCancel(t.ctx)
	t.cancel = cancel
	done := make(chan struct{})
	t.done = done
	go func() {
		defer close(done)
		defer t.active.Store(false)
		runTray(ctx, t.exe, t.snapshot, t.notices, t.actions, func() { t.active.Store(true) })
	}()
}
func (t *Tray) Close() {
	t.Enable(false)
	t.mu.Lock()
	t.closed = true
	t.mu.Unlock()
}
func updateStatus(ctx context.Context, count func() int, notices <-chan string, send func(Status) error) error {
	if err := send(Status{Count: count()}); err != nil {
		return err
	}
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-tick.C:
			if err := send(Status{Count: count()}); err != nil {
				return err
			}
		case n := <-notices:
			if err := send(Status{Count: count(), Notice: n}); err != nil {
				return err
			}
		}
	}
}

var views = []string{"radio", "live", "epg", "playlist", "wall", "dashboard", "recorder", "social", "insights", "settings", "about"}

// Bookmark accepts only EchoCast views and never forwards external URLs.
func Bookmark(raw string) (string, error) {
	if raw == "" {
		return "", nil
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "echocast" || u.Host != "open" || u.User != nil || u.Path != "" && u.Path != "/" || u.Fragment != "" {
		return "", errors.New("invalid EchoCast bookmark")
	}
	view := u.Query().Get("view")
	if view == "" {
		return "", nil
	}
	if !slices.Contains(views, view) {
		return "", errors.New("invalid EchoCast bookmark view")
	}
	return "#" + view, nil
}
func Shortcut(exe, profile, address, mode string) error {
	if mode != "direct" && mode != "launch" {
		return ErrUnavailable
	}
	if !filepath.IsAbs(exe) || !filepath.IsAbs(profile) {
		return ErrUnavailable
	}
	return shortcut(exe, profile, address, mode)
}
func Register(exe, profile string) error {
	if !filepath.IsAbs(exe) || !filepath.IsAbs(profile) {
		return ErrUnavailable
	}
	return register(exe, profile)
}
func save(path string, data []byte, perm os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".echocast-launcher-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err = f.Chmod(perm); err == nil {
		_, err = f.Write(data)
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
func commandAction(actions Actions, message string) {
	switch strings.TrimSpace(message) {
	case "open":
		if actions.Open != nil {
			actions.Open()
		}
	case "folder":
		if actions.Folder != nil {
			actions.Folder()
		}
	case "quit":
		if actions.Quit != nil {
			actions.Quit()
		}
	}
}
