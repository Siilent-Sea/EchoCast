package exporter

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image/jpeg"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"echocast/internal/ffmpeg"
	"echocast/internal/store"
)

var ErrInput = errors.New("invalid export input")
var ErrMedia = errors.New("export output did not validate")

type Inputs struct{ Video, Audio string }
type Clip struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Start int64  `json:"start_ms"`
	End   int64  `json:"end_ms"`
}
type Outcome struct {
	ID       string `json:"id"`
	Name     string `json:"name,omitempty"`
	Error    string `json:"error,omitempty"`
	Start    int64  `json:"actual_start_ms,omitempty"`
	End      int64  `json:"actual_end_ms,omitempty"`
	Duration int64  `json:"duration_ms,omitempty"`
	Width    int    `json:"width,omitempty"`
	Height   int    `json:"height,omitempty"`
	Video    string `json:"video_codec,omitempty"`
	Audio    string `json:"audio_codec,omitempty"`
	TimeMS   int64  `json:"elapsed_ms"`
}
type Engine struct {
	FF       *ffmpeg.Supervisor
	Tools    func() (string, string)
	Previews Previews
}
type Probe struct {
	Format struct {
		Duration string `json:"duration"`
	}
	Streams []struct {
		Type   string `json:"codec_type"`
		Codec  string `json:"codec_name"`
		Width  int
		Height int
	}
}

func probe(ctx context.Context, ff *ffmpeg.Supervisor, probePath string, file *os.File) (Probe, error) {
	var info Probe
	out, err := ff.RunProbe(ctx, probePath, []string{"-v", "error", "-protocol_whitelist", "fd", "-f", "mov", "-i", "fd:", "-show_entries", "format=duration:stream=codec_type,codec_name,width,height", "-of", "json"}, file)
	if err != nil {
		return info, err
	}
	err = json.Unmarshal([]byte(out.Stdout), &info)
	return info, err
}
func second(ms int64) string { return strconv.FormatFloat(float64(ms)/1000, 'f', 3, 64) }
func keyframe(ctx context.Context, ff *ffmpeg.Supervisor, probePath, input string, requested int64) (int64, error) {
	out, err := ff.RunProbe(ctx, probePath, []string{"-v", "error", "-protocol_whitelist", "http,tcp", "-f", "mov", "-select_streams", "v:0", "-skip_frame", "nokey",
		"-read_intervals", second(requested) + "%+5", "-show_entries", "frame=best_effort_timestamp_time,key_frame", "-of", "json", input}, nil)
	if err != nil {
		return 0, err
	}
	var report struct {
		Frames []struct {
			Time string `json:"best_effort_timestamp_time"`
			Key  int    `json:"key_frame"`
		}
	}
	if err := json.Unmarshal([]byte(out.Stdout), &report); err != nil {
		return 0, err
	}
	start := int64(-1)
	for _, frame := range report.Frames {
		sec, err := strconv.ParseFloat(frame.Time, 64)
		if err != nil || frame.Key != 1 || !(sec >= 0 && sec <= float64(requested)/1000) {
			continue
		}
		start = max(start, int64(sec*1000+.5))
	}
	if start < 0 {
		return 0, ErrMedia
	}
	return start, nil
}
func (e *Engine) Clip(ctx context.Context, root *os.Root, in Inputs, clip Clip, mode string) (result Outcome) {
	started := time.Now()
	result.ID = clip.ID
	defer func() { result.TimeMS = time.Since(started).Milliseconds() }()
	ff, fp := e.Tools()
	if ff == "" || fp == "" {
		result.Error = "media_tools_unavailable"
		return
	}
	if clip.Start < 0 || clip.End <= clip.Start || clip.End-clip.Start > 86400000 || mode != "fast" && mode != "accurate" {
		result.Error = "invalid_clip"
		return
	}
	start := clip.Start
	if mode == "fast" {
		var err error
		start, err = keyframe(ctx, e.FF, fp, in.Video, start)
		if err != nil {
			result.Error = "keyframe_unavailable"
			return
		}
	}
	stage := ".clip-" + store.ID()[:24] + ".part"
	out, err := root.OpenFile(stage, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		result.Error = "output_unavailable"
		return
	}
	defer root.Remove(stage)
	input := func(args []string, url string) []string {
		return append(args, "-ss", second(start), "-rw_timeout", "10000000", "-protocol_whitelist", "http,tcp", "-f", "mov", "-enable_drefs", "0", "-i", url)
	}
	args := input([]string{"-v", "error", "-threads", "2", "-filter_threads", "1"}, in.Video)
	audio := "0:a:0"
	if in.Audio != "" {
		args = input(args, in.Audio)
		audio = "1:a:0"
	}
	args = append(args, "-map", "0:v:0", "-map", audio, "-t", second(clip.End-start))
	if mode == "fast" {
		args = append(args, "-c", "copy")
	} else {
		args = append(args, "-c:v", "libx264", "-threads", "2", "-preset", "fast", "-c:a", "aac")
	}
	args = append(args, "-avoid_negative_ts", "make_zero", "-f", "mp4", "-movflags", "frag_keyframe+empty_moov+default_base_moof", "pipe:1")
	_, err = e.FF.Output(ctx, ff, args, nil, out)
	if err == nil {
		err = out.Sync()
	}
	if err == nil {
		_, err = out.Seek(0, 0)
	}
	if err == nil {
		var info Probe
		info, err = probe(ctx, e.FF, fp, out)
		for _, stream := range info.Streams {
			switch stream.Type {
			case "video":
				result.Video, result.Width, result.Height = stream.Codec, stream.Width, stream.Height
			case "audio":
				result.Audio = stream.Codec
			}
		}
		duration, _ := strconv.ParseFloat(info.Format.Duration, 64)
		if result.Video == "" || result.Audio == "" || !(duration > 0 && duration < 90000) {
			err = ErrMedia
		}
		result.Duration = int64(duration*1000 + .5)
	}
	out.Close()
	if err != nil {
		result.Error = "export_validation_failed"
		return
	}
	name := store.Component(strings.TrimSuffix(clip.Name, ".mp4"))
	if runes := []rune(name); len(runes) > 60 {
		name = string(runes[:60])
	}
	result.Name, err = store.Publish(root, stage, name+".mp4")
	if err != nil {
		result.Error = "publish_failed"
		return
	}
	result.Start, result.End = start, start+result.Duration
	return
}

const previewLimit = 20 << 20

type Image struct {
	Bytes         []byte
	Generation    uint64
	Width, Height int
	Expires       time.Time
	stamp         uint64
}
type Previews struct {
	mu    sync.Mutex
	items map[string]Image
	bytes int
	clock uint64
}

func (p *Previews) Add(image Image) (string, error) {
	if len(image.Bytes) == 0 || len(image.Bytes) > previewLimit {
		return "", ErrMedia
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.items == nil {
		p.items = map[string]Image{}
	}
	now := time.Now()
	for id, img := range p.items {
		if !now.Before(img.Expires) {
			p.bytes -= len(img.Bytes)
			delete(p.items, id)
		}
	}
	for p.bytes+len(image.Bytes) > previewLimit || len(p.items) >= 128 {
		var oldest string
		for id, img := range p.items {
			if oldest == "" || img.stamp < p.items[oldest].stamp {
				oldest = id
			}
		}
		p.bytes -= len(p.items[oldest].Bytes)
		delete(p.items, oldest)
	}
	p.clock++
	image.stamp, image.Expires = p.clock, now.Add(5*time.Minute)
	image.Bytes = bytes.Clone(image.Bytes)
	id := store.ID()
	p.items[id] = image
	p.bytes += len(image.Bytes)
	return id, nil
}
func (p *Previews) Get(id string, generation uint64) (Image, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	image, ok := p.items[id]
	if !ok || image.Generation != generation || time.Now().After(image.Expires) {
		return Image{}, os.ErrNotExist
	}
	p.clock++
	image.stamp = p.clock
	p.items[id] = image
	return image, nil
}
func (p *Previews) Commit(id string, gen uint64, root *os.Root, name string) (string, error) {
	// Serialize commit so the preview's explicit confirmation has single-use semantics.
	p.mu.Lock()
	defer p.mu.Unlock()
	image, ok := p.items[id]
	if !ok || image.Generation != gen || time.Now().After(image.Expires) {
		return "", os.ErrNotExist
	}
	stage := ".cover-" + store.ID()[:24] + ".part"
	f, err := root.OpenFile(stage, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return "", err
	}
	defer root.Remove(stage)
	if _, err = f.Write(image.Bytes); err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return "", err
	}
	name = store.Component(strings.TrimSuffix(name, ".jpg"))
	if runes := []rune(name); len(runes) > 60 {
		name = string(runes[:60])
	}
	result, err := store.Publish(root, stage, name+".jpg")
	if err == nil {
		p.bytes -= len(image.Bytes)
		delete(p.items, id)
	}
	return result, err
}

type imageBuffer struct{ bytes.Buffer }

func (b *imageBuffer) Write(p []byte) (int, error) {
	if b.Len()+len(p) > previewLimit {
		return 0, ErrMedia
	}
	return b.Buffer.Write(p)
}
func (e *Engine) Cover(ctx context.Context, input string, ms int64, aspect string, generation uint64) (string, Image, error) {
	ff, _ := e.Tools()
	if ff == "" || ms < 0 || aspect != "16:9" && aspect != "3:4" {
		return "", Image{}, ErrInput
	}
	a, b := 16, 9
	if aspect == "3:4" {
		a, b = 3, 4
	}
	unit := fmt.Sprintf("trunc(min(iw/%d,ih/%d)/2)*2", a, b)
	crop := fmt.Sprintf("crop='%s*%d':'%s*%d'", unit, a, unit, b)
	args := []string{"-v", "error", "-threads", "2", "-filter_threads", "1", "-ss", second(ms), "-rw_timeout", "10000000", "-protocol_whitelist", "http,tcp", "-f", "mov", "-enable_drefs", "0",
		"-i", input, "-map", "0:v:0", "-frames:v", "1", "-vf", crop, "-c:v", "mjpeg", "-q:v", "2", "-f", "image2pipe", "pipe:1"}
	var out imageBuffer
	if _, err := e.FF.Output(ctx, ff, args, nil, &out); err != nil {
		return "", Image{}, err
	}
	dimensions, err := jpeg.DecodeConfig(bytes.NewReader(out.Bytes()))
	if err != nil {
		return "", Image{}, err
	}
	image := Image{Bytes: out.Bytes(), Width: dimensions.Width, Height: dimensions.Height, Generation: generation}
	id, err := e.Previews.Add(image)
	return id, image, err
}
