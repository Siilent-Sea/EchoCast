package server

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"echocast/internal/playlist"
	"echocast/internal/providers"
	"echocast/internal/store"
)

func (s *Server) initPlaylists() error {
	var err error
	s.playlists, err = store.Open(filepath.Join(s.cfg.DataDir, "store", "playlists.json"), playlist.Library{Schema: 1, Lists: []playlist.List{}})
	if err != nil {
		return err
	}
	s.songTags, err = store.Open(filepath.Join(s.cfg.DataDir, "store", "song_tags_override.json"), playlist.Overrides{Schema: 1, Values: map[string]playlist.Tags{}})
	s.lyrics = providers.NewLyrics(filepath.Join(s.cfg.DataDir, "cache", "lyrics"), nil)
	return err
}
func (s *Server) playlistRoutes(m *http.ServeMux) {
	m.HandleFunc("GET "+api+"/playlists", s.library)
	m.HandleFunc("POST "+api+"/playlists", s.library)
	m.HandleFunc("GET "+api+"/playlists/{list}", s.playlist)
	m.HandleFunc("PATCH "+api+"/playlists/{list}", s.playlist)
	m.HandleFunc("DELETE "+api+"/playlists/{list}", s.playlist)
	m.HandleFunc("POST "+api+"/playlists/{list}/import", s.importPlaylist)
	m.HandleFunc("POST "+api+"/playlists/{list}/refresh", s.importPlaylist)
	m.HandleFunc("PATCH "+api+"/playlists/{list}/tracks", s.playlistTracks)
	m.HandleFunc("GET "+api+"/playlists/{list}/playplan", s.playlistPlan)
	m.HandleFunc("PATCH "+api+"/playlists/{list}/tags", s.songOverride)
	m.HandleFunc("GET "+api+"/lyrics/search", s.findLyrics)
}
func (s *Server) library(w http.ResponseWriter, r *http.Request) {
	if r.Method == "GET" {
		value := s.playlists.Read()
		items := make([]map[string]any, 0, len(value.Lists))
		for _, list := range value.Lists {
			items = append(items, map[string]any{"id": list.ID, "name": list.Name, "count": len(list.Tracks)})
		}
		write(w, 200, map[string]any{"revision": value.Revision, "playlists": items})
		return
	}
	var req struct {
		Name string  `json:"name"`
		Base *uint64 `json:"expected_revision"`
	}
	if !input(w, r, &req) {
		return
	}
	if req.Base == nil {
		problem(w, 400, "revision_required")
		return
	}
	var list playlist.List
	cfg, err := s.editLibrary(*req.Base, func(d *playlist.Library) error {
		var err error
		list, err = d.Create(req.Name)
		return err
	})
	if err != nil {
		sendError(w, err)
		return
	}
	write(w, 201, map[string]any{"revision": cfg.Revision, "playlist": list})
}
func (s *Server) editLibrary(base uint64, edit func(*playlist.Library) error) (playlist.Library, error) {
	return s.playlists.Edit(func(d *playlist.Library) error {
		if d.Revision != base {
			return store.ErrConflict
		}
		if err := edit(d); err != nil {
			return err
		}
		d.Revision++
		return nil
	})
}
func (s *Server) playlist(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("list")
	if r.Method == "GET" {
		d := s.playlists.Read()
		p, err := d.List(id)
		if err != nil {
			sendError(w, err)
			return
		}
		tags := s.songTags.Read()
		for i, track := range p.Tracks {
			track.Tags = track.Effective(tags.Values[track.ID])
			track.Cover = s.imageHandle(track.Cover)
			p.Tracks[i] = track
		}
		write(w, 200, map[string]any{"revision": d.Revision, "playlist": p, "axes": playlist.Filters(p.Tracks), "tag_revision": tags.Revision})
		return
	}
	var req struct {
		Name string  `json:"name"`
		Base *uint64 `json:"expected_revision"`
	}
	if !input(w, r, &req) {
		return
	}
	if req.Base == nil {
		problem(w, 400, "revision_required")
		return
	}
	cfg, err := s.editLibrary(*req.Base, func(d *playlist.Library) error {
		i := slices.IndexFunc(d.Lists, func(l playlist.List) bool { return l.ID == id })
		if i < 0 {
			return os.ErrNotExist
		}
		if r.Method == "DELETE" {
			d.Lists = slices.Delete(d.Lists, i, i+1)
			return nil
		}
		name := strings.TrimSpace(req.Name)
		if name == "" || len(name) > 400 {
			return playlist.ErrInput
		}
		if slices.ContainsFunc(d.Lists, func(l playlist.List) bool { return l.ID != id && strings.EqualFold(l.Name, name) }) {
			return store.ErrConflict
		}
		d.Lists[i].Name = name
		return nil
	})
	if err != nil {
		sendError(w, err)
		return
	}
	write(w, 200, map[string]uint64{"revision": cfg.Revision})
}
func (s *Server) importPlaylist(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Value string  `json:"value"`
		Base  *uint64 `json:"expected_revision"`
	}
	if !input(w, r, &req) {
		return
	}
	doc := s.playlists.Read()
	if req.Base == nil {
		problem(w, 400, "revision_required")
		return
	}
	if doc.Revision != *req.Base {
		sendError(w, store.ErrConflict)
		return
	}
	id := r.PathValue("list")
	list, err := doc.List(id)
	if err != nil {
		sendError(w, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Minute)
	defer cancel()
	sources := list.Sources
	if strings.HasSuffix(r.URL.Path, "/import") {
		source, err := s.Bili.ParseSource(ctx, req.Value)
		if err != nil {
			sendError(w, err)
			return
		}
		sources = []playlist.Source{source}
	}
	type imported struct {
		source playlist.Source
		tracks []playlist.Track
	}
	result := []imported{}
	gen := s.Bili.Generation()
	for _, source := range sources {
		tracks, err := s.Bili.Import(ctx, source)
		if err != nil {
			sendError(w, err)
			return
		}
		result = append(result, imported{source, tracks})
	}
	var added int
	cfg, err := s.editLibrary(*req.Base, func(d *playlist.Library) error {
		if s.Bili.Generation() != gen {
			return store.ErrConflict
		}
		l, err := d.List(id)
		if err != nil {
			return err
		}
		before := len(l.Tracks)
		for _, item := range result {
			l.Ingest(item.source, item.tracks)
		}
		added = len(l.Tracks) - before
		return nil
	})
	if err != nil {
		sendError(w, err)
		return
	}
	write(w, 200, map[string]any{"revision": cfg.Revision, "added": added})
}
func (s *Server) playlistTracks(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Base     *uint64        `json:"expected_revision"`
		IDs      []string       `json:"track_ids"`
		Favorite *bool          `json:"favorite"`
		Tags     *playlist.Tags `json:"tags"`
		Move     string         `json:"move_to"`
		Remove   bool           `json:"remove"`
	}
	if !input(w, r, &req) {
		return
	}
	if req.Base == nil || len(req.IDs) == 0 || len(req.IDs) > 10000 || req.Tags != nil && !req.Tags.Valid() || req.Move == r.PathValue("list") {
		problem(w, 400, "invalid_playlist_input")
		return
	}
	ids := map[string]bool{}
	for _, id := range req.IDs {
		ids[id] = true
	}
	cfg, err := s.editLibrary(*req.Base, func(d *playlist.Library) error {
		source, err := d.List(r.PathValue("list"))
		if err != nil {
			return err
		}
		var dest *playlist.List
		if req.Move != "" {
			dest, err = d.List(req.Move)
			if err != nil {
				return err
			}
		}
		matches := 0
		for i, track := range source.Tracks {
			if !ids[track.ID] {
				continue
			}
			matches++
			if req.Favorite != nil {
				track.Favorite = *req.Favorite
			}
			if req.Tags != nil {
				track.Tags = track.Tags.Merge(*req.Tags)
			}
			source.Tracks[i] = track
			if dest == nil {
				continue
			}
			index := slices.IndexFunc(dest.Tracks, func(t playlist.Track) bool { return t.ID == track.ID })
			if index < 0 {
				if len(dest.Tracks) >= 10000 {
					return playlist.ErrInput
				}
				dest.Tracks = append(dest.Tracks, track)
			} else {
				prior := dest.Tracks[index]
				prior.Tags = track.Tags.Merge(prior.Tags)
				prior.Favorite = prior.Favorite || track.Favorite
				dest.Tracks[index] = prior
			}
		}
		if matches != len(ids) {
			return os.ErrNotExist
		}
		if req.Remove || dest != nil {
			source.Tracks = slices.DeleteFunc(source.Tracks, func(t playlist.Track) bool { return ids[t.ID] })
		}
		return nil
	})
	if err != nil {
		sendError(w, err)
		return
	}
	write(w, 200, map[string]uint64{"revision": cfg.Revision})
}
func (s *Server) songOverride(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Base *uint64       `json:"expected_revision"`
		IDs  []string      `json:"track_ids"`
		Tags playlist.Tags `json:"tags"`
	}
	if !input(w, r, &req) {
		return
	}
	if req.Base == nil || !req.Tags.Valid() || len(req.IDs) == 0 || len(req.IDs) > 10000 {
		problem(w, 400, "invalid_tags")
		return
	}
	doc := s.playlists.Read()
	list, err := doc.List(r.PathValue("list"))
	if err != nil {
		sendError(w, err)
		return
	}
	tracks := map[string]bool{}
	for _, track := range list.Tracks {
		tracks[track.ID] = true
	}
	out, err := s.songTags.Edit(func(d *playlist.Overrides) error {
		if d.Revision != *req.Base {
			return store.ErrConflict
		}
		if d.Values == nil {
			d.Values = map[string]playlist.Tags{}
		}
		for _, id := range req.IDs {
			if !tracks[id] {
				return os.ErrNotExist
			}
			d.Values[id] = d.Values[id].Merge(req.Tags)
		}
		d.Revision++
		return nil
	})
	if err != nil {
		sendError(w, err)
		return
	}
	write(w, 200, map[string]uint64{"revision": out.Revision})
}
func (s *Server) playlistPlan(w http.ResponseWriter, r *http.Request) {
	d := s.playlists.Read()
	l, err := d.List(r.PathValue("list"))
	if err != nil {
		sendError(w, err)
		return
	}
	id := r.URL.Query().Get("track_id")
	i := slices.IndexFunc(l.Tracks, func(t playlist.Track) bool { return t.ID == id })
	if i < 0 {
		sendError(w, os.ErrNotExist)
		return
	}
	part, err := s.Bili.Hydrate(r.Context(), l.Tracks[i])
	if err != nil {
		sendError(w, err)
		return
	}
	plan, err := s.Bili.VOD(r.Context(), s.ctx, s.Broker, part, quality(r, 80), r.URL.Query().Get("mse") != "0")
	if err != nil {
		sendError(w, err)
		return
	}
	write(w, 200, plan)
}
func (s *Server) findLyrics(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	result, err := s.lyrics.Search(r.Context(), q.Get("track_name"), q.Get("artist_name"))
	if err != nil {
		problem(w, 502, "lyrics_unavailable")
		return
	}
	write(w, 200, result)
}
