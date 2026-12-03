package recorder

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"echocast/internal/danmaku"
	"echocast/internal/media"
	"echocast/internal/store"
)

type Dependencies struct {
	Now      func() time.Time
	DataDir  string
	Index    *store.Document[Index]
	Settings func() (Settings, []Room)
	Root     func(string) (store.RootGrant, bool)
	Resolve  func(context.Context, Room, int) (Source, error)
	Capture  func(context.Context, Source, io.Writer) (string, error)
	Chat     func(string) (<-chan danmaku.Event, func(), error)
	Cover    func(context.Context, string, io.Writer) error
	Changed  func()
	Log      *log.Logger
	Disk     func(string) (string, uint64, error)
	Poll     time.Duration
	Meter    time.Duration
}
type session struct {
	status         Status
	ctx            context.Context
	cancel         context.CancelFunc
	cut            context.CancelFunc
	reason, volume string
	root           store.RootGrant
	stopping       bool
}
type Manager struct {
	updateBlocked bool
	scanMu        sync.Mutex
	scannedAt     time.Time
	scannedRoot   string
	scanned       map[string]StoredFragment
	dep           Dependencies
	ctx           context.Context
	cancel        context.CancelFunc
	mu            sync.Mutex
	active        map[string]*session
	state         map[string]Status
	suppressed    map[string]bool
	wait          sync.WaitGroup
	closed        bool
	seek          media.SeekCache
	hooks         chan hook
	logs          []LogEntry
}
type hook struct {
	cfg   Settings
	event string
	frag  Fragment
}
type LogEntry struct {
	At    time.Time `json:"at"`
	Room  string    `json:"room_id,omitempty"`
	Event string    `json:"event"`
}

func New(ctx context.Context, d Dependencies) *Manager {
	ctx, cancel := context.WithCancel(ctx)
	if d.Now == nil {
		d.Now = time.Now
	}
	if d.Disk == nil {
		d.Disk = store.Disk
	}
	if d.Poll == 0 {
		d.Poll = 12 * time.Second
	}
	if d.Meter == 0 {
		d.Meter = time.Second
	}
	m := &Manager{dep: d, ctx: ctx, cancel: cancel, active: map[string]*session{}, state: map[string]Status{}, suppressed: map[string]bool{}, hooks: make(chan hook, 32)}
	return m
}
func (m *Manager) Run() {
	m.recover()
	m.wait.Go(m.monitor)
	m.wait.Go(func() {
		for {
			select {
			case <-m.ctx.Done():
				return
			case h := <-m.hooks:
				if err := SendWebhook(m.ctx, h.cfg, h.event, h.frag); err != nil && m.ctx.Err() == nil {
					m.note(h.frag.Room, "webhook_failed")
				}
			}
		}
	})
}
func (m *Manager) Close() {
	m.mu.Lock()
	if !m.closed {
		m.closed = true
		for _, s := range m.active {
			m.stop(s, "shutdown")
		}
		m.cancel()
	}
	m.mu.Unlock()
	m.wait.Wait()
}
func (m *Manager) Hold() bool {
	m.mu.Lock()
	busy := len(m.active) > 0
	m.mu.Unlock()
	if busy {
		return true
	}
	cfg, rooms := m.dep.Settings()
	return cfg.Auto && cfg.KeepAlive && slices.ContainsFunc(rooms, func(r Room) bool { return r.Auto })
}
func (m *Manager) Status() []Status {
	cfg, rooms := m.dep.Settings()
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Status, 0, len(rooms))
	for _, room := range rooms {
		status := m.state[room.ID]
		if active := m.active[room.ID]; active != nil {
			status = active.status
		}
		status.Room = room
		if status.State == "" {
			status.State = "idle"
			if cfg.Auto && room.Auto && !m.suppressed[room.ID] {
				status.State = "waiting"
			}
		}
		out = append(out, status)
	}
	return out
}
func (m *Manager) Logs() []LogEntry { m.mu.Lock(); defer m.mu.Unlock(); return slices.Clone(m.logs) }
func (m *Manager) note(room, event string) {
	m.mu.Lock()
	m.logs = append(m.logs, LogEntry{time.Now(), room, event})
	if len(m.logs) > 250 {
		m.logs = append([]LogEntry(nil), m.logs[len(m.logs)-200:]...)
	}
	m.mu.Unlock()
	if m.dep.Log != nil {
		m.dep.Log.Print("recorder_" + event)
	}
}
func (m *Manager) notify() {
	if m.dep.Changed != nil {
		m.dep.Changed()
	}
}
func (m *Manager) Start(room Room, automated bool) error {
	cfg, _ := m.dep.Settings()
	root, ok := m.dep.Root(cfg.Root)
	if !ok {
		return store.ErrRoot
	}
	volume, avail, err := m.dep.Disk(root.Path)
	if err != nil {
		return err
	}
	m.mu.Lock()
	if m.closed || m.updateBlocked {
		m.mu.Unlock()
		return context.Canceled
	}
	if _, ok := m.active[room.ID]; ok {
		m.mu.Unlock()
		return nil
	}
	count := 0
	for _, active := range m.active {
		if active.volume == volume {
			count++
		}
	}
	if len(m.active) >= cfg.Max || avail < uint64(cfg.ReserveMB+128*(count+1))<<20 {
		m.mu.Unlock()
		return ErrBusy
	}
	if automated && m.suppressed[room.ID] {
		m.mu.Unlock()
		return nil
	}
	delete(m.suppressed, room.ID)
	ctx, cancel := context.WithCancel(m.ctx)
	s := &session{status: Status{Room: room, State: "starting", Started: time.Now()}, volume: volume, ctx: ctx, cancel: cancel, root: root}
	m.active[room.ID] = s
	m.wait.Go(func() { m.record(s) })
	m.mu.Unlock()
	m.notify()
	return nil
}
func (m *Manager) stop(s *session, reason string) {
	if s.stopping {
		return
	}
	s.stopping = true
	s.reason = reason
	s.status.State = "finalizing"
	if s.cut != nil {
		s.cut()
	}
	s.cancel()
}
func (m *Manager) Stop(room string) bool {
	m.mu.Lock()
	s := m.active[room]
	m.suppressed[room] = true
	if s != nil {
		m.stop(s, "stopped")
	}
	m.mu.Unlock()
	if s != nil {
		m.notify()
	}
	return s != nil
}
func (m *Manager) Split(room string) bool {
	m.mu.Lock()
	s := m.active[room]
	accepted := s != nil && !s.stopping && s.cut != nil
	if accepted && s.reason == "" {
		s.reason = "manual_split"
		s.cut()
	}
	m.mu.Unlock()
	return accepted
}
func (m *Manager) monitor() {
	ticker := time.NewTicker(m.dep.Poll)
	defer ticker.Stop()
	for {
		cfg, rooms := m.dep.Settings()
		if cfg.Auto {
			for _, room := range rooms {
				if m.ctx.Err() != nil {
					return
				}
				if !room.Auto {
					continue
				}
				m.mu.Lock()
				active := m.active[room.ID] != nil
				m.mu.Unlock()
				if active {
					continue
				}
				ctx, cancel := context.WithTimeout(m.ctx, 6*time.Second)
				source, err := m.dep.Resolve(ctx, room, 0)
				cancel()
				if err == nil {
					if source.Live {
						m.Start(room, true)
					} else {
						m.mu.Lock()
						delete(m.suppressed, room.ID)
						m.state[room.ID] = Status{Room: room, State: "waiting"}
						m.mu.Unlock()
					}
				}
			}
		}
		select {
		case <-m.ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
func (m *Manager) record(s *session) {
	room := s.status.Room
	last := ""
	defer func() {
		s.cancel()
		m.mu.Lock()
		delete(m.active, room.ID)
		if s.reason != "" {
			last = s.reason
		}
		m.state[room.ID] = Status{Room: room, State: "idle", Reason: last}
		if last == "disk_pressure" {
			m.suppressed[room.ID] = true
		}
		m.mu.Unlock()
		m.notify()
	}()
	for failures, attempt := 0, 0; s.ctx.Err() == nil; {
		cfg, _ := m.dep.Settings()
		cfg.Root = s.root.ID
		ctx, cancel := context.WithTimeout(s.ctx, 20*time.Second)
		source, err := m.dep.Resolve(ctx, room, attempt)
		cancel()
		if s.ctx.Err() != nil {
			return
		}
		if err == nil && !source.Live {
			last = "offline"
			return
		}
		if err == nil && cfg.SkipPattern != "" {
			pattern, _ := regexp.Compile(cfg.SkipPattern)
			if pattern != nil && pattern.MatchString(source.Title) {
				last = "title_skipped"
				return
			}
		}
		if err == nil {
			last, err = m.fragment(s, cfg, room, source)
			if s.ctx.Err() != nil {
				return
			}
			if err == nil {
				// A playable, successfully closed fragment ends a streak of failed
				// attempts, including when the upstream ends before a planned split.
				failures = 0
				if strings.HasSuffix(last, "_split") {
					continue
				}
			} else if last == "stream_ended" {
				attempt++
			}
		}
		if err != nil || last == "stream_ended" {
			failures++
			if failures >= 6 {
				last = "retry_exhausted"
				return
			}
			m.note(room.ID, "capture_retry")
			m.mu.Lock()
			s.status.State = "waiting"
			s.status.Reason = last
			m.mu.Unlock()
			m.notify()
			timer := time.NewTimer(time.Duration(min(60, 1<<failures)) * time.Second)
			select {
			case <-s.ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
			continue
		}
		return
	}
}
func (m *Manager) reserve(s *session, cfg Settings, room Room, source Source) (StoredFragment, error) {
	var item StoredFragment
	m.mu.Lock()
	rec := s.status.RecordingID
	m.mu.Unlock()
	_, err := m.dep.Index.Edit(func(d *Index) error {
		if rec == 0 {
			d.NextRecording++
			rec = d.NextRecording
		}
		d.NextFragment++
		relative, err := RenderTemplate(cfg, room, source.Title, time.Now(), d.NextFragment)
		if err != nil {
			return err
		}
		id := store.ID()[:32]
		item = StoredFragment{Fragment: Fragment{ID: id, RecordingID: rec, FragmentID: d.NextFragment, Room: room.ID, Title: source.Title,
			Started: m.dep.Now(), State: "writing", SidecarState: "opening"}, RootPathID: cfg.Root, RelativeDir: path.Dir(relative), Basename: path.Base(relative),
			MediaName: "." + id + ".flv.part", SidecarName: "." + id + ".xml.part"}
		if d.Fragments == nil {
			d.Fragments = map[string]StoredFragment{}
		}
		d.Fragments[id] = item
		return nil
	})
	if err == nil {
		m.mu.Lock()
		s.status.RecordingID = rec
		s.status.FragmentID = item.FragmentID
		m.mu.Unlock()
	}
	return item, err
}
func (m *Manager) fragment(s *session, cfg Settings, room Room, source Source) (string, error) {
	root := s.root
	item, err := m.reserve(s, cfg, room, source)
	if err != nil {
		return "index_failed", err
	}
	directory, err := root.Output(m.dep.DataDir, item.RelativeDir, true)
	if err != nil {
		m.markFailed(item, "root_unavailable")
		return "root_unavailable", err
	}
	defer directory.Close()
	f, err := directory.OpenFile(item.MediaName, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		m.markFailed(item, "open_failed")
		return "open_failed", err
	}
	ctx, cancel := context.WithCancel(s.ctx)
	defer cancel()
	m.mu.Lock()
	if s.stopping {
		cancel()
	}
	s.cut = cancel
	if !s.stopping {
		s.reason = ""
		s.status.State = "recording"
		s.status.Title = source.Title
		s.status.Started = item.Started
	}
	m.mu.Unlock()
	m.notify()
	m.note(room.ID, "fragment_started")
	if cfg.Webhook != "" {
		m.enqueue(hook{cfg, "RecordingStarted", item.Fragment})
	}
	chatDone := make(chan string, 1)
	go func() { chatDone <- m.sidecar(ctx, directory, item) }()
	metered := make(chan struct{})
	go func() { defer close(metered); m.measure(ctx, s, cfg, source, root, f, item.Started) }()
	finalization, err := m.dep.Capture(ctx, source, f)
	cancel()
	<-metered
	item.SidecarState = <-chatDone
	item.Finalization = finalization
	syncErr := f.Sync()
	size, _ := f.Stat()
	f.Close()
	m.mu.Lock()
	reason := s.reason
	s.cut = nil
	if !s.stopping {
		s.status.State = "finalizing"
	}
	m.mu.Unlock()
	if reason == "" {
		reason = "stream_ended"
	}
	if size == nil || size.Size() == 0 {
		directory.Remove(item.MediaName)
		directory.Remove(item.SidecarName)
		m.markFailed(item, reason)
		return reason, errors.New("empty recording")
	}
	if syncErr != nil {
		m.markFailed(item, "sync_failed")
		return reason, syncErr
	}
	if _, publishErr := m.publish(directory, item, reason); publishErr != nil {
		m.note(room.ID, "publish_failed")
		return reason, publishErr
	}
	if cfg.Cover && source.Cover != "" && m.dep.Cover != nil && m.ctx.Err() == nil {
		m.cover(directory, item, source.Cover)
	}
	if ctx.Err() != nil && reason != "stream_ended" {
		return reason, nil
	}
	return reason, err
}
func (m *Manager) measure(ctx context.Context, s *session, cfg Settings, source Source, root store.RootGrant, f *os.File, start time.Time) {
	meter := time.NewTicker(m.dep.Meter)
	title := time.NewTicker(m.dep.Poll)
	defer meter.Stop()
	defer title.Stop()
	cut := func(reason string, stop bool) {
		m.mu.Lock()
		defer m.mu.Unlock()
		if s.stopping || s.reason != "" || s.cut == nil {
			return
		}
		if stop {
			m.stop(s, reason)
			return
		}
		s.reason = reason
		s.cut()
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-meter.C:
			_, available, err := m.dep.Disk(root.Path)
			if err != nil || available < uint64(cfg.LowMB)<<20 {
				cut("disk_pressure", true)
				return
			}
			if cfg.SplitSec > 0 && time.Since(start) >= time.Duration(cfg.SplitSec)*time.Second {
				cut("duration_split", false)
				return
			}
			info, err := f.Stat()
			if err == nil && cfg.SplitMB > 0 && info.Size() >= int64(cfg.SplitMB)<<20 {
				cut("size_split", false)
				return
			}
		case <-title.C:
			if !cfg.SplitTitle {
				continue
			}
			inspect, cancel := context.WithTimeout(ctx, 4*time.Second)
			current, err := m.dep.Resolve(inspect, s.status.Room, 0)
			cancel()
			if err == nil && current.Live && current.Title != "" && current.Title != source.Title {
				cut("title_split", false)
				return
			}
		}
	}
}
func (m *Manager) sidecar(ctx context.Context, root *os.Root, item StoredFragment) string {
	f, err := root.OpenFile(item.SidecarName, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return "unavailable"
	}
	defer f.Close()
	if _, err := io.WriteString(f, "<?xml version=\"1.0\" encoding=\"UTF-8\"?><i>\n"); err != nil {
		return "incomplete"
	}
	status := "complete"
	defer func() { io.WriteString(f, "</i>\n"); f.Sync() }()
	events, stop, err := m.dep.Chat(item.Room)
	if err != nil {
		return "unavailable"
	}
	defer stop()
	flush := time.NewTicker(2 * time.Second)
	defer flush.Stop()
	bytes := 0
	for {
		select {
		case <-ctx.Done():
			return status
		case <-flush.C:
			if f.Sync() != nil {
				return "incomplete"
			}
		case e, ok := <-events:
			if !ok {
				return "disconnected"
			}
			if e.Type == "connection_error" {
				status = "partial"
				continue
			}
			if e.Type != "DANMU_MSG" || e.Text == "" {
				continue
			}
			ms := max(0, m.dep.Now().Sub(item.Started).Milliseconds())
			node := struct {
				XMLName xml.Name `xml:"d"`
				Params  string   `xml:"p,attr"`
				Text    string   `xml:",chardata"`
			}{Params: fmt.Sprintf("%.3f,1,25,%d,0,0,0,0", float64(ms)/1000, e.Color), Text: e.Text}
			data, err := xml.Marshal(node)
			if err != nil {
				continue
			}
			bytes += len(data) + 1
			if bytes >= 4<<20-8192 {
				return "bounded"
			}
			if _, err := f.Write(append(data, '\n')); err != nil {
				return "incomplete"
			}
		}
	}
}
func (m *Manager) markFailed(item StoredFragment, reason string) {
	item.State = "failed"
	item.Reason = reason
	m.dep.Index.Edit(func(idx *Index) error { idx.Fragments[item.ID] = item; return nil })
}
func (m *Manager) publish(dir *os.Root, item StoredFragment, reason string) (StoredFragment, error) {
	// Canonical names contain the durable fragment sequence and an opaque suffix.
	// Recovery can find a file published just before the index transaction.
	base := fmt.Sprintf("%s-%d-%s", item.Basename, item.FragmentID, item.ID[:8])
	name := base + ".flv"
	f, err := dir.Open(item.MediaName)
	if errors.Is(err, os.ErrNotExist) {
		f, err = dir.Open(name)
	}
	if err != nil {
		return item, err
	}
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return item, err
	}
	idx, err := media.IndexFLV(f, info.Size())
	f.Close()
	if err != nil {
		m.markFailed(item, "invalid_media")
		return item, err
	}
	if _, err := dir.Stat(item.MediaName); err == nil {
		// If a crash left both links, finish the existing publication.
		if prior, err := dir.Stat(name); err == nil && os.SameFile(info, prior) {
			dir.Remove(item.MediaName)
		} else {
			name, err = store.Publish(dir, item.MediaName, name)
			if err != nil {
				return item, err
			}
		}
	}
	side := strings.TrimSuffix(name, ".flv") + ".xml"
	if _, err := dir.Stat(item.SidecarName); err == nil {
		if out, err := store.Publish(dir, item.SidecarName, side); err == nil {
			side = out
		} else {
			item.SidecarState = "incomplete"
		}
	}
	if _, err := dir.Stat(side); err != nil {
		side = ""
		item.SidecarState = "unavailable"
	}
	item.Name, item.MediaName, item.SidecarName = name, name, side
	item.Container = "flv"
	item.State, item.Reason = "published", reason
	if item.Finalization == "graceful_q" {
		item.State = "finalized"
	}
	item.Bytes = info.Size()
	item.OriginMS = idx.OriginMS(0)
	item.DurationMS = idx.DurationMS
	_, err = m.dep.Index.Edit(func(d *Index) error { d.Fragments[item.ID] = item; return nil })
	if err == nil {
		m.note(item.Room, "fragment_finalized")
		cfg, _ := m.dep.Settings()
		if cfg.Webhook != "" {
			m.enqueue(hook{cfg, "RecordingFinished", item.Fragment})
		}
	}
	return item, err
}
func (m *Manager) cover(dir *os.Root, item StoredFragment, url string) {
	ctx, cancel := context.WithTimeout(m.ctx, 4*time.Second)
	defer cancel()
	stage := "." + item.ID + ".cover.part"
	out, err := dir.OpenFile(stage, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return
	}
	defer dir.Remove(stage)
	err = m.dep.Cover(ctx, url, out)
	if err == nil {
		err = out.Sync()
	}
	out.Close()
	if err == nil {
		store.Publish(dir, stage, item.Basename+"-"+fmt.Sprint(item.FragmentID)+".jpg")
	}
}
func (m *Manager) enqueue(h hook) {
	select {
	case m.hooks <- h:
	default:
		m.note(h.frag.Room, "webhook_queue_full")
	}
}
func (m *Manager) recover() {
	for _, item := range m.dep.Index.Read().Fragments {
		if item.State != "writing" {
			continue
		}
		root, ok := m.dep.Root(item.RootPathID)
		if !ok {
			continue
		}
		dir, err := root.Output(m.dep.DataDir, item.RelativeDir, false)
		if err != nil {
			continue
		}
		item.SidecarState = "recovered"
		if _, err := m.publish(dir, item, "interrupted"); err != nil {
			m.markFailed(item, "interrupted_unplayable")
		}
		dir.Close()
	}
}

// BlockForUpdate atomically refuses a restart during capture or finalization
// and prevents any new admissions between the check and ordered shutdown.
func (m *Manager) BlockForUpdate() (func(), bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || m.updateBlocked || len(m.active) != 0 {
		return nil, false
	}
	m.updateBlocked = true
	return func() { m.mu.Lock(); m.updateBlocked = false; m.mu.Unlock() }, true
}
func (m *Manager) ActiveCount() int { m.mu.Lock(); defer m.mu.Unlock(); return len(m.active) }
