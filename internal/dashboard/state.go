package dashboard

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"echocast/internal/danmaku"
	"echocast/internal/store"
)

var ErrTransition = errors.New("invalid song request action")

type Paid struct {
	danmaku.Event
	Read bool    `json:"read"`
	Yuan float64 `json:"yuan"`
}
type Request struct {
	ID    string `json:"id"`
	Song  string `json:"song"`
	By    string `json:"by"`
	State string `json:"state"`
}
type Summary struct {
	Danmaku    int64 `json:"danmaku"`
	SuperChats int64 `json:"superchats"`
	PaidGifts  int64 `json:"paid_gifts"`
}

type Snapshot struct {
	Summary    Summary         `json:"summary"`
	Revision   uint64          `json:"revision"`
	Opened     time.Time       `json:"opened_at"`
	Chat       []danmaku.Event `json:"chat"`
	SuperChats []Paid          `json:"superchats"`
	Gifts      []Paid          `json:"gifts"`
	Entries    []danmaku.Event `json:"entries"`
	Requests   []Request       `json:"requests"`
	Gold       int64           `json:"gift_gold"`
	Online     int64           `json:"online"`
	Watched    int64           `json:"watched"`
}
type room struct {
	Snapshot
	liveStart int64
	touched   time.Time
	seen      map[string]bool
	seenOrder []string
}
type Hub struct {
	mu    sync.Mutex
	rooms map[string]*room
}

func (h *Hub) Reset() {
	h.mu.Lock()
	defer h.mu.Unlock()
	clear(h.rooms)
}
func (h *Hub) Open(id string, start time.Time) Snapshot {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.rooms == nil {
		h.rooms = map[string]*room{}
	}
	v := h.rooms[id]
	if v == nil {
		if len(h.rooms) >= 32 {
			var oldest string
			for id, r := range h.rooms {
				if oldest == "" || r.touched.Before(h.rooms[oldest].touched) {
					oldest = id
				}
			}
			delete(h.rooms, oldest)
		}
		v = &room{Snapshot: Snapshot{Opened: time.Now(), Chat: []danmaku.Event{}, SuperChats: []Paid{}, Gifts: []Paid{}, Entries: []danmaku.Event{}, Requests: []Request{}}, seen: map[string]bool{}}
		h.rooms[id] = v
	}
	if !start.IsZero() {
		next := start.Unix()
		if v.liveStart != 0 && v.liveStart != next {
			v.SuperChats = []Paid{}
			v.Gifts = []Paid{}
			v.Entries = []danmaku.Event{}
			v.Chat = []danmaku.Event{}
			v.Gold, v.Online, v.Watched = 0, 0, 0
			v.Summary = Summary{}
			v.Opened = time.Now()
			clear(v.seen)
			v.seenOrder = nil
		}
		v.liveStart = next
	}
	v.touched = time.Now()
	return clone(v.Snapshot)
}
func clone(value Snapshot) Snapshot {
	value.Chat = slices.Clone(value.Chat)
	value.SuperChats = slices.Clone(value.SuperChats)
	value.Gifts = slices.Clone(value.Gifts)
	value.Entries = slices.Clone(value.Entries)
	value.Requests = slices.Clone(value.Requests)
	return value
}
func update[T any](slice []T, value T, limit int) []T {
	if len(slice) >= limit {
		slice = append([]T{}, slice[len(slice)-limit+1:]...)
	}
	return append(slice, value)
}
func (v *room) fresh(key string) bool {
	if v.seen[key] {
		return false
	}
	v.seen[key] = true
	v.seenOrder = append(v.seenOrder, key)
	if len(v.seenOrder) > 8192 {
		delete(v.seen, v.seenOrder[0])
		v.seenOrder = v.seenOrder[1:]
	}
	return true
}
func (h *Hub) Ingest(id string, e danmaku.Event) {
	h.mu.Lock()
	defer h.mu.Unlock()
	v := h.rooms[id]
	if v == nil {
		return
	}
	v.ingest(e, false)
}
func (v *room) ingest(e danmaku.Event, backfill bool) {
	switch e.Type {
	case "DANMU_MSG":
		if e.ID != "" && !v.fresh("dm:"+e.ID) {
			return
		}
		v.Summary.Danmaku++
		v.Chat = update(v.Chat, e, 250)
	case "SUPER_CHAT_MESSAGE":
		if e.ID == "" || backfill && (v.liveStart == 0 || e.TS < v.liveStart-120) || !v.fresh("sc:"+e.ID) {
			return
		}
		v.Summary.SuperChats++
		v.SuperChats = update(v.SuperChats, Paid{Event: e, Yuan: float64(e.Coin) / 1000}, 500)
	case "SEND_GIFT", "SEND_GIFT_V2", "GUARD_BUY":
		if e.ID == "" || e.Coin <= 0 || !v.fresh("paid:"+e.ID) {
			return
		}
		v.Summary.PaidGifts++
		v.Gold += e.Coin
		v.Gifts = update(v.Gifts, Paid{Event: e, Yuan: float64(e.Coin) / 1000}, 500)
	case "INTERACT_WORD", "INTERACT_WORD_V2":
		if e.UID == "" {
			return
		}
		if e.TS == 0 {
			e.TS = time.Now().Unix()
		}
		if !v.fresh(fmt.Sprintf("entry:%s:%d", e.UID, e.TS)) {
			return
		}
		v.Entries = update(v.Entries, e, 150)
	case "ONLINE_RANK_V3", "ONLINE_RANK_COUNT":
		v.Online = e.Count
	case "WATCHED_CHANGE":
		v.Watched = e.Count
	}
}
func (h *Hub) Backfill(id string, rows []danmaku.Event) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if v := h.rooms[id]; v != nil {
		for _, e := range rows {
			v.ingest(e, true)
		}
		slices.SortStableFunc(v.SuperChats, func(a, b Paid) int {
			if a.TS < b.TS {
				return -1
			}
			if a.TS > b.TS {
				return 1
			}
			return strings.Compare(a.ID, b.ID)
		})
	}
}
func (h *Hub) Mark(id, sc string, all bool) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	v := h.rooms[id]
	if v == nil {
		return ErrTransition
	}
	for i := range v.SuperChats {
		if all || v.SuperChats[i].ID == sc {
			v.SuperChats[i].Read = true
		}
	}
	return nil
}
func (h *Hub) Queue(id string, base uint64, action, item, song, by string) (Snapshot, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	v := h.rooms[id]
	if v == nil {
		return Snapshot{}, ErrTransition
	}
	if v.Revision != base {
		return Snapshot{}, store.ErrConflict
	}
	i := slices.IndexFunc(v.Requests, func(r Request) bool { return r.ID == item })
	switch action {
	case "add":
		song = strings.TrimSpace(song)
		if song == "" || len(song) > 512 || len(by) > 160 || len(v.Requests) >= 250 {
			return Snapshot{}, ErrTransition
		}
		v.Requests = append(v.Requests, Request{ID: store.ID()[:24], Song: song, By: by, State: "pending"})
	case "approve":
		if i < 0 || v.Requests[i].State != "pending" {
			return Snapshot{}, ErrTransition
		}
		v.Requests[i].State = "approved"
	case "skip":
		if i < 0 || v.Requests[i].State == "played" || v.Requests[i].State == "skipped" {
			return Snapshot{}, ErrTransition
		}
		v.Requests[i].State = "skipped"
	case "next":
		for i := range v.Requests {
			if v.Requests[i].State == "playing" {
				v.Requests[i].State = "played"
			}
		}
		i := slices.IndexFunc(v.Requests, func(r Request) bool { return r.State == "approved" })
		if i >= 0 {
			v.Requests[i].State = "playing"
		}
	case "clear":
		v.Requests = []Request{}
	default:
		return Snapshot{}, ErrTransition
	}
	v.Revision++
	return clone(v.Snapshot), nil
}
