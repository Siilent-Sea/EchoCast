package segments

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"sync"

	"echocast/internal/radio"
	"echocast/internal/store"
)

var safeID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,90}$`)
var bvid = regexp.MustCompile(`^BV[0-9A-Za-z]{10}$`)
var ErrInput = errors.New("invalid annotation or analysis input")
var ErrOverlap = errors.New("interval conflicts with an existing decision or chapter")

type MediaRef struct {
	Kind          string `json:"kind"`
	UID           string `json:"uid,omitempty"`
	BVID          string `json:"bvid,omitempty"`
	CID           string `json:"cid,omitempty"`
	RecordingID   string `json:"recording_id,omitempty"`
	FragmentID    string `json:"fragment_id,omitempty"`
	MediaRevision string `json:"media_revision,omitempty"`
}

func (r MediaRef) Valid() bool {
	switch r.Kind {
	case "bilibili":
		return radio.Positive(r.UID) && bvid.MatchString(r.BVID) && radio.Positive(r.CID) && r.RecordingID == "" && r.FragmentID == "" && r.MediaRevision == ""
	case "local_recording":
		return safeID.MatchString(r.RecordingID) && safeID.MatchString(r.FragmentID) && safeID.MatchString(r.MediaRevision) && r.UID == "" && r.BVID == "" && r.CID == ""
	}
	return false
}
func (r MediaRef) Partition() string {
	if r.Kind == "bilibili" {
		return r.UID
	}
	return "local"
}
func (r MediaRef) Key() string {
	if r.Kind == "bilibili" {
		return r.BVID + "_" + r.CID
	}
	data, _ := json.Marshal(r)
	digest := sha256.Sum256(data)
	return "local-" + hex.EncodeToString(digest[:])
}

type Interval struct {
	Start int64 `json:"start_ms"`
	End   int64 `json:"end_ms"`
}

func (i Interval) valid() bool              { return i.Start >= 0 && i.End > i.Start }
func (i Interval) overlaps(j Interval) bool { return i.Start < j.End && j.Start < i.End }

type Candidate struct {
	ID string `json:"candidate_id"`
	Interval
	Track      string   `json:"track"`
	Kind       string   `json:"kind"`
	Title      string   `json:"title"`
	Source     string   `json:"source"`
	Confidence float64  `json:"confidence"`
	Evidence   []string `json:"evidence"`
}

func (c Candidate) valid() bool {
	return c.Interval.valid() && safeID.MatchString(c.ID) && len(c.Title) <= 1024 &&
		slices.Contains([]string{"song", "talk", "idle", "highlight"}, c.Kind) &&
		slices.Contains([]string{"manual", "auto_detected", "comment_timestamp"}, c.Source) &&
		(c.Track == "chapter" || c.Track == "overlay") && c.Confidence >= 0 && c.Confidence <= 1
}

type Observations struct {
	Silences    []Interval `json:"silences"`
	Freezes     []Interval `json:"freezes"`
	Comments    []int64    `json:"comments"`
	DanmakuBins []int      `json:"danmaku_bins_15s"`
}
type AnalysisRun struct {
	AccountGen      uint64       `json:"account_gen,omitempty"`
	ID              string       `json:"run_id"`
	Ref             MediaRef     `json:"media_ref"`
	Fingerprint     string       `json:"source_fingerprint"`
	AnalyzerVersion string       `json:"analyzer_version"`
	Preset          string       `json:"preset_name"`
	Params          Parameters   `json:"params"`
	Phase           string       `json:"phase"`
	Completed       []Interval   `json:"completed_windows"`
	Missing         []string     `json:"missing_inputs"`
	Raw             Observations `json:"raw_observations"`
	Candidates      []Candidate  `json:"candidates"`
}
type Snapshot struct {
	Chapters []Candidate `json:"chapters"`
	Overlays []Candidate `json:"overlays"`
	Marks    []int64     `json:"marks_ms"`
	Rejected []string    `json:"rejected_candidate_ids"`
	Deleted  []Candidate `json:"deleted_ranges"`
}
type AnnotationSet struct {
	SchemaVersion int      `json:"schema_version"`
	Ref           MediaRef `json:"media_ref"`
	Revision      uint64   `json:"revision"`
	Snapshot
	Undo []Snapshot `json:"undo_stack"`
}
type partition struct {
	Schema int                      `json:"schema_version"`
	Sets   map[string]AnnotationSet `json:"sets"`
}
type Repository struct {
	dir  string
	mu   sync.Mutex
	docs map[string]*store.Document[partition]
}

func NewRepository(dir string) *Repository {
	return &Repository{dir: dir, docs: map[string]*store.Document[partition]{}}
}
func (r *Repository) document(p string) (*store.Document[partition], error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if doc := r.docs[p]; doc != nil {
		return doc, nil
	}
	doc, err := store.Open(filepath.Join(r.dir, "store", "annotations", p+".json"), partition{1, map[string]AnnotationSet{}})
	if err == nil {
		r.docs[p] = doc
	}
	return doc, err
}

// SongStarts projects accepted song annotations onto a published catalog.
func (r *Repository) SongStarts(parts []radio.Part) (map[string]int64, error) {
	out := map[string]int64{}
	partitions := map[string]partition{}
	for _, part := range parts {
		data, ok := partitions[part.UID]
		if !ok {
			if _, err := os.Stat(filepath.Join(r.dir, "store", "annotations", part.UID+".json")); errors.Is(err, os.ErrNotExist) {
				partitions[part.UID] = partition{}
				continue
			}
			doc, err := r.document(part.UID)
			if err != nil {
				return nil, err
			}
			data = doc.Read()
			partitions[part.UID] = data
		}
		set := data.Sets[part.ID()]
		for _, chapter := range set.Chapters {
			if chapter.Kind == "song" {
				out[part.ID()] = chapter.Start
				break
			}
		}
	}
	return out, nil
}

func empty(ref MediaRef) AnnotationSet {
	return AnnotationSet{SchemaVersion: 1, Ref: ref, Snapshot: Snapshot{Chapters: []Candidate{}, Overlays: []Candidate{}, Marks: []int64{}, Rejected: []string{}, Deleted: []Candidate{}}, Undo: []Snapshot{}}
}
func (r *Repository) Get(ref MediaRef) (AnnotationSet, error) {
	if !ref.Valid() {
		return AnnotationSet{}, ErrInput
	}
	doc, err := r.document(ref.Partition())
	if err != nil {
		return AnnotationSet{}, err
	}
	if existing, ok := doc.Read().Sets[ref.Key()]; ok {
		return existing, nil
	}
	return empty(ref), nil
}
func (r *Repository) edit(ref MediaRef, base uint64, undo bool, fn func(*AnnotationSet) error) (AnnotationSet, error) {
	if !ref.Valid() {
		return AnnotationSet{}, ErrInput
	}
	doc, err := r.document(ref.Partition())
	if err != nil {
		return AnnotationSet{}, err
	}
	var set AnnotationSet
	_, err = doc.Edit(func(p *partition) error {
		var exists bool
		set, exists = p.Sets[ref.Key()]
		if !exists {
			set = empty(ref)
		}
		if set.Revision != base {
			return store.ErrConflict
		}
		old := set.Snapshot
		if undo {
			if len(set.Undo) == 0 {
				return ErrInput
			}
			set.Snapshot = set.Undo[len(set.Undo)-1]
			set.Undo = set.Undo[:len(set.Undo)-1]
		} else {
			// Copy slices before any append or sorting so undo owns the previous record.
			set.Chapters = slices.Clone(set.Chapters)
			set.Overlays = slices.Clone(set.Overlays)
			set.Marks = slices.Clone(set.Marks)
			set.Rejected = slices.Clone(set.Rejected)
			set.Deleted = slices.Clone(set.Deleted)
			if err := fn(&set); err != nil {
				return err
			}
			set.Undo = append(set.Undo, old)
			if len(set.Undo) > 32 {
				set.Undo = set.Undo[len(set.Undo)-32:]
			}
		}
		set.Revision++
		if p.Sets == nil {
			p.Sets = map[string]AnnotationSet{}
		}
		p.Sets[ref.Key()] = set
		return nil
	})
	return set, err
}
func validateTrack(items []Candidate, track string) error {
	if len(items) > 10000 {
		return ErrInput
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Start < items[j].Start })
	ids := map[string]bool{}
	for i, c := range items {
		if !c.valid() || c.Track != track || ids[c.ID] {
			return ErrInput
		}
		ids[c.ID] = true
		if track == "chapter" && i > 0 && items[i-1].overlaps(c.Interval) {
			return ErrOverlap
		}
	}
	return nil
}
func (r *Repository) Put(ref MediaRef, base uint64, chapters, overlays []Candidate, marks []int64, undo bool) (AnnotationSet, error) {
	return r.edit(ref, base, undo, func(s *AnnotationSet) error {
		if err := validateTrack(chapters, "chapter"); err != nil {
			return err
		}
		if err := validateTrack(overlays, "overlay"); err != nil {
			return err
		}
		if len(marks) > 10000 || slices.ContainsFunc(marks, func(m int64) bool { return m < 0 }) {
			return ErrInput
		}
		for _, old := range slices.Concat(s.Chapters, s.Overlays) {
			next := chapters
			if old.Track == "overlay" {
				next = overlays
			}
			if !slices.ContainsFunc(next, func(c Candidate) bool { return c.ID == old.ID }) {
				s.Deleted = append(s.Deleted, old)
			}
		}
		s.Chapters = append([]Candidate{}, chapters...)
		s.Overlays = append([]Candidate{}, overlays...)
		slices.Sort(marks)
		s.Marks = append([]int64{}, slices.Compact(marks)...)
		return nil
	})
}

type Decision struct {
	ID     string `json:"candidate_id"`
	Action string `json:"action"`
}

type ReviewEdit struct {
	ID   string `json:"candidate_id"`
	With string `json:"with_candidate_id,omitempty"`
	Cut  *int64 `json:"cut_ms,omitempty"`
}

func (r *Repository) Apply(ref MediaRef, id string, base uint64, decisions []Decision) (AnnotationSet, error) {
	return r.ApplyReviewed(ref, id, base, decisions, nil)
}
func (r *Repository) ApplyReviewed(ref MediaRef, id string, base uint64, decisions []Decision, edits []ReviewEdit, generation ...uint64) (AnnotationSet, error) {
	if !ref.Valid() || !safeID.MatchString(id) || len(decisions)+len(edits) == 0 || len(decisions)+len(edits) > 10000 {
		return AnnotationSet{}, ErrInput
	}
	data, err := os.ReadFile(r.runPath(ref, id))
	if err != nil {
		return AnnotationSet{}, err
	}
	var run AnalysisRun
	if json.Unmarshal(data, &run) != nil || run.Ref != ref || run.ID != id || run.Phase != "completed" {
		return AnnotationSet{}, ErrInput
	}
	if len(generation) > 0 && run.AnalyzerVersion == smartVersion && run.AccountGen != generation[0] {
		return AnnotationSet{}, os.ErrNotExist
	}
	known := map[string]Candidate{}
	for _, candidate := range run.Candidates {
		known[candidate.ID] = candidate
	}
	return r.edit(ref, base, false, func(s *AnnotationSet) error {
		used := map[string]bool{}
		reject := func(id string) {
			if !slices.Contains(s.Rejected, id) {
				s.Rejected = append(s.Rejected, id)
			}
		}
		blocked := func(c Candidate) bool {
			return slices.Contains(s.Rejected, c.ID) || slices.ContainsFunc(s.Deleted, func(old Candidate) bool { return old.Track == c.Track && old.Interval.overlaps(c.Interval) })
		}
		get := func(id string) (Candidate, error) {
			c, ok := known[id]
			if !ok || used[id] || !c.valid() {
				return Candidate{}, ErrInput
			}
			used[id] = true
			return c, nil
		}
		add := func(c Candidate) error {
			if blocked(c) {
				return ErrOverlap
			}
			target := &s.Chapters
			if c.Track == "overlay" {
				target = &s.Overlays
			}
			if !slices.ContainsFunc(*target, func(old Candidate) bool { return old.ID == c.ID }) {
				*target = append(*target, c)
			}
			return nil
		}
		for _, d := range decisions {
			c, err := get(d.ID)
			if err != nil {
				return err
			}
			switch d.Action {
			case "reject":
				reject(d.ID)
			case "accept":
				if err := add(c); err != nil {
					return err
				}
			default:
				return ErrInput
			}
		}
		for _, edit := range edits {
			first, err := get(edit.ID)
			if err != nil || edit.Cut == nil && edit.With == "" || edit.Cut != nil && edit.With != "" {
				return ErrInput
			}
			if blocked(first) {
				return ErrOverlap
			}
			output := []Candidate{}
			mark := []string{first.ID}
			if edit.Cut != nil {
				cut := *edit.Cut
				if cut <= first.Start || cut >= first.End {
					return ErrInput
				}
				left, right := first, first
				left.End, right.Start = cut, cut
				output = append(output, left, right)
			} else {
				sibling, err := get(edit.With)
				if err != nil || sibling.Track != first.Track || sibling.Kind != first.Kind || max(first.Start, sibling.Start)-min(first.End, sibling.End) > 1000 {
					return ErrInput
				}
				if blocked(sibling) {
					return ErrOverlap
				}
				mark = append(mark, sibling.ID)
				first.Start, first.End = min(first.Start, sibling.Start), max(first.End, sibling.End)
				first.Evidence = slices.Compact(append(slices.Clone(first.Evidence), sibling.Evidence...))
				first.Confidence = min(first.Confidence, sibling.Confidence)
				output = append(output, first)
			}
			for _, id := range mark {
				reject(id)
			}
			for _, c := range output {
				hash := sha256.Sum256(fmt.Appendf(nil, "%v:%d:%d", mark, c.Start, c.End))
				c.ID = hex.EncodeToString(hash[:16])
				c.Source = "manual"
				if err := add(c); err != nil {
					return err
				}
			}
		}
		if err := validateTrack(s.Chapters, "chapter"); err != nil {
			return err
		}
		return validateTrack(s.Overlays, "overlay")
	})
}

func (r *Repository) runPath(ref MediaRef, id string) string {
	return filepath.Join(r.dir, "cache", "signals", ref.Partition(), ref.Key(), id+".json")
}
