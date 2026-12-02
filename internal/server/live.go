package server

import (
	"net/http"
	"strings"
	"unicode/utf8"
)

func (s *Server) lookupRoom(w http.ResponseWriter, r *http.Request) (string, bool) {
	room := r.URL.Query().Get("room_id")
	if !s.configuredRoom(room) {
		problem(w, 404, "room_not_configured")
		return "", false
	}
	return room, true
}
func (s *Server) liveStatus(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("room_id") == "" {
		channels := s.settings.Read().Channels
		var ids []string
		for _, ch := range channels {
			ids = append(ids, ch.UID)
		}
		values, err := s.Bili.LiveStatuses(r.Context(), ids)
		if err != nil {
			sendError(w, err)
			return
		}
		result := map[string]bool{}
		for uid, value := range values {
			result[uid] = value.Live == 1
		}
		write(w, 200, result)
		return
	}
	room, ok := s.lookupRoom(w, r)
	if !ok {
		return
	}
	result, err := s.Bili.Room(r.Context(), room)
	if err != nil {
		sendError(w, err)
		return
	}
	write(w, 200, map[string]any{"room_id": string(result.ID), "uid": string(result.UID), "title": result.Title, "live_status": result.Live,
		"area_name": result.Area, "online": result.Online, "live_time": result.Start})
}
func (s *Server) livePlan(w http.ResponseWriter, r *http.Request) {
	room, ok := s.lookupRoom(w, r)
	if !ok {
		return
	}
	plan, err := s.Bili.LivePlan(r.Context(), s.Broker, room, quality(r, 10000), r.URL.Query().Get("native_hls") == "1")
	if err != nil {
		sendError(w, err)
		return
	}
	write(w, 200, plan)
}
func (s *Server) emoticons(w http.ResponseWriter, r *http.Request) {
	room, ok := s.lookupRoom(w, r)
	if !ok {
		return
	}
	result, err := s.Bili.Emoticons(r.Context(), room)
	if err != nil {
		sendError(w, err)
		return
	}
	for i := range result {
		result[i].Image = s.imageHandle(result[i].Image)
	}
	write(w, 200, result)
}
func (s *Server) sendChat(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Room  string `json:"room_id"`
		Text  string `json:"text"`
		Emoji string `json:"emoticon"`
	}
	if !input(w, r, &req) {
		return
	}
	if !s.configuredRoom(req.Room) {
		problem(w, 404, "room_not_configured")
		return
	}
	message := strings.TrimSpace(req.Text)
	if (message == "" && req.Emoji == "") || utf8.RuneCountInString(message) > 30 || len(req.Emoji) > 128 {
		problem(w, 400, "invalid_danmaku")
		return
	}
	if req.Emoji != "" {
		items, err := s.Bili.Emoticons(r.Context(), req.Room)
		if err != nil {
			sendError(w, err)
			return
		}
		found := false
		for _, e := range items {
			if e.Key == req.Emoji && e.Permitted == 1 {
				found = true
				break
			}
		}
		if !found {
			problem(w, 403, "emoticon_locked")
			return
		}
	}
	if err := s.Bili.Send(r.Context(), req.Room, message, req.Emoji); err != nil {
		sendError(w, err)
		return
	}
	w.WriteHeader(204)
}
