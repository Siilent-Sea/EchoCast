package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"

	"echocast/internal/bili"
	"echocast/internal/danmaku"
	"echocast/internal/segments"
	"echocast/internal/store"
)

func (s *Server) smartTimeline(ctx context.Context, ref segments.MediaRef) (segments.Timeline, error) {
	if ref.Kind == "local_recording" {
		entry, ok := s.files.Read().Files[ref.RecordingID]
		if !ok || entry.Ref != ref {
			return segments.Timeline{}, os.ErrNotExist
		}
		info := s.probeMedia(ctx, entry)
		open := func(context.Context) (segments.Input, error) {
			return segments.Input{Fingerprint: ref.MediaRevision, DurationMS: info.DurationMS, Format: localFormat(entry.Relative), Open: func() (*os.File, error) { return s.openLocal(entry) }}, nil
		}
		timeline := segments.Timeline{Fingerprint: ref.MediaRevision, Duration: info.DurationMS}
		if info.Audio != "" {
			timeline.Audio = open
		}
		if info.Video != "" {
			timeline.Video = open
		}
		return timeline, nil
	}
	p, ok := s.findPart(ref.UID, ref.Key())
	if !ok || s.cfg.LocalURL == "" {
		return segments.Timeline{}, os.ErrNotExist
	}
	generation := s.Bili.Generation()
	detail, err := s.Bili.Detail(ctx, ref.BVID)
	if err != nil || string(detail.Owner.UID) != ref.UID {
		return segments.Timeline{}, os.ErrNotExist
	}
	slot := 0
	var duration int64
	for i, row := range detail.Pages {
		if string(row.CID) == ref.CID {
			slot = i + 1
			duration = row.Duration * 1000
			break
		}
	}
	if slot == 0 || duration <= 0 || generation != s.Bili.Generation() {
		return segments.Timeline{}, store.ErrConflict
	}
	fingerprint := fmt.Sprintf("%s:%s:%d", ref.UID, ref.Key(), duration)
	audio := func(ctx context.Context) (segments.Input, error) {
		h, err := s.Bili.Audio(ctx, s.Broker, p)
		return segments.Input{URL: s.cfg.LocalURL + h, DurationMS: duration, Format: "mov", Fingerprint: fingerprint}, err
	}
	video := func(ctx context.Context) (segments.Input, error) {
		h, err := s.Bili.FreezeTrack(ctx, s.Broker, p)
		return segments.Input{URL: s.cfg.LocalURL + h, DurationMS: duration, Format: "mov", Fingerprint: fingerprint}, err
	}
	return segments.Timeline{Fingerprint: fingerprint, Duration: duration, Audio: audio, Video: video,
		Hints: func(ctx context.Context) ([]segments.TimestampHint, error) {
			messages, err := s.Bili.Comments(ctx, string(detail.AID))
			if err != nil {
				return nil, err
			}
			return segments.ParseHints(messages, slot, len(detail.Pages), duration), nil
		},
		Density: func(ctx context.Context) ([]int, error) { return s.density(ctx, ref.CID, duration) },
	}, nil
}
func (s *Server) density(ctx context.Context, cid string, duration int64) ([]int, error) {
	bins := make([]int, (duration+segments.ChatBinMS-1)/segments.ChatBinMS)
	const span = 360_000 / segments.ChatBinMS
	for i := range bins {
		bins[i] = -1
	}
	var last error
	received := 0
	for start := 0; start < len(bins); start += span {
		data, _, err := s.Bili.DanmakuPage(ctx, cid, start/span+1)
		if err != nil {
			last = err
			if errors.Is(err, bili.ErrCooldown) || ctx.Err() != nil || received == 0 {
				break
			}
			continue
		}
		pages := make([]int, len(bins))
		if err := segments.Accumulate(data, pages); err != nil {
			last = err
			if received == 0 {
				break
			}
			continue
		}
		for i := start; i < min(start+span, len(bins)); i++ {
			bins[i] = pages[i]
		}
		received++
	}
	if received > 0 || ctx.Err() != nil || errors.Is(last, bili.ErrCooldown) {
		return bins, last
	}
	b, encoding, err := s.Bili.DanmakuPage(ctx, cid, 0)
	if err != nil {
		return bins, err
	}
	rows, err := danmaku.XML(b, encoding)
	if err != nil {
		return bins, err
	}
	cutoff := len(bins) - 1
	if len(rows) >= 9500 {
		cutoff = -1
	}
	counts := make([]int, len(bins))
	for _, row := range rows {
		position, _, _ := strings.Cut(row.Position, ",")
		sec, err := strconv.ParseFloat(position, 64)
		if err != nil || !(sec >= 0 && sec < float64(duration)/1000) {
			continue
		}
		bin := int(sec) / 15
		counts[bin]++
		cutoff = max(cutoff, bin)
	}
	copy(bins[:cutoff+1], counts[:cutoff+1])
	return bins, nil
}
func (s *Server) analysisLatest(w http.ResponseWriter, r *http.Request) {
	var ref segments.MediaRef
	if err := json.Unmarshal([]byte(r.URL.Query().Get("media_ref")), &ref); err != nil || !ref.Valid() {
		problem(w, 400, "invalid_media_ref")
		return
	}
	if ref.Kind == "local_recording" && !owner(r) {
		problem(w, 403, "owner_required")
		return
	}
	if !s.availableRef(ref) {
		problem(w, 404, "resource_unavailable")
		return
	}
	value, err := s.jobs.Latest(ref)
	if errors.Is(err, os.ErrNotExist) {
		write(w, 200, map[string]any{"found": false, "run": nil})
		return
	}
	if err != nil {
		sendError(w, err)
		return
	}
	write(w, 200, map[string]any{"found": true, "run": value})
}
func (s *Server) analysisRefusion(w http.ResponseWriter, r *http.Request) {
	var request segments.Request
	if !input(w, r, &request) {
		return
	}
	if request.Ref.Kind == "local_recording" && !owner(r) {
		problem(w, 403, "owner_required")
		return
	}
	if !s.availableRef(request.Ref) {
		problem(w, 404, "resource_unavailable")
		return
	}
	value, err := s.jobs.Refuse(request)
	if err != nil {
		sendError(w, err)
		return
	}
	write(w, 200, value)
}
