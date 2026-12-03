package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"echocast/internal/bili"
	"echocast/internal/buildinfo"
	"echocast/internal/danmaku"
	"echocast/internal/dashboard"
	"echocast/internal/desktop"
	"echocast/internal/exporter"
	"echocast/internal/ffmpeg"
	"echocast/internal/media"
	"echocast/internal/playlist"
	"echocast/internal/profiledata"
	"echocast/internal/providers"
	"echocast/internal/radio"
	"echocast/internal/recorder"
	"echocast/internal/segments"
	"echocast/internal/store"
	"echocast/internal/updater"
	"github.com/gorilla/websocket"
)

const api = "/api/v1"

type Config struct {
	Profile                                               profiledata.Selection
	MigrateProfile                                        func(string)
	toolInstallOptions                                    ffmpeg.InstallOptions
	PublicURL                                             string
	OpenConsole                                           func()
	ApplyUpdate                                           func(string) error
	smokeAPI, smokeMedia, smokeArchive                    http.RoundTripper
	chatDial                                              func(context.Context, string, http.Header) (*websocket.Conn, *http.Response, error)
	DataDir, InstanceID, ControlToken, LANToken, LocalURL string
	LAN, LanNoAuth, LanControl, Secure, AutoExit          bool
	AllowedHosts                                          []string
	Shutdown                                              func()
	Logger                                                *log.Logger
}
type Settings struct {
	Tray           bool              `json:"tray_enabled"`
	Recorder       recorder.Settings `json:"recorder"`
	RecorderRooms  []recorder.Room   `json:"recorder_rooms"`
	Schema         int               `json:"schema_version"`
	Revision       uint64            `json:"revision"`
	Seed           string            `json:"seed"`
	Epoch          int64             `json:"activation_epoch"`
	Channels       []bili.Channel    `json:"channels"`
	Roots          []store.RootGrant `json:"roots"`
	FFmpeg         string            `json:"ffmpeg_path"`
	FFprobe        string            `json:"ffprobe_path"`
	DefaultChannel string            `json:"default_channel"`
	Switcher       string            `json:"switcher"`
	Startup        string            `json:"startup_view"`
	Order          string            `json:"order"`
	Muted          bool              `json:"default_muted"`
	Skip           bool              `json:"skip_silence"`
	UpdateMirror   string            `json:"update_mirror,omitempty"`
	AutoUpdate     bool              `json:"auto_update"`
	ShortcutSeed   int               `json:"shortcut_seed"`
	Shortcuts      map[string]string `json:"shortcuts"`
	Categories     map[string]string `json:"categories"`
}

var actions = []string{"play", "mute", "volumeUp", "volumeDown", "seekBack", "seekForward", "theater", "fullscreen", "random", "radio", "live"}

func defaults() Settings {
	return Settings{Schema: 1, Recorder: recorder.Defaults(), RecorderRooms: []recorder.Room{}, Seed: store.ID(), Epoch: time.Now().Unix(), Channels: []bili.Channel{}, Roots: []store.RootGrant{}, Switcher: "list", Startup: "radio", Order: "chronological",
		Muted: true, ShortcutSeed: 1, Shortcuts: defaultShortcuts(), Categories: map[string]string{}}
}

type Server struct {
	remux                     remuxCache
	tray                      *desktop.Tray
	updater                   *updater.Service
	update                    updateState
	archive                   *providers.Archive
	agencies                  *providers.AgencyDirectory
	weibo                     *providers.Weibo
	registry                  *providers.Registry
	rosters                   *store.Document[providers.Rosters]
	avatarMu                  sync.Mutex
	followerMu                sync.Mutex
	dashboard                 dashboard.Hub
	discoveredMu              sync.Mutex
	discovered                map[string]time.Time
	exporter                  *exporter.Engine
	exports                   chan struct{}
	playlists                 *store.Document[playlist.Library]
	songTags                  *store.Document[playlist.Overrides]
	lyrics                    *providers.Lyrics
	recorder                  *recorder.Manager
	cfg                       Config
	ctx                       context.Context
	cancel                    context.CancelFunc
	handler                   http.Handler
	settings                  *store.Document[Settings]
	files                     *store.Document[localIndex]
	Bili                      *bili.Client
	keepalive                 *bili.Keepalive
	Broker                    *media.Broker
	ff                        *ffmpeg.Supervisor
	jobs                      *segments.Jobs
	annotations               *segments.Repository
	dm                        *danmaku.Hub
	csrf, lanSession, lanCSRF string
	hosts                     map[string]bool
	events                    *events
	qmu                       sync.Mutex
	qr                        map[string]qrEntry
	previews                  map[string]diagnosticPreview
	refreshMu                 sync.Mutex
	refreshing                map[string]*catalogRefresh
	lastRefresh               map[string]time.Time
	refreshResult             map[string]string
	revisions                 map[string]radio.ScheduleRevision
	revisionOrder             []string
	tasks                     sync.WaitGroup
	requestMu                 sync.Mutex
	requests                  sync.WaitGroup
	closed                    atomic.Bool
	streams                   atomic.Int64
	toolsMu                   sync.RWMutex
	tools                     ffmpeg.Tools
	toolProbeMu               sync.Mutex
	installer                 *ffmpeg.Installer
}

func New(cfg Config, spa fs.FS) (*Server, error) {
	return newServer(cfg, spa, cfg.smokeAPI, cfg.smokeMedia)
}
func newServer(cfg Config, spa fs.FS, upstream, stream http.RoundTripper) (*Server, error) {
	initial := defaults()
	initial.Tray = runtime.GOOS == "windows" && cfg.Profile.Path != ""
	settings, err := store.Open(filepath.Join(cfg.DataDir, "config.json"), initial)
	if err != nil {
		return nil, err
	}
	if err := seedShortcuts(settings); err != nil {
		return nil, err
	}
	cred, err := store.OpenCredentials(filepath.Join(cfg.DataDir, "credentials.json"))
	if err != nil {
		return nil, err
	}
	files, err := store.Open(filepath.Join(cfg.DataDir, "store", "recordings_index.json"), localIndex{Schema: 1, Files: map[string]localFile{}})
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	s := &Server{cfg: cfg, ctx: ctx, cancel: cancel, settings: settings, files: files, csrf: store.ID(), lanSession: store.ID(), lanCSRF: store.ID(),
		qr: map[string]qrEntry{}, previews: map[string]diagnosticPreview{}, refreshing: map[string]*catalogRefresh{}, lastRefresh: map[string]time.Time{}, refreshResult: map[string]string{}, revisions: map[string]radio.ScheduleRevision{}, hosts: allowedHosts(cfg)}
	if err := s.initPlaylists(); err != nil {
		cancel()
		return nil, err
	}
	if err := s.initExternal(); err != nil {
		cancel()
		return nil, err
	}
	s.updater = updater.New(filepath.Join(cfg.DataDir, "cache", "updates"), updater.Key(), nil)
	s.ff = ffmpeg.New(ctx)
	s.exports = make(chan struct{}, 2)
	s.exporter = &exporter.Engine{FF: s.ff, Tools: func() (string, string) { return s.ffPath(), s.ffProbePath() }}
	s.Bili = bili.New(cred, upstream)
	s.keepalive = bili.NewKeepalive(ctx, s.Bili, func() {
		if cfg.Logger != nil {
			cfg.Logger.Print("bilibili_keepalive_confirm_failed")
		}
	})
	s.Broker = media.New(media.Client(stream), s.Bili.Generation)
	s.dm = danmaku.New(ctx, s.Bili)
	s.dm.Observe(s.dashboard.Ingest)
	s.discovered = map[string]time.Time{}
	if cfg.chatDial != nil {
		s.dm.UseDialer(cfg.chatDial)
	}
	s.events = newEvents(s)
	s.annotations = segments.NewRepository(cfg.DataDir)
	s.jobs = segments.NewJobs(ctx, s.ff, s.annotations, s.analysisInput, s.ffPath, func(job segments.Job) { s.events.publish("jobs", job) })
	s.jobs.Smart(segments.SmartSources{Generation: s.Bili.Generation, Resolve: s.smartTimeline})
	s.probeTools()
	s.installer = ffmpeg.NewInstaller(ctx, cfg.DataDir, s.ff, func() {
		s.probeTools()
		s.events.publish("media_tools", nil)
	}, cfg.toolInstallOptions)
	s.initializeRecorder()
	s.initDesktop()
	s.tasks.Go(s.keepalive.Run)
	s.tasks.Go(s.sampleDaily)
	mux := http.NewServeMux()
	s.routes(mux)
	s.handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Frame-Options", "DENY")
		if !s.hosts[hostName(r.Host)] {
			problem(w, 403, "host_forbidden")
			return
		}
		s.requestMu.Lock()
		if s.closed.Load() {
			s.requestMu.Unlock()
			problem(w, 503, "shutting_down")
			return
		}
		s.requests.Add(1)
		s.requestMu.Unlock()
		defer s.requests.Done()
		ctx, cancel := context.WithCancel(r.Context())
		detach := context.AfterFunc(s.ctx, cancel)
		defer func() { detach(); cancel() }()
		r = r.WithContext(ctx)
		if r.URL.Path == api || strings.HasPrefix(r.URL.Path, api+"/") {
			if strings.Contains(r.URL.Path, "//") || path.Clean(r.URL.Path) != r.URL.Path {
				problem(w, 404, "route_not_found")
				return
			}
			if (r.URL.Path == api+"/proxy/media" || r.URL.Path == api+"/proxy/image") && r.URL.Query().Has("url") {
				problem(w, 403, "destination_forbidden")
				return
			}
			_, pattern := mux.Handler(r)
			if pattern == "" {
				problem(w, 404, "route_not_found")
				return
			}
			w.Header().Set("Cache-Control", "no-store")
			s.authorize(w, r, mux)
			return
		}
		serveSPA(spa, w, r)
	})
	return s, nil
}
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) { s.handler.ServeHTTP(w, r) }
func (s *Server) Close() {
	if !s.closed.CompareAndSwap(false, true) {
		return
	}
	s.requestMu.Lock()
	s.requestMu.Unlock()
	s.events.close()
	s.tray.Close()
	s.recorder.Close()
	s.installer.Close()
	s.cancel()
	s.update.close()
	s.updater.Close()
	s.registry.Close()
	s.Broker.Close()
	s.jobs.Close()
	s.dm.Close()
	s.ff.Close()
	s.refreshMu.Lock()
	s.refreshMu.Unlock()
	s.tasks.Wait()
	s.requests.Wait()
	s.remux.close()
}
func (s *Server) mediaTools() ffmpeg.Tools {
	s.toolsMu.RLock()
	defer s.toolsMu.RUnlock()
	return s.tools
}
func (s *Server) ffPath() string      { return s.mediaTools().FFmpeg.Path }
func (s *Server) ffProbePath() string { return s.mediaTools().FFprobe.Path }
func (s *Server) probeTools() {
	s.toolProbeMu.Lock()
	defer s.toolProbeMu.Unlock()
	settings := s.settings.Read()
	next := s.ff.Discover(s.ctx, s.cfg.DataDir, settings.FFmpeg, settings.FFprobe)
	s.toolsMu.Lock()
	s.tools = next
	s.toolsMu.Unlock()
}

func serveSPA(spa fs.FS, w http.ResponseWriter, r *http.Request) {
	if (r.Method != "GET" && r.Method != "HEAD") || spa == nil {
		http.NotFound(w, r)
		return
	}
	name := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
	if strings.HasPrefix(r.URL.Path, "/assets/") || r.URL.Path == "/assets" || path.Ext(name) != "" {
		if name == "index.html" {
			w.Header().Set("Cache-Control", "no-store")
		} else {
			info, err := fs.Stat(spa, name)
			if err != nil || info.IsDir() {
				http.NotFound(w, r)
				return
			}
			if strings.HasPrefix(name, "assets/") {
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			}
			http.FileServerFS(spa).ServeHTTP(w, r)
			return
		}
	}
	data, err := fs.ReadFile(spa, "index.html")
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self' 'unsafe-inline'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; media-src 'self' blob:; worker-src 'self' blob:; object-src 'none'; base-uri 'none'; frame-ancestors 'none'")
	if r.Method == "GET" {
		w.Write(data)
	}
}
func write(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}
func problem(w http.ResponseWriter, status int, code string) {
	write(w, status, map[string]any{"error": map[string]any{"code": code}})
}
func input(w http.ResponseWriter, r *http.Request, v any) bool {
	http.NewResponseController(w).SetReadDeadline(time.Now().Add(15 * time.Second))
	r.Body = http.MaxBytesReader(w, r.Body, 7<<20)
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if d.Decode(v) != nil || d.Decode(new(any)) != io.EOF {
		problem(w, 400, "invalid_input")
		return false
	}
	return true
}
func sendError(w http.ResponseWriter, err error) {
	var upstream *bili.APIError
	switch {
	case errors.Is(err, store.ErrConflict), errors.Is(err, segments.ErrOverlap):
		problem(w, 409, "revision_or_interval_conflict")
	case errors.Is(err, store.ErrRoot), errors.Is(err, media.ErrPolicy):
		problem(w, 403, "destination_forbidden")
	case errors.Is(err, dashboard.ErrTransition):
		problem(w, 409, "invalid_queue_transition")
	case errors.Is(err, playlist.ErrInput):
		problem(w, 400, "invalid_playlist_input")
	case errors.Is(err, recorder.ErrSettings):
		problem(w, 400, "invalid_recorder_settings")
	case errors.Is(err, recorder.ErrBusy):
		problem(w, 409, "recording_capacity")
	case errors.Is(err, recorder.ErrRoom):
		problem(w, 404, "room_not_configured")
	case errors.Is(err, segments.ErrInput):
		problem(w, 400, "invalid_input")
	case errors.Is(err, media.ErrHandle), errors.Is(err, os.ErrNotExist):
		problem(w, 404, "resource_unavailable")
	case errors.Is(err, bili.ErrCooldown), errors.Is(err, segments.ErrBusy):
		problem(w, 429, "cooldown")
	case errors.Is(err, bili.ErrSendInterval):
		problem(w, 429, "send_interval")
	case errors.Is(err, bili.ErrEmoticonLocked):
		problem(w, 403, "emoticon_locked")
	case errors.Is(err, bili.ErrLogin):
		problem(w, 401, "bilibili_login_required")
	case errors.Is(err, segments.ErrUnavailable):
		problem(w, 503, "ffmpeg_unavailable")
	case errors.As(err, &upstream) && upstream.Code == -111:
		problem(w, 422, "bilibili_csrf_required")
	case errors.As(err, &upstream):
		write(w, 502, map[string]any{"error": map[string]any{"code": "bilibili_rejected", "upstream_code": upstream.Code}})
	default:
		problem(w, 502, "operation_failed")
	}
}
func (s *Server) routes(m *http.ServeMux) {
	s.recorderRoutes(m)
	s.playlistRoutes(m)
	s.exportRoutes(m)
	s.dashboardRoutes(m)
	s.discoveryRoutes(m)
	s.socialRoutes(m)
	m.HandleFunc("GET "+api+"/health", func(w http.ResponseWriter, r *http.Request) {
		data := map[string]string{"version": buildinfo.Version, "build_time": buildinfo.BuildTime}
		if owner(r) {
			data["instance_id"] = s.cfg.InstanceID
		}
		write(w, 200, data)
	})
	m.HandleFunc("POST "+api+"/lifecycle/shutdown", func(w http.ResponseWriter, r *http.Request) {
		if s.cfg.Shutdown == nil {
			problem(w, 503, "shutdown_unavailable")
			return
		}
		w.WriteHeader(202)
		http.NewResponseController(w).Flush()
		go s.cfg.Shutdown()
	})
	m.HandleFunc("GET "+api+"/capabilities", s.capabilities)
	m.HandleFunc("POST "+api+"/ffmpeg/install", s.toolInstall)
	m.HandleFunc("POST "+api+"/ffmpeg/install/cancel", s.toolInstallCancel)
	m.HandleFunc("GET "+api+"/ffmpeg/install/status", s.toolInstallStatus)
	m.HandleFunc("POST "+api+"/desktop/action", s.desktopAction)
	m.HandleFunc("POST "+api+"/auth/lan-unlock", s.unlock)
	m.HandleFunc("GET "+api+"/auth/status", s.status)
	m.HandleFunc("POST "+api+"/auth/qr/generate", s.generateQR)
	m.HandleFunc("GET "+api+"/auth/qr/poll", s.pollQR)
	m.HandleFunc("POST "+api+"/auth/csrf", s.accountCSRF)
	m.HandleFunc("POST "+api+"/auth/logout", s.logout)
	m.HandleFunc("POST "+api+"/auth/keepalive/check", s.checkKeepalive)
	m.HandleFunc("GET "+api+"/settings", s.readSettings)
	m.HandleFunc("PATCH "+api+"/settings", s.editSettings)
	m.HandleFunc("GET "+api+"/channels", s.listChannels)
	m.HandleFunc("POST "+api+"/channels/probe", s.probeChannel)
	m.HandleFunc("POST "+api+"/channels", s.addChannel)
	m.HandleFunc("PATCH "+api+"/channels/{uid}", s.editChannel)
	m.HandleFunc("DELETE "+api+"/channels/{uid}", s.editChannel)
	m.HandleFunc("GET "+api+"/channels/followings", s.followings)
	m.HandleFunc("POST "+api+"/channels/batch-import", s.batchImport)
	m.HandleFunc("POST "+api+"/channels/{uid}/refresh", s.refresh)
	m.HandleFunc("GET "+api+"/channels/{uid}/refresh", s.refresh)
	m.HandleFunc("GET "+api+"/channels/{uid}/latest-replay", s.latestReplay)
	m.HandleFunc("GET "+api+"/radio/schedule", s.schedule)
	m.HandleFunc("GET "+api+"/radio/epg", s.epg)
	m.HandleFunc("GET "+api+"/radio/song-programs", s.songPrograms)
	m.HandleFunc("POST "+api+"/radio/random", s.random)
	m.HandleFunc("PATCH "+api+"/radio/category-override", s.category)
	m.HandleFunc("GET "+api+"/radio/playplan", s.radioPlan)
	m.HandleFunc("GET "+api+"/live/status", s.liveStatus)
	m.HandleFunc("GET "+api+"/live/playplan", s.livePlan)
	m.HandleFunc("GET "+api+"/live/emoticons", s.emoticons)
	m.HandleFunc("POST "+api+"/live/send", s.sendChat)
	m.HandleFunc("GET "+api+"/fs/roots", s.roots)
	m.HandleFunc("GET "+api+"/fs/list", s.listFiles)
	m.HandleFunc("POST "+api+"/fs/open", s.openFile)
	m.HandleFunc("GET "+api+"/annotations/{ref}", s.readAnnotations)
	m.HandleFunc("PUT "+api+"/annotations/{ref}", s.putAnnotations)
	m.HandleFunc("POST "+api+"/annotations/{ref}/apply", s.applyAnnotations)
	m.HandleFunc("POST "+api+"/segments/jobs", s.startJob)
	m.HandleFunc("GET "+api+"/segments/latest", s.analysisLatest)
	m.HandleFunc("POST "+api+"/segments/refusion", s.analysisRefusion)
	m.HandleFunc("GET "+api+"/segments/jobs/{id}", s.job)
	m.HandleFunc("DELETE "+api+"/segments/jobs/{id}", s.job)
	m.HandleFunc("POST "+api+"/diagnostics/report", s.diagnostics)
	m.HandleFunc("GET "+api+"/updates/check", s.updates)
	m.HandleFunc("POST "+api+"/updates/install", s.installUpdate)
	m.HandleFunc("GET "+api+"/updates/status", s.updateStatus)
	m.HandleFunc("POST "+api+"/updates/cancel", s.cancelUpdate)
	m.HandleFunc("POST "+api+"/desktop/migrate-profile", s.migrateProfile)
	m.HandleFunc("GET "+api+"/ws/events", s.events.serve)
	for _, name := range []media.Purpose{media.Media, media.Image, media.WeiboImage, media.HLS, media.MPD, media.FLV} {
		m.HandleFunc("GET "+api+"/proxy/"+string(name)+"/{handle}", func(w http.ResponseWriter, r *http.Request) { s.proxy(w, r, name) })
	}
}

var upgrader = websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }, ReadBufferSize: 4096, WriteBufferSize: 8192}

func (s *Server) proxy(w http.ResponseWriter, r *http.Request, p media.Purpose) {
	if r.URL.Query().Has("url") {
		problem(w, 403, "destination_forbidden")
		return
	}
	res, err := s.Broker.Resolve(r.PathValue("handle"), p)
	if err != nil {
		sendError(w, err)
		return
	}
	ctx, stop := s.Broker.Bind(r.Context(), res.Generation)
	defer stop()
	if ctx.Err() != nil {
		sendError(w, media.ErrHandle)
		return
	}
	r = r.WithContext(ctx)
	if p == media.FLV {
		s.streamFLV(w, r, res)
		return
	}
	w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'")
	if err = s.Broker.Serve(w, r, res); err != nil {
		sendError(w, err)
	}
}
func (s *Server) streamFLV(w http.ResponseWriter, r *http.Request, res media.Resource) {
	if !websocket.IsWebSocketUpgrade(r) {
		problem(w, 400, "websocket_required")
		return
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	s.streams.Add(1)
	defer s.streams.Add(-1)
	var headerTimedOut atomic.Bool
	headerTimer := time.AfterFunc(6*time.Second, func() {
		headerTimedOut.Store(true)
		cancel()
	})
	remote, err := s.Broker.Fetch(ctx, res, "GET", "", "")
	if !headerTimer.Stop() || headerTimedOut.Load() {
		if remote != nil && remote.Body != nil {
			remote.Body.Close()
		}
		problem(w, 502, "live_stream_unavailable")
		return
	}
	if err != nil {
		sendError(w, err)
		return
	}
	defer remote.Body.Close()
	if remote.StatusCode != 200 {
		problem(w, 502, "live_stream_unavailable")
		return
	}
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer conn.Close()
	detach := context.AfterFunc(ctx, func() { conn.Close() })
	defer detach()
	conn.SetReadLimit(4096)
	go func() {
		defer cancel()
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				return
			}
		}
	}()
	var normalizer media.Normalizer
	buf := make([]byte, 48<<10)
	emit := func(data []byte) error {
		conn.SetWriteDeadline(time.Now().Add(12 * time.Second))
		return conn.WriteMessage(websocket.BinaryMessage, data)
	}
	for ctx.Err() == nil && res.Generation == s.Bili.Generation() {
		n, readErr := remote.Body.Read(buf)
		if n > 0 {
			err := normalizer.Feed(buf[:n], emit)
			if err != nil {
				var invalid *media.FormatError
				if errors.As(err, &invalid) {
					conn.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(1003, "invalid_flv"), time.Now().Add(time.Second))
				}
				return
			}
		}
		if readErr != nil {
			reason := "upstream_closed"
			if normalizer.Finish(emit) != nil {
				reason = "invalid_flv"
			}
			conn.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(1011, reason), time.Now().Add(time.Second))
			return
		}
	}
}
