package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"echocast/internal/bili"
	"echocast/internal/media"
	"echocast/internal/providers"
	"echocast/internal/radio"
	"echocast/internal/store"
	"golang.org/x/sync/errgroup"
)

func (s *Server) socialRoutes(m *http.ServeMux) {
	m.HandleFunc("GET "+api+"/dynamics/{uid}", s.dynamics)
	m.HandleFunc("GET "+api+"/dynamics/{uid}/weibo", s.weiboFeed)
	m.HandleFunc("POST "+api+"/auth/weibo/credentials", s.weiboAuth)
	m.HandleFunc("GET "+api+"/analytics/viewer/archive", s.viewerArchive)
	m.HandleFunc("GET "+api+"/analytics/streamer/{uid}/calendar", s.broadcastCalendar)
	m.HandleFunc("GET "+api+"/analytics/streamer/{uid}/followers", s.followers)
}
func safeBiliLink(raw string) string {
	if strings.HasPrefix(raw, "//") {
		raw = "https:" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil {
		return ""
	}
	host := strings.ToLower(u.Hostname())
	if host != "bilibili.com" && !strings.HasSuffix(host, ".bilibili.com") {
		return ""
	}
	u.RawQuery = ""
	u.Fragment = ""
	return u.String()
}
type flexInt64 int64

func (n *flexInt64) UnmarshalJSON(b []byte) error {
	s := strings.TrimSpace(string(b))
	if s == "" || s == "null" || s == `""` {
		*n = 0
		return nil
	}
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		s = s[1 : len(s)-1]
	}
	v, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return nil
	}
	*n = flexInt64(v)
	return nil
}

const dynamicFeatures = "itemOpusStyle,listOnlyfans,opusBigCover,onlyfansVote,forwardListHidden,decorationCard,commentsNewVersion,onlyfansAssetsV2,ugcDelete,onlyfansQaCard"

func (s *Server) dynamics(w http.ResponseWriter, r *http.Request) {
	uid := r.PathValue("uid")
	if _, ok := s.channel(uid); !ok {
		problem(w, 404, "channel_not_found")
		return
	}
	offset := r.URL.Query().Get("offset")
	if len(offset) > 128 {
		problem(w, 400, "invalid_offset")
		return
	}
	var page struct {
		More   bool `json:"has_more"`
		Offset string
		Items  []struct {
			ID      string `json:"id_str"`
			Modules struct {
				Author struct {
					TS flexInt64 `json:"pub_ts"`
				} `json:"module_author"`
				Dynamic struct {
					Desc  struct{ Text string }
					Major struct {
						Draw    struct{ Items []struct{ Src string } }
						Archive struct {
							Title string
							Cover string
							Link  string `json:"jump_url"`
						}
						Opus struct {
							Title   string
							Link    string `json:"jump_url"`
							Summary struct{ Text string }
							Pics    []struct{ URL string }
						}
					}
					Additional struct {
						Type    string
						Reserve struct {
							Title string
							Desc1 struct{ Text string }
							Desc2 struct{ Text string }
							Link  string `json:"jump_url"`
						}
					}
				} `json:"module_dynamic"`
			}
		}
	}
	q := url.Values{
		"host_mid":        {uid},
		"timezone_offset": {"-480"},
		"platform":        {"web"},
		"web_location":    {"333.1387"},
		"features":        {dynamicFeatures},
	}
	if offset != "" {
		q.Set("offset", offset)
	}
	if err := s.Bili.Get(r.Context(), bili.Main, "/x/polymer/web-dynamic/v1/feed/space", q, true, &page); err != nil {
		sendError(w, err)
		return
	}
	out := []providers.Post{}
	for _, item := range page.Items {
		d := item.Modules.Dynamic
		at := ""
		if item.Modules.Author.TS > 0 {
			at = time.Unix(int64(item.Modules.Author.TS), 0).UTC().Format(time.RFC3339)
		}
		p := providers.Post{ID: item.ID, Text: d.Desc.Text, At: at, Images: []string{}}
		if p.Text == "" {
			p.Text = d.Major.Opus.Summary.Text
		}
		if p.Text == "" {
			p.Text = d.Major.Archive.Title
		}
		if p.Text == "" {
			p.Text = d.Major.Opus.Title
		}
		p.Link = safeBiliLink(d.Major.Archive.Link)
		if p.Link == "" {
			p.Link = safeBiliLink(d.Major.Opus.Link)
		}
		if p.Link == "" && radio.Positive(p.ID) {
			p.Link = "https://t.bilibili.com/" + p.ID
		}
		add := func(image string) {
			if h := s.imageHandle(image); h != "" {
				p.Images = append(p.Images, h)
			}
		}
		for _, image := range d.Major.Draw.Items {
			add(image.Src)
		}
		for _, image := range d.Major.Opus.Pics {
			add(image.URL)
		}
		add(d.Major.Archive.Cover)
		if d.Additional.Type == "ADDITIONAL_TYPE_RESERVE" {
			reserve := d.Additional.Reserve
			p.Reserve = strings.TrimSpace(reserve.Title + " " + reserve.Desc1.Text + " " + reserve.Desc2.Text)
			if p.Link == "" {
				p.Link = safeBiliLink(reserve.Link)
			}
		}
		if p.Text != "" || len(p.Images) > 0 || p.Reserve != "" {
			out = append(out, p)
		}
	}
	write(w, 200, map[string]any{"posts": out, "more": page.More, "offset": page.Offset})
}
func (s *Server) weiboAuth(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Host   string `json:"host"`
		Cookie string `json:"cookie"`
		UID    string `json:"uid"`
	}
	if !input(w, r, &req) {
		return
	}
	uid := providers.WeiboUID(req.UID)
	value, err := providers.WeiboCookies(req.Cookie)
	if err != nil || !providers.WeiboHost(req.Host) || value != "" && uid == "" {
		problem(w, 400, "invalid_weibo_binding")
		return
	}
	state := "visitor"
	if value != "" {
		result, err := s.weibo.Fetch(r.Context(), uid, req.Host, value)
		if err != nil || result.State != "logged" {
			problem(w, 422, "weibo_login_unverified")
			return
		}
		state = result.State
	}
	_, err = s.Bili.Cred.Edit(func(c *store.Credentials) error {
		if c.Weibo == nil {
			c.Weibo = map[string]string{}
		}
		if value == "" {
			delete(c.Weibo, req.Host)
		} else {
			c.Weibo[req.Host] = value
		}
		c.AccountGen++
		return nil
	})
	if err != nil {
		sendError(w, err)
		return
	}
	s.accountChanged()
	write(w, 200, map[string]string{"state": state})
}
func (s *Server) weiboFeed(w http.ResponseWriter, r *http.Request) {
	ch, ok := s.channel(r.PathValue("uid"))
	if !ok || ch.WeiboUID == "" {
		problem(w, 404, "weibo_unbound")
		return
	}
	host := r.URL.Query().Get("host")
	if host == "" {
		host = "weibo.com"
	}
	if !providers.WeiboHost(host) {
		problem(w, 400, "invalid_weibo_binding")
		return
	}
	auth := s.Bili.Cred.Read()
	cookie := ""
	if owner(r) {
		cookie = auth.Weibo[host]
	}
	page, err := s.weibo.Fetch(r.Context(), ch.WeiboUID, host, cookie)
	if err != nil {
		problem(w, 502, "weibo_unavailable")
		return
	}
	gen := auth.AccountGen
	if s.Bili.Generation() != gen {
		sendError(w, store.ErrConflict)
		return
	}
	for i, p := range page.Posts {
		out := []string{}
		for _, raw := range p.Images {
			if strings.HasPrefix(raw, "//") {
				raw = "https:" + raw
			}
			raw = strings.Replace(raw, "http://", "https://", 1)
			u, err := url.Parse(raw)
			if err != nil {
				continue
			}
			if handle, err := s.Broker.Mint(media.Resource{URL: u, Purpose: media.WeiboImage, Generation: gen}); err == nil {
				out = append(out, handle)
			}
		}
		page.Posts[i].Images = out
	}
	write(w, 200, page)
}
func (s *Server) viewerArchive(w http.ResponseWriter, r *http.Request) {
	account, err := s.Bili.Account(r.Context())
	if err != nil || !account.Login {
		problem(w, 401, "bilibili_login_required")
		return
	}
	gen := s.Bili.Generation()
	streamer := r.URL.Query().Get("streamer")
	if streamer != "" {
		if _, ok := s.channel(streamer); !ok {
			problem(w, 404, "channel_not_found")
			return
		}
	}
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	result, err := s.archive.Viewer(r.Context(), string(account.UID), streamer, max(1, min(10000, page)))
	if err != nil {
		problem(w, 502, "archive_unavailable")
		return
	}
	if s.Bili.Generation() != gen {
		sendError(w, store.ErrConflict)
		return
	}
	hydrate, stop := context.WithTimeout(r.Context(), 4*time.Second)
	avatars := s.archiveAvatars(hydrate, result.Entries)
	stop()
	for i := range result.Entries {
		result.Entries[i].Viewer = ""
		result.Entries[i].Avatar = s.imageHandle(avatars[result.Entries[i].Streamer])
	}
	if s.Bili.Generation() != gen {
		sendError(w, store.ErrConflict)
		return
	}
	write(w, 200, result)
}
func (s *Server) archiveAvatars(ctx context.Context, rows []providers.Entry) map[string]string {
	seen := map[string]bool{}
	result := map[string]string{}
	type avatar struct {
		Face string `json:"face"`
	}
	group, ctx := errgroup.WithContext(ctx)
	group.SetLimit(4)
	for _, row := range rows {
		id := row.Streamer
		if !radio.Positive(id) || seen[id] || ctx.Err() != nil {
			continue
		}
		seen[id] = true
		if len(seen) > 30 {
			break
		}
		file := filepath.Join(s.cfg.DataDir, "cache", "avatars", "archive_"+id+".json")
		var cached avatar
		if data, err := os.ReadFile(file); err == nil && json.Unmarshal(data, &cached) == nil && cached.Face != "" {
			s.avatarMu.Lock()
			result[id] = cached.Face
			s.avatarMu.Unlock()
			continue
		}
		group.Go(func() error {
			if ctx.Err() != nil {
				return nil
			}
			if creator, err := s.Bili.Master(ctx, id); err == nil && creator.Face != "" {
				s.avatarMu.Lock()
				result[id] = creator.Face
				s.avatarMu.Unlock()
				store.Atomic(file, avatar{creator.Face})
			}
			return nil
		})
	}
	group.Wait()
	return result
}

type followerSample struct {
	Date      string `json:"date"`
	Followers int64  `json:"followers"`
}
type followerFile struct {
	Schema  int              `json:"schema_version"`
	Entries []followerSample `json:"entries"`
}

func (s *Server) sampleFollowers(ctx context.Context, uid string) followerFile {
	history := followerFile{1, []followerSample{}}
	if !radio.Positive(uid) {
		return history
	}
	file := filepath.Join(s.cfg.DataDir, "store", "follower_history", uid+".json")
	now, _ := providers.ParseStart(time.Now().UTC().Format(time.RFC3339))
	day := now.Format("2006-01-02")
	read := func() {
		if data, err := os.ReadFile(file); err == nil {
			json.Unmarshal(data, &history)
		}
	}
	read()
	if history.Schema != 1 || len(history.Entries) > 0 && history.Entries[len(history.Entries)-1].Date == day {
		return history
	}
	var stats struct{ Follower int64 }
	if err := s.Bili.Get(ctx, bili.Main, "/x/relation/stat", url.Values{"vmid": {uid}}, false, &stats); err != nil {
		return history
	}
	s.followerMu.Lock()
	defer s.followerMu.Unlock()
	read()
	if history.Schema != 1 || len(history.Entries) > 0 && history.Entries[len(history.Entries)-1].Date == day {
		return history
	}
	history.Entries = append(history.Entries, followerSample{day, stats.Follower})
	store.Atomic(file, history)
	return history
}
func (s *Server) sampleDaily() {
	tick := time.NewTicker(4 * time.Hour)
	defer tick.Stop()
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-tick.C:
		}
		for _, ch := range s.settings.Read().Channels {
			if s.ctx.Err() != nil {
				return
			}
			ctx, stop := context.WithTimeout(s.ctx, 8*time.Second)
			s.sampleFollowers(ctx, ch.UID)
			stop()
		}
	}
}
func (s *Server) broadcastCalendar(w http.ResponseWriter, r *http.Request) {
	uid := r.PathValue("uid")
	if _, ok := s.channel(uid); !ok {
		problem(w, 404, "channel_not_found")
		return
	}
	rows, err := s.archive.Calendar(r.Context(), uid)
	if err != nil {
		problem(w, 502, "archive_unavailable")
		return
	}
	write(w, 200, rows)
}
func (s *Server) followers(w http.ResponseWriter, r *http.Request) {
	uid := r.PathValue("uid")
	if _, ok := s.channel(uid); !ok {
		problem(w, 404, "channel_not_found")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 7*time.Second)
	defer cancel()
	write(w, 200, s.sampleFollowers(ctx, uid))
}
