package server

import (
	"errors"
	"net/http"

	"echocast/internal/ffmpeg"
)

type toolInstallResponse struct {
	ffmpeg.InstallStatus
	ffmpeg.Tools
}

func (s *Server) toolStatus(status ffmpeg.InstallStatus) toolInstallResponse {
	return toolInstallResponse{status, s.mediaTools()}
}

func (s *Server) toolInstall(w http.ResponseWriter, r *http.Request) {
	var request struct {
		Mirror ffmpeg.Mirror `json:"mirror"`
	}
	if r.ContentLength != 0 && r.Body != http.NoBody {
		if !input(w, r, &request) {
			return
		}
	}
	status, err := s.installer.Start(request.Mirror)
	switch {
	case err == nil:
		write(w, http.StatusAccepted, s.toolStatus(status))
	case errors.Is(err, ffmpeg.ErrInstallRunning):
		write(w, http.StatusConflict, s.toolStatus(status))
	case errors.Is(err, ffmpeg.ErrMirror):
		problem(w, http.StatusBadRequest, "install_invalid_mirror")
	case errors.Is(err, ffmpeg.ErrUnsupported):
		problem(w, http.StatusServiceUnavailable, "install_unsupported")
	default:
		problem(w, http.StatusServiceUnavailable, "install_unavailable")
	}
}

func (s *Server) toolInstallStatus(w http.ResponseWriter, r *http.Request) {
	write(w, http.StatusOK, s.toolStatus(s.installer.Status()))
}

func (s *Server) toolInstallCancel(w http.ResponseWriter, r *http.Request) {
	status, err := s.installer.Cancel()
	if errors.Is(err, ffmpeg.ErrInstallFinishing) {
		write(w, http.StatusConflict, s.toolStatus(status))
		return
	}
	write(w, http.StatusOK, s.toolStatus(status))
}
