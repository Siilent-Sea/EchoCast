package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"echocast/internal/bili"
	"echocast/internal/danmaku"
	"echocast/internal/providers"
)

type ranked struct {
	UID    json.Number `json:"uid"`
	Name   string      `json:"uname"`
	Avatar string      `json:"face"`
	Score  string      `json:"score"`
	Level  int         `json:"guard_level"`
}

func (s *Server) dashboardRoutes(m *http.ServeMux) {
	m.HandleFunc("GET "+api+"/live/dashboard/{room}/state", s.dashboardState)
	m.HandleFunc("GET "+api+"/live/dashboard/{room}/audience", s.audience)
	m.HandleFunc("POST "+api+"/live/dashboard/{room}/queue", s.songRequests)
	m.HandleFunc("POST "+api+"/live/dashboard/{room}/superchat", s.markSuperChat)
}
func (s *Server) dashboardRoom(w http.ResponseWriter, r *http.Request) (string, bool) {
	id := r.PathValue("room")
	if !s.allowedRoom(id) {
		problem(w, 404, "room_not_configured")
		return "", false
	}
	return id, true
}
func (s *Server) dashboardState(w http.ResponseWriter, r *http.Request) {
	id, ok := s.dashboardRoom(w, r)
	if !ok {
		return
	}
	room, err := s.Bili.Room(r.Context(), id)
	if err != nil {
		sendError(w, err)
		return
	}
	start, _ := providers.ParseStart(room.Start)
	if room.Live != 1 {
		start = time.Time{}
	}
	s.dashboard.Open(id, start)
	var rows struct {
		List []struct {
			ID      json.Number
			UID     json.Number
			Start   int64 `json:"start_time"`
			Message string
			Price   int64
			User    struct {
				Name string `json:"uname"`
			} `json:"user_info"`
		} `json:"list"`
	}
	backfillErr := false
	if !start.IsZero() {
		ctx, cancel := context.WithTimeout(r.Context(), 4*time.Second)
		err := s.Bili.Get(ctx, bili.Live, "/xlive/web-room/v1/SuperChat/getMessageList", url.Values{"room_id": {id}}, false, &rows)
		cancel()
		backfillErr = err != nil
		if err == nil {
			events := []danmaku.Event{}
			for _, row := range rows.List {
				events = append(events, danmaku.Event{Type: "SUPER_CHAT_MESSAGE", ID: string(row.ID), UID: string(row.UID), Name: row.User.Name, Text: row.Message, Coin: row.Price * 1000, TS: row.Start})
			}
			s.dashboard.Backfill(id, events)
		}
	}
	value := s.dashboard.Open(id, start)
	for i, e := range value.Chat {
		if e.Image != "" {
			value.Chat[i].Image = s.imageHandle(e.Image)
		}
	}
	write(w, 200, map[string]any{"state": value, "title": room.Title, "live_status": room.Live, "online": room.Online, "backfill_unavailable": backfillErr})
}
func (s *Server) audience(w http.ResponseWriter, r *http.Request) {
	id, ok := s.dashboardRoom(w, r)
	if !ok {
		return
	}
	room, err := s.Bili.Room(r.Context(), id)
	if err != nil {
		sendError(w, err)
		return
	}
	out := []ranked{}
	q := r.URL.Query()
	if q.Get("kind") == "guard" {
		seen := map[string]bool{}
		for page := 1; r.Context().Err() == nil; page++ {
			var data struct {
				List []ranked
				Top  []ranked `json:"top3"`
				Info struct{ Num int }
			}
			err := s.Bili.Get(r.Context(), bili.Live, "/xlive/app-room/v2/guardTab/topList", url.Values{"roomid": {id}, "ruid": {string(room.UID)}, "page": {strconv.Itoa(page)}, "page_size": {"25"}}, false, &data)
			if err != nil {
				sendError(w, err)
				return
			}
			before := len(out)
			for _, item := range append(data.Top, data.List...) {
				key := string(item.UID)
				if key == "" || seen[key] {
					continue
				}
				seen[key] = true
				out = append(out, item)
			}
			if len(out) == before || len(data.List) == 0 || data.Info.Num > 0 && len(out) >= data.Info.Num {
				break
			}
		}
	} else {
		var data struct {
			List  []ranked `json:"OnlineRankItem"`
			Other []ranked `json:"online_list"`
		}
		err := s.Bili.Get(r.Context(), bili.Live, "/xlive/general-interface/v1/rank/getOnlineGoldRank", url.Values{"roomId": {id}, "ruid": {string(room.UID)}, "page": {"1"}, "pageSize": {"50"}}, false, &data)
		if err != nil {
			sendError(w, err)
			return
		}
		out = append(out, data.List...)
		out = append(out, data.Other...)
	}
	for i := range out {
		out[i].Avatar = s.imageHandle(out[i].Avatar)
	}
	write(w, 200, out)
}
func (s *Server) songRequests(w http.ResponseWriter, r *http.Request) {
	id, ok := s.dashboardRoom(w, r)
	if !ok {
		return
	}
	var req struct {
		Base   *uint64 `json:"expected_revision"`
		Action string  `json:"action"`
		ID     string  `json:"id"`
		Song   string  `json:"song"`
		By     string  `json:"by"`
	}
	if !input(w, r, &req) {
		return
	}
	if req.Base == nil {
		problem(w, 400, "revision_required")
		return
	}
	s.dashboard.Open(id, time.Time{})
	state, err := s.dashboard.Queue(id, *req.Base, req.Action, req.ID, req.Song, req.By)
	if err != nil {
		sendError(w, err)
		return
	}
	write(w, 200, map[string]any{"revision": state.Revision, "requests": state.Requests})
}
func (s *Server) markSuperChat(w http.ResponseWriter, r *http.Request) {
	id, ok := s.dashboardRoom(w, r)
	if !ok {
		return
	}
	var req struct {
		ID  string `json:"id"`
		All bool   `json:"all"`
	}
	if !input(w, r, &req) {
		return
	}
	if err := s.dashboard.Mark(id, req.ID, req.All); err != nil {
		sendError(w, err)
		return
	}
	w.WriteHeader(204)
}
