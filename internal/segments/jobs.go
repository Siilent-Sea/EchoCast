package segments

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"echocast/internal/ffmpeg"
	"echocast/internal/store"
)

var ErrBusy = errors.New("analysis queue full")
var ErrUnavailable = errors.New("FFmpeg unavailable")

type Parameters struct {
	Noise       float64 `json:"noise_db"`
	Silence     float64 `json:"min_silence_sec"`
	FreezeNoise float64 `json:"freeze_noise,omitempty"`
	Freeze      float64 `json:"min_freeze_sec,omitempty"`
}
type Input struct {
	Open        func() (*os.File, error)
	Format      string
	URL         string
	Fingerprint string
	DurationMS  int64
}
type Request struct {
	Smart  bool       `json:"smart,omitempty"`
	Ref    MediaRef   `json:"media_ref"`
	Preset string     `json:"preset_name"`
	Params Parameters `json:"params"`
}
type Job struct {
	Generation uint64       `json:"-"`
	Stage      string       `json:"stage,omitempty"`
	ID         string       `json:"id"`
	Ref        MediaRef     `json:"media_ref"`
	Phase      string       `json:"phase"`
	Progress   int          `json:"progress"`
	Error      string       `json:"error,omitempty"`
	Run        *AnalysisRun `json:"run,omitempty"`
}
type jobEntry struct {
	job    Job
	cancel context.CancelFunc
}
type Jobs struct {
	smart      SmartSources
	mu         sync.Mutex
	ctx        context.Context
	cancel     context.CancelFunc
	supervisor *ffmpeg.Supervisor
	repository *Repository
	resolve    func(context.Context, MediaRef) (Input, error)
	path       func() string
	notify     func(Job)
	queue      chan struct{}
	entries    map[string]*jobEntry
	order      []string
	wait       sync.WaitGroup
	closed     bool
}

func NewJobs(ctx context.Context, s *ffmpeg.Supervisor, r *Repository, resolve func(context.Context, MediaRef) (Input, error), path func() string, notify func(Job)) *Jobs {
	ctx, cancel := context.WithCancel(ctx)
	return &Jobs{ctx: ctx, cancel: cancel, supervisor: s, repository: r, resolve: resolve, path: path, notify: notify, queue: make(chan struct{}, 1), entries: map[string]*jobEntry{}}
}
func (j *Jobs) Close() {
	j.mu.Lock()
	j.closed = true
	j.cancel()
	j.mu.Unlock()
	j.wait.Wait()
}
func (j *Jobs) Get(id string) (Job, bool) {
	j.mu.Lock()
	defer j.mu.Unlock()
	entry, ok := j.entries[id]
	if !ok {
		return Job{}, false
	}
	return entry.job, true
}
func (j *Jobs) Cancel(id string) bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	entry, ok := j.entries[id]
	if ok {
		entry.cancel()
	}
	return ok
}
func parameters(req Request) (Parameters, error) {
	switch req.Preset {
	case "loose":
		return Parameters{Noise: -45, Silence: 8, FreezeNoise: .003, Freeze: 15}, nil
	case "standard":
		return Parameters{Noise: -38, Silence: 4, FreezeNoise: .005, Freeze: 8}, nil
	case "strict":
		return Parameters{Noise: -32, Silence: 2, FreezeNoise: .008, Freeze: 4}, nil
	case "custom":
		if req.Params.Noise >= -100 && req.Params.Noise <= -5 && req.Params.Silence >= 0.25 && req.Params.Silence <= 120 {
			p := req.Params
			if p.FreezeNoise == 0 {
				p.FreezeNoise = .005
			}
			if p.Freeze == 0 {
				p.Freeze = 8
			}
			if !(p.FreezeNoise >= .001 && p.FreezeNoise <= .05 && p.Freeze >= 1 && p.Freeze <= 120) {
				return Parameters{}, ErrInput
			}
			return p, nil
		}
	}
	return Parameters{}, ErrInput
}
func (j *Jobs) Start(req Request) (Job, error) {
	if req.Preset == "" {
		req.Preset = "standard"
	}
	params, err := parameters(req)
	if err != nil || !req.Ref.Valid() {
		return Job{}, ErrInput
	}
	path := j.path()
	if path == "" {
		return Job{}, ErrUnavailable
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.closed {
		return Job{}, context.Canceled
	}
	active := 0
	for _, e := range j.entries {
		if e.job.Phase == "queued" || e.job.Phase == "running" {
			active++
		}
	}
	if active >= 8 {
		return Job{}, ErrBusy
	}
	if len(j.order) >= 64 {
		for i, id := range j.order {
			phase := j.entries[id].job.Phase
			if phase != "queued" && phase != "running" {
				delete(j.entries, id)
				j.order = append(j.order[:i], j.order[i+1:]...)
				break
			}
		}
	}
	ctx, cancel := context.WithCancel(j.ctx)
	job := Job{ID: store.ID(), Ref: req.Ref, Phase: "queued", Generation: j.generation()}
	j.entries[job.ID] = &jobEntry{job, cancel}
	j.order = append(j.order, job.ID)
	j.wait.Add(1)
	go func() {
		defer j.wait.Done()
		defer cancel()
		if req.Smart {
			j.analyzeSmart(ctx, job.ID, path, req, params)
		} else {
			j.analyze(ctx, job.ID, path, req, params)
		}
	}()
	return job, nil
}
func (j *Jobs) change(id string, edit func(*Job)) {
	j.mu.Lock()
	job := &j.entries[id].job
	edit(job)
	copy := *job
	j.mu.Unlock()
	if j.notify != nil {
		j.notify(copy)
	}
}

var silenceEvent = regexp.MustCompile(`silence_(start|end): ([0-9.eE+-]+)`)

type lineReader struct {
	pending string
	line    func(string)
}

func (l *lineReader) write(chunk []byte) {
	l.pending += string(chunk)
	for {
		line, rest, ok := strings.Cut(l.pending, "\n")
		if !ok {
			break
		}
		l.line(line)
		l.pending = rest
	}
	if len(l.pending) > 8192 {
		l.pending = ""
	}
}
func (j *Jobs) analyze(ctx context.Context, id, path string, req Request, p Parameters) {
	fail := func(message string) {
		j.change(id, func(job *Job) {
			job.Phase = "failed"
			job.Error = message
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
	j.change(id, func(job *Job) { job.Phase = "running" })
	in, err := j.resolve(ctx, req.Ref)
	if err != nil {
		fail("source_unavailable")
		return
	}
	run := &AnalysisRun{ID: id, Ref: req.Ref, Fingerprint: in.Fingerprint, AnalyzerVersion: "silencedetect/1", Preset: req.Preset, Params: p,
		Phase: "completed", Missing: []string{"freeze", "comments", "danmaku"}, Completed: []Interval{},
		Raw: Observations{Silences: []Interval{}, Freezes: []Interval{}, Comments: []int64{}, DanmakuBins: []int{}}, Candidates: []Candidate{}}
	windows := analysisWindows(in.DurationMS)
	checkpointKey := sha256.Sum256(fmt.Appendf(nil, "%s:%s:%g:%g", run.AnalyzerVersion, in.Fingerprint, p.Noise, p.Silence))
	checkpoint := j.repository.runPath(req.Ref, "checkpoint-"+hex.EncodeToString(checkpointKey[:16]))
	if data, err := os.ReadFile(checkpoint); err == nil {
		var previous AnalysisRun
		if json.Unmarshal(data, &previous) == nil && previous.Fingerprint == run.Fingerprint && previous.Ref == req.Ref &&
			previous.AnalyzerVersion == run.AnalyzerVersion && previous.Params == p && len(previous.Completed) <= len(windows) {
			run.Completed = previous.Completed
			run.Raw.Silences = previous.Raw.Silences
		}
	}
	for i := len(run.Completed); i < len(windows); i++ {
		for j.supervisor.Recording() {
			select {
			case <-ctx.Done():
				fail("")
				return
			case <-time.After(time.Second):
			}
		}
		core := windows[i]
		overlap := int64(p.Silence*1000) + 1000
		padded := Interval{max(0, core.Start-overlap), min(in.DurationMS, core.End+overlap)}
		if in.DurationMS <= 0 {
			padded = Interval{}
		}
		observations, final, err := j.scan(ctx, path, in, p, padded, func(analyzed int64) {
			if in.DurationMS <= 0 {
				return
			}
			progress := int(min(99, (padded.Start+analyzed)*100/in.DurationMS))
			j.change(id, func(job *Job) { job.Progress = max(job.Progress, progress) })
		})
		if err != nil {
			fail("analysis_failed")
			return
		}
		if final <= 0 {
			fail("empty_audio")
			return
		}
		if core.End == 0 {
			core.End = final
		}
		for _, obs := range observations {
			next := Interval{max(obs.Start, core.Start), min(obs.End, core.End)}
			if !next.valid() {
				continue
			}
			n := len(run.Raw.Silences)
			if n > 0 && run.Raw.Silences[n-1].End >= next.Start {
				run.Raw.Silences[n-1].End = max(run.Raw.Silences[n-1].End, next.End)
			} else {
				run.Raw.Silences = append(run.Raw.Silences, next)
			}
		}
		run.Completed = append(run.Completed, core)
		if in.DurationMS > 0 {
			progress := *run
			progress.Phase = "checkpoint"
			if err := store.Atomic(checkpoint, progress); err != nil {
				fail("storage_failed")
				return
			}
		}
	}

	for _, i := range run.Raw.Silences {
		digest := sha256.Sum256(fmt.Appendf(nil, "%s:%d:%d", in.Fingerprint, i.Start, i.End))
		run.Candidates = append(run.Candidates, Candidate{ID: hex.EncodeToString(digest[:16]), Interval: i, Track: "chapter", Kind: "idle", Source: "auto_detected", Confidence: 0.7, Evidence: []string{"silencedetect"}})
	}
	if ctx.Err() != nil {
		fail("")
		return
	}
	if err := store.Atomic(j.repository.runPath(req.Ref, id), run); err != nil {
		if errors.Is(err, os.ErrPermission) {
			fail("storage_denied")
		} else {
			fail("storage_failed")
		}
		return
	}
	j.change(id, func(job *Job) { job.Phase = "completed"; job.Progress = 100; job.Run = run })
}

const windowMS = 20 * 60 * 1000

func analysisWindows(duration int64) []Interval {
	if duration <= 0 {
		return []Interval{{}}
	}
	windows := []Interval{}
	for start := int64(0); start < duration; start += windowMS {
		windows = append(windows, Interval{start, min(start+windowMS, duration)})
	}
	return windows
}

func (j *Jobs) scan(ctx context.Context, path string, in Input, p Parameters, window Interval, progress func(int64)) ([]Interval, int64, error) {
	var begin int64 = -1
	var final int64
	var observations []Interval
	stderr := lineReader{line: func(line string) {
		match := silenceEvent.FindStringSubmatch(line)
		if match == nil {
			return
		}
		sec, err := strconv.ParseFloat(match[2], 64)
		if err != nil {
			return
		}
		ms := window.Start + int64(math.Round(sec*1000))
		if match[1] == "start" {
			begin = max(window.Start, ms)
			return
		}
		if begin >= 0 && ms > begin {
			observations = append(observations, Interval{begin, ms})
		}
		begin = -1
	}}
	lastPercent := int64(-1)
	stdout := lineReader{line: func(line string) {
		value, ok := strings.CutPrefix(line, "out_time_us=")
		if !ok {
			return
		}
		us, err := strconv.ParseInt(value, 10, 64)
		if err != nil {
			return
		}
		final = max(final, us/1000)
		if final/1000 != lastPercent {
			lastPercent = final / 1000
			progress(final)
		}
	}}
	var feed io.Reader
	address, protocols := in.URL, "http,tcp"
	if in.Open != nil {
		file, err := in.Open()
		if err != nil {
			return nil, 0, err
		}
		defer file.Close()
		feed = file
		address, protocols = "fd:", "fd"
	}
	args := []string{"-hide_banner", "-loglevel", "info", "-filter_threads", "1", "-threads", "2", "-protocol_whitelist", protocols}
	if in.Format != "" {
		args = append(args, "-f", in.Format)
	}
	if in.Format == "mov" {
		args = append(args, "-enable_drefs", "0", "-use_absolute_path", "0")
	}
	if window.Start > 0 {
		args = append(args, "-ss", fmt.Sprintf("%.3f", float64(window.Start)/1000))
	}
	args = append(args, "-i", address)
	if window.End > window.Start {
		args = append(args, "-t", fmt.Sprintf("%.3f", float64(window.End-window.Start)/1000))
	}
	args = append(args, "-map", "0:a:0", "-vn", "-sn", "-dn", "-af", fmt.Sprintf("silencedetect=noise=%gdB:d=%g", p.Noise, p.Silence), "-progress", "pipe:1", "-nostats", "-f", "null", "-")
	if _, err := j.supervisor.RunCancellable(ctx, path, args, feed, stdout.write, stderr.write); err != nil {
		return nil, 0, err
	}
	if begin >= 0 && window.Start+final > begin {
		observations = append(observations, Interval{begin, window.Start + final})
	}
	return observations, final, nil
}
