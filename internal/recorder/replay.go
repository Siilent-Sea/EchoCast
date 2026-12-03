package recorder

import (
	"context"
	"crypto/sha256"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"slices"
	"strings"
	"time"

	"echocast/internal/danmaku"
	"echocast/internal/media"
	"echocast/internal/store"
)

func (m *Manager) Scan(ctx context.Context) {
	m.scanMu.Lock()
	defer m.scanMu.Unlock()
	cfg, _ := m.dep.Settings()
	if cfg.Root == m.scannedRoot && time.Since(m.scannedAt) < 15*time.Second {
		return
	}
	m.scannedRoot, m.scannedAt = cfg.Root, time.Now()
	m.scanned = map[string]StoredFragment{}
	grant, ok := m.dep.Root(cfg.Root)
	if !ok {
		return
	}
	root, err := grant.ReadDirectory(m.dep.DataDir)
	if err != nil {
		return
	}
	defer root.Close()
	known := map[string]bool{}
	snapshot := m.dep.Index.Read()
	for _, item := range snapshot.Fragments {
		if item.RootPathID == grant.ID {
			known[path.Join(item.RelativeDir, item.MediaName)] = true
		}
	}
	indexedMP4 := map[string]LocalFile{}
	for _, item := range snapshot.Files {
		if item.Root == grant.ID && strings.EqualFold(path.Ext(item.Relative), ".mp4") {
			indexedMP4[item.Relative] = item
		}
	}
	visited := 0
	fs.WalkDir(root.FS(), ".", func(rel string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return fs.SkipAll
		}
		if err != nil {
			return nil
		}
		visited++
		if visited > 20000 || len(m.scanned) >= 2000 {
			return fs.SkipAll
		}
		if d.IsDir() {
			if rel != "." && strings.HasPrefix(d.Name(), ".") {
				return fs.SkipDir
			}
			return nil
		}
		if known[rel] || !d.Type().IsRegular() || strings.HasPrefix(d.Name(), ".") {
			return nil
		}
		container := strings.TrimPrefix(strings.ToLower(path.Ext(rel)), ".")
		if container != "flv" && container != "mp4" {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		id := fmt.Sprintf("%x", sha256.Sum256(fmt.Appendf(nil, "%s:%s:%d:%d", grant.ID, rel, info.Size(), info.ModTime().UnixNano())))[:32]
		if old, ok := indexedMP4[rel]; ok && old.Size == info.Size() && old.Modified == info.ModTime().UnixNano() {
			id = old.Ref.RecordingID
		}
		item := StoredFragment{RootPathID: grant.ID, RelativeDir: path.Dir(rel), MediaName: d.Name(),
			Fragment: Fragment{ID: id, Name: d.Name(), State: "published", SidecarState: "unavailable", Started: info.ModTime(), Bytes: info.Size(), Container: container}}
		if container == "flv" {
			file, err := grant.Open(m.dep.DataDir, rel, "read-media")
			if err != nil {
				return nil
			}
			index, err := m.Seek(id, file)
			file.Close()
			if err != nil {
				return nil
			}
			item.DurationMS = index.DurationMS
			item.OriginMS = index.OriginMS(0)
		}
		side := strings.TrimSuffix(d.Name(), path.Ext(d.Name())) + ".xml"
		if stat, err := root.Lstat(path.Join(item.RelativeDir, side)); err == nil && stat.Mode().IsRegular() {
			item.SidecarName = side
			item.SidecarState = "available"
		}
		m.scanned[id] = item
		return nil
	})
}
func (m *Manager) item(id string) (StoredFragment, bool) {
	if item, ok := m.dep.Index.Read().Fragments[id]; ok {
		return item, true
	}
	m.scanMu.Lock()
	defer m.scanMu.Unlock()
	item, ok := m.scanned[id]
	return item, ok
}
func (m *Manager) Files() []Fragment {
	index := m.dep.Index.Read()
	out := make([]Fragment, 0, len(index.Fragments)+len(index.Files))
	for _, item := range index.Fragments {
		if item.State == "finalized" || item.State == "published" {
			out = append(out, item.Fragment)
		}
	}
	m.scanMu.Lock()
	for id, file := range index.Files {
		if _, scanned := m.scanned[id]; scanned {
			continue
		}
		if strings.EqualFold(path.Ext(file.Relative), ".mp4") {
			out = append(out, Fragment{ID: id, Name: path.Base(file.Relative), Container: "mp4", Bytes: file.Size, State: "local", SidecarState: "unavailable"})
		}
	}
	for _, item := range m.scanned {
		out = append(out, item.Fragment)
	}
	m.scanMu.Unlock()
	slices.SortFunc(out, func(a, b Fragment) int {
		if a.FragmentID > b.FragmentID {
			return -1
		}
		if a.FragmentID < b.FragmentID {
			return 1
		}
		return strings.Compare(a.ID, b.ID)
	})
	return out
}
func (m *Manager) Open(id string) (*os.File, Fragment, error) {
	item, ok := m.item(id)
	if !ok || item.State != "finalized" && item.State != "published" {
		return nil, Fragment{}, os.ErrNotExist
	}
	root, ok := m.dep.Root(item.RootPathID)
	if !ok {
		return nil, Fragment{}, store.ErrRoot
	}
	f, err := root.Open(m.dep.DataDir, path.Join(item.RelativeDir, item.MediaName), "read-media")
	if err != nil {
		return nil, Fragment{}, err
	}
	return f, item.Fragment, nil
}
func (m *Manager) Seek(id string, f *os.File) (*media.FLVIndex, error) { return m.seek.Index(id, f) }
func (m *Manager) Danmaku(id string) ([]danmaku.XMLLine, error) {
	item, ok := m.item(id)
	if !ok || item.State != "finalized" && item.State != "published" {
		return nil, os.ErrNotExist
	}
	none := []danmaku.XMLLine{}
	if item.SidecarName == "" {
		return none, nil
	}
	root, ok := m.dep.Root(item.RootPathID)
	if !ok {
		return nil, store.ErrRoot
	}
	f, err := root.Open(m.dep.DataDir, path.Join(item.RelativeDir, item.SidecarName), "read-media")
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 4<<20+1))
	if err != nil {
		return nil, err
	}
	rows, err := danmaku.XML(b, "")
	if err != nil {
		var syntaxErr *xml.SyntaxError
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.As(err, &syntaxErr) {
			return none, nil
		}
		return nil, err
	}
	if rows == nil {
		rows = none
	}
	return rows, nil
}
