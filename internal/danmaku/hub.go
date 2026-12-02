package danmaku

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"echocast/internal/bili"
	"echocast/internal/media"
	"github.com/gorilla/websocket"
)

var ErrCapacity = errors.New("six live chat rooms are already active")

type Key struct {
	Room  string
	Gen   uint64
	Guest bool
}
type subscriber struct {
	ch       chan Event
	priority bool
	overlay  bool
}
type worker struct {
	cancel  context.CancelFunc
	members map[*subscriber]bool
	started time.Time
	linger  *time.Timer
}
type Hub struct {
	observe func(string, Event)
	dialer  websocket.Dialer
	dial    func(context.Context, string, http.Header) (*websocket.Conn, *http.Response, error)
	ctx     context.Context
	client  *bili.Client
	mu      sync.Mutex
	rooms   map[Key]*worker
	wait    sync.WaitGroup
	closed  bool
	Drops   atomic.Uint64
}

func New(ctx context.Context, c *bili.Client) *Hub {
	return &Hub{ctx: ctx, client: c, rooms: map[Key]*worker{}, dialer: websocket.Dialer{HandshakeTimeout: 8 * time.Second, NetDialContext: media.NewDialer()}}
}
func (h *Hub) Observe(fn func(string, Event)) { h.observe = fn }
func (h *Hub) UseDialer(dial func(context.Context, string, http.Header) (*websocket.Conn, *http.Response, error)) {
	h.dial = dial
}
func (h *Hub) stop(key Key, w *worker) {
	delete(h.rooms, key)
	if w.linger != nil {
		w.linger.Stop()
	}
	w.cancel()
	for sub := range w.members {
		close(sub.ch)
	}
	clear(w.members)
}
func (h *Hub) Reset() {
	h.mu.Lock()
	defer h.mu.Unlock()
	for key, w := range h.rooms {
		if !key.Guest {
			h.stop(key, w)
		}
	}
}
func (h *Hub) Close() {
	h.mu.Lock()
	h.closed = true
	for key, w := range h.rooms {
		h.stop(key, w)
	}
	h.mu.Unlock()
	h.wait.Wait()
}
func (h *Hub) Subscribe(key Key, priority bool) (<-chan Event, func(), error) {
	return h.subscribe(key, priority, false)
}
func (h *Hub) Overlay(key Key) (<-chan Event, func(), error) { return h.subscribe(key, false, true) }
func (h *Hub) subscribe(key Key, priority, overlay bool) (<-chan Event, func(), error) {
	if priority || h.client.Cred.Read().Session == "" {
		key.Guest = true
		key.Gen = 0
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed || !key.Guest && key.Gen != h.client.Generation() {
		return nil, nil, context.Canceled
	}
	w := h.rooms[key]
	if w == nil {
		if len(h.rooms) >= 6 {
			if !priority {
				return nil, nil, ErrCapacity
			}
			var oldest *worker
			var chosen Key
			oldestOverlay := false
			for k, candidate := range h.rooms {
				protected := false
				hasOverlay := len(candidate.members) == 0
				for sub := range candidate.members {
					protected = protected || sub.priority
					hasOverlay = hasOverlay || sub.overlay
				}
				if !protected && (oldest == nil || hasOverlay && !oldestOverlay || hasOverlay == oldestOverlay && candidate.started.Before(oldest.started)) {
					oldest, chosen, oldestOverlay = candidate, k, hasOverlay
				}
			}
			if oldest != nil {
				for sub := range oldest.members {
					select {
					case sub.ch <- Event{Type: "room_capacity"}:
					default:
					}
				}
				h.stop(chosen, oldest)
			}
		}
		ctx, cancel := context.WithCancel(h.ctx)
		w = &worker{cancel: cancel, members: map[*subscriber]bool{}, started: time.Now()}
		h.rooms[key] = w
		h.wait.Add(1)
		go func() {
			defer h.wait.Done()
			h.run(ctx, key, w)
		}()
	}
	if w.linger != nil {
		w.linger.Stop()
		w.linger = nil
	}
	sub := &subscriber{ch: make(chan Event, 128), priority: priority, overlay: overlay}
	w.members[sub] = true
	return sub.ch, func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		if !w.members[sub] {
			return
		}
		delete(w.members, sub)
		close(sub.ch)
		if len(w.members) == 0 {
			w.linger = time.AfterFunc(7*time.Second, func() {
				h.mu.Lock()
				defer h.mu.Unlock()
				if h.rooms[key] == w && len(w.members) == 0 {
					h.stop(key, w)
				}
			})
		}
	}, nil
}
func (h *Hub) publish(key Key, w *worker, event Event) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.rooms[key] != w || !key.Guest && key.Gen != h.client.Generation() {
		return
	}
	if h.observe != nil {
		h.observe(key.Room, event)
	}
	for sub := range w.members {
		select {
		case sub.ch <- event:
		default:
			h.Drops.Add(1)
		}
	}
}
func (h *Hub) run(ctx context.Context, key Key, w *worker) {
	seen := map[string]bool{}
	for attempt := 0; ctx.Err() == nil; attempt++ {
		err := h.connect(ctx, key, func(e Event) {
			if e.ID != "" {
				k := e.Type + ":" + e.ID
				if seen[k] {
					return
				}
				if len(seen) >= 4096 {
					clear(seen)
				}
				seen[k] = true
			}
			h.publish(key, w, e)
		})
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			h.publish(key, w, Event{Type: "connection_error"})
		}
		timer := time.NewTimer(time.Duration(min(30, 2<<min(attempt, 4))) * time.Second)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}
func (h *Hub) connect(ctx context.Context, key Key, emit func(Event)) error {
	var info struct {
		Token string `json:"token"`
		Hosts []struct {
			Host string `json:"host"`
			Port int    `json:"wss_port"`
		} `json:"host_list"`
	}
	query := url.Values{"id": {key.Room}, "type": {"0"}}
	get := h.client.Get
	if key.Guest {
		get = h.client.GuestGet
	}
	err := get(ctx, bili.Live, "/xlive/web-room/v1/index/getDanmuInfo", query, true, &info)
	if err != nil {
		return err
	}
	a, err := h.client.Identity(ctx)
	if err != nil || !key.Guest && a.AccountGen != key.Gen {
		return context.Canceled
	}
	uid := json.Number("0")
	if !key.Guest && a.Session != "" {
		account, err := h.client.Account(ctx)
		if err != nil {
			return err
		}
		uid = account.UID
	}
	room, err := strconv.ParseUint(key.Room, 10, 64)
	if err != nil || info.Token == "" {
		return ErrWire
	}
	header := http.Header{"Origin": []string{"https://live.bilibili.com"}, "User-Agent": []string{bili.UA}}
	if value := h.client.Cookies(a, key.Guest || a.Session == ""); value != "" {
		header.Set("Cookie", value)
	}
	dial := h.dial
	if dial == nil {
		dial = h.dialer.DialContext
	}
	var conn *websocket.Conn
	for _, entry := range info.Hosts {
		host := strings.ToLower(entry.Host)
		if !strings.HasSuffix(host, ".bilibili.com") || strings.ContainsAny(host, "/\\:@") || entry.Port < 1 || entry.Port > 65535 {
			continue
		}
		var res *http.Response
		conn, res, err = dial(ctx, "wss://"+net.JoinHostPort(host, strconv.Itoa(entry.Port))+"/sub", header)
		if res != nil && err != nil {
			res.Body.Close()
		}
		if err == nil {
			break
		}
	}
	if conn == nil {
		return errors.New("Bilibili chat endpoint unavailable")
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	auth, _ := json.Marshal(map[string]any{"uid": uid, "roomid": room, "protover": 2, "buvid": a.Buvid3, "platform": "web", "type": 2, "key": info.Token})
	conn.SetReadLimit(wireLimit)
	conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
	if err := conn.WriteMessage(websocket.BinaryMessage, Packet(7, auth)); err != nil {
		return err
	}
	heartbeatDone := make(chan struct{})
	heartbeatExit := make(chan struct{})
	defer func() { close(heartbeatDone); conn.Close(); <-heartbeatExit }()
	go func() {
		defer close(heartbeatExit)
		tick := time.NewTicker(28 * time.Second)
		defer tick.Stop()
		for {
			conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
			if conn.WriteMessage(websocket.BinaryMessage, Packet(2, []byte("[object Object]"))) != nil {
				conn.Close()
				return
			}
			select {
			case <-ctx.Done():
				return
			case <-heartbeatDone:
				return
			case <-tick.C:
			}
		}
	}()
	for {
		conn.SetReadDeadline(time.Now().Add(65 * time.Second))
		typ, body, err := conn.ReadMessage()
		if err != nil {
			return err
		}
		if typ != websocket.BinaryMessage {
			continue
		}
		events, err := Decode(body)
		if err != nil {
			return err
		}
		for _, event := range events {
			emit(event)
		}
	}
}
