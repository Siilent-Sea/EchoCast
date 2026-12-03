package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"echocast/internal/bili"
	"echocast/internal/providers"
	"echocast/internal/radio"
	"echocast/internal/store"
)

type roomCard struct {
	ID     string `json:"room_id"`
	UID    string `json:"uid"`
	Name   string `json:"name"`
	Title  string `json:"title"`
	Avatar string `json:"avatar"`
	Live   bool   `json:"live"`
}

func (s *Server) allowDiscovered(id string) {
	if !roomID(id) {
		return
	}
	s.discoveredMu.Lock()
	defer s.discoveredMu.Unlock()
	now := time.Now()
	if len(s.discovered) >= 3000 {
		for k, expires := range s.discovered {
			if now.After(expires) {
				delete(s.discovered, k)
			}
		}
		if len(s.discovered) >= 3000 {
			return
		}
	}
	s.discovered[id] = now.Add(2 * time.Hour)
}
func (s *Server) allowedRoom(id string) bool {
	if !roomID(id) {
		return false
	}
	if s.configuredRoom(id) {
		return true
	}
	_, rooms := s.recorderConfig()
	for _, room := range rooms {
		if room.ID == id {
			return true
		}
	}
	s.discoveredMu.Lock()
	defer s.discoveredMu.Unlock()
	return time.Now().Before(s.discovered[id])
}
func (s *Server) initExternal() error {
	s.archive = providers.NewArchive(s.cfg.smokeArchive)
	s.agencies = providers.NewAgencyDirectory(filepath.Join(s.cfg.DataDir, "cache", "agency_rosters.json"))
	s.weibo = providers.NewWeibo(nil, nil)
	s.registry = providers.NewRegistry(s.ctx, filepath.Join(s.cfg.DataDir, "cache", "vtbs_info.json"), nil)
	var err error
	s.rosters, err = store.Open(filepath.Join(s.cfg.DataDir, "store", "rosters.json"), providers.Rosters{Schema: 1, Groups: []providers.Roster{}})
	return err
}
func (s *Server) discoveryRoutes(m *http.ServeMux) {
	m.HandleFunc("GET "+api+"/discovery/rooms", s.discoverRooms)
	m.HandleFunc("GET "+api+"/discovery/rosters", s.groupRosters)
	m.HandleFunc("POST "+api+"/discovery/rosters", s.groupRosters)
}
var liveRoomURLPattern = regexp.MustCompile(`(?i)(?:^|\s)(?:https?://)?live\.bilibili\.com/(?:(?:blanc|h5)/)?([1-9][0-9]{0,19})(?:[/?#\s]|$)`)

func parseDiscoveryRoomInput(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if roomID(trimmed) {
		return trimmed
	}
	candidate := trimmed
	if strings.HasPrefix(strings.ToLower(candidate), "live.bilibili.com/") {
		candidate = "https://" + candidate
	}
	if u, err := url.Parse(candidate); err == nil && (u.Scheme == "http" || u.Scheme == "https") && strings.EqualFold(u.Hostname(), "live.bilibili.com") {
		seg := strings.Trim(u.Path, "/")
		lower := strings.ToLower(seg)
		if strings.HasPrefix(lower, "blanc/") {
			seg = seg[len("blanc/"):]
		} else if strings.HasPrefix(lower, "h5/") {
			seg = seg[len("h5/"):]
		}
		if i := strings.IndexByte(seg, '/'); i >= 0 {
			seg = seg[:i]
		}
		if roomID(seg) {
			return seg
		}
	}
	if m := liveRoomURLPattern.FindStringSubmatch(trimmed); len(m) == 2 && roomID(m[1]) {
		return m[1]
	}
	return trimmed
}

func (s *Server) discoverRooms(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	out := []roomCard{}
	add := func(v roomCard) {
		if !roomID(v.ID) || slices.ContainsFunc(out, func(old roomCard) bool { return old.ID == v.ID }) {
			return
		}
		s.allowDiscovered(v.ID)
		v.Avatar = s.imageHandle(v.Avatar)
		out = append(out, v)
	}
	switch q.Get("source") {
	case "room":
		value := parseDiscoveryRoomInput(q.Get("room_id"))
		info, err := s.resolveRoom(r.Context(), value)
		if err != nil {
			sendError(w, err)
			return
		}
		c := roomCard{ID: string(info.ID), UID: string(info.UID), Name: "UID " + string(info.UID), Title: info.Title, Live: info.Live == 1}
		if master, err := s.Bili.Master(r.Context(), c.UID); err == nil {
			c.Name, c.Avatar = master.Name, master.Face
		}
		add(c)
	case "followed":
		page, _ := strconv.Atoi(q.Get("page"))
		page = max(1, page)
		if res, err := s.Bili.LiveFollowings(r.Context(), page); err == nil {
			for _, c := range res.Rooms {
				add(roomCard{ID: string(c.Room), UID: string(c.UID), Name: c.Name, Title: c.Title, Avatar: c.Face, Live: true})
			}
			write(w, 200, map[string]any{"rooms": out, "has_more": res.HasMore, "total": res.LiveCount, "page_size": 29})
			return
		} else if errors.Is(err, bili.ErrLogin) || errors.Is(err, bili.ErrCooldown) || r.Context().Err() != nil {
			sendError(w, err)
			return
		}
		list, total, err := s.Bili.Followings(r.Context(), page)
		if err != nil {
			sendError(w, err)
			return
		}
		ids := []string{}
		for _, c := range list {
			ids = append(ids, c.UID)
		}
		statuses, err := s.Bili.LiveStatuses(r.Context(), ids)
		if err != nil {
			sendError(w, err)
			return
		}
		for _, c := range list {
			if statuses[c.UID].Live == 1 {
				add(roomCard{ID: c.Room, UID: c.UID, Name: c.Alias, Avatar: c.Face, Live: true})
			}
		}
		write(w, 200, map[string]any{"rooms": out, "total": total, "page_size": 50})
		return
	case "recommended":
		page, _ := strconv.Atoi(q.Get("page"))
		page = max(1, page)
		area := q.Get("area_id")
		if area == "" {
			area = "0"
		}
		parent := q.Get("parent_area_id")
		if parent == "" {
			parent = "9"
		}
		if !radio.Positive(parent) || area != "0" && !radio.Positive(area) {
			problem(w, 400, "invalid_area")
			return
		}
		var data struct {
			List []struct {
				ID    json.Number `json:"roomid"`
				UID   json.Number
				Name  string `json:"uname"`
				Title string
				Face  string
			}
			More  int `json:"has_more"`
			Count int `json:"count"`
		}
		if err := s.Bili.GetCached(r.Context(), bili.Live, "/room/v3/area/getRoomList", url.Values{"parent_area_id": {parent}, "area_id": {area}, "page": {strconv.Itoa(page)}, "page_size": {"30"}, "sort_type": {"online"}}, false, 15*time.Second, &data); err != nil {
			sendError(w, err)
			return
		}
		for _, c := range data.List {
			add(roomCard{ID: string(c.ID), UID: string(c.UID), Name: c.Name, Title: c.Title, Avatar: c.Face, Live: true})
		}
		hasMore := data.More == 1 || (data.Count > 0 && page*30 < data.Count) || (data.Count == 0 && len(data.List) == 30)
		write(w, 200, map[string]any{"rooms": out, "has_more": hasMore, "total": data.Count, "page_size": 30})
		return
	case "roster":
		registry, err := s.registry.Members(r.Context())
		if err != nil {
			sendError(w, err)
			return
		}
		group := q.Get("group")
		ids := []string{}
		if group == "" || group == "vtbs" {
			for uid, member := range registry {
				if q.Get("q") == "" || strings.Contains(strings.ToLower(member.Name+" "+uid), strings.ToLower(q.Get("q"))) {
					ids = append(ids, uid)
				}
			}
			slices.SortFunc(ids, func(a, b string) int {
				if registry[a].Followers > registry[b].Followers {
					return -1
				}
				if registry[a].Followers < registry[b].Followers {
					return 1
				}
				return strings.Compare(a, b)
			})
		} else if name, ok := strings.CutPrefix(group, "agency:"); ok {
			for _, uid := range s.agencies.Groups(r.Context())[name] {
				if _, ok := registry[uid]; ok && !slices.Contains(ids, uid) {
					ids = append(ids, uid)
				}
			}
		} else {
			for _, v := range s.rosters.Read().Groups {
				if v.Name == group {
					ids = slices.Clone(v.UIDs)
					break
				}
			}
		}
		page, _ := strconv.Atoi(q.Get("page"))
		first := (max(1, min(page, 10000)) - 1) * 50
		total := len(ids)
		if first >= total {
			write(w, 200, map[string]any{"rooms": out, "total": total, "page_size": 50})
			return
		}
		ids = ids[first:min(first+50, total)]
		statuses, err := s.Bili.LiveStatuses(r.Context(), ids)
		if err != nil {
			sendError(w, err)
			return
		}
		for _, id := range ids {
			v, ok := registry[id]
			if !ok {
				continue
			}
			status := statuses[id]
			add(roomCard{ID: string(status.Room), UID: id, Name: v.Name, Avatar: v.Avatar, Live: status.Live == 1})
		}
		write(w, 200, map[string]any{"rooms": out, "total": total, "page_size": 50})
		return
	default:
		statuses := map[string]bool{}
		channels := s.settings.Read().Channels
		var ids []string
		for _, c := range channels {
			ids = append(ids, c.UID)
		}
		if batch, err := s.Bili.LiveStatuses(r.Context(), ids); err == nil {
			for id, v := range batch {
				statuses[id] = v.Live == 1
			}
		}
		for _, c := range channels {
			add(roomCard{ID: c.Room, UID: c.UID, Name: c.Alias, Avatar: c.Face, Live: statuses[c.UID]})
		}
	}
	write(w, 200, map[string]any{"rooms": out})
}
func (s *Server) groupRosters(w http.ResponseWriter, r *http.Request) {
	if r.Method == "GET" {
		d := s.rosters.Read()
		labels := []string{"vtbs"}
		display := map[string]string{}
		var groups []string
		for name := range s.agencies.Groups(r.Context()) {
			groups = append(groups, name)
		}
		slices.Sort(groups)
		for _, name := range groups {
			key := "agency:" + name
			labels = append(labels, key)
			display[key] = name
		}
		for _, v := range d.Groups {
			labels = append(labels, v.Name)
		}
		write(w, 200, map[string]any{"groups": labels, "labels": display, "revision": d.Revision})
		return
	}
	var req struct {
		Name string   `json:"name"`
		UIDs []string `json:"uids"`
		Base *uint64  `json:"expected_revision"`
	}
	if !input(w, r, &req) {
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	if req.Base == nil || req.Name == "" || req.Name == "vtbs" || strings.HasPrefix(req.Name, "agency:") || len(req.Name) > 150 || len(req.UIDs) > 2000 {
		problem(w, 400, "invalid_roster")
		return
	}
	registry, err := s.registry.Members(r.Context())
	if err != nil {
		sendError(w, err)
		return
	}
	n := 0
	d, err := s.rosters.Edit(func(doc *providers.Rosters) error {
		if doc.Revision != *req.Base {
			return store.ErrConflict
		}
		i := slices.IndexFunc(doc.Groups, func(v providers.Roster) bool { return v.Name == req.Name })
		if i < 0 {
			doc.Groups = append(doc.Groups, providers.Roster{Name: req.Name, UIDs: []string{}})
			i = len(doc.Groups) - 1
		}
		target := &doc.Groups[i]
		for _, id := range req.UIDs {
			if _, ok := registry[id]; ok && !slices.Contains(target.UIDs, id) {
				target.UIDs = append(target.UIDs, id)
				n++
			}
		}
		doc.Revision++
		return nil
	})
	if err != nil {
		sendError(w, err)
		return
	}
	write(w, 200, map[string]any{"revision": d.Revision, "added": n})
}
