package server

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image/jpeg"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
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

var diagnosticSecrets = regexp.MustCompile(`(?i)(sessdata|bili_jct|buvid[34]|b_nut|control_token|qrcode_key|refresh(?:_|%5f)(?:token|csrf)|x-echocast-csrf|x-echocast-control-token|authorization|subp?|x-xsrf-token|cookies?|set-cookie)(?:\\?["']|%2[27])?\s*(?:[:=]|%3[ad])\s*[^\r\n]+`)
var diagnosticURL = regexp.MustCompile(`(?i)(https?://[^\s<>?#"']+)[?#][^\s<>"']+`)
var diagnosticHome = regexp.MustCompile(`(?i)(/users/|/home/|[a-z]:\\users\\)[^\r\n"']+`)

func redactNote(note string, secrets ...string) string {
	note = diagnosticSecrets.ReplaceAllString(note, "[redacted credential]")
	for _, secret := range secrets {
		if secret == "" {
			continue
		}
		note = strings.ReplaceAll(note, url.QueryEscape(secret), "[redacted]")
		note = strings.ReplaceAll(note, secret, "[redacted]")
	}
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
		if len(fields) != 3 || !slices.Contains([]string{"service_started", "service_stopped", "catalog_refresh_failed", "bilibili_keepalive_confirm_failed"}, fields[2]) {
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
	cred := s.Bili.Cred.Read()
	payload.Attachments.Feedback = redactNote(p.Feedback, cred.RefreshToken, cred.Session, cred.CSRF, s.cfg.DataDir)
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

const releaseHistoryURL = "https://api.github.com/repos/Siilent-Sea/EchoCast/releases"

func readRelease(ctx context.Context, client *http.Client, address string, value any) bool {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return false
	}
	req.Header.Set("User-Agent", "EchoCast/"+buildinfo.Version)
	req.Header.Set("Accept", "application/vnd.github+json")
	response, err := client.Do(req)
	if err != nil {
		return false
	}
	defer response.Body.Close()
	return response.StatusCode == http.StatusOK && json.NewDecoder(io.LimitReader(response.Body, 8<<20)).Decode(value) == nil
}

func readReleaseHistory(ctx context.Context, client *http.Client, current string) []release {
	const pageSize = 100
	history := []release{}
	baseline, baselineOK := updater.Version(current)
	for page := 1; page <= 5; page++ {
		var batch []release
		address := fmt.Sprintf("%s?per_page=%d&page=%d", releaseHistoryURL, pageSize, page)
		if !readRelease(ctx, client, address, &batch) {
			break
		}
		history = append(history, batch...)
		if len(batch) < pageSize || (baselineOK && slices.ContainsFunc(batch, func(item release) bool {
			v, valid := updater.Version(item.Tag)
			return valid && !item.Draft && !item.Prerelease && slices.Compare(v[:], baseline[:]) <= 0
		})) {
			break
		}
	}
	return history
}

// releaseNotes sorts stable versions, using the signed notes for the install
// target and limiting unsigned history to strictly older, skipped versions.
func releaseNotes(current string, history []release, signed *updater.Manifest) []release {
	baseline, _ := updater.Version(current)
	type entry struct {
		version [3]int
		notes   release
	}
	entries := []entry{}
	seen := map[[3]int]bool{}
	var latest [3]int
	if signed != nil {
		if !signed.Newer(current) {
			return []release{}
		}
		latest, _ = updater.Version(signed.Version)
		entries = append(entries, entry{latest, release{Version: signed.Version, Notes: strings.Join(signed.Notes, "\n")}})
		seen[latest] = true
	}
	for _, item := range history {
		if item.Version == "" {
			item.Version = item.Tag
		}
		v, valid := updater.Version(item.Version)
		if !valid || item.Draft || item.Prerelease || seen[v] || slices.Compare(v[:], baseline[:]) <= 0 ||
			(signed != nil && slices.Compare(v[:], latest[:]) >= 0) {
			continue
		}
		seen[v] = true
		entries = append(entries, entry{v, item})
	}
	slices.SortStableFunc(entries, func(a, b entry) int { return slices.Compare(b.version[:], a.version[:]) })
	output := make([]release, 0, len(entries))
	for _, e := range entries {
		item := e.notes
		item.Notes = strings.TrimSpace(item.Notes)
		if text := []rune(item.Notes); len(text) > 4000 {
			item.Notes = string(text[:4000])
		}
		output = append(output, item)
	}
	return output
}

func (s *Server) updates(w http.ResponseWriter, r *http.Request) {
	_, signed, source, err := s.updater.Check(r.Context(), updater.Transfer{
		Mirror: s.settings.Read().UpdateMirror, Current: buildinfo.Version,
	})

	budget := 6 * time.Second
	if err == nil {
		budget = 1500 * time.Millisecond
	}
	ctx, cancel := context.WithTimeout(r.Context(), budget)
	defer cancel()
	client := &http.Client{Transport: media.NewTransport(), CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	defer client.CloseIdleConnections()
	if err == nil {
		if !owner(r) {
			source = ""
		}
		_, assetErr := signed.Asset(runtime.GOOS, runtime.GOARCH)
		available := signed.Newer(buildinfo.Version)
		releases := []release{}
		if available {
			releases = releaseNotes(buildinfo.Version, readReleaseHistory(ctx, client, buildinfo.Version), &signed)
		}
		write(w, 200, map[string]any{"available": available, "releases": releases, "verified_install": available && assetErr == nil && owner(r) && s.cfg.ApplyUpdate != nil,
			"download_url": releasePage, "source": source})
		return
	}

	history := readReleaseHistory(ctx, client, buildinfo.Version)
	if len(history) == 0 {
		var fallback release
		if !readRelease(ctx, client, updater.RawIndexURL, &fallback) {
			problem(w, 502, "update_check_unavailable")
			return
		}
		history = []release{fallback}
	}
	newer := releaseNotes(buildinfo.Version, history, nil)
	write(w, 200, map[string]any{"available": len(newer) > 0, "releases": newer, "download_url": releasePage, "issue_url": "https://github.com/Siilent-Sea/EchoCast/issues/new?title=" + url.QueryEscape("EchoCast feedback")})
}
