package segments

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"echocast/internal/store"
	"google.golang.org/protobuf/encoding/protowire"
)

func benchmarkSignals(duration int64, level int16) Signals {
	s := Signals{Duration: duration, Audio: make([]int16, duration/SampleMS), Bins: make([]int, duration/ChatBinMS)}
	for i := range s.Audio {
		s.Audio[i] = level
	}
	return s
}
func TestFourSignalAdversarialAccuracy(t *testing.T) {
	p, _ := parameters(Request{Preset: "standard"})
	var falseSkipped int64
	var matched, wanted, predicted int
	for _, test := range []string{"quiet_avatar", "speech_over_bgm", "engagement_spike", "multipart_comments"} {
		t.Run(test, func(t *testing.T) {
			raw := benchmarkSignals(90_000, -170)
			var truth []int64
			switch test {
			case "quiet_avatar":
				raw = benchmarkSignals(90_000, -580)
				for n := int64(0); n < 90_000; n += 1000 {
					raw.Visual = append(raw.Visual, VisualSample{n, .0001})
				}
			case "speech_over_bgm":
				for i := 0; i < 50; i++ {
					raw.Audio[i] = -1200
				}
				truth = []int64{0, 5000}
			case "engagement_spike":
				raw.Bins = []int{0, 1, 43, 0, 1, -1}
			case "multipart_comments":
				raw.Hints = ParseHints([]string{"P1 0:12 歌曲\nP2 0:21 演唱\n0:40 未标分段\nP3 0:22", "Ｐ２ ００：２４ song\nP2 1:31 超出时长"}, 2, 3, 90_000)
				truth = []int64{21000}
			}
			_, candidates := Fuse(raw, p, test)
			var skip int64
			var bounds []int64
			for _, c := range candidates {
				if c.Kind == "idle" {
					skip += c.End - c.Start
				}
				if c.Track == "chapter" {
					bounds = append(bounds, c.Start)
					if c.Kind == "idle" {
						bounds = append(bounds, c.End)
					}
				}
			}
			switch test {
			case "quiet_avatar", "engagement_spike":
				if skip != 0 {
					t.Fatalf("false-skipped %d ms", skip)
				}
				falseSkipped += skip
			case "speech_over_bgm":
				false := max(0, skip-5000)
				falseSkipped += false
				if false != 0 {
					t.Fatalf("BGM speech skipped by %d ms", false)
				}
			}
			if test == "engagement_spike" && (len(candidates) != 1 || candidates[0].Track != "overlay" || candidates[0].Kind != "highlight") {
				t.Fatalf("chat spike became chapter: %+v", candidates)
			}
			if test == "multipart_comments" && (len(candidates) != 1 || candidates[0].Source != "comment_timestamp" || len(raw.Hints) != 1 || raw.Hints[0].Votes != 2) {
				t.Fatalf("multipart timestamps escaped binding: %+v", raw.Hints)
			}
			for _, want := range truth {
				for _, got := range bounds {
					if got-want <= 500 && want-got <= 500 {
						matched++
						break
					}
				}
			}
			wanted += len(truth)
			predicted += len(bounds)
		})
	}
	t.Logf("false-skipped vocal/speech seconds %.3f; boundary precision %.3f (%d/%d), recall %.3f (%d/%d) within ±500 ms",
		float64(falseSkipped)/1000, float64(matched)/float64(predicted), matched, predicted, float64(matched)/float64(wanted), matched, wanted)
	if falseSkipped != 0 || matched != wanted || matched != predicted {
		t.Fatal("labeled evaluation failed")
	}
}
func TestDensityFieldsAndMissingBins(t *testing.T) {
	encode := func(ms uint64) []byte {
		return protowire.AppendBytes([]byte{10}, protowire.AppendVarint([]byte{16}, ms))
	}
	data := append(encode(0), encode(15000)...)
	data = append(data, encode(50_000)...)
	bins := make([]int, 2)
	if err := Accumulate(data, bins); err != nil || bins[0] != 1 || bins[1] != 1 {
		t.Fatalf("bins %v %v", bins, err)
	}
	if err := Accumulate([]byte{0x0a, 0xff}, bins); !errors.Is(err, ErrDensity) {
		t.Fatalf("malformed: %v", err)
	}
}
func TestRefusionCacheAndAtomicReviewEdits(t *testing.T) {
	ref := MediaRef{Kind: "bilibili", UID: "1", BVID: "BVTEST123456", CID: "2"}
	dir := t.TempDir()
	r := NewRepository(dir)
	j := &Jobs{repository: r}
	s := benchmarkSignals(30_000, -150)
	for i := 0; i < 58; i++ {
		s.Audio[i] = -1200
	}
	raw := rawRun{Format: smartVersion, Ref: ref, Fingerprint: "fixture", Complete: true, Signals: s}
	if err := store.Atomic(r.rawPath(ref), raw); err != nil {
		t.Fatal(err)
	}
	a, err := j.Refuse(Request{Ref: ref, Preset: "loose"})
	if err != nil || len(a.Candidates) != 0 {
		t.Fatalf("loose %+v %v", a, err)
	}
	b, err := j.Refuse(Request{Ref: ref, Preset: "strict"})
	if err != nil || len(b.Candidates) != 1 {
		t.Fatalf("strict %+v %v", b, err)
	}
	latest, err := j.Latest(ref)
	if err != nil || latest.ID != b.ID || !strings.HasSuffix(r.rawPath(ref), filepath.Join("1", "BVTEST123456_2.json")) {
		t.Fatalf("latest %+v %v", latest, err)
	}
	cut := int64(2500)
	edits := []ReviewEdit{{ID: b.Candidates[0].ID, Cut: &cut}}
	set, err := r.ApplyReviewed(ref, b.ID, 0, nil, edits)
	if err != nil || set.Revision != 1 || len(set.Chapters) != 2 || set.Chapters[0].End != cut || set.Chapters[1].Start != cut {
		t.Fatalf("split %+v %v", set, err)
	}
	if _, err := r.ApplyReviewed(ref, b.ID, 0, nil, edits); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("stale Apply %v", err)
	}
	set, err = r.Put(ref, 1, nil, nil, nil, true)
	if err != nil || len(set.Chapters) != 0 || len(set.Rejected) != 0 {
		t.Fatalf("undo %+v %v", set, err)
	}
}
