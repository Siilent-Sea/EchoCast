package server

import (
	"context"
	"net/http"
	"os"
	"time"

	"echocast/internal/exporter"
	"echocast/internal/segments"
	"echocast/internal/store"
)

func (s *Server) exportRoutes(m *http.ServeMux) {
	m.HandleFunc("POST "+api+"/export/clips", s.clipExport)
	m.HandleFunc("POST "+api+"/export/cover-preview", s.coverPreview)
	m.HandleFunc("GET "+api+"/export/cover-preview/{id}", s.coverImage)
	m.HandleFunc("POST "+api+"/export/cover-commit", s.coverCommit)
}
func (s *Server) exportInput(ctx context.Context, ref segments.MediaRef) (exporter.Inputs, error) {
	if !ref.Valid() || s.cfg.LocalURL == "" {
		return exporter.Inputs{}, exporter.ErrInput
	}
	if ref.Kind == "local_recording" {
		entry, ok := s.files.Read().Files[ref.RecordingID]
		if !ok || entry.Ref != ref || localFormat(entry.Relative) != "mov" {
			return exporter.Inputs{}, os.ErrNotExist
		}
		handle, err := s.localHandle(entry)
		return exporter.Inputs{Video: s.cfg.LocalURL + handle}, err
	}
	part, ok := s.findPart(ref.UID, ref.Key())
	if !ok {
		return exporter.Inputs{}, os.ErrNotExist
	}
	video, audio, err := s.Bili.ExportTracks(ctx, s.Broker, part, 120)
	return exporter.Inputs{Video: s.cfg.LocalURL + video, Audio: s.cfg.LocalURL + audio}, err
}

type destination struct {
	Root string `json:"root_id"`
	Dir  string `json:"dir_rel"`
}

func (s *Server) exportRoot(d destination) (*os.Root, error) {
	root, ok := s.root(d.Root)
	if !ok {
		return nil, store.ErrRoot
	}
	if d.Dir == "" {
		d.Dir = "."
	}
	return root.Output(s.cfg.DataDir, d.Dir, false)
}
func (s *Server) clipExport(w http.ResponseWriter, r *http.Request) {
	var req struct {
		destination
		Ref   segments.MediaRef `json:"media_ref"`
		Mode  string            `json:"mode"`
		Clips []struct {
			ID   string `json:"candidate_id"`
			Name string `json:"name"`
		} `json:"clips"`
	}
	if !input(w, r, &req) {
		return
	}
	if !req.Ref.Valid() || len(req.Clips) == 0 || len(req.Clips) > 12 || req.Mode != "fast" && req.Mode != "accurate" {
		problem(w, 400, "invalid_export")
		return
	}
	if s.ffPath() == "" || s.ffProbePath() == "" {
		problem(w, 503, "media_tools_unavailable")
		return
	}
	root, err := s.exportRoot(req.destination)
	if err != nil {
		sendError(w, err)
		return
	}
	defer root.Close()
	set, err := s.annotations.Get(req.Ref)
	if err != nil {
		sendError(w, err)
		return
	}
	spans := map[string]segments.Candidate{}
	for _, c := range set.Chapters {
		spans[c.ID] = c
	}
	for _, c := range set.Overlays {
		spans[c.ID] = c
	}
	if !s.lockExport(w) {
		return
	}
	defer s.unlockExport()
	in, err := s.exportInput(r.Context(), req.Ref)
	if err != nil {
		sendError(w, err)
		return
	}
	out := make([]exporter.Outcome, 0, len(req.Clips))
	for _, clip := range req.Clips {
		if r.Context().Err() != nil {
			break
		}
		c, ok := spans[clip.ID]
		if !ok {
			out = append(out, exporter.Outcome{ID: clip.ID, Error: "annotation_unavailable"})
			continue
		}
		ctx, cancel := context.WithTimeout(r.Context(), 4*time.Minute)
		name := clip.Name
		if name == "" {
			name = c.Title
		}
		out = append(out, s.exporter.Clip(ctx, root, in, exporter.Clip{ID: clip.ID, Name: name, Start: c.Start, End: c.End}, req.Mode))
		cancel()
	}
	write(w, 200, map[string]any{"outcomes": out})
}
func (s *Server) lockExport(w http.ResponseWriter) bool {
	select {
	case s.exports <- struct{}{}:
		return true
	default:
		problem(w, 429, "export_busy")
		return false
	}
}
func (s *Server) unlockExport() { <-s.exports }
func (s *Server) coverPreview(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Ref    segments.MediaRef `json:"media_ref"`
		MS     int64             `json:"time_ms"`
		Aspect string            `json:"aspect"`
	}
	if !input(w, r, &req) {
		return
	}
	if !req.Ref.Valid() || req.MS < 0 || req.Aspect != "16:9" && req.Aspect != "3:4" {
		problem(w, 400, "invalid_export")
		return
	}
	if s.ffPath() == "" {
		problem(w, 503, "ffmpeg_unavailable")
		return
	}
	if !s.lockExport(w) {
		return
	}
	defer s.unlockExport()
	ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
	defer cancel()
	gen := s.Bili.Generation()
	in, err := s.exportInput(ctx, req.Ref)
	if err != nil {
		sendError(w, err)
		return
	}
	id, img, err := s.exporter.Cover(ctx, in.Video, req.MS, req.Aspect, gen)
	if err != nil {
		sendError(w, err)
		return
	}
	write(w, 200, map[string]any{"preview_id": id, "src": api + "/export/cover-preview/" + id, "width": img.Width, "height": img.Height})
}
func (s *Server) coverImage(w http.ResponseWriter, r *http.Request) {
	image, err := s.exporter.Previews.Get(r.PathValue("id"), s.Bili.Generation())
	if err != nil {
		sendError(w, err)
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cache-Control", "no-store")
	if r.Method == "GET" {
		w.Write(image.Bytes)
	}
}
func (s *Server) coverCommit(w http.ResponseWriter, r *http.Request) {
	var req struct {
		destination
		ID   string `json:"preview_id"`
		Name string `json:"name"`
	}
	if !input(w, r, &req) {
		return
	}
	root, err := s.exportRoot(req.destination)
	if err != nil {
		sendError(w, err)
		return
	}
	defer root.Close()
	name, err := s.exporter.Previews.Commit(req.ID, s.Bili.Generation(), root, req.Name)
	if err != nil {
		sendError(w, err)
		return
	}
	write(w, 201, map[string]string{"name": name})
}
