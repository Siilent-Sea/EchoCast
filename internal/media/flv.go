package media

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"time"
)

const maxTag = 8 << 20

type FormatError struct{ Reason string }

func (e *FormatError) Error() string { return fmt.Sprintf("invalid FLV: %s", e.Reason) }

type clockTrack struct {
	seen                        bool
	lastRaw                     uint32
	lastTime, unwrapped, offset int64
	config                      []byte
}
type Normalizer struct {
	twoTracks       bool
	first           uint32
	firstTrack      byte
	queued          [][]byte
	queuedBytes     int
	waitingSince    time.Time
	stash           []byte
	header, started bool
	tracks          [2]clockTrack
	epoch, latest   int64
	pendingShift    int64
	shift           [2]bool
	failed          error
}

func Timestamp(h []byte) uint32 {
	return uint32(h[7])<<24 | uint32(h[4])<<16 | uint32(h[5])<<8 | uint32(h[6])
}
func setTimestamp(h []byte, ts uint32) {
	h[4], h[5], h[6], h[7] = byte(ts>>16), byte(ts>>8), byte(ts), byte(ts>>24)
}
func (n *Normalizer) fail(reason string) error { n.failed = &FormatError{reason}; return n.failed }
func (n *Normalizer) End() error {
	if n.failed != nil {
		return n.failed
	}
	if !n.header || len(n.stash) != 0 {
		return n.fail("truncated framing")
	}
	return nil
}
func (n *Normalizer) Feed(chunk []byte, emit func([]byte) error) error {
	if n.failed != nil {
		return n.failed
	}
	n.stash = append(n.stash, chunk...)
	if !n.header {
		if len(n.stash) < 9 {
			return nil
		}
		offset := int(binary.BigEndian.Uint32(n.stash[5:9]))
		if string(n.stash[:3]) != "FLV" || n.stash[3] != 1 || offset < 9 || offset > 65536 {
			return n.fail("header")
		}
		if len(n.stash) < offset+4 {
			return nil
		}
		if binary.BigEndian.Uint32(n.stash[offset:offset+4]) != 0 {
			return n.fail("initial previous tag size")
		}
		if err := emit(n.stash[:offset+4]); err != nil {
			return err
		}
		n.twoTracks = n.stash[4]&5 == 5
		n.stash = n.stash[offset+4:]
		n.header = true
	}
	for len(n.stash) >= 11 {
		h := n.stash
		size := int(h[1])<<16 | int(h[2])<<8 | int(h[3])
		if size > maxTag {
			return n.fail("tag larger than 8 MB")
		}
		if (h[0] != 8 && h[0] != 9 && h[0] != 18) || h[8]|h[9]|h[10] != 0 {
			return n.fail("tag header")
		}
		end := size + 11
		if len(h) < end+4 {
			break
		}
		if binary.BigEndian.Uint32(h[end:end+4]) != uint32(end) {
			return n.fail("previous tag size")
		}
		if err := n.normalize(h[:end+4], emit); err != nil {
			return err
		}
		n.stash = h[end+4:]
	}
	if len(n.stash) == 0 {
		n.stash = nil
	}
	return nil
}
func sequence(h []byte) bool {
	p := h[11 : len(h)-4]
	return len(p) >= 2 && p[1] == 0 && (h[0] == 9 && p[0]&15 == 7 || h[0] == 8 && p[0]>>4 == 10)
}
func (n *Normalizer) normalize(tag []byte, emit func([]byte) error) error {
	mediaFrame := tag[0] != 18 && !sequence(tag)
	if n.twoTracks && !n.started && (mediaFrame || len(n.queued) > 0) {
		raw := Timestamp(tag)
		if len(n.queued) == 0 {
			n.first = raw
			n.firstTrack = tag[0]
			n.waitingSince = time.Now()
		}
		n.queued = append(n.queued, bytes.Clone(tag))
		n.queuedBytes += len(tag)
		second := mediaFrame && tag[0] != n.firstTrack
		if !second && n.queuedBytes < 1<<20 && len(n.queued) < 64 && time.Since(n.waitingSince) < 150*time.Millisecond {
			return nil
		}
		return n.flush(raw, second, emit)
	}
	return n.writeTag(tag, emit)
}
func (n *Normalizer) flush(raw uint32, second bool, emit func([]byte) error) error {
	if len(n.queued) == 0 {
		return nil
	}
	// A second track can begin a little earlier even if its first tag arrives
	// second. Hold a bounded startup prefix so both sides preserve that offset.
	n.epoch = int64(n.first)
	delta := int64(int32(raw - n.first))
	if second && delta < 0 && delta >= -5000 {
		n.epoch += delta
	}
	n.started = true
	queued := n.queued
	n.queued = nil
	for _, tag := range queued {
		if err := n.writeTag(tag, emit); err != nil {
			return err
		}
	}
	return nil
}
func (n *Normalizer) Finish(emit func([]byte) error) error {
	if err := n.End(); err != nil {
		return err
	}
	return n.flush(0, false, emit)
}
func (n *Normalizer) writeTag(h []byte, emit func([]byte) error) error {
	ts := Timestamp(h)
	if h[0] == 18 {
		ts = 0
	} else {
		index := int(h[0] - 8)
		track := &n.tracks[index]
		if sequence(h) {
			p := h[11 : len(h)-4]
			if len(track.config) > 0 && !bytes.Equal(track.config, p) {
				// Keep the previous raw clock for streams that reset their counter
				// during a codec change. The discontinuity path then realigns A/V.
				n.shift[index] = false
			}
			track.config = append(track.config[:0], p...)
			ts = 0
		} else {
			ts = n.frame(index, ts)
		}
	}
	setTimestamp(h, ts)
	return emit(h)
}
func (n *Normalizer) frame(index int, raw uint32) uint32 {
	t := &n.tracks[index]
	if !n.started {
		n.epoch = int64(raw)
		n.started = true
	}
	if !t.seen {
		t.unwrapped = n.epoch + int64(int32(raw-uint32(n.epoch)))
		if delta := t.unwrapped - n.epoch - n.latest; delta > 5000 || delta < -5000 {
			t.offset = n.latest - (t.unwrapped - n.epoch)
		}
	} else {
		delta := int64(int32(raw - t.lastRaw))
		t.unwrapped += delta
		if delta > 5000 || delta < -5000 {
			if n.shift[index] && abs(delta-n.pendingShift) < 5000 {
				t.offset -= n.pendingShift
				n.shift[index] = false
			} else {
				shift := t.unwrapped - n.epoch + t.offset - n.latest
				t.offset -= shift
				n.pendingShift = shift
				n.shift[1-index] = true
				n.shift[index] = false
			}
		}
	}
	t.seen = true
	t.lastRaw = raw
	t.lastTime = max(t.lastTime, t.unwrapped-n.epoch+t.offset)
	n.latest = max(n.latest, t.lastTime)
	return uint32(t.lastTime)
}
func abs(v int64) int64 {
	if v < 0 {
		return -v
	}
	return v
}
