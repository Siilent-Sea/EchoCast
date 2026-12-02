package server

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"echocast/internal/danmaku"
	"echocast/internal/radio"
	"echocast/internal/segments"
	"github.com/gorilla/websocket"
)

type message struct {
	generation *uint64
	Topic      string `json:"topic"`
	Data       any    `json:"data"`
}
type eventClient struct {
	conn   *websocket.Conn
	queue  chan message
	topics map[string]bool
	owner  bool
}
type events struct {
	server  *Server
	mu      sync.Mutex
	clients map[*eventClient]bool
	timer   *time.Timer
	epoch   uint64
	closed  bool
	drops   atomic.Uint64
}

func newEvents(s *Server) *events {
	e := &events{server: s, clients: map[*eventClient]bool{}}
	e.arm(60 * time.Second)
	return e
}
func (e *events) arm(delay time.Duration) {
	e.epoch++
	epoch := e.epoch
	if e.timer != nil {
		e.timer.Stop()
	}
	if !e.server.cfg.AutoExit || e.server.cfg.LAN || e.closed {
		return
	}
	e.timer = time.AfterFunc(delay, func() {
		e.mu.Lock()
		valid := !e.closed && len(e.clients) == 0 && e.epoch == epoch
		if valid && (e.server.ff.Recording() || e.server.tray != nil && e.server.tray.Active() || e.server.recorder != nil && e.server.recorder.Hold()) {
			e.arm(15 * time.Second)
			valid = false
		}
		e.mu.Unlock()
		if valid && e.server.cfg.Shutdown != nil {
			e.server.cfg.Shutdown()
		}
	})
}
func (e *events) close() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.closed = true
	if e.timer != nil {
		e.timer.Stop()
	}
	for c := range e.clients {
		c.conn.Close()
	}
}
func (e *events) publish(topic string, data any) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for c := range e.clients {
		if c.topics[topic] {
			if job, ok := data.(segments.Job); ok && (job.Generation != e.server.Bili.Generation() || job.Ref.Kind == "local_recording" && !c.owner) {
				continue
			}
			e.deliver(c, message{Topic: topic, Data: data})
		}
	}
}
func (e *events) deliver(c *eventClient, m message) {
	select {
	case c.queue <- m:
	default:
		e.drops.Add(1)
	}
}
func (e *events) serve(w http.ResponseWriter, r *http.Request) {
	if !websocket.IsWebSocketUpgrade(r) {
		problem(w, 400, "websocket_required")
		return
	}
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer conn.Close()
	c := &eventClient{conn: conn, queue: make(chan message, 128), topics: map[string]bool{}, owner: owner(r)}
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return
	}
	e.clients[c] = true
	e.epoch++
	if e.timer != nil {
		e.timer.Stop()
	}
	e.mu.Unlock()
	defer func() {
		e.mu.Lock()
		defer e.mu.Unlock()
		delete(e.clients, c)
		if len(e.clients) == 0 {
			e.arm(15 * time.Second)
		}
	}()
	ctx, cancel := context.WithCancel(e.server.ctx)
	defer cancel()
	conn.SetReadLimit(4096)
	conn.SetReadDeadline(time.Now().Add(55 * time.Second))
	conn.SetPongHandler(func(string) error { return conn.SetReadDeadline(time.Now().Add(55 * time.Second)) })
	requests := make(chan []string, 4)
	go func() {
		defer cancel()
		for {
			var req struct {
				Topics []string `json:"topics"`
			}
			if conn.ReadJSON(&req) != nil {
				return
			}
			select {
			case requests <- req.Topics:
			case <-ctx.Done():
				return
			}
		}
	}()
	type subscription struct {
		stop   func()
		active *atomic.Bool
	}
	subs := map[string]subscription{}
	released := make(chan *atomic.Bool, 18)
	detach := func(topic string) {
		sub := subs[topic]
		sub.active.Store(false)
		sub.stop()
		delete(subs, topic)
	}
	defer func() {
		for topic := range subs {
			detach(topic)
		}
	}()
	ticker := time.NewTicker(20 * time.Second)
	defer ticker.Stop()
	writeMessage := func(m message) bool {
		conn.SetWriteDeadline(time.Now().Add(12 * time.Second))
		return conn.WriteJSON(m) == nil
	}
	if !writeMessage(message{Topic: "presence", Data: map[string]bool{"connected": true}}) {
		return
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if conn.WriteControl(websocket.PingMessage, nil, time.Now().Add(5*time.Second)) != nil {
				return
			}
		case dead := <-released:
			for topic, sub := range subs {
				if dead == sub.active {
					detach(topic)
					break
				}
			}
		case topics := <-requests:
			permitted := map[string]bool{}
			for _, topic := range topics[:min(len(topics), 18)] {
				permitted[topic] = true
			}
			for topic := range subs {
				if !permitted[topic] {
					detach(topic)
				}
			}
			allowed := map[string]bool{}
			for _, topic := range topics[:min(len(topics), 18)] {
				if topic == "jobs" || topic == "live_status" || topic == "catalog" || topic == "recorder" || topic == "account" || topic == "media_tools" {
					allowed[topic] = true
					continue
				}
				room, ok := strings.CutPrefix(topic, "danmaku:")
				overlay := false
				if !ok {
					room, ok = strings.CutPrefix(topic, "overlay:")
					overlay = ok
				}
				statusOnly := !ok
				if statusOnly {
					room, ok = strings.CutPrefix(topic, "room_status:")
				}
				if !ok || !radio.Positive(room) {
					continue
				}
				allowed[topic] = true
				if _, exists := subs[topic]; exists {
					continue
				}
				if !e.server.allowedRoom(room) {
					e.deliver(c, message{Topic: topic, Data: map[string]string{"type": "room_not_configured"}})
					continue
				}
				generation := e.server.Bili.Generation()
				key := danmaku.Key{Room: room, Gen: generation}
				subscribe := func() (<-chan danmaku.Event, func(), error) { return e.server.dm.Subscribe(key, false) }
				if overlay {
					subscribe = func() (<-chan danmaku.Event, func(), error) { return e.server.dm.Overlay(key) }
				}
				events, stop, err := subscribe()
				if err != nil {
					e.deliver(c, message{Topic: topic, Data: map[string]string{"type": "room_capacity"}})
					continue
				}
				active := new(atomic.Bool)
				active.Store(true)
				subs[topic] = subscription{stop, active}
				go func(topic string) {
					defer func() {
						select {
						case released <- active:
						case <-ctx.Done():
						}
					}()
					for event := range events {
						if !active.Load() || generation != e.server.Bili.Generation() {
							return
						}
						if event.Type == "LIVE" || event.Type == "PREPARING" {
							e.publish("live_status", map[string]any{"room_id": room, "live_status": event.Type == "LIVE"})
						}
						if statusOnly && event.Type != "LIVE" && event.Type != "PREPARING" && event.Type != "WATCHED_CHANGE" && event.Type != "popularity" {
							continue
						}
						if event.Image != "" {
							event.Image = e.server.imageHandle(event.Image)
						}
						e.deliver(c, message{generation: &generation, Topic: topic, Data: event})
					}
				}(topic)
			}
			for topic := range subs {
				if !allowed[topic] {
					detach(topic)
				}
			}
			e.mu.Lock()
			c.topics = allowed
			e.mu.Unlock()
		case m := <-c.queue:
			if m.generation != nil && (e.server.Bili.Generation() != *m.generation || subs[m.Topic].active == nil && !isCapacity(m.Data)) {
				continue
			}
			if m.Topic == "account" {
				for topic := range subs {
					detach(topic)
				}
			}
			if !writeMessage(m) {
				return
			}
		}
	}
}

func isCapacity(value any) bool {
	e, ok := value.(danmaku.Event)
	return ok && e.Type == "room_capacity"
}
