package danmaku

import (
	"bytes"
	"compress/flate"
	"compress/gzip"
	"compress/zlib"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"encoding/xml"
	"errors"
	"io"
	"math"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/andybalholm/brotli"
	"google.golang.org/protobuf/encoding/protowire"
)

const wireLimit = 4 << 20

var ErrWire = errors.New("invalid or oversized danmaku frame")

type Event struct {
	Type   string `json:"type"`
	UID    string `json:"uid,omitempty"`
	Name   string `json:"name,omitempty"`
	ID     string `json:"id,omitempty"`
	Text   string `json:"text,omitempty"`
	Image  string `json:"image,omitempty"`
	Medal  string `json:"medal,omitempty"`
	Color  int64  `json:"color,omitempty"`
	Count  int64  `json:"count,omitempty"`
	Coin   int64  `json:"coin,omitempty"`
	Action int64  `json:"action,omitempty"`
	Admin  bool   `json:"admin,omitempty"`
	Guard  int64  `json:"guard,omitempty"`
	TS     int64  `json:"timestamp,omitempty"`
}

func Packet(op uint32, body []byte) []byte {
	packet := make([]byte, 16+len(body))
	binary.BigEndian.PutUint32(packet, uint32(len(packet)))
	binary.BigEndian.PutUint16(packet[4:], 16)
	binary.BigEndian.PutUint16(packet[6:], 1)
	binary.BigEndian.PutUint32(packet[8:], op)
	binary.BigEndian.PutUint32(packet[12:], 1)
	copy(packet[16:], body)
	return packet
}
func Decode(data []byte) ([]Event, error) {
	if len(data) > wireLimit {
		return nil, ErrWire
	}
	out := []Event{}
	budget := wireLimit
	packets := 0
	var decode func([]byte, int) error
	decode = func(data []byte, depth int) error {
		if depth > 3 {
			return ErrWire
		}
		for len(data) > 0 {
			packets++
			if len(data) < 16 || packets > 4096 {
				return ErrWire
			}
			length := int(binary.BigEndian.Uint32(data))
			header := int(binary.BigEndian.Uint16(data[4:]))
			ver := binary.BigEndian.Uint16(data[6:])
			op := binary.BigEndian.Uint32(data[8:])
			if header < 16 || length < header || length > len(data) {
				return ErrWire
			}
			payload := data[header:length]
			data = data[length:]
			if ver == 2 || ver == 3 {
				var reader io.Reader = brotli.NewReader(bytes.NewReader(payload))
				if ver == 2 {
					z, err := zlib.NewReader(bytes.NewReader(payload))
					if err != nil {
						return ErrWire
					}
					reader = z
				}
				unpacked, err := io.ReadAll(io.LimitReader(reader, int64(budget)+1))
				if closer, ok := reader.(io.Closer); ok {
					closer.Close()
				}
				if err != nil || len(unpacked) > budget {
					return ErrWire
				}
				budget -= len(unpacked)
				if err := decode(unpacked, depth+1); err != nil {
					return err
				}
				continue
			}
			if ver > 1 {
				continue
			}
			switch op {
			case 5:
				if event, ok := JSON(payload); ok {
					out = append(out, event)
				}
			case 3:
				if len(payload) >= 4 {
					out = append(out, Event{Type: "popularity", Count: int64(binary.BigEndian.Uint32(payload))})
				}
			case 8:
				var auth struct {
					Code int `json:"code"`
				}
				if json.Unmarshal(payload, &auth) != nil || auth.Code != 0 {
					return ErrWire
				}
			}
		}
		return nil
	}
	err := decode(data, 0)
	return out, err
}
func at(list []any, i int) any {
	if i < len(list) {
		return list[i]
	}
	return nil
}
func list(v any) []any { a, _ := v.([]any); return a }
func text(v any) string {
	switch a := v.(type) {
	case string:
		return a
	case json.Number:
		return a.String()
	}
	return ""
}
func number(v any) int64 {
	raw := strings.TrimSpace(text(v))
	if n, err := strconv.ParseInt(raw, 10, 64); err == nil {
		return n
	}
	f, ok := v.(float64)
	if !ok {
		var err error
		f, err = strconv.ParseFloat(raw, 64)
		if err != nil {
			return 0
		}
	}
	if f >= -0x1p63 && f < 0x1p63 && math.Trunc(f) == f {
		return int64(f)
	}
	return 0
}
func image(raw string) string {
	u, err := url.Parse(raw)
	if err == nil && u.Scheme == "https" && u.User == nil && strings.HasSuffix(strings.ToLower(u.Hostname()), ".hdslb.com") {
		return raw
	}
	return ""
}
func JSON(payload []byte) (Event, bool) {
	var raw struct {
		Type string         `json:"cmd"`
		Info []any          `json:"info"`
		Data map[string]any `json:"data"`
	}
	dec := json.NewDecoder(bytes.NewReader(payload))
	dec.UseNumber()
	if dec.Decode(&raw) != nil {
		return Event{}, false
	}
	key, _, _ := strings.Cut(raw.Type, ":")
	event := Event{Type: key}
	switch key {
	case "DANMU_MSG":
		style, who, medal := list(at(raw.Info, 0)), list(at(raw.Info, 2)), list(at(raw.Info, 3))
		event.Text, event.UID, event.Name = text(at(raw.Info, 1)), text(at(who, 0)), text(at(who, 1))
		event.Guard, event.Color, event.Medal = number(at(raw.Info, 7)), number(at(style, 3)), text(at(medal, 1))
		event.TS = number(at(style, 4))
		a, _ := at(who, 2).(bool)
		event.Admin = a || number(at(who, 2)) != 0
		if img, ok := at(style, 13).(map[string]any); ok {
			event.Image = image(text(img["url"]))
		}
		if meta, ok := at(style, 15).(map[string]any); ok {
			switch extra := meta["extra"].(type) {
			case string:
				var parsed struct {
					ID string `json:"id_str"`
				}
				if json.Unmarshal([]byte(extra), &parsed) == nil && parsed.ID != "" {
					event.ID = parsed.ID
				}
			case map[string]any:
				event.ID = text(extra["id_str"])
			}
		}
		if event.ID == "" && (event.UID != "" || event.TS != 0) {
			event.ID = event.UID + ":" + strconv.FormatInt(event.TS, 10) + ":" + event.Text
		}
		return event, event.Text != "" || event.Image != ""
	case "SEND_GIFT_V2", "INTERACT_WORD_V2", "ONLINE_RANK_V3":
		return decodePB(key, text(raw.Data["pb"]))
	case "LIVE", "PREPARING":
		return event, true
	case "WATCHED_CHANGE":
		event.Count = number(raw.Data["num"])
		return event, true
	case "SUPER_CHAT_MESSAGE", "SEND_GIFT", "GUARD_BUY", "INTERACT_WORD", "ONLINE_RANK_COUNT":
		event.UID = text(raw.Data["uid"])
		event.ID = text(raw.Data["tid"])
		if event.ID == "" {
			event.ID = text(raw.Data["id"])
		}
		event.Name = text(raw.Data["uname"])
		event.Count = number(raw.Data["num"])
		event.TS = number(raw.Data["timestamp"])
		if event.TS == 0 {
			event.TS = number(raw.Data["start_time"])
		}
		event.Text = text(raw.Data["message"])
		if event.Text == "" {
			event.Text = text(raw.Data["giftName"])
		}
		switch key {
		case "SUPER_CHAT_MESSAGE":
			event.Coin = 1000 * number(raw.Data["price"])
			if info, ok := raw.Data["user_info"].(map[string]any); ok {
				event.Name = text(info["uname"])
			}
		case "SEND_GIFT":
			if text(raw.Data["coin_type"]) == "gold" {
				event.Coin = number(raw.Data["total_coin"])
			}
		case "GUARD_BUY":
			event.Coin = max(0, event.Count) * number(raw.Data["price"])
			event.Guard = number(raw.Data["guard_level"])
			if event.ID == "" {
				event.ID = event.UID + ":" + strconv.FormatInt(event.TS, 10) + ":" + strconv.FormatInt(event.Guard, 10)
			}
		case "INTERACT_WORD":
			event.Action = number(raw.Data["msg_type"])
			if event.ID == "" && (event.UID != "" || event.TS != 0) {
				event.ID = event.UID + ":" + strconv.FormatInt(event.TS, 10) + ":" + strconv.FormatInt(event.Action, 10)
			}
		case "ONLINE_RANK_COUNT":
			event.Count = number(raw.Data["count"])
		}
		return event, true
	}
	return Event{}, false
}

type field struct {
	n uint64
	b []byte
}

func protobuf(bytes []byte) map[protowire.Number]field {
	fields := map[protowire.Number]field{}
	for count := 0; len(bytes) > 0; count++ {
		no, typ, n := protowire.ConsumeTag(bytes)
		if n < 0 || count >= 128 {
			return nil
		}
		bytes = bytes[n:]
		var v field
		switch typ {
		case protowire.VarintType:
			v.n, n = protowire.ConsumeVarint(bytes)
		case protowire.BytesType:
			v.b, n = protowire.ConsumeBytes(bytes)
		case protowire.Fixed32Type, protowire.Fixed64Type:
			n = protowire.ConsumeFieldValue(no, typ, bytes)
		default:
			return nil
		}
		if n < 0 {
			return nil
		}
		fields[no] = v
		bytes = bytes[n:]
	}
	return fields
}
func fieldText(v field) string {
	if utf8.Valid(v.b) {
		return string(v.b)
	}
	return ""
}
func id(v field) string {
	if len(v.b) > 0 {
		return fieldText(v)
	}
	if v.n == 0 {
		return ""
	}
	return strconv.FormatUint(v.n, 10)
}
func decodePB(kind, encoded string) (Event, bool) {
	if len(encoded) > 256<<10 {
		return Event{}, false
	}
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return Event{}, false
	}
	p := protobuf(raw)
	if len(p) == 0 {
		return Event{}, false
	}
	e := Event{Type: kind}
	switch kind {
	case "SEND_GIFT_V2":
		e.UID, e.Name, e.Image, e.Guard = id(p[1]), fieldText(p[2]), image(fieldText(p[3])), int64(p[5].n)
		if face := image(fieldText(protobuf(protobuf(p[15].b)[2].b)[2])); face != "" {
			e.Image = face
		}
		gift := protobuf(p[10].b)
		e.Text, e.Count, e.Coin, e.Action, e.ID, e.TS = fieldText(gift[2]), int64(gift[3].n), int64(gift[7].n), int64(gift[8].n), id(gift[9]), int64(gift[10].n)
	case "INTERACT_WORD_V2":
		e.UID, e.Name, e.Action, e.TS = id(p[1]), fieldText(p[2]), int64(p[5].n), int64(p[7].n)
		e.Image = image(fieldText(protobuf(protobuf(p[22].b)[2].b)[2]))
		if e.ID == "" && (e.UID != "" || e.TS != 0) {
			e.ID = e.UID + ":" + strconv.FormatInt(e.TS, 10) + ":" + strconv.FormatInt(e.Action, 10)
		}
	case "ONLINE_RANK_V3":
		e.Count = int64(p[2].n)
	}
	return e, true
}

type XMLLine struct {
	Position string `xml:"p,attr"`
	Text     string `xml:",chardata"`
}

func XML(data []byte, encoding string) ([]XMLLine, error) {
	if len(data) > wireLimit {
		return nil, ErrWire
	}
	var r io.ReadCloser
	var err error
	reader := bytes.NewReader(data)
	switch encoding {
	case "gzip":
		r, err = gzip.NewReader(reader)
	case "zlib":
		r, err = zlib.NewReader(reader)
	case "deflate":
		r, err = zlib.NewReader(reader)
		if err != nil {
			reader.Reset(data)
			r = flate.NewReader(reader)
			err = nil
		}
	case "", "identity":
		trimmed := bytes.TrimSpace(data)
		if len(trimmed) > 0 && trimmed[0] != '<' {
			if len(data) >= 2 && data[0] == 0x1f && data[1] == 0x8b {
				return XML(data, "gzip")
			}
			return XML(data, "deflate")
		}
	default:
		return nil, ErrWire
	}
	if err != nil {
		return nil, ErrWire
	}
	if r != nil {
		defer r.Close()
		data, err = io.ReadAll(io.LimitReader(r, wireLimit+1))
		if err != nil || len(data) > wireLimit {
			return nil, ErrWire
		}
	}
	data = bytes.Map(func(r rune) rune {
		if r < 32 && r != 9 && r != 10 && r != 13 {
			return -1
		}
		return r
	}, data)
	if final := bytes.LastIndex(data, []byte("</d>")); !bytes.Contains(data, []byte("</i>")) && final >= 0 {
		data = append(append([]byte{}, data[:final+4]...), []byte("</i>")...)
	}
	decoder := xml.NewDecoder(bytes.NewReader(data))
	var out struct {
		Lines []XMLLine `xml:"d"`
	}
	decoder.Strict = false
	if err := decoder.Decode(&out); err != nil {
		return nil, err
	}
	if len(out.Lines) > 9600 {
		out.Lines = out.Lines[:9600]
	}
	return out.Lines, nil
}
