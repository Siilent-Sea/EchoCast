package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"golang.org/x/sync/errgroup"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"echocast/internal/bili"
	"echocast/internal/media"
	"echocast/internal/providers"
	"echocast/internal/radio"
	"echocast/internal/segments"
	"echocast/internal/store"
	_ "golang.org/x/image/webp"
)

func (s *Server) imageResource(raw string) (media.Resource, bool) {
	u, err := url.Parse(strings.Replace(raw, "http://", "https://", 1))
	if err != nil || media.Validate(u) != nil {
		return media.Resource{}, false
	}
	return media.Resource{URL: u, Purpose: media.Image, Referer: "https://www.bilibili.com/", Generation: s.Bili.Generation()}, true
}
func (s *Server) imageHandle(raw string) string {
	r, ok := s.imageResource(raw)
	if !ok {
		return ""
	}
	handle, _ := s.Broker.Mint(r)
	return handle
}

type swatch struct {
	Hex      string  `json:"hex"`
	Dark     string  `json:"dark"`
	Light    string  `json:"light"`
	Coverage float64 `json:"coverage"`
}

func rgb(hex string) ([3]int, bool) {
	if len(hex) != 7 || hex[0] != '#' {
		return [3]int{}, false
	}
	v, err := strconv.ParseUint(hex[1:], 16, 24)
	return [3]int{int(v >> 16), int(v >> 8 & 255), int(v & 255)}, err == nil
}
func hexColor(c [3]int) string { return fmt.Sprintf("#%02x%02x%02x", c[0], c[1], c[2]) }
func linearRGB(v int) float64 {
	value := float64(v) / 255
	if value <= 0.04045 {
		return value / 12.92
	}
	return math.Pow((value+0.055)/1.055, 2.4)
}
func lum(c [3]int) float64 {
	return .2126*linearRGB(c[0]) + .7152*linearRGB(c[1]) + .0722*linearRGB(c[2])
}
func chromatic(c [3]int) bool { return max(c[0], c[1], c[2])-min(c[0], c[1], c[2]) >= 22 }
func oklab(c [3]int) [3]float64 {
	r, g, b := linearRGB(c[0]), linearRGB(c[1]), linearRGB(c[2])
	l := math.Cbrt(.4122214708*r + .5363325363*g + .0514459929*b)
	m := math.Cbrt(.2119034982*r + .6806995451*g + .1073969566*b)
	s := math.Cbrt(.0883024619*r + .2817188376*g + .6299787005*b)
	return [3]float64{.2104542553*l + .793617785*m - .0040720468*s, 1.9779984951*l - 2.428592205*m + .4505937099*s, .0259040371*l + .7827717662*m - .808675766*s}
}
func accent(hex string) swatch {
	c, ok := rgb(hex)
	if !ok {
		hex = "#35c9ad"
		c, _ = rgb(hex)
	}
	adjust := func(background [3]int, towards int) string {
		back := lum(background)
		for i := 0; i <= 255; i++ {
			next := [3]int{}
			for j, v := range c {
				next[j] = (v*(255-i) + towards*i) / 255
			}
			y := lum(next)
			if (max(y, back)+0.05)/(min(y, back)+0.05) >= 4.5 {
				return hexColor(next)
			}
		}
		return hexColor(c)
	}
	return swatch{Hex: hex, Dark: adjust([3]int{32, 40, 51}, 255), Light: adjust([3]int{234, 229, 218}, 0)}
}
func (s *Server) palette(ctx context.Context, uid, face string) []swatch {
	cache := filepath.Join(s.cfg.DataDir, "cache", "avatars", uid+".json")
	var saved struct {
		Face    string
		Palette []swatch
	}
	if data, err := os.ReadFile(cache); err == nil && json.Unmarshal(data, &saved) == nil && saved.Face == face && len(saved.Palette) > 0 {
		return saved.Palette
	}
	fallback := []swatch{accent("")}
	r, ok := s.imageResource(face)
	if !ok {
		return fallback
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	res, err := s.Broker.Fetch(ctx, r, "GET", "", "")
	if err != nil {
		return fallback
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return fallback
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, 4<<20))
	if err != nil {
		return fallback
	}
	bounds, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || bounds.Width < 1 || bounds.Height < 1 || int64(bounds.Width)*int64(bounds.Height) > 4_000_000 {
		return fallback
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return fallback
	}
	type bin struct {
		count int
		sum   [3]int
	}
	bins := map[int]bin{}
	total := 0
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y += max(1, b.Dy()/100) {
		for x := b.Min.X; x < b.Max.X; x += max(1, b.Dx()/100) {
			rr, gg, bb, aa := img.At(x, y).RGBA()
			if aa < 49152 {
				continue
			}
			c := [3]int{int(rr * 255 / aa), int(gg * 255 / aa), int(bb * 255 / aa)}
			low, high := min(c[0], c[1], c[2]), max(c[0], c[1], c[2])
			if low > 243 || high < 12 {
				continue
			}
			key := c[0]/40*49 + c[1]/40*7 + c[2]/40
			if high-low < 22 {
				key = 350 + (high+low)/128
			}
			v := bins[key]
			v.count++
			total++
			for j := range c {
				v.sum[j] += c[j]
			}
			bins[key] = v
		}
	}
	type bucket struct {
		id int
		bin
	}
	ordered := []bucket{}
	for key, b := range bins {
		ordered = append(ordered, bucket{key, b})
	}
	slices.SortFunc(ordered, func(a, b bucket) int {
		weight := func(b bucket) int {
			if b.id >= 350 {
				return b.count
			}
			return b.count * 2
		}
		if delta := weight(b) - weight(a); delta != 0 {
			return delta
		}
		return a.id - b.id
	})
	out := []swatch{}
	for _, b := range ordered {
		c := b.sum
		for i := range c {
			c[i] /= b.count
		}
		l := oklab(c)
		similar := slices.IndexFunc(out, func(w swatch) bool {
			raw, _ := rgb(w.Hex)
			d := oklab(raw)
			return (l[0]-d[0])*(l[0]-d[0])+(l[1]-d[1])*(l[1]-d[1])+(l[2]-d[2])*(l[2]-d[2]) < .005
		})
		if similar >= 0 {
			out[similar].Coverage += 100 * float64(b.count) / float64(total)
			continue
		}
		if len(out) >= 8 {
			continue
		}
		sw := accent(hexColor(c))
		sw.Coverage = 100 * float64(b.count) / float64(total)
		out = append(out, sw)

	}
	if len(out) == 0 {
		return fallback
	}
	first := slices.IndexFunc(out, func(w swatch) bool { c, _ := rgb(w.Hex); return chromatic(c) })
	if first > 0 {
		top := out[first]
		copy(out[1:first+1], out[:first])
		out[0] = top
	}
	saved.Face, saved.Palette = face, out
	store.Atomic(cache, saved)
	return out
}
func (s *Server) channelJSON(c bili.Channel) bili.Channel { c.Face = s.imageHandle(c.Face); return c }
func (s *Server) listChannels(w http.ResponseWriter, r *http.Request) {
	list := s.settings.Read().Channels
	for i := range list {
		list[i] = s.channelJSON(list[i])
	}
	write(w, 200, list)
}
func (s *Server) probeChannel(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Value     string `json:"value"`
		Reextract bool   `json:"reextract"`
	}
	if !input(w, r, &req) {
		return
	}
	if _, _, err := bili.ParseChannel(req.Value); err != nil {
		problem(w, 400, "invalid_channel")
		return
	}
	channels, note, err := s.Bili.Probe(r.Context(), req.Value)
	if err != nil {
		sendError(w, err)
		return
	}
	type option struct {
		bili.Channel
		Palette []swatch `json:"palette"`
	}
	out := []option{}
	for _, c := range channels {
		if req.Reextract {
			os.Remove(filepath.Join(s.cfg.DataDir, "cache", "avatars", c.UID+".json"))
		}
		palette := s.palette(r.Context(), c.UID, c.Face)
		c.Accent, c.Dark, c.Light = palette[0].Hex, palette[0].Dark, palette[0].Light
		out = append(out, option{s.channelJSON(c), palette})
	}
	write(w, 200, map[string]any{"options": out, "note": note})
}

type channelEdit struct {
	Weibo    *string `json:"weibo_uid"`
	Revision *uint64 `json:"expected_revision"`
	UID      string  `json:"uid"`
	Alias    *string `json:"alias"`
	Accent   *string `json:"accent"`
	Source   *string `json:"source"`
}

func applyChannel(c *bili.Channel, p channelEdit) error {
	if p.Weibo != nil {
		uid := providers.WeiboUID(*p.Weibo)
		if strings.TrimSpace(*p.Weibo) != "" && uid == "" {
			return segments.ErrInput
		}
		c.WeiboUID = uid
	}
	if p.Alias != nil {
		if len(*p.Alias) > 8192 {
			return segments.ErrInput
		}
		c.Alias = strings.TrimSpace(*p.Alias)
		if c.Alias == "" {
			c.Alias = c.Name
		}
	}
	if p.Accent != nil {
		if _, ok := rgb(*p.Accent); !ok {
			return segments.ErrInput
		}
		sw := accent(*p.Accent)
		c.Accent, c.Dark, c.Light = sw.Hex, sw.Dark, sw.Light
	}
	if p.Source != nil {
		if *p.Source != "" && !slices.ContainsFunc(c.Sources, func(item bili.Source) bool { return item.Kind+":"+item.ID == *p.Source }) {
			return segments.ErrInput
		}
		c.Source = *p.Source
	}
	return nil
}
func (s *Server) addChannel(w http.ResponseWriter, r *http.Request) {
	var p channelEdit
	if !input(w, r, &p) {
		return
	}
	if p.Revision == nil || !radio.Positive(p.UID) {
		problem(w, 400, "invalid_channel")
		return
	}
	fresh, _, err := s.Bili.Probe(r.Context(), "https://space.bilibili.com/"+p.UID)
	if err != nil {
		sendError(w, err)
		return
	}
	c := fresh[0]
	sw := s.palette(r.Context(), c.UID, c.Face)[0]
	c.Accent, c.Dark, c.Light = sw.Hex, sw.Dark, sw.Light
	if err = applyChannel(&c, p); err != nil {
		sendError(w, err)
		return
	}
	settings, err := s.addChannels(*p.Revision, []bili.Channel{c})
	if err != nil {
		sendError(w, err)
		return
	}
	s.startRefresh(c, false)
	write(w, 201, map[string]any{"channel": s.channelJSON(c), "revision": settings.Revision})
}
func (s *Server) addChannels(revision uint64, items []bili.Channel) (Settings, error) {
	return s.settings.Edit(func(cfg *Settings) error {
		if cfg.Revision != revision {
			return store.ErrConflict
		}
		for _, c := range items {
			if !slices.ContainsFunc(cfg.Channels, func(old bili.Channel) bool { return old.UID == c.UID }) {
				cfg.Channels = append(cfg.Channels, c)
			}
		}
		cfg.Revision++
		if cfg.DefaultChannel == "" && len(cfg.Channels) > 0 {
			cfg.DefaultChannel = cfg.Channels[0].UID
		}
		return nil
	})
}
func (s *Server) editChannel(w http.ResponseWriter, r *http.Request) {
	var p channelEdit
	if !input(w, r, &p) {
		return
	}
	if p.Revision == nil {
		problem(w, 400, "revision_required")
		return
	}
	uid := r.PathValue("uid")
	var updated bili.Channel
	var discovered []bili.Source
	if r.Method == "PATCH" && p.Source != nil && *p.Source != "" {
		ch, ok := s.channel(uid)
		if !ok {
			problem(w, 404, "channel_not_found")
			return
		}
		if !slices.ContainsFunc(ch.Sources, func(src bili.Source) bool { return src.Kind+":"+src.ID == *p.Source }) {
			var err error
			discovered, err = s.Bili.Sources(r.Context(), uid)
			if err != nil {
				sendError(w, err)
				return
			}
		}
	}
	cfg, err := s.settings.Edit(func(c *Settings) error {
		if c.Revision != *p.Revision {
			return store.ErrConflict
		}
		i := slices.IndexFunc(c.Channels, func(ch bili.Channel) bool { return ch.UID == uid })
		if i < 0 {
			return os.ErrNotExist
		}
		if r.Method == "DELETE" {
			c.Channels = slices.Delete(c.Channels, i, i+1)
			if c.DefaultChannel == uid {
				c.DefaultChannel = ""
				if len(c.Channels) > 0 {
					c.DefaultChannel = c.Channels[0].UID
				}
			}
		} else {
			if discovered != nil {
				c.Channels[i].Sources = discovered
			}
			if err := applyChannel(&c.Channels[i], p); err != nil {
				return err
			}
			updated = c.Channels[i]
		}
		c.Revision++
		return nil
	})
	if err != nil {
		sendError(w, err)
		return
	}
	if updated.UID != "" && p.Source != nil {
		s.startRefresh(updated, false)
	}
	write(w, 200, map[string]any{"revision": cfg.Revision})
}
func (s *Server) followings(w http.ResponseWriter, r *http.Request) {
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	if page < 1 {
		page = 1
	}
	list, total, err := s.Bili.Followings(r.Context(), page)
	if err != nil {
		sendError(w, err)
		return
	}
	for i := range list {
		list[i] = s.channelJSON(list[i])
	}
	write(w, 200, map[string]any{"items": list, "total": total, "page": page, "page_size": 50})
}
func (s *Server) batchImport(w http.ResponseWriter, r *http.Request) {
	var req struct {
		IDs      []string `json:"uids"`
		Revision *uint64  `json:"expected_revision"`
	}
	if !input(w, r, &req) {
		return
	}
	if req.Revision == nil || len(req.IDs) == 0 || len(req.IDs) > 200 {
		problem(w, 400, "invalid_batch")
		return
	}
	a, err := s.Bili.Account(r.Context())
	if err != nil || !a.Login {
		problem(w, 401, "bilibili_login_required")
		return
	}
	seen := map[string]bool{}
	existing := s.settings.Read().Channels
	ids := []string{}
	for _, uid := range req.IDs {
		if !radio.Positive(uid) {
			problem(w, 400, "invalid_channel")
			return
		}
		if !seen[uid] && !slices.ContainsFunc(existing, func(c bili.Channel) bool { return c.UID == uid }) {
			ids = append(ids, uid)
		}
		seen[uid] = true
	}
	out := make([]bili.Channel, len(ids))
	group, ctx := errgroup.WithContext(r.Context())
	group.SetLimit(4)
	for i, uid := range ids {
		group.Go(func() error {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			c, err := s.Bili.Master(ctx, uid)
			if err != nil {
				return err
			}
			if !radio.Positive(c.Room) {
				return segments.ErrInput
			}
			sw := s.palette(ctx, c.UID, c.Face)[0]
			c.Accent, c.Dark, c.Light = sw.Hex, sw.Dark, sw.Light
			out[i] = c
			return nil
		})
	}
	if err := group.Wait(); err != nil {
		sendError(w, err)
		return
	}

	cfg, err := s.addChannels(*req.Revision, out)
	if err != nil {
		sendError(w, err)
		return
	}
	write(w, 201, map[string]any{"revision": cfg.Revision, "added": len(out)})
}

type catalog struct {
	Generation uint64       `json:"account_gen"`
	Source     string       `json:"source"`
	Parts      []radio.Part `json:"parts"`
	Updated    int64        `json:"updated_at"`
}

func (s *Server) catalogPath(uid string) string {
	return filepath.Join(s.cfg.DataDir, "cache", "catalog_"+uid+".json")
}
func (s *Server) catalog(ch bili.Channel) (catalog, bool) {
	data, err := os.ReadFile(s.catalogPath(ch.UID))
	var c catalog
	return c, err == nil && json.Unmarshal(data, &c) == nil && c.Source == ch.Source && c.Generation == s.Bili.Generation()
}

type catalogRefresh struct {
	fresh       bool
	queuedFresh bool
}

func (s *Server) startRefresh(ch bili.Channel, fresh bool) bool {
	s.refreshMu.Lock()
	defer s.refreshMu.Unlock()
	if s.closed.Load() {
		return false
	}
	if active := s.refreshing[ch.UID]; active != nil {
		active.queuedFresh = active.queuedFresh || fresh && !active.fresh
		return false
	}
	s.launchRefreshLocked(ch, fresh)
	return true
}

func (s *Server) launchRefreshLocked(ch bili.Channel, fresh bool) {
	task := &catalogRefresh{fresh: fresh}
	s.refreshing[ch.UID] = task
	s.refreshResult[ch.UID] = "running"
	s.lastRefresh[ch.UID] = time.Now()
	goGeneration := s.Bili.Generation()
	s.tasks.Go(func() {
		status := "superseded"
		defer func() {
			current, ok := s.channel(ch.UID)
			s.refreshMu.Lock()
			if ok && !s.closed.Load() && (task.queuedFresh || current.Source != ch.Source || goGeneration != s.Bili.Generation()) {
				s.launchRefreshLocked(current, fresh || task.queuedFresh)
				s.refreshMu.Unlock()
				return
			}
			delete(s.refreshing, ch.UID)
			s.refreshResult[ch.UID] = status
			s.refreshMu.Unlock()
			s.events.publish("catalog", map[string]string{"uid": ch.UID, "state": status})
		}()
		if s.Bili.Generation() != goGeneration {
			return
		}
		ctx, cancel := context.WithTimeout(s.ctx, 40*time.Minute)
		defer cancel()
		parts, err := s.Bili.Catalog(ctx, ch, s.cfg.DataDir, fresh)
		current, ok := s.channel(ch.UID)
		if !ok || current.Source != ch.Source || goGeneration != s.Bili.Generation() {
			return
		}
		if err == nil {
			err = store.Atomic(s.catalogPath(ch.UID), catalog{Generation: goGeneration, Source: ch.Source, Parts: parts, Updated: time.Now().Unix()})
			if err == nil {
				os.Remove(filepath.Join(s.cfg.DataDir, "cache", "crawl_checkpoints", ch.UID+".json"))
			}
		}
		status = "ready"
		if err != nil {
			status = "failed"
			if s.cfg.Logger != nil {
				s.cfg.Logger.Print("catalog_refresh_failed")
			}
		}
	})
}

func (s *Server) maybeRefresh(ch bili.Channel) {
	if _, left := s.Bili.MainBreaker.Snapshot(time.Now()); left > 0 {
		return
	}
	s.refreshMu.Lock()
	last := s.lastRefresh[ch.UID]
	s.refreshMu.Unlock()
	if time.Since(last) > time.Minute {
		s.startRefresh(ch, false)
	}
}
func (s *Server) channel(uid string) (bili.Channel, bool) {
	for _, c := range s.settings.Read().Channels {
		if c.UID == uid {
			return c, true
		}
	}
	return bili.Channel{}, false
}
func (s *Server) configuredRoom(room string) bool {
	return slices.ContainsFunc(s.settings.Read().Channels, func(c bili.Channel) bool { return c.Room == room })
}
func (s *Server) refresh(w http.ResponseWriter, r *http.Request) {
	c, ok := s.channel(r.PathValue("uid"))
	if !ok {
		problem(w, 404, "channel_not_found")
		return
	}
	if r.Method == http.MethodGet {
		s.refreshMu.Lock()
		state := s.refreshResult[c.UID]
		s.refreshMu.Unlock()
		if state == "" {
			state = "idle"
		}
		write(w, 200, map[string]string{"state": state})
		return
	}
	write(w, 202, map[string]bool{"started": s.startRefresh(c, r.URL.Query().Get("fresh") == "1")})
}

type replayUpload struct {
	Title     string `json:"title"`
	Published int64  `json:"published_at"`
	Link      string `json:"link"`
}

func (s *Server) latestReplay(w http.ResponseWriter, r *http.Request) {
	channel, ok := s.channel(r.PathValue("uid"))
	if !ok {
		problem(w, 404, "channel_not_found")
		return
	}
	var latest *replayUpload
	if catalog, ok := s.catalog(channel); ok {
		for _, part := range catalog.Parts {
			ref := segments.MediaRef{Kind: "bilibili", UID: channel.UID, BVID: part.BVID, CID: part.CID}
			if !ref.Valid() || part.Published <= 0 || (latest != nil && part.Published <= latest.Published) {
				continue
			}
			latest = &replayUpload{part.Title, part.Published, "https://www.bilibili.com/video/" + part.BVID}
		}
	} else {
		s.maybeRefresh(channel)
	}
	write(w, 200, map[string]any{"replay": latest})
}

func (s *Server) findPart(uid, key string) (radio.Part, bool) {
	if c, ok := s.channel(uid); ok {
		if data, ok := s.catalog(c); ok {
			for _, p := range data.Parts {
				if p.ID() == key {
					return p, true
				}
			}
		}
	}
	return radio.Part{}, false
}
func (s *Server) makeRevision(uidList []string) radio.ScheduleRevision {
	generation := s.Bili.Generation()
	cfg := s.settings.Read()
	if len(uidList) == 0 && cfg.DefaultChannel != "" {
		uidList = []string{cfg.DefaultChannel}
	}
	var parts []radio.Part
	for _, ch := range cfg.Channels {
		if !slices.Contains(uidList, ch.UID) {
			continue
		}
		cat, ok := s.catalog(ch)
		if !ok {
			s.maybeRefresh(ch)
			continue
		}
		if time.Since(time.Unix(cat.Updated, 0)) > time.Hour {
			s.maybeRefresh(ch)
		}
		for _, p := range cat.Parts {
			if v := cfg.Categories[p.UID+":"+p.ID()]; v != "" {
				p.Category = v
			}
			parts = append(parts, p)
		}
	}
	rev := radio.Build(parts, cfg.Order, cfg.Seed, cfg.Epoch)
	s.refreshMu.Lock()
	if generation != s.Bili.Generation() {
		s.refreshMu.Unlock()
		return radio.Build(nil, cfg.Order, cfg.Seed, cfg.Epoch)
	}
	if _, exists := s.revisions[rev.ID]; !exists {
		if len(s.revisionOrder) >= 64 {
			delete(s.revisions, s.revisionOrder[0])
			s.revisionOrder = s.revisionOrder[1:]
		}
		s.revisions[rev.ID] = rev
		s.revisionOrder = append(s.revisionOrder, rev.ID)
	}
	s.refreshMu.Unlock()
	return rev
}
func (s *Server) requestedRevision(r *http.Request) (radio.ScheduleRevision, bool) {
	if id := r.URL.Query().Get("revision_id"); id != "" {
		s.refreshMu.Lock()
		defer s.refreshMu.Unlock()
		v, ok := s.revisions[id]
		return v, ok
	}
	raw := r.URL.Query().Get("uids")
	var uids []string
	if raw != "" {
		uids = strings.Split(raw, ",")
	}
	return s.makeRevision(uids), true
}
func (s *Server) schedule(w http.ResponseWriter, r *http.Request) {
	revision, ok := s.requestedRevision(r)
	if !ok {
		problem(w, 404, "revision_unavailable")
		return
	}
	write(w, 200, revision)
}
func (s *Server) songPrograms(w http.ResponseWriter, r *http.Request) {
	revision, ok := s.requestedRevision(r)
	if !ok {
		problem(w, 404, "revision_unavailable")
		return
	}
	result, err := s.annotations.SongStarts(revision.Parts)
	if err != nil {
		sendError(w, err)
		return
	}
	write(w, 200, result)
}
func (s *Server) epg(w http.ResponseWriter, r *http.Request) {
	horizon := r.URL.Query().Get("horizon")
	if horizon == "" {
		horizon = "24h"
	}
	if !slices.Contains([]string{"24h", "72h", "full"}, horizon) {
		problem(w, 400, "invalid_horizon")
		return
	}
	revision, ok := s.requestedRevision(r)
	if !ok {
		problem(w, 404, "revision_unavailable")
		return
	}
	write(w, 200, map[string]any{"revision_id": revision.ID, "total_cycle_sec": revision.Total, "programs": revision.Guide(time.Now(), horizon)})
}
func (s *Server) random(w http.ResponseWriter, r *http.Request) {
	var req struct {
		UIDs     []string `json:"uids"`
		Exclude  string   `json:"exclude"`
		Category string   `json:"category"`
		Query    string   `json:"query"`
	}
	if !input(w, r, &req) {
		return
	}
	rev := s.makeRevision(req.UIDs)
	parts := []radio.Part{}
	for _, p := range rev.Parts {
		if req.Category != "" && p.Category != req.Category {
			continue
		}
		if !strings.Contains(strings.ToLower(p.Title+" "+time.Unix(p.Published, 0).UTC().Format("2006-01-02")), strings.ToLower(req.Query)) {
			continue
		}
		parts = append(parts, p)
	}
	choice, ok := radio.Pick(parts, req.Exclude)
	if !ok {
		problem(w, 404, "empty_catalog")
		return
	}
	write(w, 200, choice)
}
func (s *Server) category(w http.ResponseWriter, r *http.Request) {
	var p struct {
		UID      string  `json:"uid"`
		ID       string  `json:"part_id"`
		Category string  `json:"category"`
		Expected *uint64 `json:"expected_revision"`
	}
	if !input(w, r, &p) {
		return
	}
	if _, ok := s.findPart(p.UID, p.ID); !ok || p.Expected == nil || len(p.Category) > 512 {
		problem(w, 400, "invalid_category")
		return
	}
	updated, err := s.settings.Edit(func(cfg *Settings) error {
		if cfg.Revision != *p.Expected {
			return store.ErrConflict
		}
		if cfg.Categories == nil {
			cfg.Categories = map[string]string{}
		}
		key := p.UID + ":" + p.ID
		if p.Category == "" {
			delete(cfg.Categories, key)
		} else {
			cfg.Categories[key] = p.Category
		}
		cfg.Revision++
		return nil
	})
	if err != nil {
		sendError(w, err)
		return
	}
	write(w, 200, map[string]uint64{"revision": updated.Revision})
}
func quality(r *http.Request, fallback int) int {
	n, _ := strconv.Atoi(r.URL.Query().Get("qn"))
	if n < 1 || n > 20000 {
		return fallback
	}
	return n
}
func (s *Server) radioPlan(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	part, ok := s.findPart(q.Get("uid"), q.Get("part_id"))
	if id := q.Get("revision_id"); !ok && id != "" {
		rev, found := s.requestedRevision(r)
		if found {
			for _, p := range rev.Parts {
				if p.UID == q.Get("uid") && p.ID() == q.Get("part_id") {
					part, ok = p, true
					break
				}
			}
		}
	}
	if !ok {
		problem(w, 404, "program_unavailable")
		return
	}
	if !(segments.MediaRef{Kind: "bilibili", UID: part.UID, BVID: part.BVID, CID: part.CID}).Valid() {
		problem(w, 400, "invalid_media_ref")
		return
	}
	ctx := r.Context()
	if r.URL.Query().Get("fresh") == "1" {
		ctx = bili.FreshPlayback(ctx)
	}
	plan, err := s.Bili.VOD(ctx, s.ctx, s.Broker, part, quality(r, 80), q.Get("mse") != "0")
	if err != nil {
		sendError(w, err)
		return
	}
	write(w, 200, plan)
}
