package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"math"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"echocast/internal/bili"
	"echocast/internal/media"
	"echocast/internal/segments"
	"echocast/internal/store"
)

type localFile struct {
	Ref         segments.MediaRef `json:"media_ref"`
	Root        string            `json:"root_id"`
	Relative    string            `json:"relative"`
	Size        int64             `json:"size"`
	Modified    int64             `json:"modified"`
	Fingerprint string            `json:"fingerprint"`
}
type localIndex struct {
	Schema int                  `json:"schema_version"`
	Files  map[string]localFile `json:"files"`
}

func (s *Server) root(id string) (store.RootGrant, bool) {
	for _, g := range s.settings.Read().Roots {
		if g.ID == id {
			return g, true
		}
	}
	return store.RootGrant{}, false
}
func (s *Server) roots(w http.ResponseWriter, r *http.Request) {
	write(w, 200, s.settings.Read().Roots)
}
func (s *Server) listFiles(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	root, ok := s.root(q.Get("root_id"))
	if !ok {
		problem(w, 404, "root_not_found")
		return
	}
	rel := q.Get("rel")
	if rel == "" {
		rel = "."
	}
	dir, err := root.Open(s.cfg.DataDir, rel, "list")
	if err != nil {
		sendError(w, err)
		return
	}
	defer dir.Close()
	stat, err := dir.Stat()
	if err != nil || !stat.IsDir() {
		problem(w, 400, "directory_required")
		return
	}
	entries, err := dir.ReadDir(-1)
	if err != nil {
		sendError(w, err)
		return
	}
	slices.SortFunc(entries, func(a, b os.DirEntry) int {
		if a.IsDir() != b.IsDir() {
			if a.IsDir() {
				return -1
			}
			return 1
		}
		return strings.Compare(strings.ToLower(a.Name()), strings.ToLower(b.Name()))
	})
	out := []map[string]any{}
	for _, item := range entries {
		if strings.EqualFold(item.Name(), "credentials.json") || item.Type()&fs.ModeSymlink != 0 {
			continue
		}
		out = append(out, map[string]any{"name": item.Name(), "directory": item.IsDir(), "playable": mimeFor(item.Name()) != ""})
	}
	write(w, 200, map[string]any{"root_id": root.ID, "rel": rel, "entries": out})
}
func mimeFor(name string) string {
	ext := strings.ToLower(filepath.Ext(name))
	switch ext {
	case ".wav":
		return "audio/wav"
	case ".flac":
		return "audio/flac"
	case ".m4a":
		return "audio/mp4"
	case ".mp4", ".webm", ".mp3", ".ogg":
		return mime.TypeByExtension(ext)
	}
	return ""
}
func (s *Server) openFile(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Root string `json:"root_id"`
		Rel  string `json:"rel"`
	}
	if !input(w, r, &req) {
		return
	}
	root, ok := s.root(req.Root)
	if !ok {
		problem(w, 404, "root_not_found")
		return
	}
	mime := mimeFor(req.Rel)
	if mime == "" {
		problem(w, 400, "unsupported_media")
		return
	}
	file, err := root.Open(s.cfg.DataDir, req.Rel, "read-media")
	if err != nil {
		sendError(w, err)
		return
	}
	defer file.Close()
	stat, err := file.Stat()
	if err != nil || !stat.Mode().IsRegular() {
		problem(w, 403, "regular_file_required")
		return
	}
	id := sha256.Sum256([]byte(root.ID + "\x00" + root.Path + "\x00" + req.Rel))
	fingerprint, err := sampleFile(file, stat.Size())
	if err != nil {
		sendError(w, err)
		return
	}
	rev := sha256.Sum256(fmt.Appendf(nil, "%x:%d:%d:%s", id, stat.Size(), stat.ModTime().UnixNano(), fingerprint))
	ref := segments.MediaRef{Kind: "local_recording", RecordingID: hex.EncodeToString(id[:16]), FragmentID: "original", MediaRevision: hex.EncodeToString(rev[:16])}
	entry := localFile{Ref: ref, Root: root.ID, Relative: req.Rel, Size: stat.Size(), Modified: stat.ModTime().UnixNano(), Fingerprint: fingerprint}
	_, err = s.files.Edit(func(idx *localIndex) error {
		if idx.Files == nil {
			idx.Files = map[string]localFile{}
		}
		idx.Files[ref.RecordingID] = entry
		return nil
	})
	if err != nil {
		sendError(w, err)
		return
	}
	handle, err := s.localHandle(entry)
	if err != nil {
		sendError(w, err)
		return
	}
	format := strings.TrimPrefix(strings.ToLower(filepath.Ext(req.Rel)), ".")
	info := s.probeMedia(r.Context(), entry)
	plan := bili.NewPlan(s.Bili.Generation(), format, "http", info.Video, info.Audio, "range", handle, 0, false)
	write(w, 200, map[string]any{"media_ref": ref, "annotation_key": ref.Key(), "name": stat.Name(), "playback_plan": plan})
}
func sampleFile(f *os.File, size int64) (string, error) {
	digest := sha256.New()
	for _, offset := range []int64{0, max(0, size/2-4096), max(0, size-8192)} {
		if _, err := io.Copy(digest, io.NewSectionReader(f, offset, min(8192, size-offset))); err != nil {
			return "", err
		}
	}
	return hex.EncodeToString(digest.Sum(nil)), nil
}
func (s *Server) openLocal(entry localFile) (*os.File, error) {
	root, ok := s.root(entry.Root)
	if !ok {
		return nil, store.ErrRoot
	}
	f, err := root.Open(s.cfg.DataDir, entry.Relative, "read-media")
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err == nil && info.Mode().IsRegular() && info.Size() == entry.Size && info.ModTime().UnixNano() == entry.Modified {
		if fingerprint, err := sampleFile(f, info.Size()); err == nil && fingerprint == entry.Fingerprint {
			return f, nil
		}
	}
	f.Close()
	return nil, media.ErrHandle
}
func (s *Server) localHandle(entry localFile) (string, error) {
	return s.Broker.Mint(media.Resource{Purpose: media.Media, Generation: s.Bili.Generation(), MIME: mimeFor(entry.Relative), Representation: entry.Ref.MediaRevision,
		Local: func() (*os.File, error) { return s.openLocal(entry) }})
}
func localFormat(name string) string {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".m4a", ".mp4":
		return "mov"
	case ".webm":
		return "matroska"
	default:
		return strings.ToLower(strings.TrimPrefix(filepath.Ext(name), "."))
	}
}

type localInfo struct {
	Audio      string
	Video      string
	DurationMS int64
}

func (s *Server) probeMedia(ctx context.Context, entry localFile) localInfo {
	s.toolsMu.RLock()
	path := s.ffprobePath
	s.toolsMu.RUnlock()
	if path == "" {
		return localInfo{}
	}
	file, err := s.openLocal(entry)
	if err != nil {
		return localInfo{}
	}
	defer file.Close()
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	args := []string{"-v", "error", "-protocol_whitelist", "fd", "-f", localFormat(entry.Relative), "-i", "fd:", "-show_entries", "format=duration:stream=codec_name,codec_type", "-of", "json"}
	result, err := s.ff.RunProbe(ctx, path, args, file)
	if err != nil {
		return localInfo{}
	}
	var data struct {
		Format struct {
			Duration string `json:"duration"`
		} `json:"format"`
		Streams []struct {
			Type  string `json:"codec_type"`
			Codec string `json:"codec_name"`
		} `json:"streams"`
	}
	if json.Unmarshal([]byte(result.Stdout), &data) != nil {
		return localInfo{}
	}
	var info localInfo
	if sec, err := strconv.ParseFloat(data.Format.Duration, 64); err == nil && sec > 0 && sec < 365*86400 {
		info.DurationMS = int64(math.Round(sec * 1000))
	}
	for _, stream := range data.Streams {
		if stream.Type == "audio" && info.Audio == "" {
			info.Audio = stream.Codec
		}
		if stream.Type == "video" && info.Video == "" {
			info.Video = stream.Codec
		}
	}
	return info
}
func (s *Server) analysisInput(ctx context.Context, ref segments.MediaRef) (segments.Input, error) {
	if ref.Kind == "local_recording" {
		entry, ok := s.files.Read().Files[ref.RecordingID]
		if !ok || entry.Ref != ref {
			return segments.Input{}, os.ErrNotExist
		}
		info := s.probeMedia(ctx, entry)
		return segments.Input{Fingerprint: ref.MediaRevision, Format: localFormat(entry.Relative), DurationMS: info.DurationMS, Open: func() (*os.File, error) { return s.openLocal(entry) }}, nil
	}
	if s.cfg.LocalURL == "" {
		return segments.Input{}, segments.ErrUnavailable
	}
	part, ok := s.findPart(ref.UID, ref.Key())
	if !ok {
		return segments.Input{}, os.ErrNotExist
	}
	handle, err := s.Bili.Audio(ctx, s.Broker, part)
	return segments.Input{URL: s.cfg.LocalURL + handle, Fingerprint: ref.UID + ":" + ref.Key(), DurationMS: part.Duration * 1000, Format: "mov"}, err
}
func refFrom(r *http.Request) (segments.MediaRef, bool) {
	key := r.PathValue("ref")
	if data := r.URL.Query().Get("media_ref"); data != "" {
		var ref segments.MediaRef
		if json.Unmarshal([]byte(data), &ref) == nil && ref.Valid() && ref.Key() == key {
			return ref, true
		}
		return segments.MediaRef{}, false
	}
	bv, cid, _ := strings.Cut(key, "_")
	ref := segments.MediaRef{Kind: "bilibili", UID: r.URL.Query().Get("uid"), BVID: bv, CID: cid}
	return ref, ref.Valid()
}
func (s *Server) availableRef(ref segments.MediaRef) bool {
	if ref.Kind == "local_recording" {
		entry, exists := s.files.Read().Files[ref.RecordingID]
		return exists && entry.Ref == ref
	}
	if _, ok := s.findPart(ref.UID, ref.Key()); ok {
		return true
	}
	if _, ok := s.channel(ref.UID); !ok {
		return false
	}
	s.refreshMu.Lock()
	defer s.refreshMu.Unlock()
	for _, revision := range s.revisions {
		for _, part := range revision.Parts {
			if part.UID == ref.UID && part.ID() == ref.Key() {
				return true
			}
		}
	}
	return false
}
func (s *Server) readAnnotations(w http.ResponseWriter, r *http.Request) {
	ref, ok := refFrom(r)
	if !ok {
		problem(w, 400, "invalid_media_ref")
		return
	}
	if !s.availableRef(ref) {
		problem(w, 404, "resource_unavailable")
		return
	}
	set, err := s.annotations.Get(ref)
	if err != nil {
		sendError(w, err)
		return
	}
	write(w, 200, set)
}
func (s *Server) putAnnotations(w http.ResponseWriter, r *http.Request) {
	ref, ok := refFrom(r)
	if !ok {
		problem(w, 400, "invalid_media_ref")
		return
	}
	if !s.availableRef(ref) {
		problem(w, 404, "resource_unavailable")
		return
	}
	var p struct {
		Base     *uint64              `json:"expected_revision"`
		Chapters []segments.Candidate `json:"chapters"`
		Overlays []segments.Candidate `json:"overlays"`
		Marks    []int64              `json:"marks_ms"`
		Undo     bool                 `json:"undo"`
	}
	if !input(w, r, &p) {
		return
	}
	if p.Base == nil {
		problem(w, 400, "revision_required")
		return
	}
	if ref.Kind == "local_recording" && !owner(r) {
		problem(w, 403, "owner_required")
		return
	}
	set, err := s.annotations.Put(ref, *p.Base, p.Chapters, p.Overlays, p.Marks, p.Undo)
	if err != nil {
		sendError(w, err)
		return
	}
	write(w, 200, set)
}
func (s *Server) applyAnnotations(w http.ResponseWriter, r *http.Request) {
	ref, ok := refFrom(r)
	if !ok {
		problem(w, 400, "invalid_media_ref")
		return
	}
	if !s.availableRef(ref) {
		problem(w, 404, "resource_unavailable")
		return
	}
	var p struct {
		Run       string              `json:"run_id"`
		Base      *uint64             `json:"base_revision"`
		Decisions []segments.Decision `json:"decisions"`
	}
	if !input(w, r, &p) {
		return
	}
	if p.Base == nil {
		problem(w, 400, "revision_required")
		return
	}
	if ref.Kind == "local_recording" && !owner(r) {
		problem(w, 403, "owner_required")
		return
	}
	set, err := s.annotations.Apply(ref, p.Run, *p.Base, p.Decisions)
	if err != nil {
		sendError(w, err)
		return
	}
	write(w, 200, set)
}
func (s *Server) startJob(w http.ResponseWriter, r *http.Request) {
	var req segments.Request
	if !input(w, r, &req) {
		return
	}
	if !req.Ref.Valid() {
		problem(w, 400, "invalid_media_ref")
		return
	}
	if req.Ref.Kind == "local_recording" && !owner(r) {
		problem(w, 403, "owner_required")
		return
	}
	if !s.availableRef(req.Ref) {
		problem(w, 404, "resource_unavailable")
		return
	}
	job, err := s.jobs.Start(req)
	if err != nil {
		sendError(w, err)
		return
	}
	write(w, 202, job)
}
func (s *Server) job(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	job, ok := s.jobs.Get(id)
	if !ok {
		problem(w, 404, "job_not_found")
		return
	}
	if job.Ref.Kind == "local_recording" && !owner(r) {
		problem(w, 403, "owner_required")
		return
	}
	if r.Method == "DELETE" {
		s.jobs.Cancel(id)
		w.WriteHeader(202)
		return
	}
	write(w, 200, job)
}
