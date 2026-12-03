package danmaku

import (
	"bytes"
	"compress/flate"
	"compress/zlib"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/andybalholm/brotli"
	"google.golang.org/protobuf/encoding/protowire"
)

func TestStyleMedalProtobufAndCompressedPackets(t *testing.T) {
	msg := []byte(`{"cmd":"DANMU_MSG:4:0:2:2:2:0","info":[[0,1,25,555,0,0,0,0,0,0,0,0,0,{"url":"https://i.hdslb.com/face.png"}],"word",[90873409283402934,"name",1],[8,"medal"],null,null,null,2]}`)
	event, ok := JSON(msg)
	if !ok || event.UID != "90873409283402934" || event.Name != "name" || event.Medal != "medal" || event.Image != "https://i.hdslb.com/face.png" || event.Color != 555 || !event.Admin || event.Guard != 2 {
		t.Fatalf("event=%+v", event)
	}
	stringField := func(data []byte, key protowire.Number, value string) []byte {
		return protowire.AppendString(protowire.AppendTag(data, key, protowire.BytesType), value)
	}
	intField := func(data []byte, key protowire.Number, value uint64) []byte {
		return protowire.AppendVarint(protowire.AppendTag(data, key, protowire.VarintType), value)
	}
	gift := stringField(nil, 2, "gift")
	gift = intField(gift, 3, 2)
	gift = intField(gift, 7, 1000)
	gift = stringField(gift, 9, "paid-id")
	pb := intField(nil, 1, 9007199254740999)
	pb = stringField(pb, 2, "name")
	pb = stringField(pb, 10, string(gift))
	payload := fmt.Sprintf(`{"cmd":"SEND_GIFT_V2","data":{"pb":%q}}`, base64.StdEncoding.EncodeToString(pb))
	wire := bytes.Join([][]byte{Packet(5, msg), Packet(5, []byte("{bad")), Packet(5, []byte(payload))}, nil)
	for _, version := range []uint16{2, 3} {
		var buf bytes.Buffer
		if version == 2 {
			w := zlib.NewWriter(&buf)
			w.Write(wire)
			w.Close()
		} else {
			w := brotli.NewWriter(&buf)
			w.Write(wire)
			w.Close()
		}
		packet := Packet(5, buf.Bytes())
		binary.BigEndian.PutUint16(packet[6:], version)
		events, err := Decode(packet)
		if err != nil || len(events) != 2 || events[1].UID != "9007199254740999" || events[1].ID != "paid-id" || events[1].Coin != 1000 || events[1].Count != 2 {
			t.Fatalf("ver=%d events=%+v err=%v", version, events, err)
		}
	}
}
func TestInflationBoundAndTruncatedXML(t *testing.T) {
	var z bytes.Buffer
	w := zlib.NewWriter(&z)
	w.Write(make([]byte, wireLimit+1))
	w.Close()
	packet := Packet(5, z.Bytes())
	binary.BigEndian.PutUint16(packet[6:], 2)
	if _, err := Decode(packet); err != ErrWire {
		t.Fatalf("inflate: %v", err)
	}
	input := []byte("<i><d p=\"1.25,1\">one &amp; \x01two</d><d p=\"2,1\">partial")
	var raw bytes.Buffer
	f, _ := flate.NewWriter(&raw, flate.BestSpeed)
	f.Write(input)
	f.Close()
	events, err := XML(raw.Bytes(), "deflate")
	if err != nil || len(events) != 1 || events[0].Text != "one & two" || events[0].Position != "1.25,1" {
		t.Fatalf("XML: %+v %v", events, err)
	}
}

func TestIntegerCountersFromDecimalWireNumbers(t *testing.T) {
	for _, test := range []struct {
		wire any
		want int64
	}{
		{"123.0", 123}, {json.Number("23.0"), 23}, {float64(27), 27}, {json.Number("1e3"), 1000}, {json.Number("9007199254740993"), 9007199254740993},
		{"NaN", 0}, {"1.5", 0}, {"9223372036854775808.0", 0},
	} {
		if got := number(test.wire); got != test.want {
			t.Errorf("number(%v)=%d, want %d", test.wire, got, test.want)
		}
	}
	event, ok := JSON([]byte(`{"cmd":"SEND_GIFT","data":{"tid":"gift","uid":"123","num":2.0,"coin_type":"gold","total_coin":"1000.0"}}`))
	if !ok || event.Count != 2 || event.Coin != 1000 {
		t.Fatalf("decimal gift: %+v", event)
	}
}

func TestDanmakuAndInteractDedupIDs(t *testing.T) {
	withExtra := []byte(`{"cmd":"DANMU_MSG","info":[[0,1,25,555,1700000123000,0,0,0,0,0,0,0,0,null,null,{"extra":"{\"id_str\":\"dm-unique-42\"}"}],"hello",[1001,"alice",0]]}`)
	ev, ok := JSON(withExtra)
	if !ok || ev.ID != "dm-unique-42" || ev.TS != 1700000123000 {
		t.Fatalf("expected extra id_str, got %+v", ev)
	}
	fallback := []byte(`{"cmd":"DANMU_MSG","info":[[0,1,25,555,1700000456000],"world",[1002,"bob",0]]}`)
	ev2, ok := JSON(fallback)
	if !ok || ev2.ID != "1002:1700000456000:world" {
		t.Fatalf("expected fallback danmaku ID, got %+v", ev2)
	}
	interact, ok := JSON([]byte(`{"cmd":"INTERACT_WORD","data":{"uid":2001,"uname":"carol","timestamp":1700000789,"msg_type":2}}`))
	if !ok || interact.ID != "2001:1700000789:2" {
		t.Fatalf("expected interact fallback ID, got %+v", interact)
	}
	intField := func(data []byte, key protowire.Number, value uint64) []byte {
		return protowire.AppendVarint(protowire.AppendTag(data, key, protowire.VarintType), value)
	}
	stringField := func(data []byte, key protowire.Number, value string) []byte {
		return protowire.AppendString(protowire.AppendTag(data, key, protowire.BytesType), value)
	}
	pb := intField(nil, 1, 3001)
	pb = stringField(pb, 2, "dave")
	pb = intField(pb, 5, 1)
	pb = intField(pb, 7, 1700000999)
	v2Payload := fmt.Sprintf(`{"cmd":"INTERACT_WORD_V2","data":{"pb":%q}}`, base64.StdEncoding.EncodeToString(pb))
	v2, ok := JSON([]byte(v2Payload))
	if !ok || v2.ID != "3001:1700000999:1" {
		t.Fatalf("expected INTERACT_WORD_V2 fallback ID, got %+v", v2)
	}
}
