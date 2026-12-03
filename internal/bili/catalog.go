package bili

import (
	"context"
	"encoding/json"
	"errors"
	"golang.org/x/sync/errgroup"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"echocast/internal/radio"
	"echocast/internal/store"
)

type Channel struct {
	WeiboUID string   `json:"weibo_uid,omitempty"`
	UID      string   `json:"uid"`
	Room     string   `json:"room_id"`
	Name     string   `json:"name"`
	Alias    string   `json:"alias"`
	Face     string   `json:"face"`
	Accent   string   `json:"accent"`
	Dark     string   `json:"dark_accent"`
	Light    string   `json:"light_accent"`
	Source   string   `json:"source"`
	Sources  []Source `json:"sources"`
}
type Source struct {
	ID   string `json:"id"`
	Kind string `json:"kind"`
	Name string `json:"name"`
}
type Room struct {
	ID       json.Number `json:"room_id"`
	UID      json.Number `json:"uid"`
	Title    string      `json:"title"`
	Live     int         `json:"live_status"`
	Area     string      `json:"area_name"`
	Online   int64       `json:"online"`
	Start    string      `json:"live_time"`
	Cover    string      `json:"user_cover"`
	Keyframe string      `json:"keyframe"`
}

func (c *Client) Room(ctx context.Context, id string) (Room, error) {
	var r Room
	err := c.Get(ctx, Live, "/room/v1/Room/get_info", url.Values{"room_id": {id}}, false, &r)
	return r, err
}
func (c *Client) Master(ctx context.Context, uid string) (Channel, error) {
	var data struct {
		Info struct {
			UID  json.Number `json:"uid"`
			Name string      `json:"uname"`
			Face string      `json:"face"`
		} `json:"info"`
		Room json.Number `json:"room_id"`
	}
	err := c.Get(ctx, Live, "/live_user/v1/Master/info", url.Values{"uid": {uid}}, false, &data)
	if err != nil {
		return Channel{}, err
	}
	if !radio.Positive(string(data.Info.UID)) {
		return Channel{}, errors.New("bilibili profile unavailable")
	}
	return Channel{UID: string(data.Info.UID), Room: string(data.Room), Name: data.Info.Name, Alias: data.Info.Name, Face: data.Info.Face}, nil
}
func ParseChannel(input string) (string, string, error) {
	input = strings.TrimSpace(input)
	if radio.Positive(input) {
		return input, "numeric", nil
	}
	u, err := url.Parse(input)
	if err != nil || u.User != nil || (u.Scheme != "https" && u.Scheme != "http") {
		return "", "", errors.New("invalid Bilibili UID or room")
	}
	first := strings.Split(strings.Trim(u.Path, "/"), "/")[0]
	if !radio.Positive(first) {
		return "", "", errors.New("invalid Bilibili UID or room")
	}
	switch u.Hostname() {
	case "space.bilibili.com":
		return first, "uid", nil
	case "live.bilibili.com":
		return first, "room", nil
	}
	return "", "", errors.New("invalid Bilibili UID or room")
}
func (c *Client) ProbeRooms(ctx context.Context, input string) ([]Channel, string, error) {
	id, kind, err := ParseChannel(input)
	if err != nil {
		return nil, "", err
	}
	result := []Channel{}
	var room Room
	var roomErr, errorUID error
	var master Channel
	var group sync.WaitGroup
	if kind != "uid" {
		group.Go(func() { room, roomErr = c.Room(ctx, id) })
	}
	if kind != "room" {
		group.Go(func() { master, errorUID = c.Master(ctx, id) })
	}
	group.Wait()
	if master.UID != "" && (kind == "uid" || radio.Positive(master.Room) || !radio.Positive(string(room.UID))) {
		result = append(result, master)
	}
	note := ""
	if roomErr == nil && radio.Positive(string(room.UID)) && kind != "uid" && (len(result) == 0 || result[0].UID != string(room.UID)) {
		profile, err := c.Master(ctx, string(room.UID))
		if err != nil {
			return nil, "", err
		}
		profile.Room = string(room.ID)
		result = append(result, profile)
		if kind == "numeric" && len(result) == 1 && profile.UID != id {
			note = "resolved_room"
		}
	}
	if len(result) == 0 {
		if errorUID != nil {
			return nil, "", errorUID
		}
		if roomErr != nil {
			return nil, "", roomErr
		}
		return nil, "", errors.New("no matching Bilibili creator")
	}
	return result, note, nil
}
func (c *Client) Probe(ctx context.Context, input string) ([]Channel, string, error) {
	result, note, err := c.ProbeRooms(ctx, input)
	if err != nil {
		return nil, "", err
	}
	for i := range result {
		sources, err := c.Sources(ctx, result[i].UID)
		if err != nil {
			return nil, "", err
		}
		result[i].Sources = sources
		if len(sources) > 0 {
			result[i].Source = sources[0].Kind + ":" + sources[0].ID
		}
	}
	return result, note, nil
}
func pause(ctx context.Context) error {
	timer := time.NewTimer(400 * time.Millisecond)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
func (c *Client) Sources(ctx context.Context, uid string) ([]Source, error) {
	result := []Source{}
	for page := 1; ; page++ {
		var data struct {
			Items struct {
				Series []struct {
					Meta struct {
						ID   json.Number `json:"series_id"`
						Name string      `json:"name"`
					} `json:"meta"`
				} `json:"series_list"`
				Seasons []struct {
					Meta struct {
						ID   json.Number `json:"season_id"`
						Name string      `json:"name"`
					} `json:"meta"`
				} `json:"seasons_list"`
				Page struct {
					Total int `json:"total"`
				} `json:"page"`
			} `json:"items_lists"`
		}
		err := c.Get(ctx, Main, "/x/polymer/web-space/seasons_series_list", url.Values{"mid": {uid}, "page_num": {strconv.Itoa(page)}, "page_size": {"20"}}, false, &data)
		if err != nil {
			return nil, err
		}
		for _, item := range data.Items.Series {
			if radio.Positive(string(item.Meta.ID)) {
				result = append(result, Source{string(item.Meta.ID), "series", item.Meta.Name})
			}
		}
		for _, item := range data.Items.Seasons {
			if radio.Positive(string(item.Meta.ID)) {
				result = append(result, Source{string(item.Meta.ID), "season", item.Meta.Name})
			}
		}
		if page*20 >= data.Items.Page.Total || len(data.Items.Series)+len(data.Items.Seasons) == 0 {
			return result, nil
		}
		if err := pause(ctx); err != nil {
			return nil, err
		}
	}
}
func (c *Client) Followings(ctx context.Context, page int) ([]Channel, int, error) {
	a, err := c.Account(ctx)
	if err != nil {
		return nil, 0, err
	}
	if !a.Login {
		return nil, 0, ErrLogin
	}
	var data struct {
		List []struct {
			UID  json.Number `json:"mid"`
			Name string      `json:"uname"`
			Face string      `json:"face"`
		} `json:"list"`
		Total int `json:"total"`
	}
	if err := c.Get(ctx, Main, "/x/relation/followings", url.Values{"vmid": {string(a.UID)}, "pn": {strconv.Itoa(page)}, "ps": {"50"}, "order_type": {"attention"}}, false, &data); err != nil {
		return nil, 0, err
	}
	var ids []string
	for _, item := range data.List {
		if radio.Positive(string(item.UID)) {
			ids = append(ids, string(item.UID))
		}
	}
	statuses, err := c.LiveStatuses(ctx, ids)
	if err != nil {
		return nil, 0, err
	}
	out := []Channel{}
	seen := map[string]bool{}
	for _, item := range data.List {
		uid := string(item.UID)
		if room := string(statuses[uid].Room); radio.Positive(room) && !seen[uid] {
			seen[uid] = true
			out = append(out, Channel{UID: uid, Room: room, Name: item.Name, Alias: item.Name, Face: item.Face})
		}
	}
	return out, data.Total, nil
}

type LiveFollowingRoom struct {
	Room   json.Number `json:"roomid"`
	UID    json.Number `json:"uid"`
	Name   string      `json:"uname"`
	Title  string      `json:"title"`
	Face   string      `json:"face"`
	Status int         `json:"live_status"`
}

type LiveFollowingPage struct {
	Rooms     []LiveFollowingRoom
	LiveCount int
	Total     int
	TotalPage int
	HasMore   bool
}

func (c *Client) LiveFollowings(ctx context.Context, page int) (LiveFollowingPage, error) {
	if a := c.Cred.Read(); a.Session == "" || a.SessionExpired {
		return LiveFollowingPage{}, ErrLogin
	}
	page = max(1, page)
	const pageSize = 29
	var data struct {
		List      []LiveFollowingRoom `json:"list"`
		Count     int                 `json:"count"`
		LiveCount int                 `json:"live_count"`
		TotalPage int                 `json:"totalPage"`
	}
	q := url.Values{
		"page":         {strconv.Itoa(page)},
		"page_size":    {strconv.Itoa(pageSize)},
		"ignoreRecord": {"1"},
		"hit_ab":       {"true"},
	}
	if err := c.GetCached(ctx, Live, "/xlive/web-ucenter/user/following", q, false, 15*time.Second, &data); err != nil {
		var apiErr *APIError
		if errors.As(err, &apiErr) && apiErr.Code == -101 {
			return LiveFollowingPage{}, ErrLogin
		}
		return LiveFollowingPage{}, err
	}
	rooms := make([]LiveFollowingRoom, 0, len(data.List))
	for _, item := range data.List {
		if item.Status == 1 && radio.Positive(string(item.Room)) {
			rooms = append(rooms, item)
		}
	}
	hasMore := false
	if data.LiveCount > 0 {
		hasMore = page*pageSize < data.LiveCount
	} else if len(data.List) == pageSize && data.List[len(data.List)-1].Status == 1 {
		hasMore = data.TotalPage == 0 || page < data.TotalPage
	}
	return LiveFollowingPage{
		Rooms:     rooms,
		LiveCount: data.LiveCount,
		Total:     data.Count,
		TotalPage: data.TotalPage,
		HasMore:   hasMore,
	}, nil
}

type LiveStatus struct {
	Room json.Number `json:"room_id"`
	Live int         `json:"live_status"`
}

func (c *Client) LiveStatuses(ctx context.Context, ids []string) (map[string]LiveStatus, error) {
	group, ctx := errgroup.WithContext(ctx)
	group.SetLimit(6)
	var mu sync.Mutex
	out := map[string]LiveStatus{}
	for start := 0; start < len(ids); start += 50 {
		batch := ids[start:min(len(ids), start+50)]
		group.Go(func() error {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			var part map[string]LiveStatus
			if err := c.Get(ctx, Live, "/room/v1/Room/get_status_info_by_uids", url.Values{"uids[]": batch}, false, &part); err != nil {
				return err
			}
			mu.Lock()
			for k, v := range part {
				out[k] = v
			}
			mu.Unlock()
			return nil
		})
	}
	return out, group.Wait()
}

type Archive struct {
	BV        string `json:"bvid"`
	Published int64  `json:"pubdate"`
	Category  string `json:"tname"`
}
type Detail struct {
	AID   json.Number `json:"aid"`
	UID   json.Number
	Pages []struct {
		CID      json.Number `json:"cid"`
		Page     int         `json:"page"`
		Title    string      `json:"part"`
		Duration int64       `json:"duration"`
	}
	Cover     string `json:"pic"`
	Title     string `json:"title"`
	Category  string `json:"tname"`
	Published int64  `json:"pubdate"`
	Owner     struct {
		Name string      `json:"name"`
		UID  json.Number `json:"mid"`
	} `json:"owner"`
	Stat struct {
		Danmaku int64 `json:"danmaku"`
	} `json:"stat"`
}

func (c *Client) Detail(ctx context.Context, bv string) (Detail, error) {
	return c.detail(ctx, bv, false)
}
func (c *Client) detail(ctx context.Context, bv string, fresh bool) (Detail, error) {
	var detail Detail
	err := c.getMetadata(ctx, Main, "/x/web-interface/view", url.Values{"bvid": {bv}}, false, fresh, &detail)
	return detail, err
}

type Checkpoint struct {
	Source     string    `json:"source"`
	Page       int       `json:"next_page"`
	Complete   bool      `json:"complete"`
	Generation uint64    `json:"account_gen"`
	At         int64     `json:"at"`
	Archives   []Archive `json:"archives"`
}

func (c *Client) Catalog(ctx context.Context, ch Channel, dir string, fresh bool) ([]radio.Part, error) {
	kind, id, _ := strings.Cut(ch.Source, ":")
	if ch.Source == "" {
		kind = "space"
	}
	endpoint := "/x/space/wbi/arc/search"
	switch kind {
	case "space":
	case "series":
		endpoint = "/x/series/archives"
	case "season":
		endpoint = "/x/polymer/web-space/seasons_archives_list"
	default:
		return nil, errors.New("invalid archive source")
	}
	checkpointFile := filepath.Join(dir, "cache", "crawl_checkpoints", ch.UID+".json")
	checkpoint := Checkpoint{Source: ch.Source, Page: 1, At: time.Now().Unix(), Generation: c.Generation()}
	if !fresh {
		if blob, err := os.ReadFile(checkpointFile); err == nil {
			var last Checkpoint
			if json.Unmarshal(blob, &last) == nil && last.Source == ch.Source && last.Generation == checkpoint.Generation && last.Page > 0 && time.Since(time.Unix(last.At, 0)) < time.Hour {
				checkpoint = last
			}
		}
	}
	// Each completed API page is published independently of the final catalog.
	for page := checkpoint.Page; !checkpoint.Complete; page++ {
		q := url.Values{"mid": {ch.UID}}
		q.Set("pn", strconv.Itoa(page))
		q.Set("ps", "30")
		if kind == "series" {
			q.Set("series_id", id)
		}
		if kind == "season" {
			q.Set("season_id", id)
			q.Set("page_num", strconv.Itoa(page))
			q.Set("page_size", "30")
		}
		var data struct {
			Archives []Archive `json:"archives"`
			List     struct {
				Videos []Archive `json:"vlist"`
			} `json:"list"`
			Page struct {
				Total int `json:"total"`
				Count int `json:"count"`
			} `json:"page"`
		}
		if err := c.getMetadata(ctx, Main, endpoint, q, kind == "space", fresh, &data); err != nil {
			return nil, err
		}
		items := data.Archives
		if kind == "space" {
			items = data.List.Videos
		}
		checkpoint.Archives = append(checkpoint.Archives, items...)
		checkpoint.Page = page + 1
		total := max(data.Page.Total, data.Page.Count)
		checkpoint.Complete = len(items) == 0 || (total > 0 && len(checkpoint.Archives) >= total) || (total == 0 && len(items) < 30)
		if err := store.Atomic(checkpointFile, checkpoint); err != nil {
			return nil, err
		}
		if checkpoint.Complete {
			break
		}
		if err := pause(ctx); err != nil {
			return nil, err
		}
	}
	parts := []radio.Part{}
	seen := map[string]bool{}
	var mu sync.Mutex
	group, ctx := errgroup.WithContext(ctx)
	group.SetLimit(8)
	for _, archive := range checkpoint.Archives {
		if archive.BV == "" || seen[archive.BV] {
			continue
		}
		seen[archive.BV] = true
		group.Go(func() error {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			detail, err := c.detail(ctx, archive.BV, fresh)
			if err != nil {
				return err
			}
			if string(detail.Owner.UID) != ch.UID {
				return nil
			}
			var found []radio.Part
			for i, page := range detail.Pages {
				number := page.Page
				if number <= 0 {
					number = i + 1
				}
				title := detail.Title
				if len(detail.Pages) > 1 && page.Title != "" {
					title += " · " + page.Title
				}
				found = append(found, radio.Part{UID: ch.UID, BVID: archive.BV, CID: string(page.CID), Page: number, Title: title, Category: detail.Category, Duration: page.Duration, Published: detail.Published, Activity: detail.Stat.Danmaku})
			}
			mu.Lock()
			parts = append(parts, found...)
			mu.Unlock()
			return pause(ctx)
		})
	}
	if err := group.Wait(); err != nil {
		return nil, err
	}
	if c.Generation() != checkpoint.Generation {
		return nil, errors.New("bilibili account changed")
	}
	sort.Slice(parts, func(i, j int) bool { return parts[i].ID() < parts[j].ID() })
	return parts, nil
}
