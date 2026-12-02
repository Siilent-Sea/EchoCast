package bili

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"echocast/internal/media"
	"echocast/internal/radio"
	"echocast/internal/store"
)

type Plan struct {
	ID         string `json:"plan_id"`
	Generation uint64 `json:"generation"`
	Container  string `json:"container"`
	Transport  string `json:"transport"`
	Video      string `json:"video_codec"`
	Audio      string `json:"audio_codec"`
	Init       string `json:"init_range"`
	Index      string `json:"index_range"`
	Seek       string `json:"seek_model"`
	Handle     string `json:"media_handle"`
	Fallbacks  []Plan `json:"fallbacks"`
	Degraded   bool   `json:"degraded"`
	Quality    int    `json:"quality"`
}
type track struct {
	Backup    []string `json:"backupUrl"`
	BackupAlt []string `json:"backup_url"`
	ID        int      `json:"id"`
	URL       string   `json:"baseUrl"`
	Alt       string   `json:"base_url"`
	Codec     string   `json:"codecs"`
	CodecID   int      `json:"codecid"`
	Bandwidth int      `json:"bandwidth"`
	Width     int      `json:"width"`
	Height    int      `json:"height"`
	Segment   struct {
		Init  string `json:"Initialization"`
		Index string `json:"indexRange"`
	} `json:"SegmentBase"`
}

func (t track) address() string {
	if t.URL != "" {
		return t.URL
	}
	return t.Alt
}

type playData struct {
	Quality int `json:"quality"`
	Dash    struct {
		Duration int64   `json:"duration"`
		Video    []track `json:"video"`
		Audio    []track `json:"audio"`
	} `json:"dash"`
	DURL []struct {
		URL    string   `json:"url"`
		Backup []string `json:"backup_url"`
	} `json:"durl"`
}

func expiry(raw string) time.Time {
	u, err := url.Parse(raw)
	if err == nil {
		for _, k := range []string{"deadline", "expires", "expire", "wsTime"} {
			val := u.Query().Get(k)
			base := 10
			if k == "wsTime" {
				base = 16
			}
			if n, err := strconv.ParseInt(val, base, 64); err == nil && n > 0 {
				return time.Unix(n, 0)
			}
		}
	}
	return time.Now().Add(30 * time.Minute)
}
func degradedTTL(until, now time.Time, left time.Duration) time.Duration {
	return max(0, min(until.Sub(now), max(15*time.Second, left)))
}

type refreshRequestKey struct{}

func FreshPlayback(ctx context.Context) context.Context {
	return context.WithValue(ctx, refreshRequestKey{}, true)
}
func (c *Client) rawPlay(ctx context.Context, base, endpoint string, query url.Values, a store.Credentials) (json.RawMessage, bool, error) {
	breaker := &c.MainBreaker
	if base == Live {
		breaker = &c.LiveBreaker
	}
	_, left := breaker.Snapshot(c.now())
	prefix := fmt.Sprintf("play:%d:%s:%s:%s:", a.AccountGen, base, endpoint, query.Encode())
	load := func(anon bool) (json.RawMessage, error) {
		key := prefix + strconv.FormatBool(anon)
		if fresh, _ := ctx.Value(refreshRequestKey{}).(bool); fresh {
			c.mu.Lock()
			delete(c.cache, key)
			c.mu.Unlock()
		}
		return c.cached(ctx, key, func() (json.RawMessage, time.Duration, error) {
			data, err := c.request(ctx, base, endpoint, query, nil, false, anon, true, a)
			ttl := 10 * time.Second
			if anon {
				_, left := breaker.Snapshot(c.now())
				until := c.now().Add(30 * time.Minute)
				for _, raw := range urlInJSON.FindAll(data, -1) {
					var address string
					if json.Unmarshal(raw, &address) == nil {
						until = minTime(until, expiry(address))
					}
				}
				ttl = degradedTTL(until, c.now(), left)
			}
			return data, ttl, err
		})
	}
	if left == 0 {
		data, err := load(false)
		if err == nil {
			return data, false, nil
		}
		if !errors.Is(err, ErrCooldown) {
			return nil, false, err
		}
	}
	data, err := load(true)
	return data, true, err
}

var urlInJSON = regexp.MustCompile(`"https?[^"]+"`)

func minTime(a, b time.Time) time.Time {
	if b.Before(a) {
		return b
	}
	return a
}
func (c *Client) vod(ctx context.Context, ref radio.Part, qn int, mse bool) (playData, store.Credentials, bool, error) {
	a, err := c.Identity(ctx)
	if err != nil {
		return playData{}, a, false, err
	}
	flag := "1"
	if mse {
		flag = "16"
	}
	q := url.Values{"bvid": {ref.BVID}, "cid": {ref.CID}, "qn": {strconv.Itoa(qn)}, "fnval": {flag}, "fnver": {"0"}, "fourk": {"1"}}
	raw, degraded, err := c.rawPlay(ctx, Main, "/x/player/playurl", q, a)
	var data playData
	if err == nil {
		err = json.Unmarshal(raw, &data)
	}
	return data, a, degraded, err
}
func resource(raw string, p media.Purpose, referer, mime string, gen uint64) (media.Resource, error) {
	if strings.HasPrefix(raw, "//") {
		raw = "https:" + raw
	}
	if strings.HasPrefix(raw, "http://") {
		raw = "https://" + strings.TrimPrefix(raw, "http://")
	}
	u, err := url.Parse(raw)
	if err != nil || media.Validate(u) != nil {
		return media.Resource{}, media.ErrPolicy
	}
	return media.Resource{URL: u, Purpose: p, Referer: referer, MIME: mime, Generation: gen, Expires: expiry(raw)}, nil
}
func mirrorResource(primary string, alternates []string, p media.Purpose, referer, mime string, gen uint64) (media.Resource, error) {
	var output media.Resource
	for _, address := range append([]string{primary}, alternates...) {
		r, err := resource(address, p, referer, mime, gen)
		if err != nil || !r.Expires.After(time.Now()) {
			continue
		}
		if output.URL == nil {
			output = r
			continue
		}
		if len(output.Mirrors) >= 4 {
			break
		}
		if r.URL.String() != output.URL.String() {
			output.Mirrors = append(output.Mirrors, r.URL)
		}
	}
	if output.URL == nil {
		return media.Resource{}, media.ErrPolicy
	}
	return output, nil
}

func NewPlan(g uint64, container, transport, video, audio, seek, handle string, qn int, degraded bool) Plan {
	return Plan{ID: store.ID(), Generation: g, Container: container, Transport: transport, Video: video, Audio: audio, Seek: seek, Handle: handle, Quality: qn, Degraded: degraded, Fallbacks: []Plan{}}
}
func compatibleAudio(items []track) []track {
	out := []track{}
	for _, t := range items {
		if strings.HasPrefix(t.Codec, "mp4a.") && t.address() != "" {
			out = append(out, t)
		}
	}
	slices.SortFunc(out, func(a, b track) int { return b.Bandwidth - a.Bandwidth })
	return out
}
func (c *Client) Audio(ctx context.Context, b *media.Broker, part radio.Part) (string, error) {
	data, a, _, err := c.vod(ctx, part, 80, true)
	if err != nil {
		return "", err
	}
	audio := compatibleAudio(data.Dash.Audio)
	if len(audio) == 0 {
		return "", errors.New("compatible DASH audio unavailable")
	}
	r, err := mirrorResource(audio[0].address(), append(slices.Clone(audio[0].Backup), audio[0].BackupAlt...), media.Media, "https://www.bilibili.com/", "audio/mp4", a.AccountGen)
	if err != nil {
		return "", err
	}
	return b.Mint(r)
}
func escaped(s string) string {
	var buf strings.Builder
	xml.EscapeText(&buf, []byte(s))
	return buf.String()
}

var dashRange = regexp.MustCompile(`^[0-9]+-[0-9]+$`)

func (c *Client) VOD(ctx, app context.Context, b *media.Broker, part radio.Part, qn int, mse bool) (Plan, error) {
	data, a, degraded, err := c.vod(ctx, part, qn, mse)
	if err != nil {
		return Plan{}, err
	}
	if !mse {
		if len(data.DURL) != 1 {
			return Plan{}, errors.New("single-file progressive playback unavailable")
		}
		r, err := mirrorResource(data.DURL[0].URL, data.DURL[0].Backup, media.Media, "https://www.bilibili.com/", "video/mp4", a.AccountGen)
		if err != nil {
			return Plan{}, err
		}
		handle, err := b.Mint(r)
		return NewPlan(a.AccountGen, "mp4", "http", "avc", "aac", "range", handle, data.Quality, degraded), err
	}
	videos := []track{}
	for _, t := range data.Dash.Video {
		if t.ID <= qn && (t.CodecID == 7 || strings.HasPrefix(t.Codec, "avc")) && t.address() != "" {
			videos = append(videos, t)
		}
	}
	slices.SortFunc(videos, func(a, b track) int { return a.Bandwidth - b.Bandwidth })
	audios := compatibleAudio(data.Dash.Audio)
	if len(videos) == 0 || len(audios) == 0 {
		return Plan{}, errors.New("compatible AVC/AAC DASH tracks unavailable")
	}
	var body strings.Builder
	fmt.Fprintf(&body, `<?xml version="1.0"?><MPD xmlns="urn:mpeg:dash:schema:mpd:2011" type="static" minBufferTime="PT2S" mediaPresentationDuration="PT%dS" profiles="urn:mpeg:dash:profile:isoff-on-demand:2011"><Period>`, max(data.Dash.Duration, part.Duration))
	expires := time.Now().Add(90 * time.Minute)
	rep := func(t track, id, mime string, warm bool) error {
		if !dashRange.MatchString(t.Segment.Init) || !dashRange.MatchString(t.Segment.Index) {
			return errors.New("invalid DASH index")
		}
		r, err := mirrorResource(t.address(), append(slices.Clone(t.Backup), t.BackupAlt...), media.Media, "https://www.bilibili.com/", mime, a.AccountGen)
		if err != nil {
			return err
		}
		handle, err := b.Mint(r)
		if err != nil {
			return err
		}
		expires = minTime(expires, r.Expires)
		fmt.Fprintf(&body, `<Representation id="%s" bandwidth="%d" codecs="%s"`, id, t.Bandwidth, escaped(t.Codec))
		if t.Width > 0 && t.Height > 0 {
			fmt.Fprintf(&body, ` width="%d" height="%d"`, t.Width, t.Height)
		}
		fmt.Fprintf(&body, `><BaseURL>%s</BaseURL><SegmentBase indexRange="%s"><Initialization range="%s"/></SegmentBase></Representation>`, handle, t.Segment.Index, t.Segment.Init)
		if warm {
			go b.Warm(app, r)
		}
		return nil
	}
	body.WriteString(`<AdaptationSet mimeType="video/mp4" contentType="video" segmentAlignment="true">`)
	for i, t := range videos {
		if err := rep(t, fmt.Sprintf("v%d", i), "video/mp4", i == 0); err != nil {
			return Plan{}, err
		}
	}
	body.WriteString(`</AdaptationSet><AdaptationSet mimeType="audio/mp4" contentType="audio" segmentAlignment="true">`)
	if err := rep(audios[0], "audio", "audio/mp4", true); err != nil {
		return Plan{}, err
	}
	body.WriteString("</AdaptationSet></Period></MPD>")
	handle, err := b.Mint(media.Resource{Purpose: media.MPD, Generation: a.AccountGen, Manifest: body.String(), Expires: expires})
	t := videos[len(videos)-1]
	plan := NewPlan(a.AccountGen, "mp4", "dash", t.Codec, audios[0].Codec, "dash-index", handle, t.ID, degraded)
	plan.Init, plan.Index = t.Segment.Init, t.Segment.Index
	return plan, err
}
func (c *Client) LivePlan(ctx context.Context, b *media.Broker, room string, qn int, native bool) (Plan, error) {
	a, err := c.Identity(ctx)
	if err != nil {
		return Plan{}, err
	}
	q := url.Values{"room_id": {room}, "qn": {strconv.Itoa(qn)}, "protocol": {"0,1"}, "format": {"0,1,2"}, "codec": {"0"}, "platform": {"web"}, "ptype": {"8"}}
	raw, degraded, err := c.rawPlay(ctx, Live, "/xlive/web-room/v2/index/getRoomPlayInfo", q, a)
	if err != nil {
		return Plan{}, err
	}
	var data struct {
		Info struct {
			Play struct {
				Streams []struct {
					Protocol string `json:"protocol_name"`
					Formats  []struct {
						Name   string `json:"format_name"`
						Codecs []struct {
							Name    string `json:"codec_name"`
							Audio   string `json:"audio_codec"`
							Quality int    `json:"current_qn"`
							Base    string `json:"base_url"`
							URLInfo []struct {
								Host  string `json:"host"`
								Extra string `json:"extra"`
							} `json:"url_info"`
						} `json:"codec"`
					} `json:"format"`
				} `json:"stream"`
			} `json:"playurl"`
		} `json:"playurl_info"`
	}
	if err := json.Unmarshal(raw, &data); err != nil {
		return Plan{}, err
	}
	var flv, hls []Plan
	for _, stream := range data.Info.Play.Streams {
		p, mime, transport := media.FLV, "video/x-flv", "ws-flv"
		if stream.Protocol == "http_hls" {
			p, mime, transport = media.HLS, "application/vnd.apple.mpegurl", "hls"
		} else if stream.Protocol != "http_stream" {
			continue
		}
		for _, format := range stream.Formats {
			if p == media.FLV && format.Name != "flv" {
				continue
			}
			for _, codec := range format.Codecs {
				if codec.Name != "avc" || (codec.Audio != "" && codec.Audio != "aac" && !strings.HasPrefix(codec.Audio, "mp4a.")) {
					continue
				}
				for _, item := range codec.URLInfo {
					r, err := resource(item.Host+codec.Base+item.Extra, p, "https://live.bilibili.com/"+room, mime, a.AccountGen)
					if err != nil {
						continue
					}
					handle, err := b.Mint(r)
					if err != nil {
						continue
					}
					plan := NewPlan(a.AccountGen, format.Name, transport, codec.Name, "aac", "live", handle, codec.Quality, degraded)
					if p == media.FLV {
						flv = append(flv, plan)
					} else {
						hls = append(hls, plan)
					}
				}
			}
		}
	}
	first, second := flv, hls
	if native {
		first, second = hls, flv
	}
	plans := []Plan{}
	// Try the alternate transport before walking every CDN edge.
	for i := 0; i < 3; i++ {
		if i < len(first) {
			plans = append(plans, first[i])
		}
		if i < len(second) {
			plans = append(plans, second[i])
		}
	}

	if len(plans) == 0 {
		return Plan{}, errors.New("no compatible live playback")
	}
	selected := plans[0]
	selected.Fallbacks = append(selected.Fallbacks, plans[1:]...)
	return selected, nil
}

type Emoticon struct {
	PackageID   int    `json:"pkg_id"`
	PackageName string `json:"pkg_name"`
	ID          int    `json:"emoticon_id,omitempty"`
	Key         string `json:"emoticon_unique"`
	Label       string `json:"emoji"`
	Image       string `json:"url"`
	Width       int    `json:"width,omitempty"`
	Height      int    `json:"height,omitempty"`
	Permitted   int    `json:"perm"`
}

func (c *Client) Emoticons(ctx context.Context, room string) ([]Emoticon, error) {
	var data struct {
		Packages []struct {
			ID    int        `json:"pkg_id"`
			Name  string     `json:"pkg_name"`
			Items []Emoticon `json:"emoticons"`
		} `json:"data"`
	}
	err := c.Get(ctx, Live, "/xlive/web-ucenter/v2/emoticon/GetEmoticons", url.Values{"platform": {"pc"}, "room_id": {room}}, false, &data)
	out := []Emoticon{}
	for _, pkg := range data.Packages {
		for _, item := range pkg.Items {
			if item.Key != "" {
				item.PackageID, item.PackageName = pkg.ID, pkg.Name
				out = append(out, item)
			}
		}
	}
	return out, err
}

var ErrEmoticonLocked = errors.New("emoticon is unavailable in this room")

type SendLimiter struct {
	mu   sync.Mutex
	last time.Time
}

func (l *SendLimiter) Allow() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if time.Since(l.last) < time.Second {
		return false
	}
	l.last = time.Now()
	return true
}
func (c *Client) Send(ctx context.Context, room, message, emoji string) error {
	a := c.Cred.Read()
	if a.Session == "" {
		return ErrLogin
	}
	if a.CSRF == "" {
		return &APIError{-111}
	}
	q := url.Values{"roomid": {room}, "msg": {message}, "csrf": {a.CSRF}, "csrf_token": {a.CSRF}, "rnd": {strconv.FormatInt(c.now().Unix(), 10)}, "color": {"16777215"}, "fontsize": {"25"}, "mode": {"1"}, "bubble": {"0"}}
	if emoji != "" {
		items, err := c.Emoticons(ctx, room)
		if err != nil {
			return err
		}
		selected := slices.IndexFunc(items, func(item Emoticon) bool { return item.Key == emoji && item.Permitted == 1 })
		if selected < 0 {
			return ErrEmoticonLocked
		}
		// The native message is still the unique key. Send the accompanying
		// metadata from the room's upstream catalog, never from the browser.
		options, err := json.Marshal(items[selected])
		if err != nil {
			return err
		}
		q.Set("msg", emoji)
		q.Set("dm_type", "1")
		q.Set("emoticonOptions", string(options))
	}
	_, err := c.request(ctx, Live, "/msg/send", nil, q, false, false, false, a)
	return err
}

// ExportTracks resolves the selected AVC representation and an independent AAC track.
func (c *Client) ExportTracks(ctx context.Context, b *media.Broker, part radio.Part, qn int) (string, string, error) {
	data, a, _, err := c.vod(ctx, part, qn, true)
	if err != nil {
		return "", "", err
	}
	var video track
	for _, v := range data.Dash.Video {
		if v.ID <= qn && (v.CodecID == 7 || strings.HasPrefix(v.Codec, "avc")) && v.address() != "" && v.Bandwidth > video.Bandwidth {
			video = v
		}
	}
	audio := compatibleAudio(data.Dash.Audio)
	if video.address() == "" || len(audio) == 0 {
		return "", "", errors.New("export requires compatible video and audio")
	}
	mint := func(t track, mime string) (string, error) {
		r, err := mirrorResource(t.address(), append(slices.Clone(t.Backup), t.BackupAlt...), media.Media, "https://www.bilibili.com/", mime, a.AccountGen)
		if err != nil {
			return "", err
		}
		return b.Mint(r)
	}
	vh, err := mint(video, "video/mp4")
	if err != nil {
		return "", "", err
	}
	ah, err := mint(audio[0], "audio/mp4")
	return vh, ah, err
}
