package providers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata"

	"google.golang.org/protobuf/encoding/protowire"
)

const archiveBase = "https://api.vtb.cat"

var archiveHeaders = http.Header{"Origin": {"https://vtb.cat"}, "Referer": {"https://vtb.cat/"}}

type Archive struct {
	http   *http.Client
	budget chan struct{}
}

func NewArchive(transport http.RoundTripper) *Archive {
	return &Archive{HTTP(10*time.Second, transport, false), make(chan struct{}, 2)}
}

type Entry struct {
	ID           string    `json:"id"`
	Viewer       string    `json:"viewer_uid,omitempty"`
	Streamer     string    `json:"streamer_uid"`
	Room         string    `json:"room_id"`
	StreamerName string    `json:"streamer_name"`
	Kind         string    `json:"kind"`
	Text         string    `json:"text"`
	At           time.Time `json:"at"`
	Money        float64   `json:"yuan"`
	Avatar       string    `json:"avatar,omitempty"`
}
type ArchiveResult struct {
	Entries      []Entry `json:"entries"`
	ScannedPages int     `json:"scanned_pages"`
	ScannedRows  int     `json:"scanned_rows"`
	Total        int     `json:"provider_total"`
	Complete     bool    `json:"complete"`
	Exhausted    bool    `json:"exhausted"`
	Partial      bool    `json:"partial"`
	Scope        string  `json:"scope"`
}

func (a *Archive) Viewer(ctx context.Context, viewer, streamer string, startPage int) (ArchiveResult, error) {
	select {
	case a.budget <- struct{}{}:
		defer func() { <-a.budget }()
	case <-ctx.Done():
		return ArchiveResult{}, ctx.Err()
	default:
		return ArchiveResult{}, ErrUnavailable
	}
	result := ArchiveResult{Entries: []Entry{}, Scope: viewer}
	if streamer != "" {
		result.Scope = streamer
	}
	count := 1
	if streamer != "" {
		count = 5
	}
	seen := map[string]bool{}
	for i := 0; i < count; i++ {
		page := max(1, startPage) + i
		query := url.Values{"uid": {viewer}, "pn": {strconv.Itoa(page)}, "ps": {"50"}, "order": {"time"}, "pb": {"1"}}
		blob, err := get(ctx, a.http, archiveBase+"/actions?"+query.Encode(), archiveHeaders, 4<<20)
		if err != nil {
			if result.ScannedPages == 0 {
				return result, err
			}
			result.Partial = true
			break
		}
		rows, total, err := decodeActions(blob)
		if err != nil {
			if result.ScannedPages == 0 {
				return result, err
			}
			result.Partial = true
			break
		}
		result.Total = total
		result.ScannedPages++
		result.ScannedRows += len(rows)
		for _, entry := range rows {
			if entry.Viewer != "" && entry.Viewer != viewer || streamer != "" && entry.Streamer != streamer {
				continue
			}
			if entry.ID != "" && seen[entry.ID] {
				continue
			}
			seen[entry.ID] = true
			result.Entries = append(result.Entries, entry)
		}
		if len(rows) < 50 || total > 0 && page*50 >= total {
			result.Exhausted = true
			result.Complete = startPage <= 1
			// The provider has no more rows, so another request would duplicate known coverage.
			break
		}
	}
	return result, nil
}

type wireField struct {
	number protowire.Number
	bytes  []byte
	value  uint64
}

func fields(data []byte, limit int) ([]wireField, error) {
	out := []wireField{}
	for len(data) > 0 {
		if len(out) >= limit {
			return nil, ErrUnavailable
		}
		n, kind, read := protowire.ConsumeTag(data)
		if read < 1 {
			return nil, ErrUnavailable
		}
		data = data[read:]
		f := wireField{number: n}
		switch kind {
		case protowire.BytesType:
			f.bytes, read = protowire.ConsumeBytes(data)
		case protowire.VarintType:
			f.value, read = protowire.ConsumeVarint(data)
		case protowire.Fixed32Type:
			var v uint32
			v, read = protowire.ConsumeFixed32(data)
			f.value = uint64(v)
		case protowire.Fixed64Type:
			f.value, read = protowire.ConsumeFixed64(data)
		default:
			return nil, ErrUnavailable
		}
		if read < 1 {
			return nil, ErrUnavailable
		}
		out = append(out, f)
		data = data[read:]
	}
	return out, nil
}
func decimal(id uint64) string {
	if id == 0 {
		return ""
	}
	return strconv.FormatUint(id, 10)
}

type rawAction struct {
	ID       json.Number     `json:"id"`
	Viewer   json.Number     `json:"from_id"`
	Streamer json.Number     `json:"liver_id"`
	Room     json.Number     `json:"live_room"`
	Name     string          `json:"liver_name"`
	Kind     string          `json:"action_name"`
	Text     string          `json:"extra"`
	Money    float64         `json:"gift_price"`
	At       json.RawMessage `json:"created_at"`
}

func decodeActions(blob []byte) ([]Entry, int, error) {
	var out = []Entry{}
	if bytes.HasPrefix(bytes.TrimSpace(blob), []byte("{")) {
		var response struct {
			Items []rawAction
			Total json.Number
		}
		if json.Unmarshal(blob, &response) != nil || response.Items == nil {
			return nil, 0, ErrUnavailable
		}
		total, _ := response.Total.Int64()
		for _, a := range response.Items {
			out = append(out, Entry{ID: string(a.ID), Viewer: string(a.Viewer), Streamer: string(a.Streamer), Room: string(a.Room), StreamerName: a.Name, Kind: a.Kind, Text: a.Text, Money: max(0, a.Money), At: archiveTime(a.At)})
		}
		return out, int(total), nil
	}
	root, err := fields(blob, 4096)
	if err != nil {
		return nil, 0, err
	}
	var total int
	for _, f := range root {
		switch f.number {
		case 4:
			total = int(f.value)
		case 1:
			row, err := fields(f.bytes, 256)
			if err != nil {
				continue
			}
			var e Entry
			var gift string
			for _, f := range row {
				switch f.number {
				case 1:
					e.Kind = string(f.bytes)
				case 3:
					ts, _ := fields(f.bytes, 8)
					var seconds, nanos int64
					for _, v := range ts {
						if v.number == 1 {
							seconds = int64(v.value)
						}
						if v.number == 2 {
							nanos = int64(v.value)
						}
					}
					if seconds > 0 {
						e.At = time.Unix(seconds, nanos).UTC()
					}
				case 5:
					e.Text = string(f.bytes)
				case 6:
					e.Viewer = decimal(f.value)
				case 9:
					gift = string(f.bytes)
				case 10:
					money := float64(math.Float32frombits(uint32(f.value)))
					if money > 0 && money < 1e9 {
						e.Money = money
					}
				case 14:
					e.ID = decimal(f.value)
				case 16:
					e.Room = decimal(f.value)
				case 17:
					e.Streamer = decimal(f.value)
				case 18:
					e.StreamerName = string(f.bytes)
				}
			}
			if e.Text == "" {
				e.Text = gift
			}
			if e.Streamer != "" {
				out = append(out, e)
			}
		}
	}
	return out, total, nil
}

var asia, _ = time.LoadLocation("Asia/Shanghai")

func ParseStart(raw string) (time.Time, error) {
	if n, err := strconv.ParseInt(raw, 10, 64); err == nil && n > 0 {
		if n > 1e12 {
			return time.UnixMilli(n).In(asia), nil
		}
		return time.Unix(n, 0).In(asia), nil
	}
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02 15:04:05", "2006-01-02T15:04:05", "2006-01-02 15:04:05Z07:00"} {
		if parsed, err := time.ParseInLocation(layout, raw, asia); err == nil {
			return parsed.In(asia), nil
		}
	}
	return time.Time{}, errors.New("unknown archive timestamp")
}
func archiveTime(raw json.RawMessage) time.Time {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		v, _ := ParseStart(s)
		return v
	}
	var object struct {
		Seconds json.Number
		Nanos   int64
	}
	if json.Unmarshal(raw, &object) == nil {
		secs, _ := object.Seconds.Int64()
		if secs > 0 {
			return time.Unix(secs, object.Nanos).In(asia)
		}
	}
	v, _ := ParseStart(string(raw))
	return v
}

type Broadcast struct {
	ID       string    `json:"id"`
	Title    string    `json:"title"`
	Start    time.Time `json:"start_at"`
	Duration int64     `json:"duration_sec,omitempty"`
}

func (a *Archive) Calendar(ctx context.Context, uid string) ([]Broadcast, error) {
	select {
	case a.budget <- struct{}{}:
		defer func() { <-a.budget }()
	case <-ctx.Done():
		return nil, ctx.Err()
	default:
		return nil, ErrUnavailable
	}
	address := archiveBase + "/liver/space?" + url.Values{"uid": {uid}}.Encode()
	data, err := get(ctx, a.http, address, archiveHeaders, 8<<20)
	if err != nil {
		return nil, err
	}
	var response struct {
		Lives []struct {
			ID       json.Number
			Title    string
			Start    json.RawMessage `json:"start_at"`
			Duration int64           `json:"duration_sec"`
			Length   int64           `json:"duration"`
		} `json:"live_list"`
	}
	if json.Unmarshal(data, &response) != nil || response.Lives == nil {
		return nil, ErrUnavailable
	}
	out := []Broadcast{}
	for _, row := range response.Lives {
		at := archiveTime(row.Start)
		if at.IsZero() {
			continue
		}
		duration := max(row.Duration, row.Length)
		if duration < 0 || duration > 48*3600 {
			duration = 0
		}
		out = append(out, Broadcast{ID: fmt.Sprint(row.ID), Title: strings.TrimSpace(row.Title), Start: at, Duration: duration})
	}
	return out, nil
}
