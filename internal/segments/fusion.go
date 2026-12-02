package segments

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
)

const SampleMS = 100
const ChatBinMS = 15_000

type VisualSample struct {
	MS         int64   `json:"ms"`
	Difference float64 `json:"difference"`
}
type TimestampHint struct {
	MS    int64  `json:"ms"`
	Kind  string `json:"kind,omitempty"`
	Votes int    `json:"votes"`
}
type Signals struct {
	Audio    []int16         `json:"audio_peak_deci_db"`
	Visual   []VisualSample  `json:"visual_difference"`
	Freeze   []Interval      `json:"freezedetect"`
	Silence  []Interval      `json:"silencedetect"`
	Hints    []TimestampHint `json:"timestamp_hints"`
	Bins     []int           `json:"danmaku_bins_15s"`
	Missing  []string        `json:"missing_inputs"`
	Duration int64           `json:"duration_ms"`
}

var timestampRE = regexp.MustCompile(`(?:[0-9]{1,3}:)?[0-9]{1,3}:[0-9]{2}`)
var partRE = regexp.MustCompile(`(?i)(?:^|[^a-z0-9])[pｐ]\s*([0-9]{1,4})\s*(?:[：:]\s*)?`)

func normalizePunctuation(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= '０' && r <= '９' {
			return r - '０' + '0'
		}
		if r == '：' {
			return ':'
		}
		if r == 'Ｐ' || r == 'ｐ' {
			return 'p'
		}
		return r
	}, s)
}
func ParseHints(comments []string, part, count int, duration int64) []TimestampHint {
	found := []TimestampHint{}
	for _, body := range comments {
		if len(body) > 12_000 {
			continue
		}
		for _, line := range strings.Split(normalizePunctuation(body), "\n") {
			// P prefixes are scoped to a line or the following clause. A hint on a
			// multipart upload has no implicit part assignment.
			prefixes := partRE.FindAllStringSubmatchIndex(line, -1)
			matched := count == 1 && len(prefixes) == 0
			mark := 0
			spans := append([][]int{}, prefixes...)
			spans = append(spans, []int{len(line), len(line), 0, 0})
			for _, next := range spans {
				if matched {
					clause := line[mark:next[0]]
					for _, value := range timestampRE.FindAllString(clause, -1) {
						fields := strings.Split(value, ":")
						ms := int64(0)
						valid := true
						for i, field := range fields {
							n, err := strconv.ParseInt(field, 10, 16)
							if err != nil || i > 0 && n >= 60 {
								valid = false
								break
							}
							ms = ms*60 + n
						}
						ms *= 1000
						if !valid || ms < 0 || ms >= duration {
							continue
						}
						kind := "talk"
						lower := strings.ToLower(clause)
						for _, key := range []string{"翻唱", "演唱", "歌曲", "歌回", "首歌", "♪", "song", "cover"} {
							if strings.Contains(lower, key) {
								kind = "song"
								break
							}
						}
						found = append(found, TimestampHint{MS: ms, Kind: kind, Votes: 1})
					}
				}
				if next[2] != next[3] {
					p, _ := strconv.Atoi(line[next[2]:next[3]])
					matched = p == part
				}
				mark = next[1]
			}
		}
	}
	sort.SliceStable(found, func(i, j int) bool { return found[i].MS < found[j].MS })
	result := []TimestampHint{}
	for i := 0; i < len(found); {
		start := i
		songs := 0
		for i < len(found) && found[i].MS-found[start].MS <= 5000 {
			if found[i].Kind == "song" {
				songs++
			}
			i++
		}
		item := found[start+(i-start-1)/2]
		item.Votes = i - start
		if songs > 0 {
			item.Kind = "song"
		}
		result = append(result, item)
	}
	return result
}

func silenceBands(samples []int16, threshold float64, length int64, duration int64) []Interval {
	spans := []Interval{}
	start := -1
	for i := 0; i <= len(samples); i++ {
		if i < len(samples) && samples[i] != missingPeak && float64(samples[i])/10 <= threshold {
			if start < 0 {
				start = i
			}
			continue
		}
		if start < 0 {
			continue
		}
		span := Interval{int64(start) * SampleMS, min(int64(i)*SampleMS, duration)}
		if span.End-span.Start >= length {
			spans = append(spans, span)
		}
		start = -1
	}
	return spans
}
func freezeBands(items []VisualSample, threshold float64, length, duration int64) []Interval {
	spans := []Interval{}
	start := int64(-1)
	for _, sample := range items {
		if sample.Difference <= threshold {
			if start < 0 {
				start = sample.MS
			}
			continue
		}
		if start >= 0 && sample.MS-start >= length {
			spans = append(spans, Interval{start, sample.MS})
		}
		start = -1
	}
	if start >= 0 && duration-start >= length {
		spans = append(spans, Interval{start, duration})
	}
	return spans
}
func intersect(a, b []Interval, length int64) []Interval {
	out := []Interval{}
	for i, j := 0, 0; i < len(a) && j < len(b); {
		span := Interval{max(a[i].Start, b[j].Start), min(a[i].End, b[j].End)}
		if span.End-span.Start >= length {
			out = append(out, span)
		}
		if a[i].End < b[j].End {
			i++
		} else {
			j++
		}
	}
	return out
}
func mergeSpans(input []Interval) []Interval {
	if len(input) == 0 {
		return []Interval{}
	}
	input = slices.Clone(input)
	sort.Slice(input, func(i, j int) bool { return input[i].Start < input[j].Start })
	out := input[:1]
	for _, v := range input[1:] {
		last := &out[len(out)-1]
		if v.Start <= last.End {
			last.End = max(last.End, v.End)
		} else {
			out = append(out, v)
		}
	}
	return out
}
func overlapWith(i Interval, list []Interval) bool {
	for _, j := range list {
		if i.overlaps(j) {
			return true
		}
	}
	return false
}

// Fuse produces bounded suggestions from observations. Visual stasis and a
// chat spike are never sufficient to remove audio or to mark a song.
func Fuse(sig Signals, p Parameters, fingerprint string) (Observations, []Candidate) {
	minSilence := int64(p.Silence * 1000)
	silence := silenceBands(sig.Audio, p.Noise, minSilence, sig.Duration)
	freezes := freezeBands(sig.Visual, p.FreezeNoise, int64(p.Freeze*1000), sig.Duration)
	if p.FreezeNoise == 0.005 {
		for _, span := range sig.Freeze {
			if span.End-span.Start >= int64(p.Freeze*1000) {
				freezes = append(freezes, span)
			}
		}
	}
	freezes = mergeSpans(freezes)
	output := Observations{Silences: silence, Freezes: freezes, Comments: []int64{}, DanmakuBins: slices.Clone(sig.Bins)}
	candidate := func(span Interval, track, kind, source string, confidence float64, evidence ...string) Candidate {
		hash := sha256.Sum256(fmt.Appendf(nil, "%s:%s:%s:%d:%d", fingerprint, track, kind, span.Start, span.End))
		return Candidate{ID: hex.EncodeToString(hash[:16]), Interval: span, Track: track, Kind: kind, Source: source, Confidence: confidence, Evidence: evidence}
	}
	candidates := []Candidate{}
	occupied := []Interval{}
	// Very quiet digital gaps are strong audio evidence. Low-volume voice
	// and music must survive a static frame even with a permissive preset.
	digital := silenceBands(sig.Audio, min(-78, p.Noise), minSilence, sig.Duration)
	shared := intersect(silenceBands(sig.Audio, min(-68, p.Noise), minSilence, sig.Duration), freezes, minSilence)
	for _, span := range mergeSpans(append(digital, shared...)) {
		conf := .82
		evidence := []string{"silencedetect"}
		if overlapWith(span, freezes) {
			conf = .94
			evidence = append(evidence, "freezedetect")
		}
		candidates = append(candidates, candidate(span, "chapter", "idle", "auto_detected", conf, evidence...))
		occupied = append(occupied, span)
	}
	for i, hint := range sig.Hints {
		output.Comments = append(output.Comments, hint.MS)
		end := min(sig.Duration, hint.MS+240_000)
		if i+1 < len(sig.Hints) {
			end = min(end, sig.Hints[i+1].MS)
		}
		if hint.Kind != "song" {
			end = min(end, hint.MS+45_000)
		}
		span := Interval{hint.MS, end}
		// A comment is a suggestion, and stops before a corroborated idle interval.
		for _, gap := range occupied {
			if gap.Start <= span.Start && span.Start < gap.End {
				span.End = span.Start
				break
			}
			if gap.Start > span.Start && gap.Start < span.End {
				span.End = gap.Start
			}
		}
		if span.End-span.Start < 1000 {
			continue
		}
		candidates = append(candidates, candidate(span, "chapter", hint.Kind, "comment_timestamp", min(.91, .64+.06*float64(hint.Votes)), "comment_timestamp"))
	}
	peak := 0
	var total float64
	var observed int
	for _, count := range sig.Bins {
		if count >= 0 {
			total += float64(count)
			observed++
			peak = max(peak, count)
		}
	}
	if observed > 0 && peak >= 4 {
		mean := total / float64(observed)
		threshold := max(4, math.Ceil(mean*2.8))
		for i, count := range sig.Bins {
			if float64(count) < threshold {
				continue
			}
			span := Interval{int64(i) * ChatBinMS, min(sig.Duration, int64(i+1)*ChatBinMS)}
			if span.valid() {
				candidates = append(candidates, candidate(span, "overlay", "highlight", "auto_detected", min(.92, .52+.38*float64(count)/float64(peak)), "danmaku_density"))
			}
		}
	}
	sort.SliceStable(candidates, func(i, j int) bool { return candidates[i].Start < candidates[j].Start })
	return output, candidates
}
