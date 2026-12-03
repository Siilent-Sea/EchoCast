package bili

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"echocast/internal/media"
	"echocast/internal/playlist"
	"echocast/internal/radio"
)

var bvPattern = regexp.MustCompile(`^BV[A-Za-z0-9]{10}$`)

func videoID(id string) bool { return bvPattern.MatchString(id) }
func (c *Client) ParseSource(ctx context.Context, raw string) (playlist.Source, error) {
	raw = strings.TrimSpace(raw)
	if videoID(raw) {
		return playlist.Source{Kind: "video", ID: raw}, nil
	}
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || u.Scheme != "https" && u.Scheme != "http" {
		return playlist.Source{}, playlist.ErrInput
	}
	short := strings.EqualFold(u.Hostname(), "b23.tv")
	if short {
		u, err = c.expand(ctx, u)
		if err != nil {
			return playlist.Source{}, err
		}
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if host != "bilibili.com" && !strings.HasSuffix(host, ".bilibili.com") {
		return playlist.Source{}, playlist.ErrInput
	}
	q := u.Query()
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	for i, p := range parts {
		if videoID(p) {
			part, _ := strconv.Atoi(q.Get("p"))
			if short {
				var view struct {
					Owner struct {
						UID json.Number `json:"mid"`
					} `json:"owner"`
					Season struct {
						ID json.Number `json:"id"`
					} `json:"ugc_season"`
				}
				if err := c.Get(ctx, Main, "/x/web-interface/view", url.Values{"bvid": {p}}, false, &view); err != nil {
					return playlist.Source{}, err
				}
				if radio.Positive(string(view.Season.ID)) && radio.Positive(string(view.Owner.UID)) {
					return playlist.Source{Kind: "season", ID: string(view.Season.ID), UID: string(view.Owner.UID)}, nil
				}
			}
			return playlist.Source{Kind: "video", ID: p, Part: part}, nil
		}
		if i > 0 && p == "favlist" && radio.Positive(q.Get("fid")) {
			return playlist.Source{Kind: "favorites", ID: q.Get("fid")}, nil
		}
		if strings.HasPrefix(p, "ml") && radio.Positive(strings.TrimPrefix(p, "ml")) {
			return playlist.Source{Kind: "favorites", ID: strings.TrimPrefix(p, "ml")}, nil
		}
	}
	uid := q.Get("mid")
	if uid == "" {
		for _, value := range parts {
			if radio.Positive(value) {
				uid = value
				break
			}
		}
	}
	if id := q.Get("business_id"); radio.Positive(id) && radio.Positive(uid) {
		switch q.Get("business") {
		case "space_series":
			return playlist.Source{Kind: "series", ID: id, UID: uid}, nil
		case "space_collection", "ugc_season":
			return playlist.Source{Kind: "season", ID: id, UID: uid}, nil
		case "space_fav":
			return playlist.Source{Kind: "favorites", ID: id}, nil
		}
	}
	for _, kind := range []string{"series", "season"} {
		id := q.Get(kind + "_id")
		if id == "" && q.Get("type") == kind {
			id = q.Get("sid")
		}
		if id == "" && kind == "season" {
			id = q.Get("season")
		}
		if radio.Positive(id) && radio.Positive(uid) {
			return playlist.Source{Kind: kind, ID: id, UID: uid}, nil
		}
	}
	if radio.Positive(q.Get("fid")) {
		return playlist.Source{Kind: "favorites", ID: q.Get("fid")}, nil
	}
	if radio.Positive(q.Get("sid")) && radio.Positive(uid) {
		kind := "season"
		if q.Get("type") == "series" || strings.Contains(u.Path, "/series") {
			kind = "series"
		}
		return playlist.Source{Kind: kind, ID: q.Get("sid"), UID: uid}, nil
	}
	return playlist.Source{}, playlist.ErrInput
}
func (c *Client) expand(ctx context.Context, start *url.URL) (*url.URL, error) {
	allowed := func(u *url.URL) bool {
		host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
		return u.Scheme == "https" && u.User == nil && (host == "b23.tv" || host == "bilibili.com" || strings.HasSuffix(host, ".bilibili.com"))
	}
	start.Scheme = "https"
	if !allowed(start) {
		return nil, media.ErrPolicy
	}
	client := &http.Client{Transport: c.http.Transport, Timeout: 8 * time.Second, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if !allowed(req.URL) || len(via) > 5 {
			return media.ErrPolicy
		}
		req.Header.Del("Cookie")
		return nil
	}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, start.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", UA)
	res, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode >= 400 || strings.EqualFold(res.Request.URL.Hostname(), "b23.tv") {
		return nil, playlist.ErrInput
	}
	return res.Request.URL, nil
}
func (c *Client) Import(ctx context.Context, source playlist.Source) ([]playlist.Track, error) {
	if source.Kind == "video" {
		v, err := c.Detail(ctx, source.ID)
		if err != nil {
			return nil, err
		}
		tracks := []playlist.Track{}
		for i, p := range v.Pages {
			if source.Part > 0 && source.Part != i+1 {
				continue
			}
			if !radio.Positive(string(p.CID)) {
				continue
			}
			title := v.Title
			if len(v.Pages) > 1 && p.Title != "" {
				title += " · " + p.Title
			}
			tracks = append(tracks, playlist.Track{ID: source.ID + ":" + string(p.CID), BVID: source.ID, CID: string(p.CID), Title: title, Duration: p.Duration,
				UID: string(v.Owner.UID), Artist: v.Owner.Name, Cover: v.Cover})
		}
		if len(tracks) == 0 {
			return nil, playlist.ErrInput
		}
		return tracks, nil
	}
	endpoint := ""
	if !radio.Positive(source.ID) {
		return nil, playlist.ErrInput
	}
	switch source.Kind {
	case "favorites":
		endpoint = "/x/v3/fav/resource/list"
	case "series":
		endpoint = "/x/series/archives"
	case "season":
		endpoint = "/x/polymer/web-space/seasons_archives_list"
	default:
		return nil, playlist.ErrInput
	}
	tracks := []playlist.Track{}
	seen := map[string]bool{}
	type listing struct {
		BV       string      `json:"bvid"`
		CID      json.Number `json:"cid"`
		Page     int         `json:"page"`
		Videos   int         `json:"videos"`
		Title    string      `json:"title"`
		Duration int64       `json:"duration"`
		Pic      string      `json:"pic"`
		Cover    string      `json:"cover"`
		Upper    struct {
			UID  json.Number `json:"mid"`
			Name string      `json:"name"`
		} `json:"upper"`
	}
	for page := 1; len(tracks) < 10000; page++ {
		q := url.Values{"pn": {strconv.Itoa(page)}, "ps": {"20"}}
		switch source.Kind {
		case "favorites":
			q.Set("media_id", source.ID)
			q.Set("order", "mtime")
		case "series":
			q.Set("mid", source.UID)
			q.Set("series_id", source.ID)
			q.Set("sort", "desc")
		case "season":
			q.Set("mid", source.UID)
			q.Set("season_id", source.ID)
			q.Set("page_num", strconv.Itoa(page))
			q.Set("page_size", "20")
		}
		var response struct {
			Media    []listing `json:"medias"`
			Archives []listing `json:"archives"`
			More     bool      `json:"has_more"`
			Page     struct {
				Total int `json:"total"`
			} `json:"page"`
		}
		if err := c.Get(ctx, Main, endpoint, q, false, &response); err != nil {
			return nil, err
		}
		items := response.Archives
		if source.Kind == "favorites" {
			items = response.Media
		}
		fresh := 0
		for _, entry := range items {
			if !videoID(entry.BV) || seen[entry.BV] {
				continue
			}
			seen[entry.BV] = true
			fresh++
			cover := entry.Cover
			if cover == "" {
				cover = entry.Pic
			}
			uid := string(entry.Upper.UID)
			if uid == "" {
				uid = source.UID
			}
			cid := string(entry.CID)
			if source.Kind == "favorites" {
				cid = ""
			}
			if (entry.Page > 1 || entry.Videos > 1) && len(tracks) < 10000 {
				if detail, err := c.Detail(ctx, entry.BV); err == nil && len(detail.Pages) > 1 {
					expanded := 0
					for _, p := range detail.Pages {
						if !radio.Positive(string(p.CID)) || len(tracks) >= 10000 {
							continue
						}
						title := entry.Title
						if title == "" {
							title = detail.Title
						}
						if p.Title != "" {
							title += " · " + p.Title
						}
						partUID := uid
						if partUID == "" {
							partUID = string(detail.Owner.UID)
						}
						artist := entry.Upper.Name
						if artist == "" {
							artist = detail.Owner.Name
						}
						partCover := cover
						if partCover == "" {
							partCover = detail.Cover
						}
						tracks = append(tracks, playlist.Track{
							ID: entry.BV + ":" + string(p.CID), BVID: entry.BV, CID: string(p.CID),
							Title: title, Duration: p.Duration, UID: partUID, Artist: artist, Cover: partCover,
						})
						expanded++
					}
					if expanded > 0 {
						continue
					}
				}
			}
			tracks = append(tracks, playlist.Track{ID: entry.BV, BVID: entry.BV, CID: cid, Title: entry.Title, Duration: entry.Duration, UID: uid, Artist: entry.Upper.Name, Cover: cover})
		}
		if len(items) == 0 || page > 1 && fresh == 0 || source.Kind == "favorites" && !response.More || source.Kind != "favorites" && (response.Page.Total > 0 && page*20 >= response.Page.Total || len(items) < 20) {
			break
		}
		if err := pause(ctx); err != nil {
			return nil, err
		}
	}
	return tracks, nil
}
func (c *Client) Hydrate(ctx context.Context, t playlist.Track) (radio.Part, error) {
	part := radio.Part{UID: t.UID, BVID: t.BVID, CID: t.CID, Title: t.Title, Duration: t.Duration}
	if part.CID != "" {
		return part, nil
	}
	detail, err := c.Detail(ctx, t.BVID)
	if err != nil {
		return part, err
	}
	if len(detail.Pages) == 0 || !radio.Positive(string(detail.Pages[0].CID)) {
		return part, errors.New("video part unavailable")
	}
	part.CID, part.UID, part.Duration = string(detail.Pages[0].CID), string(detail.Owner.UID), detail.Pages[0].Duration
	return part, nil
}
