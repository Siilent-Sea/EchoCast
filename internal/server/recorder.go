package server

import (
	"bufio"
	"context"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"echocast/internal/bili"
	"echocast/internal/danmaku"
	"echocast/internal/media"
	"echocast/internal/radio"
	"echocast/internal/recorder"
	"echocast/internal/store"
)

func (s *Server) recorderConfig() (recorder.Settings, []recorder.Room) {
	p := s.settings.Read()
	if p.Recorder.Max == 0 {
		p.Recorder = recorder.Defaults()
	}
	return p.Recorder, p.RecorderRooms
}
func (s *Server) initializeRecorder() {
	d := recorder.Dependencies{DataDir: s.cfg.DataDir, Index: s.files, Settings: s.recorderConfig, Root: s.root, Log: s.cfg.Logger,
		Resolve: s.recordingSource, Capture: s.capture,
		Chat: func(room string) (<-chan danmaku.Event, func(), error) {
			return s.dm.Subscribe(danmaku.Key{Room: room, Guest: true}, true)
		},
		Cover: s.recordingCover, Changed: func() { s.events.publish("recorder", map[string]bool{"changed": true}) }}
	s.recorder = recorder.New(s.ctx, d)
	s.recorder.Run()
}
func (s *Server) recordingSource(ctx context.Context, room recorder.Room) (recorder.Source, error) {
	info, err := s.Bili.Room(ctx, room.ID)
	if err != nil {
		return recorder.Source{}, err
	}
	source := recorder.Source{Title: info.Title, Live: info.Live == 1, Cover: info.Keyframe}
	if source.Cover == "" {
		source.Cover = info.Cover
	}
	if !source.Live {
		return source, nil
	}
	qn := room.Quality
	if qn == 0 {
		qn = 10000
	}
	plan, err := s.Bili.LivePlan(ctx, s.Broker, room.ID, qn, false)
	if err != nil {
		return source, err
	}
	handle := plan.Handle
	if plan.Transport == "ws-flv" {
		upstream, err := s.Broker.Resolve(path.Base(handle), media.FLV)
		if err != nil {
			return source, err
		}
		upstream.Purpose = media.Media
		handle, err = s.Broker.Mint(upstream)
		if err != nil {
			return source, err
		}
		source.Format = "flv"
	} else {
		source.Format = "hls"
	}
	source.URL = s.cfg.LocalURL + handle
	return source, nil
}
func (s *Server) capture(ctx context.Context, source recorder.Source, output io.Writer) (string, error) {
	flags := []string{"-hide_banner", "-loglevel", "warning", "-rw_timeout", "6000000", "-protocol_whitelist", "http,tcp,crypto",
		"-reconnect", "1", "-reconnect_streamed", "1", "-reconnect_on_network_error", "1", "-reconnect_delay_max", "2", "-reconnect_max_retries", "2", "-f", source.Format}
	if source.Format == "hls" {
		flags = append(flags, "-allowed_extensions", "ALL", "-allowed_segment_extensions", "ALL", "-extension_picky", "0")
	}
	flags = append(flags, "-i", source.URL, "-map", "0:v:0?", "-map", "0:a:0?", "-c", "copy", "-f", "flv", "-flvflags", "no_duration_filesize", "-flush_packets", "1", "pipe:1")
	result, err := s.ff.Capture(ctx, s.ffPath(), flags, output)
	return result.Finalization, err
}
func (s *Server) recordingCover(ctx context.Context, raw string, out io.Writer) error {
	r, ok := s.imageResource(raw)
	if !ok {
		return media.ErrPolicy
	}
	resp, err := s.Broker.Fetch(ctx, r, "GET", "", "")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 || !strings.HasPrefix(resp.Header.Get("Content-Type"), "image/jpeg") {
		return media.ErrPolicy
	}
	n, err := io.Copy(out, io.LimitReader(resp.Body, 2<<20+1))
	if n > 2<<20 {
		return media.ErrPolicy
	}
	return err
}
func (s *Server) recorderLogs() []recorder.LogEntry {
	logs := s.recorder.Logs()
	if len(logs) > 0 {
		return logs
	}
	out := []recorder.LogEntry{}
	for _, name := range []string{"server.log.1", "server.log"} {
		file, err := os.Open(filepath.Join(s.cfg.DataDir, "logs", name))
		if err != nil {
			continue
		}
		info, _ := file.Stat()
		if info != nil {
			file.Seek(max(0, info.Size()-32768), io.SeekStart)
		}
		scan := bufio.NewScanner(file)
		for scan.Scan() {
			fields := strings.Fields(scan.Text())
			if len(fields) != 3 {
				continue
			}
			event, ok := strings.CutPrefix(fields[2], "recorder_")
			if !ok || !slices.Contains([]string{"fragment_started", "fragment_finalized", "capture_retry", "publish_failed", "webhook_failed", "webhook_queue_full"}, event) {
				continue
			}
			at, err := time.Parse("2006/01/02 15:04:05", fields[0]+" "+fields[1])
			if err == nil {
				out = append(out, recorder.LogEntry{At: at, Event: event})
			}
		}
		file.Close()
	}
	return out[max(0, len(out)-200):]
}
func (s *Server) recorderRoutes(m *http.ServeMux) {
	m.HandleFunc("GET "+api+"/recorder/rooms", s.recorderRooms)
	m.HandleFunc("POST "+api+"/recorder/rooms", s.recorderRooms)
	m.HandleFunc("PATCH "+api+"/recorder/rooms/{room}", s.changeRecorderRoom)
	m.HandleFunc("DELETE "+api+"/recorder/rooms/{room}", s.changeRecorderRoom)
	m.HandleFunc("POST "+api+"/recorder/rooms/{room}/action", s.recorderAction)
	m.HandleFunc("GET "+api+"/recorder/settings", s.recorderSettings)
	m.HandleFunc("PATCH "+api+"/recorder/settings", s.recorderSettings)
	m.HandleFunc("POST "+api+"/recorder/template", s.recorderTemplate)
	m.HandleFunc("POST "+api+"/recorder/open-folder", s.recorderFolder)
	m.HandleFunc("GET "+api+"/recorder/files", func(w http.ResponseWriter, r *http.Request) {
		s.recorder.Scan(r.Context())
		write(w, 200, s.recorder.Files())
	})
	m.HandleFunc("GET "+api+"/recorder/logs", func(w http.ResponseWriter, r *http.Request) { write(w, 200, s.recorderLogs()) })
	m.HandleFunc("GET "+api+"/recorder/replay/{file_id}", s.replay)
	m.HandleFunc("GET "+api+"/recorder/danmaku/{file_id}", s.replayDanmaku)
}
func (s *Server) recorderRooms(w http.ResponseWriter, r *http.Request) {
	if r.Method == "GET" {
		write(w, 200, map[string]any{"revision": s.settings.Read().Revision, "rooms": s.recorder.Status()})
		return
	}
	var req struct {
		Value    string  `json:"value"`
		Revision *uint64 `json:"expected_revision"`
		Auto     bool    `json:"auto"`
	}
	if !input(w, r, &req) {
		return
	}
	if req.Revision == nil {
		problem(w, 400, "revision_required")
		return
	}
	profiles, _, err := s.Bili.Probe(r.Context(), req.Value)
	if err != nil {
		sendError(w, err)
		return
	}
	if len(profiles) != 1 {
		for i := range profiles {
			profiles[i] = s.channelJSON(profiles[i])
		}
		write(w, 409, map[string]any{"error": map[string]string{"code": "choose_room"}, "options": profiles})
		return
	}
	p := profiles[0]
	room := recorder.Room{ID: p.Room, UID: p.UID, Name: p.Alias, Auto: req.Auto}
	if !room.Valid() {
		problem(w, 400, "invalid_room")
		return
	}
	cfg, err := s.settings.Edit(func(p *Settings) error {
		if p.Revision != *req.Revision {
			return store.ErrConflict
		}
		if len(p.RecorderRooms) >= 200 {
			return recorder.ErrBusy
		}
		if !slices.ContainsFunc(p.RecorderRooms, func(old recorder.Room) bool { return old.ID == room.ID }) {
			p.RecorderRooms = append(p.RecorderRooms, room)
		}
		p.Revision++
		return nil
	})
	if err != nil {
		sendError(w, err)
		return
	}
	write(w, 201, map[string]any{"revision": cfg.Revision, "room": room})
}
func (s *Server) changeRecorderRoom(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Revision *uint64 `json:"expected_revision"`
		Auto     *bool   `json:"auto"`
		Quality  *int    `json:"quality"`
	}
	if !input(w, r, &req) {
		return
	}
	if req.Revision == nil || req.Quality != nil && (*req.Quality < 0 || *req.Quality > 20000) {
		problem(w, 400, "invalid_room")
		return
	}
	room := r.PathValue("room")
	cfg, err := s.settings.Edit(func(p *Settings) error {
		if p.Revision != *req.Revision {
			return store.ErrConflict
		}
		i := slices.IndexFunc(p.RecorderRooms, func(v recorder.Room) bool { return v.ID == room })
		if i < 0 {
			return os.ErrNotExist
		}
		if r.Method == "DELETE" {
			p.RecorderRooms = slices.Delete(p.RecorderRooms, i, i+1)
		} else {
			if req.Auto != nil {
				p.RecorderRooms[i].Auto = *req.Auto
			}
			if req.Quality != nil {
				p.RecorderRooms[i].Quality = *req.Quality
			}
		}
		p.Revision++
		return nil
	})
	if err != nil {
		sendError(w, err)
		return
	}
	if r.Method == "DELETE" {
		s.recorder.Stop(room)
	}
	write(w, 200, map[string]uint64{"revision": cfg.Revision})
}
func (s *Server) recorderAction(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Action string `json:"action"`
	}
	if !input(w, r, &req) {
		return
	}
	if !slices.Contains([]string{"start", "stop", "split"}, req.Action) {
		problem(w, 400, "invalid_action")
		return
	}
	if req.Action == "start" && s.ffPath() == "" {
		problem(w, 503, "ffmpeg_unavailable")
		return
	}
	_, rooms := s.recorderConfig()
	id := r.PathValue("room")
	result := map[string]string{}
	for _, room := range rooms {
		if id != "all" && id != room.ID {
			continue
		}
		switch req.Action {
		case "start":
			if err := s.recorder.Start(room, false); err != nil {
				if id != "all" {
					sendError(w, err)
					return
				}
				result[room.ID] = "unavailable"
				continue
			}
		case "stop":
			s.recorder.Stop(room.ID)
		case "split":
			s.recorder.Split(room.ID)
		}
		result[room.ID] = "accepted"
	}
	if len(result) == 0 && id != "all" {
		problem(w, 404, "room_not_configured")
		return
	}
	write(w, 202, result)
}
func (s *Server) recorderSettings(w http.ResponseWriter, r *http.Request) {
	cfg := s.settings.Read()
	settings, _ := s.recorderConfig()
	if r.Method == "GET" {
		if !owner(r) {
			settings.Root = ""
			settings.Webhook = ""
			settings.PrivateWebhook = false
		}
		write(w, 200, map[string]any{"revision": cfg.Revision, "settings": settings})
		return
	}
	var req struct {
		Revision *uint64            `json:"expected_revision"`
		Settings *recorder.Settings `json:"settings"`
		Auto     *bool              `json:"auto_record"`
	}
	if !input(w, r, &req) {
		return
	}
	if req.Settings != nil && !owner(r) {
		problem(w, 403, "owner_required")
		return
	}
	if req.Settings != nil {
		settings = *req.Settings
		if settings.Root != "" {
			root, ok := s.root(settings.Root)
			if !ok || !slices.Contains(root.Permissions, "read-media") {
				problem(w, 400, "invalid_root")
				return
			}
			dir, err := root.Output(s.cfg.DataDir, ".", false)
			if err != nil {
				problem(w, 400, "invalid_root")
				return
			}
			dir.Close()
		}
	}
	if req.Auto != nil {
		settings.Auto = *req.Auto
	}
	if req.Revision == nil || settings.Validate() != nil {
		problem(w, 400, "invalid_recorder_settings")
		return
	}
	next, err := s.settings.Edit(func(p *Settings) error {
		if p.Revision != *req.Revision {
			return store.ErrConflict
		}
		p.Recorder = settings
		p.Revision++
		return nil
	})
	if err != nil {
		sendError(w, err)
		return
	}
	if !owner(r) {
		settings.Root = ""
		settings.Webhook = ""
		settings.PrivateWebhook = false
	}
	write(w, 200, map[string]any{"revision": next.Revision, "settings": settings})
}
func (s *Server) recorderTemplate(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Custom   bool   `json:"custom_template"`
		Template string `json:"template"`
		Room     string `json:"room_id"`
		Title    string `json:"title"`
	}
	if !input(w, r, &req) {
		return
	}
	settings, rooms := s.recorderConfig()
	settings.CustomTemplate, settings.Template = req.Custom, req.Template
	room := recorder.Room{Name: "Preview"}
	for _, candidate := range rooms {
		if candidate.ID == req.Room {
			room = candidate
			break
		}
	}
	name, err := recorder.RenderTemplate(settings, room, req.Title, time.Now(), s.files.Read().NextFragment+1)
	if err != nil {
		problem(w, 400, "invalid_template")
		return
	}
	write(w, 200, map[string]string{"preview": name + ".flv"})
}
func (s *Server) recorderFolder(w http.ResponseWriter, r *http.Request) {
	cfg, _ := s.recorderConfig()
	root, ok := s.root(cfg.Root)
	if !ok {
		sendError(w, store.ErrRoot)
		return
	}
	dir, err := root.Output(s.cfg.DataDir, ".", false)
	if err != nil {
		sendError(w, err)
		return
	}
	defer dir.Close()
	name := "xdg-open"
	switch runtime.GOOS {
	case "darwin":
		name = "open"
	case "windows":
		name = "explorer.exe"
	}
	if err := exec.CommandContext(r.Context(), name, dir.Name()).Run(); err != nil {
		sendError(w, err)
		return
	}
	w.WriteHeader(204)
}
func (s *Server) replay(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("file_id")
	if entry, ok := s.files.Read().Files[id]; ok {
		f, err := s.openLocal(entry)
		if err != nil {
			sendError(w, err)
			return
		}
		defer f.Close()
		info, err := f.Stat()
		if err != nil {
			sendError(w, err)
			return
		}
		w.Header().Set("Content-Type", mimeFor(entry.Relative))
		http.ServeContent(w, r, info.Name(), info.ModTime(), f)
		return
	}
	f, fragment, err := s.recorder.Open(id)
	if err != nil {
		sendError(w, err)
		return
	}
	defer f.Close()
	if fragment.Container == "mp4" {
		info, err := f.Stat()
		if err != nil {
			sendError(w, err)
			return
		}
		w.Header().Set("Content-Type", "video/mp4")
		http.ServeContent(w, r, fragment.Name, info.ModTime(), f)
		return
	}
	q := r.URL.Query()
	start := 0.0
	if q.Has("start") {
		start, err = strconv.ParseFloat(q.Get("start"), 64)
		if err != nil || !(start >= 0 && start <= 1e8) {
			problem(w, 400, "invalid_seek")
			return
		}
	}
	idx, err := s.recorder.Seek(id, f)
	if err != nil {
		sendError(w, err)
		return
	}
	ms := int64(start * 1000)
	w.Header().Set("X-EchoCast-Origin-MS", strconv.FormatInt(idx.OriginMS(ms), 10))
	w.Header().Set("X-EchoCast-Duration-MS", strconv.FormatInt(fragment.DurationMS, 10))
	w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'")
	if q.Get("format") == "mp4" {
		s.replayMP4(w, r, f, idx, ms)
		return
	}
	w.Header().Set("Content-Type", "video/x-flv")
	if r.Method != "HEAD" {
		idx.Replay(w, f, ms)
	}
}
func (s *Server) replayMP4(w http.ResponseWriter, r *http.Request, f *os.File, idx *media.FLVIndex, start int64) {
	ff := s.ffPath()
	if ff == "" {
		problem(w, 503, "ffmpeg_unavailable")
		return
	}
	w.Header().Set("Content-Type", "video/mp4")
	if r.Method == "HEAD" {
		return
	}
	pr, pw := io.Pipe()
	defer pr.Close()
	complete := make(chan struct{})
	go func() { defer close(complete); pw.CloseWithError(idx.Replay(pw, f, start)) }()
	cw := &flushWriter{w: w}
	args := []string{"-v", "error", "-protocol_whitelist", "pipe", "-f", "flv", "-i", "pipe:0", "-c", "copy", "-f", "mp4",
		"-movflags", "frag_keyframe+empty_moov+default_base_moof", "pipe:1"}
	_, err := s.ff.Output(r.Context(), ff, args, pr, cw)
	pr.Close()
	<-complete
	if err != nil && !cw.started && r.Context().Err() == nil {
		sendError(w, err)
	}
}

type flushWriter struct {
	w       http.ResponseWriter
	started bool
}

func (f *flushWriter) Write(p []byte) (int, error) {
	c := http.NewResponseController(f.w)
	c.SetWriteDeadline(time.Now().Add(12 * time.Second))
	f.started = true
	n, err := f.w.Write(p)
	if err == nil {
		err = c.Flush()
	}
	return n, err
}
func (s *Server) replayDanmaku(w http.ResponseWriter, r *http.Request) {
	rows, err := s.recorder.Danmaku(r.PathValue("file_id"))
	if err != nil {
		sendError(w, err)
		return
	}
	out := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		times, _, _ := strings.Cut(row.Position, ",")
		sec, err := strconv.ParseFloat(times, 64)
		if err == nil && sec >= 0 && sec <= 1e8 {
			out = append(out, map[string]any{"time_ms": int64(sec * 1000), "text": row.Text})
		}
	}
	write(w, 200, out)
}

var adHocRoom = regexp.MustCompile(`^[0-9]{1,20}$`)

func roomID(v string) bool { return adHocRoom.MatchString(v) && radio.Positive(v) }
func (s *Server) resolveRoom(ctx context.Context, room string) (bili.Room, error) {
	if !roomID(room) {
		return bili.Room{}, recorder.ErrRoom
	}
	info, err := s.Bili.Room(ctx, room)
	if err != nil {
		return info, err
	}
	if !roomID(string(info.ID)) {
		return info, recorder.ErrRoom
	}
	return info, nil
}
func (s *Server) ffProbePath() string {
	s.toolsMu.RLock()
	defer s.toolsMu.RUnlock()
	return s.ffprobePath
}
