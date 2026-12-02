package server

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"image/jpeg"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"echocast/internal/buildinfo"
	"echocast/internal/media"
	"echocast/internal/store"
	"echocast/internal/updater"
)

type diagnosticInput struct {
	View        string   `json:"view"`
	Theme       string   `json:"theme"`
	Locale      string   `json:"locale"`
	Width       int      `json:"width"`
	Height      int      `json:"height"`
	Feedback    string   `json:"feedback"`
	Screenshots []string `json:"screenshots"`
	Save        bool     `json:"save"`
	Preview     string   `json:"preview_id"`
}
type diagnosticRecord struct {
	Version        string          `json:"version"`
	Build          string          `json:"build_time"`
	View           string          `json:"view"`
	Theme          string          `json:"theme"`
	Locale         string          `json:"locale"`
	Width          int             `json:"width"`
	Height         int             `json:"height"`
	ActiveChildren int             `json:"active_children"`
	QueueDrops     uint64          `json:"queue_drops"`
	MainCooldown   int             `json:"main_cooldown_sec"`
	LiveCooldown   int             `json:"live_cooldown_sec"`
	Streams        int64           `json:"active_live_streams"`
	AccountGen     uint64          `json:"stream_account_generation"`
	Log            []diagnosticLog `json:"log_tail"`
}

type diagnosticLog struct {
	At    string `json:"at"`
	Event string `json:"event"`
}
type diagnosticPayload struct {
	Record      diagnosticRecord `json:"diagnostics"`
	Attachments struct {
		Feedback    string   `json:"feedback"`
		Screenshots []string `json:"screenshots"`
	} `json:"user_attachments"`
}
type diagnosticPreview struct {
	Payload diagnosticPayload
	At      time.Time
}

var diagnosticSecrets = regexp.MustCompile(`(?i)(sessdata|bili_jct|buvid[34]|b_nut|control_token|qrcode_key|x-echocast-csrf|x-echocast-control-token|authorization|subp?|x-xsrf-token|cookies?|set-cookie)\s*[:=]\s*[^\r\n]+`)
var diagnosticURL = regexp.MustCompile(`(?i)(https?://[^\s<>?#"']+)[?#][^\s<>"']+`)
var diagnosticHome = regexp.MustCompile(`(?i)(/users/|/home/|[a-z]:\\users\\)[^\r\n"']+`)

func redactNote(note string) string {
	note = diagnosticSecrets.ReplaceAllString(note, "${1}=[redacted]")
	note = diagnosticURL.ReplaceAllString(note, "${1}?[redacted]")
	return diagnosticHome.ReplaceAllString(note, "[redacted path]")
}
func (s *Server) diagnosticTail() []diagnosticLog {
	out := []diagnosticLog{}
	file, err := os.Open(filepath.Join(s.cfg.DataDir, "logs", "server.log"))
	if err != nil {
		return out
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return out
	}
	file.Seek(max(0, info.Size()-32768), io.SeekStart)
	data, err := io.ReadAll(io.LimitReader(file, 32768))
	if err != nil {
		return out
	}
	for line := range strings.SplitSeq(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) != 3 || !slices.Contains([]string{"service_started", "service_stopped", "catalog_refresh_failed"}, fields[2]) {
			continue
		}
		ts, err := time.Parse("2006/01/02 15:04:05", fields[0]+" "+fields[1])
		if err == nil {
			out = append(out, diagnosticLog{ts.Format(time.RFC3339), fields[2]})
		}
	}
	return out[max(0, len(out)-20):]
}
func (s *Server) diagnostics(w http.ResponseWriter, r *http.Request) {
	var p diagnosticInput
	if !input(w, r, &p) {
		return
	}
	if p.Save {
		if !owner(r) {
			problem(w, 403, "owner_required")
			return
		}
		s.qmu.Lock()
		preview, ok := s.previews[p.Preview]
		s.qmu.Unlock()
		if !ok || time.Since(preview.At) > 10*time.Minute {
			problem(w, 404, "preview_expired")
			return
		}
		name := "feedback-" + store.ID()[:20] + ".json"
		if err := store.Atomic(filepath.Join(s.cfg.DataDir, "feedback", name), preview.Payload); err != nil {
			sendError(w, err)
			return
		}
		s.qmu.Lock()
		delete(s.previews, p.Preview)
		s.qmu.Unlock()
		write(w, 201, map[string]string{"file": name})
		return
	}
	if !slices.Contains([]string{"onboarding", "radio", "live", "epg", "settings", "about", "playlist", "wall", "dashboard", "recorder", "social", "insights"}, p.View) ||
		!slices.Contains([]string{"light", "dark"}, p.Theme) || !slices.Contains([]string{"zh-Hans", "zh-Hant"}, p.Locale) ||
		p.Width < 1 || p.Width > 20000 || p.Height < 1 || p.Height > 20000 || len(p.Feedback) > 8000 || len(p.Screenshots) > 3 {
		problem(w, 400, "invalid_diagnostic_fields")
		return
	}
	images := []string{}
	for _, image := range p.Screenshots {
		data, ok := strings.CutPrefix(image, "data:image/jpeg;base64,")
		if !ok || len(data) > 2<<20 {
			problem(w, 400, "invalid_screenshot")
			return
		}
		cfg, err := jpeg.DecodeConfig(base64.NewDecoder(base64.StdEncoding, strings.NewReader(data)))
		if err != nil || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > 1400 || cfg.Height > 1400 {
			problem(w, 400, "invalid_screenshot")
			return
		}
		images = append(images, image)
	}
	_, main := s.Bili.MainBreaker.Snapshot(time.Now())
	_, live := s.Bili.LiveBreaker.Snapshot(time.Now())
	record := diagnosticRecord{Version: buildinfo.Version, Build: buildinfo.BuildTime, View: p.View, Theme: p.Theme, Locale: p.Locale, Width: p.Width, Height: p.Height,
		ActiveChildren: s.ff.Active(), QueueDrops: s.dm.Drops.Load() + s.events.drops.Load(), MainCooldown: int(main.Seconds()), LiveCooldown: int(live.Seconds()),
		Streams: s.streams.Load(), AccountGen: s.Bili.Generation(), Log: s.diagnosticTail()}
	payload := diagnosticPayload{Record: record}
	payload.Attachments.Feedback = redactNote(p.Feedback)
	payload.Attachments.Screenshots = images
	id := ""
	if owner(r) {
		id = store.ID()
		s.qmu.Lock()
		var oldest string
		now := time.Now()
		for key, value := range s.previews {
			if now.Sub(value.At) > 10*time.Minute {
				delete(s.previews, key)
				continue
			}
			if oldest == "" || value.At.Before(s.previews[oldest].At) {
				oldest = key
			}
		}
		if len(s.previews) >= 4 {
			delete(s.previews, oldest)
		}
		s.previews[id] = diagnosticPreview{payload, now}
		s.qmu.Unlock()
	}
	write(w, 200, map[string]any{"preview_id": id, "payload": payload})
}

const releasePage = updater.ReleasePage

type release struct {
	Tag        string `json:"tag_name"`
	Version    string `json:"version"`
	Notes      string `json:"body"`
	Draft      bool   `json:"draft"`
	Prerelease bool   `json:"prerelease"`
}

func versionParts(raw string) ([3]int, bool) {
	var nums [3]int
	core, _, _ := strings.Cut(strings.TrimPrefix(raw, "v"), "-")
	core, _, _ = strings.Cut(core, "+")
	parts := strings.Split(core, ".")
	if len(parts) != 3 {
		return nums, false
	}
	for i, v := range parts {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			return nums, false
		}
		nums[i] = n
	}
	return nums, true
}
func (s *Server) updates(w http.ResponseWriter, r *http.Request) {
	verify, cancelCheck := context.WithTimeout(r.Context(), 5*time.Second)
	_, signed, err := s.updater.Check(verify)
	cancelCheck()
	if err == nil {
		_, assetErr := signed.Asset(runtime.GOOS, runtime.GOARCH)
		available := signed.Newer(buildinfo.Version)
		releases := []release{}
		if available {
			releases = append(releases, release{Version: signed.Version, Notes: strings.Join(signed.Notes, "\n")})
		}
		write(w, 200, map[string]any{"available": available, "releases": releases, "verified_install": available && assetErr == nil && owner(r) && s.cfg.ApplyUpdate != nil,
			"download_url": releasePage})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 6*time.Second)
	defer cancel()
	client := &http.Client{Transport: media.NewTransport(), CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	read := func(address string, v any) bool {
		req, err := http.NewRequestWithContext(ctx, "GET", address, nil)
		if err != nil {
			return false
		}
		req.Header.Set("User-Agent", "EchoCast/"+buildinfo.Version)
		resp, err := client.Do(req)
		if err != nil {
			return false
		}
		defer resp.Body.Close()
		return resp.StatusCode == 200 && json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(v) == nil
	}
	list := []release{}
	if !read("https://api.github.com/repos/Siilent-Sea/EchoCast/releases?per_page=20", &list) || len(list) == 0 {
		var fallback release
		if !read("https://raw.githubusercontent.com/Siilent-Sea/EchoCast/main/version.json", &fallback) {
			problem(w, 502, "update_check_unavailable")
			return
		}
		list = []release{fallback}
	}
	sort.SliceStable(list, func(i, j int) bool {
		version := func(item release) [3]int {
			raw := item.Version
			if raw == "" {
				raw = item.Tag
			}
			n, _ := versionParts(raw)
			return n
		}
		a, b := version(list[i]), version(list[j])
		return slices.Compare(a[:], b[:]) > 0
	})
	current, _ := versionParts(buildinfo.Version)
	newer := []release{}
	for _, item := range list {
		if item.Version == "" {
			item.Version = item.Tag
		}
		n, ok := versionParts(item.Version)
		if ok && !item.Draft && !item.Prerelease && slices.Compare(n[:], current[:]) > 0 {
			item.Notes = strings.TrimSpace(item.Notes)
			if rs := []rune(item.Notes); len(rs) > 4000 {
				item.Notes = string(rs[:4000])
			}
			newer = append(newer, item)
		}
	}
	write(w, 200, map[string]any{"available": len(newer) > 0, "releases": newer, "download_url": releasePage, "issue_url": "https://github.com/Siilent-Sea/EchoCast/issues/new?title=" + url.QueryEscape("EchoCast feedback")})
}
