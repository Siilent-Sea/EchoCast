package server

import (
	"encoding/base64"
	"errors"
	"maps"
	"net/http"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"

	"echocast/internal/bili"
	"echocast/internal/buildinfo"
	"echocast/internal/store"
	"echocast/internal/updater"
	"github.com/skip2/go-qrcode"
)

func defaultShortcuts() map[string]string {
	return map[string]string{"play": "Space", "mute": "KeyK", "volumeUp": "ArrowUp", "volumeDown": "ArrowDown", "seekBack": "ArrowLeft",
		"seekForward": "ArrowRight", "theater": "KeyT", "fullscreen": "KeyF", "random": "KeyR", "radio": "Digit1", "live": "Digit2"}
}
func seedShortcuts(doc *store.Document[Settings]) error {
	if doc.Read().ShortcutSeed > 0 {
		return nil
	}
	previous := map[string]string{"volumeUp": "ArrowUp", "volumeDown": "ArrowDown", "seekBack": "ArrowLeft", "seekForward": "ArrowRight"}
	_, err := doc.Edit(func(cfg *Settings) error {
		if cfg.Shortcuts == nil || maps.Equal(cfg.Shortcuts, previous) {
			cfg.Shortcuts = defaultShortcuts()
		}
		cfg.ShortcutSeed = 1
		return nil
	})
	return err
}

func (s *Server) capabilities(w http.ResponseWriter, r *http.Request) {
	tools := s.mediaTools()
	cap := map[string]any{"active_children": s.ff.Active(), "ffmpeg": tools.FFmpeg.Path != "", "ffprobe": tools.FFprobe.Path != "",
		"os": runtime.GOOS, "version": buildinfo.Version, "build_time": buildinfo.BuildTime, "tray_available": s.tray.Available(), "tray_active": s.tray.Active()}
	if owner(r) {
		cap["media_tools"] = tools
		if s.cfg.Profile.Path != "" {
			cap["data_profile"] = s.cfg.Profile
		}
	}
	write(w, 200, cap)
}

type qrEntry struct {
	upstream string
	gen      uint64
	expires  time.Time
	busy     bool
	saved    bool
	lastCode int
}

func (s *Server) generateQR(w http.ResponseWriter, r *http.Request) {
	generation := s.Bili.Generation()
	qr, err := s.Bili.QR(r.Context())
	if err != nil || qr.Key == "" || qr.URL == "" || s.Bili.Generation() != generation {
		if s.cfg.Logger != nil {
			s.cfg.Logger.Print("bilibili_qr_generate_failed")
		}
		problem(w, 502, "qr_unavailable")
		return
	}
	png, err := qrcode.Encode(qr.URL, qrcode.Medium, 256)
	if err != nil {
		problem(w, 502, "qr_unavailable")
		return
	}
	id := store.ID()
	s.qmu.Lock()
	for k, v := range s.qr {
		if time.Now().After(v.expires) || v.saved && v.gen != generation {
			delete(s.qr, k)
		}
	}
	if len(s.qr) >= 32 {
		s.qmu.Unlock()
		problem(w, 429, "qr_capacity")
		return
	}
	s.qr[id] = qrEntry{upstream: qr.Key, gen: generation, expires: time.Now().Add(3 * time.Minute)}
	s.qmu.Unlock()
	if s.cfg.Logger != nil {
		s.cfg.Logger.Print("bilibili_qr_generated")
	}
	write(w, 200, map[string]string{"id": id, "image": "data:image/png;base64," + base64.StdEncoding.EncodeToString(png)})
}
func (s *Server) pollQR(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("id")
	s.qmu.Lock()
	entry, ok := s.qr[id]
	if !ok || time.Now().After(entry.expires) {
		delete(s.qr, id)
		s.qmu.Unlock()
		problem(w, 404, "qr_expired")
		return
	}
	if entry.busy {
		s.qmu.Unlock()
		problem(w, 429, "qr_busy")
		return
	}
	if entry.gen != s.Bili.Generation() {
		delete(s.qr, id)
		s.qmu.Unlock()
		problem(w, 404, "qr_expired")
		return
	}
	if entry.saved {
		s.qmu.Unlock()
		write(w, 200, map[string]any{"code": 0, "account_gen": entry.gen})
		return
	}
	entry.busy = true
	s.qr[id] = entry
	s.qmu.Unlock()
	code, err := s.Bili.PollQR(r.Context(), entry.upstream, entry.gen)
	if s.cfg.Logger != nil {
		switch {
		case errors.Is(err, bili.ErrQRCredentials):
			s.cfg.Logger.Print("bilibili_qr_credentials_incomplete")
		case err != nil:
			s.cfg.Logger.Print("bilibili_qr_poll_failed")
		case code == 0:
			s.cfg.Logger.Print("bilibili_qr_session_saved")
		case code == 86090 && entry.lastCode != code:
			s.cfg.Logger.Print("bilibili_qr_scanned")
		case code == 86038:
			s.cfg.Logger.Print("bilibili_qr_expired")
		}
	}
	entry.busy = false
	if err == nil {
		entry.lastCode = code
		if code == 0 {
			// A disconnected browser may retry after the session has been saved.
			entry.gen++
			entry.saved, entry.upstream = true, ""
		}
	}
	s.qmu.Lock()
	if err == nil && code == 86038 || errors.Is(err, bili.ErrQRCredentials) {
		delete(s.qr, id)
	} else if _, ok := s.qr[id]; ok {
		s.qr[id] = entry
	}
	s.qmu.Unlock()
	if err != nil {
		if errors.Is(err, bili.ErrQRCredentials) {
			problem(w, 502, "qr_credentials_incomplete")
			return
		}
		sendError(w, err)
		return
	}
	if code == 0 {
		s.accountChanged()
		write(w, 200, map[string]any{"code": code, "account_gen": entry.gen})
		return
	}
	write(w, 200, map[string]int{"code": code})
}
func (s *Server) accountChanged() {
	s.Broker.Revoke()
	s.refreshMu.Lock()
	clear(s.revisions)
	s.revisionOrder = nil
	s.refreshMu.Unlock()
	s.dm.Reset()
	s.dashboard.Reset()
	s.events.publish("account", map[string]uint64{"account_gen": s.Bili.Generation()})
}
func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	if err := s.Bili.Change("", "", s.Bili.Generation()); err != nil {
		sendError(w, err)
		return
	}
	s.accountChanged()
	w.WriteHeader(204)
}

var sessionCSRF = regexp.MustCompile(`^[0-9a-fA-F]{32}$`)

func (s *Server) accountCSRF(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Value string `json:"bili_jct"`
	}
	if !input(w, r, &req) {
		return
	}
	if !sessionCSRF.MatchString(req.Value) {
		problem(w, 400, "invalid_csrf_format")
		return
	}
	_, err := s.Bili.Cred.Edit(func(c *store.Credentials) error {
		if c.Session == "" {
			return store.ErrConflict
		}
		c.CSRF = req.Value
		return nil
	})
	if err != nil {
		sendError(w, err)
		return
	}
	w.WriteHeader(204)
}
func (s *Server) status(w http.ResponseWriter, r *http.Request) {
	gen := s.Bili.Generation()
	account, accountErr := s.Bili.Account(r.Context())
	cred := s.Bili.Cred.Read()
	if cred.AccountGen != gen || cred.SessionExpired {
		account = bili.Account{}
	}
	csrf := s.lanCSRF
	if owner(r) {
		csrf = s.csrf
	}
	_, main := s.Bili.MainBreaker.Snapshot(time.Now())
	_, live := s.Bili.LiveBreaker.Snapshot(time.Now())
	data := map[string]any{"owner": owner(r), "can_control": owner(r) || s.cfg.LanControl, "csrf": csrf, "paired": true, "insecure_lan": s.cfg.LAN && s.cfg.LanNoAuth,
		"logged_in": account.Login, "account_gen": cred.AccountGen, "has_bili_csrf": cred.CSRF != "", "main_cooldown_sec": int(main.Seconds()), "live_cooldown_sec": int(live.Seconds()),
		"keepalive_enabled": cred.Session != "" && cred.RefreshToken != "" && !cred.SessionExpired, "session_expired": cred.SessionExpired,
		"last_refreshed_at": cred.LastRefreshedAt, "last_refresh_check_at": cred.LastRefreshCheckAt}
	if accountErr != nil {
		data["account_unavailable"] = true
	}
	if owner(r) && account.Login {
		data["uid"] = string(account.UID)
		data["name"] = account.Name
		data["face"] = s.imageHandle(account.Face)
		data["vip"] = account.VIP
	}
	write(w, 200, data)
}

func (s *Server) checkKeepalive(w http.ResponseWriter, r *http.Request) {
	if err := s.keepalive.Check(true); err != nil {
		if err == store.ErrConflict {
			problem(w, 409, "account_changed")
		} else {
			problem(w, 502, "keepalive_check_failed")
		}
		return
	}
	s.status(w, r)
}
func (s *Server) readSettings(w http.ResponseWriter, r *http.Request) {
	value := s.settings.Read()
	if !owner(r) {
		value.UpdateMirror = ""
		value.FFmpeg = ""
		value.FFprobe = ""
		value.Roots = nil
		value.Recorder.Root = ""
		value.Recorder.Webhook = ""
		value.Recorder.PrivateWebhook = false
	}
	value.Channels = nil
	value.Seed = ""
	write(w, 200, value)
}

type settingsPatch struct {
	Tray           *bool              `json:"tray_enabled"`
	Expected       *uint64            `json:"expected_revision"`
	FFmpeg         *string            `json:"ffmpeg_path"`
	FFprobe        *string            `json:"ffprobe_path"`
	Roots          *[]store.RootGrant `json:"roots"`
	DefaultChannel *string            `json:"default_channel"`
	Switcher       *string            `json:"switcher"`
	Startup        *string            `json:"startup_view"`
	Order          *string            `json:"order"`
	Muted          *bool              `json:"default_muted"`
	Skip           *bool              `json:"skip_silence"`
	UpdateMirror   *string            `json:"update_mirror"`
	AutoUpdate     *bool              `json:"auto_update"`
	Shortcuts      *map[string]string `json:"shortcuts"`
}

var physical = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9]{0,31}$`)

func (s *Server) editSettings(w http.ResponseWriter, r *http.Request) {
	var p settingsPatch
	if !input(w, r, &p) {
		return
	}
	hostChange := p.UpdateMirror != nil || p.Tray != nil || p.FFmpeg != nil || p.FFprobe != nil || p.Roots != nil
	if hostChange && !owner(r) {
		problem(w, 403, "owner_required")
		return
	}
	validPath := func(v *string) bool { return v == nil || *v == "" || filepath.IsAbs(*v) }
	validEnum := func(v *string, items ...string) bool { return v == nil || slices.Contains(items, *v) }
	if p.Expected == nil || !validPath(p.FFmpeg) || !validPath(p.FFprobe) ||
		!validEnum(p.Switcher, "dots", "list", "grid") || !validEnum(p.Startup, "radio", "live", "epg", "settings", "about", "playlist", "wall", "dashboard", "recorder", "social", "insights") || !validEnum(p.Order, "chronological", "reverse", "shuffle") {
		problem(w, 400, "invalid_settings")
		return
	}
	if p.UpdateMirror != nil {
		mirror, err := updater.MirrorPrefix(*p.UpdateMirror)
		if err != nil {
			problem(w, 400, "update_mirror_invalid")
			return
		}
		*p.UpdateMirror = mirror
	}
	if p.Shortcuts != nil {
		used := map[string]bool{}
		for action, key := range *p.Shortcuts {
			if !slices.Contains(actions, action) || (key != "" && (!physical.MatchString(key) || key == "Escape" || key == "Tab" || key == "KeyM" || key == "Slash" || used[key])) {
				problem(w, 400, "shortcut_conflict")
				return
			}
			used[key] = true
		}
	}
	if p.Roots != nil {
		ids := map[string]bool{}
		byPath := map[string]int{}
		merged := make([]store.RootGrant, 0, len(*p.Roots))
		if len(*p.Roots) > 64 {
			problem(w, 400, "invalid_root")
			return
		}
		for _, g := range *p.Roots {
			if g.ID == "" {
				g.ID = store.ID()
			}
			if ids[g.ID] || !physical.MatchString("r"+g.ID[:min(15, len(g.ID))]) || strings.ContainsAny(g.ID, "/\\:") || !filepath.IsAbs(g.Path) || len(g.Permissions) == 0 {
				problem(w, 400, "invalid_root")
				return
			}
			for _, perm := range g.Permissions {
				if !slices.Contains([]string{"list", "read-media", "create-output"}, perm) {
					problem(w, 400, "invalid_root")
					return
				}
			}
			canonical, err := g.Canonical(s.cfg.DataDir)
			if err != nil {
				problem(w, 400, "invalid_root")
				return
			}
			ids[g.ID] = true
			if idx, ok := byPath[canonical.Path]; ok {
				for _, perm := range canonical.Permissions {
					if !slices.Contains(merged[idx].Permissions, perm) {
						merged[idx].Permissions = append(merged[idx].Permissions, perm)
					}
				}
				continue
			}
			byPath[canonical.Path] = len(merged)
			merged = append(merged, canonical)
		}
		*p.Roots = merged
	}
	updated, err := s.settings.Edit(func(c *Settings) error {
		if c.Revision != *p.Expected {
			return store.ErrConflict
		}
		if p.Tray != nil {
			c.Tray = *p.Tray
		}
		if p.FFmpeg != nil {
			c.FFmpeg = *p.FFmpeg
		}
		if p.FFprobe != nil {
			c.FFprobe = *p.FFprobe
		}
		if p.Roots != nil {
			c.Roots = *p.Roots
		}
		if p.DefaultChannel != nil {
			if *p.DefaultChannel != "" && !slices.ContainsFunc(c.Channels, func(v bili.Channel) bool { return v.UID == *p.DefaultChannel }) {
				return store.ErrConflict
			}
			c.DefaultChannel = *p.DefaultChannel
		}
		if p.Switcher != nil {
			c.Switcher = *p.Switcher
		}
		if p.Startup != nil {
			c.Startup = *p.Startup
		}
		if p.Order != nil {
			c.Order = *p.Order
		}
		if p.Muted != nil {
			c.Muted = *p.Muted
		}
		if p.Skip != nil {
			c.Skip = *p.Skip
		}
		if p.UpdateMirror != nil {
			c.UpdateMirror = *p.UpdateMirror
		}
		if p.AutoUpdate != nil {
			c.AutoUpdate = *p.AutoUpdate
		}
		if p.Shortcuts != nil {
			c.Shortcuts = *p.Shortcuts
		}
		c.Revision++
		return nil
	})
	if err != nil {
		sendError(w, err)
		return
	}
	if p.FFmpeg != nil || p.FFprobe != nil {
		s.probeTools()
	}
	if p.Tray != nil {
		s.tray.Enable(updated.Tray)
	}
	s.readSettings(w, r)
}
