package server

import (
	"context"
	"errors"
	"net/http"
	"os"
	"time"

	"echocast/internal/buildinfo"
	"echocast/internal/store"
	"echocast/internal/updater"
)

func (s *Server) installUpdate(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Version string `json:"version"`
	}
	if !input(w, r, &req) {
		return
	}
	if s.cfg.ApplyUpdate == nil || len(updater.Key()) == 0 {
		problem(w, 503, "update_install_unavailable")
		return
	}
	if s.recorder.ActiveCount() != 0 {
		problem(w, 409, "update_recording_active")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	raw, manifest, err := s.updater.Check(ctx)
	if err != nil || manifest.Version != req.Version {
		problem(w, 502, "update_verification_failed")
		return
	}
	target, err := os.Executable()
	if err != nil {
		problem(w, 503, "update_install_unavailable")
		return
	}
	id, err := s.updater.Stage(ctx, raw, buildinfo.Version, target)
	if err != nil {
		if errors.Is(err, store.ErrLocked) {
			problem(w, 409, "update_in_progress")
			return
		}
		problem(w, 502, "update_verification_failed")
		return
	}
	unblock, ok := s.recorder.BlockForUpdate()
	if !ok {
		s.updater.Remove(id)
		problem(w, 409, "update_recording_active")
		return
	}
	if err := s.cfg.ApplyUpdate(id); err != nil {
		unblock()
		s.updater.Remove(id)
		problem(w, 503, "update_install_unavailable")
		return
	}
	write(w, 202, map[string]bool{"restarting": true})
	http.NewResponseController(w).Flush()
	if s.cfg.Shutdown != nil {
		go s.cfg.Shutdown()
	}
}
