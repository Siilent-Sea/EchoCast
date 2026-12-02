package playlist

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"echocast/internal/store"
)

var ErrInput = errors.New("invalid playlist input")

//go:embed default_tags.json
var dictionary []byte

type Tags struct {
	Language string `json:"language,omitempty"`
	Style    string `json:"style,omitempty"`
	Vocalist string `json:"vocalist,omitempty"`
}
type Rule struct {
	Contains []string `json:"contains"`
	Tags
}

var defaults []Rule

func init() {
	if err := json.Unmarshal(dictionary, &defaults); err != nil {
		panic(err)
	}
}

var Languages = []string{"Chinese", "Japanese", "English", "Korean", "Other"}
var Styles = []string{"Pop", "Ballad", "Rock", "Dance", "Folk", "Traditional", "Jazz", "Classic", "Children's", "ACG", "Uncategorized"}

func (t Tags) Valid() bool {
	return (t.Language == "" || slices.Contains(Languages, t.Language)) && (t.Style == "" || slices.Contains(Styles, t.Style)) && len(t.Vocalist) <= 256
}
func (t Tags) Merge(other Tags) Tags {
	if other.Language != "" {
		t.Language = other.Language
	}
	if other.Style != "" {
		t.Style = other.Style
	}
	if other.Vocalist != "" {
		t.Vocalist = other.Vocalist
	}
	return t
}

type Source struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
	UID  string `json:"uid,omitempty"`
	Part int    `json:"part,omitempty"`
}
type Track struct {
	ID       string `json:"id"`
	BVID     string `json:"bvid"`
	CID      string `json:"cid,omitempty"`
	UID      string `json:"uid,omitempty"`
	Title    string `json:"title"`
	Artist   string `json:"artist"`
	Cover    string `json:"cover"`
	Duration int64  `json:"duration_sec"`
	Favorite bool   `json:"favorite"`
	Tags     Tags   `json:"tags"`
}

func (t Track) Effective(override Tags) Tags {
	text := strings.ToLower(t.Title)
	tags := Tags{}
	for _, rule := range defaults {
		if slices.ContainsFunc(rule.Contains, func(term string) bool { return strings.Contains(text, term) }) {
			if tags.Language == "" {
				tags.Language = rule.Language
			}
			if tags.Style == "" {
				tags.Style = rule.Style
			}
		}
	}
	if tags.Language == "" {
		tags.Language = "Other"
	}
	if tags.Style == "" {
		tags.Style = "Uncategorized"
	}
	tags.Vocalist = t.Artist
	return tags.Merge(override).Merge(t.Tags)
}
func Filters(tracks []Track) map[string][]string {
	values := map[string]map[string]bool{"language": {}, "style": {}, "vocalist": {}}
	for _, track := range tracks {
		for k, v := range map[string]string{"language": track.Tags.Language, "style": track.Tags.Style, "vocalist": track.Tags.Vocalist} {
			if v != "" {
				values[k][v] = true
			}
		}
	}
	out := map[string][]string{}
	for k, distinct := range values {
		if len(distinct) < 2 {
			continue
		}
		for v := range distinct {
			out[k] = append(out[k], v)
		}
		slices.Sort(out[k])
	}
	return out
}

type List struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Sources []Source `json:"sources"`
	Tracks  []Track  `json:"tracks"`
}
type Library struct {
	Schema   int    `json:"schema_version"`
	Revision uint64 `json:"revision"`
	Lists    []List `json:"playlists"`
}
type Overrides struct {
	Schema   int             `json:"schema_version"`
	Revision uint64          `json:"revision"`
	Values   map[string]Tags `json:"tags"`
}

func (d *Library) List(id string) (*List, error) {
	for i := range d.Lists {
		if d.Lists[i].ID == id {
			return &d.Lists[i], nil
		}
	}
	return nil, os.ErrNotExist
}
func (d *Library) Create(name string) (List, error) {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 400 || len(d.Lists) >= 200 {
		return List{}, ErrInput
	}
	used := map[string]bool{}
	for _, item := range d.Lists {
		used[strings.ToLower(item.Name)] = true
	}
	base := name
	for i := 2; used[strings.ToLower(name)]; i++ {
		name = fmt.Sprintf("%s (%d)", base, i)
	}
	list := List{ID: store.ID()[:24], Name: name, Sources: []Source{}, Tracks: []Track{}}
	d.Lists = append(d.Lists, list)
	return list, nil
}

// Ingest adds new source entries or metadata while retaining user edits.
func (l *List) Ingest(source Source, tracks []Track) {
	if !slices.Contains(l.Sources, source) {
		l.Sources = append(l.Sources, source)
	}
	known := map[string]int{}
	for i, t := range l.Tracks {
		known[t.ID] = i
	}
	for _, track := range tracks {
		if i, ok := known[track.ID]; ok {
			old := l.Tracks[i]
			if track.CID == "" {
				track.CID = old.CID
			}
			track.Favorite, track.Tags = old.Favorite, old.Tags
			l.Tracks[i] = track
			continue
		}
		if len(l.Tracks) >= 10000 {
			break
		}
		known[track.ID] = len(l.Tracks)
		l.Tracks = append(l.Tracks, track)
	}
}
