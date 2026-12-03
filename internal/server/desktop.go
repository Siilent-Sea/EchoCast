package server

import (
	"context"
	"echocast/internal/store"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"echocast/internal/desktop"
)

func (s *Server) initDesktop() {
	exe, _ := os.Executable()
	s.tray = desktop.New(s.ctx, exe, s.recorder.ActiveCount, desktop.Actions{
		Open: func() {
			if s.cfg.OpenConsole != nil {
				go s.cfg.OpenConsole()
			}
		},
		Folder: func() {
			go func() {
				ctx, cancel := context.WithTimeout(s.ctx, 8*time.Second)
				defer cancel()
				s.openRecorderFolder(ctx)
			}()
		},
		Quit: func() {
			if s.cfg.Shutdown != nil {
				go s.cfg.Shutdown()
			}
		},
	})
	s.tray.Enable(s.settings.Read().Tray)
	s.tasks.Go(s.watchTray)
}
func (s *Server) watchTray() {
	ticker := time.NewTicker(20 * time.Second)
	defer ticker.Stop()
	known := map[string]int{}
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-ticker.C:
		}
		if !s.tray.Active() {
			clear(known)
			continue
		}
		channels := s.settings.Read().Channels
		ids := make([]string, 0, len(channels))
		for _, ch := range channels {
			ids = append(ids, ch.UID)
		}
		if len(ids) == 0 {
			continue
		}
		ctx, cancel := context.WithTimeout(s.ctx, 8*time.Second)
		states, err := s.Bili.LiveStatuses(ctx, ids)
		cancel()
		if err != nil {
			continue
		}
		for _, ch := range channels {
			if state, ok := states[ch.UID]; ok {
				if last, seen := known[ch.UID]; seen && last != 1 && state.Live == 1 {
					s.tray.Notify(ch.Alias + " · LIVE")
				}
				known[ch.UID] = state.Live
			}
		}
	}
}
func (s *Server) desktopAction(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Action string `json:"action"`
	}
	if !input(w, r, &req) {
		return
	}
	exec, err := os.Executable()
	if err != nil {
		problem(w, 503, "desktop_unavailable")
		return
	}
	switch req.Action {
	case "choose-folder":
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Minute)
		defer cancel()
		path, err := desktop.ChooseFolder(ctx)
		if err != nil {
			problem(w, 503, "desktop_unavailable")
			return
		}
		write(w, 200, map[string]string{"path": path})
		return
	case "register":
		err = desktop.Register(exec, s.cfg.DataDir)
		if err == nil {
			err = store.Atomic(filepath.Join(s.cfg.DataDir, "store", "desktop_protocol.json"), true)
		}
	case "launch", "direct":
		if s.cfg.PublicURL == "" {
			err = desktop.ErrUnavailable
		} else {
			err = desktop.Shortcut(exec, s.cfg.DataDir, s.cfg.PublicURL, req.Action)
		}
	default:
		problem(w, 400, "invalid_action")
		return
	}
	if err != nil {
		problem(w, 503, "desktop_unavailable")
		return
	}
	w.WriteHeader(204)
}
