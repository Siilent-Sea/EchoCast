package server

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"

	"echocast/internal/profiledata"
	"sync"

	"echocast/internal/buildinfo"
	"echocast/internal/store"
	"echocast/internal/updater"
)

type updateProgress struct {
	updater.Progress
	Version    string `json:"version,omitempty"`
	InstanceID string `json:"instance_id,omitempty"`
	Error      string `json:"error,omitempty"`
}

type updateState struct {
	mu        sync.Mutex
	cancel    context.CancelFunc
	done      chan struct{}
	progress  updateProgress
	migrating bool
}

func (u *updateState) close() {
	u.mu.Lock()
	done := u.done
	u.mu.Unlock()
	if done != nil {
		<-done
	}
}

func (s *Server) updateStatus(w http.ResponseWriter, _ *http.Request) {
	s.update.mu.Lock()
	progress := s.update.progress
	s.update.mu.Unlock()
	write(w, 200, progress)
}

func (s *Server) cancelUpdate(w http.ResponseWriter, _ *http.Request) {
	s.update.mu.Lock()
	defer s.update.mu.Unlock()
	if s.update.cancel == nil || s.update.progress.Phase == "restarting" {
		problem(w, 409, "update_not_cancellable")
		return
	}
	s.update.cancel()
	w.WriteHeader(202)
}

func (s *Server) installUpdate(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Version string `json:"version"`
	}
	if !input(w, r, &req) {
		return
	}
	if s.cfg.ApplyUpdate == nil || s.cfg.Shutdown == nil || !s.updater.CanVerify() {
		problem(w, 503, "update_install_unavailable")
		return
	}
	if !(updater.Manifest{Version: req.Version}).Newer(buildinfo.Version) {
		problem(w, 400, "update_version_invalid")
		return
	}
	if s.recorder.ActiveCount() != 0 {
		problem(w, 409, "update_recording_active")
		return
	}
	target, err := os.Executable()
	if err != nil || !profiledata.Writable(filepath.Dir(target)) {
		problem(w, 503, "update_install_unavailable")
		return
	}
	u := &s.update
	u.mu.Lock()
	defer u.mu.Unlock()
	if s.closed.Load() || u.cancel != nil || u.migrating || u.progress.Phase == "restarting" {
		problem(w, 409, "update_in_progress")
		return
	}
	ctx, cancel := context.WithCancel(s.ctx)
	u.progress = updateProgress{Progress: updater.Progress{Phase: "checking"}, Version: req.Version, InstanceID: s.cfg.InstanceID}
	u.cancel, u.done = cancel, make(chan struct{})
	write(w, 202, u.progress)
	go s.runUpdate(ctx, target, req.Version, u.done)
}

func (s *Server) runUpdate(ctx context.Context, target, version string, done chan struct{}) {
	defer close(done)
	u := &s.update
	opts := updater.Transfer{Mirror: s.settings.Read().UpdateMirror, Expected: version, Report: func(p updater.Progress) {
		u.mu.Lock()
		u.progress.Progress = p
		u.mu.Unlock()
	}}
	code := "update_verification_failed"
	raw, _, source, err := s.updater.Check(ctx, opts)
	if err == nil {
		opts.Preferred = source
		var id string
		id, err = s.updater.Stage(ctx, raw, buildinfo.Version, target, opts)
		switch {
		case err == nil:
			code = s.restartForUpdate(ctx, id)
			if code == "" {
				s.cfg.Shutdown()
				return
			}
			s.updater.Remove(id)
		case errors.Is(err, store.ErrLocked):
			code = "update_in_progress"
		}
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	u.progress.Phase, u.progress.Error = "failed", code
	if ctx.Err() != nil {
		u.progress.Phase, u.progress.Error = "cancelled", ""
	}
	u.cancel()
	u.cancel = nil
}

func (s *Server) restartForUpdate(ctx context.Context, id string) string {
	u := &s.update
	u.mu.Lock()
	defer u.mu.Unlock()
	if ctx.Err() != nil {
		return "update_cancelled"
	}
	unblock, ok := s.recorder.BlockForUpdate()
	if !ok {
		return "update_recording_active"
	}
	if err := s.cfg.ApplyUpdate(id); err != nil {
		unblock()
		return "update_install_unavailable"
	}
	u.progress.Phase = "restarting"
	return ""
}

func (s *Server) migrateProfile(w http.ResponseWriter, _ *http.Request) {
	u := &s.update
	u.mu.Lock()
	defer u.mu.Unlock()
	if s.cfg.MigrateProfile == nil || s.cfg.Shutdown == nil {
		problem(w, 409, "profile_migration_unavailable")
		return
	}
	if s.closed.Load() || u.cancel != nil || u.migrating {
		problem(w, 409, "update_in_progress")
		return
	}
	target, err := s.cfg.Profile.MigrationTarget()
	if err != nil {
		problem(w, 409, "profile_migration_unavailable")
		return
	}
	if _, ok := s.recorder.BlockForUpdate(); !ok {
		problem(w, 409, "update_recording_active")
		return
	}
	u.migrating = true
	s.cfg.MigrateProfile(target)
	write(w, 202, map[string]string{"instance_id": s.cfg.InstanceID})
	http.NewResponseController(w).Flush()
	s.cfg.Shutdown()
}
