package radio

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"math/rand/v2"
	"sort"
	"strconv"
	"time"
)

type Part struct {
	UID       string `json:"uid"`
	BVID      string `json:"bvid"`
	CID       string `json:"cid"`
	Page      int    `json:"page,omitempty"`
	Title     string `json:"title"`
	Category  string `json:"category"`
	Duration  int64  `json:"duration_sec"`
	Published int64  `json:"published_at"`
	Activity  int64  `json:"activity"`
}

func (p Part) ID() string { return p.BVID + "_" + p.CID }

type ScheduleRevision struct {
	ID      string   `json:"revision_id"`
	PartIDs []string `json:"part_ids"`
	Parts   []Part   `json:"parts"`
	Seed    string   `json:"seed"`
	Epoch   int64    `json:"activation_epoch"`
	Total   int64    `json:"total_cycle_sec"`
}

func Build(input []Part, order, seed string, epoch int64) ScheduleRevision {
	rev := ScheduleRevision{Seed: seed, Epoch: epoch, PartIDs: []string{}, Parts: []Part{}}
	seen := map[string]bool{}
	for _, p := range input {
		if p.Duration <= 0 || p.Duration > 365*86400 || p.CID == "" || p.BVID == "" || seen[p.ID()] {
			continue
		}
		seen[p.ID()] = true
		rev.Parts = append(rev.Parts, p)
		rev.Total += p.Duration
	}
	hashes := map[string]string{}
	if order == "shuffle" {
		for _, p := range rev.Parts {
			digest := sha256.Sum256([]byte(seed + p.BVID + p.CID))
			hashes[p.ID()] = hex.EncodeToString(digest[:])
		}
	}
	sort.Slice(rev.Parts, func(i, j int) bool {
		a, b := rev.Parts[i], rev.Parts[j]
		if order == "shuffle" && hashes[a.ID()] != hashes[b.ID()] {
			return hashes[a.ID()] < hashes[b.ID()]
		}
		if order != "shuffle" && a.Published != b.Published {
			if order == "reverse" {
				return a.Published > b.Published
			}
			return a.Published < b.Published
		}
		return a.ID() < b.ID()
	})
	for _, p := range rev.Parts {
		rev.PartIDs = append(rev.PartIDs, p.ID())
	}
	encoded, _ := json.Marshal(rev)
	hash := sha256.Sum256(encoded)
	rev.ID = hex.EncodeToString(hash[:])
	return rev
}
func (r ScheduleRevision) Clock(unix int64) (int, int64) {
	if r.Total <= 0 {
		return -1, 0
	}
	position := (unix - r.Epoch) % r.Total
	if position < 0 {
		position += r.Total
	}
	for i, p := range r.Parts {
		if position < p.Duration {
			return i, position
		}
		position -= p.Duration
	}
	return -1, 0
}

type Program struct {
	Part
	Start int64 `json:"start_at"`
}

func (r ScheduleRevision) Guide(now time.Time, horizon string) []Program {
	result := []Program{}
	i, offset := r.Clock(now.Unix())
	if i < 0 {
		return result
	}
	start := now.Unix() - offset
	end := now.Unix() + 86400
	if horizon == "72h" {
		end = now.Unix() + 72*3600
	}
	for count := 0; (horizon == "full" && count < len(r.Parts)) || (horizon != "full" && start < end); count++ {
		part := r.Parts[(i+count)%len(r.Parts)]
		result = append(result, Program{part, start})
		start += part.Duration
	}
	return result
}
func Pick(parts []Part, exclude string) (Part, bool) {
	var total uint64
	var choice Part
	for _, p := range parts {
		if p.ID() == exclude {
			continue
		}
		weight := uint64(min(1_000_000, max(1, p.Activity)))
		total += weight
		if rand.Uint64N(total) < weight {
			choice = p
		}
	}
	return choice, total != 0
}

type Loop string

const (
	Off    Loop = "off"
	Single Loop = "single"
	List   Loop = "list"
	Random Loop = "random"
)

func Next(index, size int, loop Loop, auto bool) int {
	if index < 0 || index >= size {
		return -1
	}
	if loop == Single {
		return index
	}
	if !auto {
		return -1
	}
	switch loop {
	case Random:
		if size == 1 {
			return index
		}
		return (index + 1 + rand.IntN(size-1)) % size
	case List:
		return (index + 1) % size
	default:
		if index+1 < size {
			return index + 1
		}
		return -1
	}
}
func Positive(v string) bool {
	n, err := strconv.ParseUint(v, 10, 64)
	return err == nil && n > 0 && strconv.FormatUint(n, 10) == v
}
