package segments

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"echocast/internal/store"
)

const smartVersion = "echocast-signals/3"
const missingPeak int16 = -32768
const maxAnalysisMS int64 = 24 * 3600 * 1000

// The source factory validates identity and duration before the first fetch.
// Track resolvers reissue handles before each window on long runs.
type SmartSources struct {
	Generation func() uint64
	Resolve    func(context.Context, MediaRef) (Timeline, error)
}
type Timeline struct {
	Fingerprint string
	Duration    int64
	Audio       func(context.Context) (Input, error)
	Video       func(context.Context) (Input, error)
	Hints       func(context.Context) ([]TimestampHint, error)
	Density     func(context.Context) ([]int, error)
}
type rawRun struct {
	Format      string     `json:"format"`
	Ref         MediaRef   `json:"media_ref"`
	Generation  uint64     `json:"account_gen"`
	Fingerprint string     `json:"source_fingerprint"`
	AudioDone   []Interval `json:"audio_windows"`
	VideoDone   []Interval `json:"video_windows"`
	HintsDone   bool       `json:"comments_complete"`
	DensityDone bool       `json:"density_complete"`
	Complete    bool       `json:"complete"`
	Signals     Signals    `json:"signals"`
}

func (j *Jobs) Smart(s SmartSources) { j.smart = s }
func (j *Jobs) generation() uint64 {
	if j.smart.Generation != nil {
		return j.smart.Generation()
	}
	return 0
}
func (r *Repository) rawPath(ref MediaRef) string {
	return filepath.Join(r.dir, "cache", "signals", ref.Partition(), ref.Key()+".json")
}
func (j *Jobs) readRaw(ref MediaRef) (rawRun, error) {
	var raw rawRun
	if !ref.Valid() {
		return raw, ErrInput
	}
	b, err := os.ReadFile(j.repository.rawPath(ref))
	if err != nil {
		return raw, err
	}
	if len(b) > 24<<20 || json.Unmarshal(b, &raw) != nil || raw.Format != smartVersion || raw.Ref != ref || raw.Generation != j.generation() || raw.Signals.Duration < 1 || raw.Signals.Duration > maxAnalysisMS || len(raw.AudioDone) > len(analysisWindows(raw.Signals.Duration)) || len(raw.VideoDone) > len(analysisWindows(raw.Signals.Duration)) {
		return raw, os.ErrNotExist
	}
	return raw, nil
}
func (j *Jobs) latestPath(ref MediaRef) string { return j.repository.runPath(ref, "latest") }
func (j *Jobs) Latest(ref MediaRef) (AnalysisRun, error) {
	raw, err := j.readRaw(ref)
	if err != nil {
		return AnalysisRun{}, err
	}
	if !raw.Complete {
		return AnalysisRun{}, os.ErrNotExist
	}
	blob, err := os.ReadFile(j.latestPath(ref))
	if err != nil {
		return AnalysisRun{}, err
	}
	var latest AnalysisRun
	if json.Unmarshal(blob, &latest) != nil || latest.Ref != ref || latest.Fingerprint != raw.Fingerprint || latest.AnalyzerVersion != smartVersion || latest.AccountGen != raw.Generation {
		return AnalysisRun{}, os.ErrNotExist
	}
	return latest, nil
}
func (j *Jobs) Refuse(req Request) (AnalysisRun, error) {
	if req.Preset == "" {
		req.Preset = "standard"
	}
	p, err := parameters(req)
	if err != nil {
		return AnalysisRun{}, err
	}
	raw, err := j.readRaw(req.Ref)
	if err != nil || !raw.Complete {
		return AnalysisRun{}, os.ErrNotExist
	}
	return j.finishSmart(store.ID(), req, p, raw)
}
func (j *Jobs) finishSmart(id string, req Request, p Parameters, raw rawRun) (AnalysisRun, error) {
	if raw.Generation != j.generation() {
		return AnalysisRun{}, store.ErrConflict
	}
	observations, candidates := Fuse(raw.Signals, p, raw.Fingerprint)
	run := AnalysisRun{ID: id, AccountGen: raw.Generation, Ref: req.Ref, Fingerprint: raw.Fingerprint, AnalyzerVersion: smartVersion, Preset: req.Preset, Params: p,
		Phase: "completed", Completed: mergeSpans(append(slices.Clone(raw.AudioDone), raw.VideoDone...)),
		Missing: append([]string{}, raw.Signals.Missing...), Raw: observations, Candidates: candidates}
	if err := store.Atomic(j.repository.runPath(req.Ref, id), run); err != nil {
		return run, err
	}
	if err := store.Atomic(j.latestPath(req.Ref), run); err != nil {
		return run, err
	}
	return run, nil
}
func (j *Jobs) analyzeSmart(ctx context.Context, id, path string, req Request, p Parameters) {
	fail := func(code string) {
		j.change(id, func(job *Job) {
			job.Error = code
			job.Phase = "failed"
			if ctx.Err() != nil {
				job.Phase = "canceled"
				job.Error = ""
			}
		})
	}
	select {
	case <-ctx.Done():
		fail("")
		return
	case j.queue <- struct{}{}:
	}
	defer func() { <-j.queue }()
	update := func(stage string, pct int) {
		j.change(id, func(job *Job) { job.Phase = "running"; job.Stage = stage; job.Progress = max(job.Progress, pct) })
	}
	update("resolve", 0)
	generation := j.generation()
	existing, _ := j.readRaw(req.Ref)
	complete := func(raw rawRun) {
		if ctx.Err() != nil {
			fail("")
			return
		}
		run, err := j.finishSmart(id, req, p, raw)
		if err != nil {
			fail("storage_failed")
			return
		}
		j.change(id, func(job *Job) { job.Phase = "completed"; job.Stage = "fusion"; job.Progress = 100; job.Run = &run })
	}
	if existing.Complete && len(existing.Signals.Missing) == 0 && existing.Format == smartVersion && existing.Ref == req.Ref && existing.Generation == j.generation() {
		complete(existing)
		return
	}
	if j.smart.Resolve == nil {
		fail("source_unavailable")
		return
	}
	timeline, err := j.smart.Resolve(ctx, req.Ref)
	if err != nil || generation != j.generation() || timeline.Duration <= 0 || timeline.Duration > maxAnalysisMS {
		fail("source_unavailable")
		return
	}
	raw := rawRun{Format: smartVersion, Ref: req.Ref, Generation: generation, Fingerprint: timeline.Fingerprint,
		Signals: Signals{Duration: timeline.Duration, Bins: []int{}, Visual: []VisualSample{}, Hints: []TimestampHint{}, Missing: []string{}}}
	if existing.Fingerprint == raw.Fingerprint && existing.Signals.Duration == timeline.Duration && existing.Generation == raw.Generation && existing.Format == smartVersion {
		raw = existing
	}
	raw.Signals.Missing = []string{}
	raw.Complete = false
	checkpoint := func() bool {
		if ctx.Err() != nil || raw.Generation != j.generation() {
			fail("source_changed")
			return false
		}
		if err := store.Atomic(j.repository.rawPath(req.Ref), raw); err != nil {
			fail("storage_failed")
			return false
		}
		return true
	}
	windows := analysisWindows(timeline.Duration)
	if len(raw.Signals.Audio) == 0 && timeline.Audio != nil {
		raw.Signals.Audio = make([]int16, (timeline.Duration+SampleMS-1)/SampleMS)
		for i := range raw.Signals.Audio {
			raw.Signals.Audio[i] = missingPeak
		}
	}
	prepareWindow := func(core Interval) Interval {
		return Interval{max(0, core.Start-125000), min(core.End+125000, timeline.Duration)}
	}
	runTrack := func(visual bool, resolve func(context.Context) (Input, error), done *[]Interval) bool {
		label := "audio"
		start, end := 0, 46
		if visual {
			label = "freeze"
			start, end = 46, 87
		}
		if resolve == nil {
			raw.Signals.Missing = append(raw.Signals.Missing, label)
			return true
		}
		for _, core := range windows[len(*done):] {
			window := prepareWindow(core)
			sample, err := j.recordingPriority(ctx, func(windowCtx context.Context) (measured, error) {
				input, err := resolve(windowCtx)
				if err != nil {
					return measured{}, err
				}
				return j.measure(windowCtx, path, input, window, visual, func(t int64) {
					update(label, min(end, start+int((core.Start+min(t, core.End-core.Start))*int64(end-start)/timeline.Duration)))
				})
			}, func() { update("waiting_for_recorder", start) })
			if err != nil {
				if ctx.Err() != nil {
					fail("")
					return false
				}
				raw.Signals.Missing = append(raw.Signals.Missing, label)
				break
			}
			if visual {
				for _, point := range sample.Visual {
					if point.MS >= core.Start && point.MS < core.End {
						raw.Signals.Visual = append(raw.Signals.Visual, point)
					}
				}
				raw.Signals.Freeze = addCore(raw.Signals.Freeze, sample.Spans, core)
			} else {
				updates := 0
				for _, point := range sample.Peaks {
					i := point.ms / SampleMS
					if i >= 0 && i < int64(len(raw.Signals.Audio)) && i*SampleMS >= core.Start && i*SampleMS < core.End {
						raw.Signals.Audio[i] = point.level
						updates++
					}
				}
				if updates == 0 {
					raw.Signals.Missing = append(raw.Signals.Missing, label)
					break
				}
				raw.Signals.Silence = addCore(raw.Signals.Silence, sample.Spans, core)
			}
			*done = append(*done, core)
			if !checkpoint() {
				return false
			}
		}
		return true
	}
	if !runTrack(false, timeline.Audio, &raw.AudioDone) || !runTrack(true, timeline.Video, &raw.VideoDone) {
		return
	}
	if !raw.HintsDone {
		update("comments", 88)
		if timeline.Hints != nil && ctx.Err() == nil {
			raw.Signals.Hints, err = timeline.Hints(ctx)
			raw.HintsDone = err == nil
		}
		if !raw.HintsDone {
			raw.Signals.Missing = append(raw.Signals.Missing, "comments")
		}
	}
	if !raw.DensityDone {
		update("danmaku", 93)
		if timeline.Density != nil && ctx.Err() == nil {
			raw.Signals.Bins, err = timeline.Density(ctx)
			raw.DensityDone = err == nil
		}
		if !raw.DensityDone || slices.Contains(raw.Signals.Bins, -1) {
			raw.Signals.Missing = append(raw.Signals.Missing, "danmaku")
		}
	}
	slices.Sort(raw.Signals.Missing)
	raw.Signals.Missing = slices.Compact(raw.Signals.Missing)
	raw.Complete = true
	if checkpoint() {
		complete(raw)
	}
}

// A recorder starting during a scan cancels the media child and requeues
// only the uncommitted window. Completed windows remain on disk.
func (j *Jobs) recordingPriority(ctx context.Context, run func(context.Context) (measured, error), wait func()) (measured, error) {
	for {
		for j.supervisor.Recording() {
			wait()
			select {
			case <-ctx.Done():
				return measured{}, ctx.Err()
			case <-time.After(200 * time.Millisecond):
			}
		}
		child, cancel := context.WithCancel(ctx)
		ended := make(chan struct{})
		guard := make(chan bool, 1)
		go func() {
			tick := time.NewTicker(200 * time.Millisecond)
			defer tick.Stop()
			for {
				select {
				case <-ended:
					guard <- false
					return
				case <-child.Done():
					guard <- false
					return
				case <-tick.C:
					if j.supervisor.Recording() {
						cancel()
						guard <- true
						return
					}
				}
			}
		}()
		result, err := run(child)
		close(ended)
		preempted := <-guard
		cancel()
		if !preempted || ctx.Err() != nil {
			return result, err
		}
	}
}
func addCore(dest, spans []Interval, core Interval) []Interval {
	for _, row := range spans {
		cut := Interval{max(row.Start, core.Start), min(row.End, core.End)}
		if cut.valid() {
			dest = append(dest, cut)
		}
	}
	return mergeSpans(dest)
}

type peakSample struct {
	ms    int64
	level int16
}
type measured struct {
	Peaks  []peakSample
	Visual []VisualSample
	Spans  []Interval
}

var freezeEvent = regexp.MustCompile(`freeze_(start|end): ([0-9.eE+-]+)`)
var ptsTime = regexp.MustCompile(`pts_time:([0-9.eE+-]+)`)

func (j *Jobs) measure(ctx context.Context, path string, in Input, window Interval, visual bool, progress func(int64)) (measured, error) {
	var result measured
	var final, metadataMS int64
	begin := int64(-1)
	event, metric := silenceEvent, "lavfi.astats.Overall.Peak_level"
	if visual {
		event, metric = freezeEvent, "lavfi.signalstats.YAVG"
	}
	parseTime := func(v string) (int64, bool) {
		sec, err := strconv.ParseFloat(v, 64)
		return int64(math.Round(sec * 1000)), err == nil && !math.IsNaN(sec) && !math.IsInf(sec, 0)
	}
	stderr := lineReader{line: func(line string) {
		match := event.FindStringSubmatch(line)
		if match == nil {
			return
		}
		ms, ok := parseTime(match[2])
		if !ok {
			return
		}
		ms += window.Start
		if match[1] == "start" {
			begin = max(window.Start, ms)
			return
		}
		if begin >= 0 && ms > begin {
			result.Spans = append(result.Spans, Interval{begin, ms})
			begin = -1
		}
	}}
	last := int64(-1)
	stdout := lineReader{line: func(line string) {
		if v, ok := strings.CutPrefix(line, "out_time_us="); ok {
			if us, err := strconv.ParseInt(v, 10, 64); err == nil {
				final = max(final, us/1000)
				if final/1000 != last {
					last = final / 1000
					progress(final)
				}
			}
			return
		}
		if p := ptsTime.FindStringSubmatch(line); p != nil {
			if ms, ok := parseTime(p[1]); ok {
				metadataMS = window.Start + ms
			}
			return
		}
		if value, ok := strings.CutPrefix(line, metric+"="); ok {
			n, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
			if err != nil || math.IsNaN(n) || metadataMS < window.Start || metadataMS > window.End {
				return
			}
			if visual {
				sample := VisualSample{metadataMS, max(0, min(1, n/255))}
				if prev := len(result.Visual) - 1; prev >= 0 && sample.MS-result.Visual[prev].MS < 500 {
					result.Visual[prev].Difference = max(result.Visual[prev].Difference, sample.Difference)
				} else {
					result.Visual = append(result.Visual, sample)
				}
			} else {
				result.Peaks = append(result.Peaks, peakSample{metadataMS, int16(math.Round(max(-120, min(25, n)) * 10))})
			}
		}
	}}
	var feed io.Reader
	address, protocol := in.URL, "http,tcp"
	if in.Open != nil {
		f, err := in.Open()
		if err != nil {
			return result, err
		}
		defer f.Close()
		feed, address, protocol = f, "fd:", "fd"
	}
	args := []string{"-hide_banner", "-loglevel", "info", "-filter_threads", "1", "-threads", "2", "-protocol_whitelist", protocol}
	if visual {
		args = append(args, "-skip_frame", "nokey")
	}
	if in.Format != "" {
		args = append(args, "-f", in.Format)
	}
	if in.Format == "mov" {
		args = append(args, "-enable_drefs", "0", "-use_absolute_path", "0")
	}
	if window.Start > 0 {
		args = append(args, "-ss", fmt.Sprintf("%.3f", float64(window.Start)/1000))
	}
	args = append(args, "-i", address, "-t", fmt.Sprintf("%.3f", float64(window.End-window.Start)/1000))
	if visual {
		args = append(args, "-map", "0:v:0", "-an", "-sn", "-dn", "-vf", "scale=160:90,format=yuv420p,freezedetect=n=0.005:d=1,tblend=all_mode=difference,signalstats,metadata=mode=print:key="+metric+":file='pipe\\:1'")
	} else {
		args = append(args, "-map", "0:a:0", "-vn", "-sn", "-dn", "-af", "silencedetect=n=-38dB:d=0.25,aresample=8000,asetnsamples=n=800:p=0,astats=metadata=1:reset=1:measure_perchannel=none:measure_overall=Peak_level,ametadata=mode=print:key="+metric+":file='pipe\\:1'")
	}
	args = append(args, "-progress", "pipe:1", "-nostats", "-f", "null", "-")
	if _, err := j.supervisor.RunCancellable(ctx, path, args, feed, stdout.write, stderr.write); err != nil {
		return result, err
	}
	if begin >= 0 && window.Start+final > begin {
		result.Spans = append(result.Spans, Interval{begin, min(window.End, window.Start+final)})
	}
	if len(result.Peaks) == 0 && len(result.Visual) == 0 && len(result.Spans) == 0 {
		return result, errors.New("empty measurements")
	}
	return result, nil
}
