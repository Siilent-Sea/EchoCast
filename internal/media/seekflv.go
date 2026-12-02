package media

import (
	"encoding/binary"
	"errors"
	"io"
	"os"
	"sync"
)

type Frame struct {
	Time     uint32
	offset   int64
	length   int64
	kind     byte
	sequence bool
}
type FLVIndex struct {
	Header     []byte
	Frames     []Frame
	Keyframes  []Frame
	DurationMS int64
	end        int64
	origin     uint32
}

var ErrFLV = errors.New("no playable FLV frames")

// IndexFLV reads framing and the two codec discriminator bytes. Payloads are
// skipped by offset, including the payload of large keyframes.
func IndexFLV(file *os.File, size int64) (*FLVIndex, error) {
	var header [13]byte
	if _, err := file.ReadAt(header[:9], 0); err != nil || string(header[:3]) != "FLV" || header[3] != 1 {
		return nil, ErrFLV
	}
	start := int64(binary.BigEndian.Uint32(header[5:]))
	if start < 9 || start > 65536 || start+4 > size {
		return nil, ErrFLV
	}
	idx := &FLVIndex{Header: make([]byte, start+4)}
	if _, err := file.ReadAt(idx.Header, 0); err != nil || binary.BigEndian.Uint32(idx.Header[start:]) != 0 {
		return nil, ErrFLV
	}
	var tag [11]byte
	var prev [4]byte
	var first uint32
	var seen bool
	for pos := start + 4; pos+15 <= size; {
		if _, err := file.ReadAt(tag[:], pos); err != nil {
			break
		}
		kind := tag[0]
		length := int64(tag[1])<<16 | int64(tag[2])<<8 | int64(tag[3])
		if length > maxTag || pos+length+15 > size || (kind != 8 && kind != 9 && kind != 18) {
			break
		}
		if _, err := file.ReadAt(prev[:], pos+length+11); err != nil || binary.BigEndian.Uint32(prev[:]) != uint32(length+11) {
			break
		}
		frame := Frame{Time: Timestamp(tag[:]), offset: pos, length: length + 15, kind: kind}
		if (kind == 8 || kind == 9) && length >= 2 {
			var codec [2]byte
			if _, err := file.ReadAt(codec[:], pos+11); err != nil {
				break
			}
			frame.sequence = codec[1] == 0 && (kind == 9 && codec[0]&15 == 7 || kind == 8 && codec[0]>>4 == 10)
			if frame.sequence {
				idx.Frames = append(idx.Frames, frame)
			}
			if !frame.sequence {
				if !seen {
					seen = true
					first = frame.Time
				}
				idx.DurationMS = max(idx.DurationMS, int64(int32(frame.Time-first)))
				if kind == 9 && codec[0]>>4 == 1 || kind == 8 && idx.Header[4]&1 == 0 && (len(idx.Keyframes) == 0 || frame.Time-idx.Keyframes[len(idx.Keyframes)-1].Time >= 1000) {
					idx.Keyframes = append(idx.Keyframes, frame)
				}
			}
		}
		pos += frame.length
		idx.end = pos
	}
	if len(idx.Keyframes) == 0 {
		return nil, ErrFLV
	}
	// An audio packet may precede the first video keyframe.
	idx.origin = first
	return idx, nil
}
func (idx *FLVIndex) OriginMS(start int64) int64 {
	f := idx.keyframe(start)
	return int64(int32(f.Time - idx.origin))
}
func (idx *FLVIndex) keyframe(start int64) Frame {
	chosen := idx.Keyframes[0]
	for _, frame := range idx.Keyframes {
		if int64(int32(frame.Time-idx.origin)) > start {
			break
		}
		chosen = frame
	}
	return chosen
}
func (idx *FLVIndex) Replay(w io.Writer, f *os.File, start int64) error {
	k := idx.keyframe(start)
	if _, err := w.Write(idx.Header); err != nil {
		return err
	}
	var audio, video Frame
	for _, frame := range idx.Frames {
		if frame.offset >= k.offset {
			break
		}
		if frame.kind == 8 {
			audio = frame
		} else {
			video = frame
		}
	}
	for _, frame := range []Frame{video, audio} {
		if frame.length == 0 {
			continue
		}
		if err := writeTag(w, f, frame.offset, frame.length, 0); err != nil {
			return err
		}
	}
	var hdr [11]byte
	for pos := k.offset; pos < idx.end; {
		if _, err := f.ReadAt(hdr[:], pos); err != nil {
			return err
		}
		size := int64(hdr[1])<<16 | int64(hdr[2])<<8 | int64(hdr[3])
		ts := uint32(max(0, int32(Timestamp(hdr[:])-k.Time)))
		if hdr[0] == 18 {
			ts = 0
		}
		if err := writeTag(w, f, pos, size+15, ts); err != nil {
			return err
		}
		pos += size + 15
	}
	return nil
}
func writeTag(w io.Writer, f *os.File, pos, length int64, ts uint32) error {
	var h [11]byte
	if _, err := f.ReadAt(h[:], pos); err != nil {
		return err
	}
	setTimestamp(h[:], ts)
	if _, err := w.Write(h[:]); err != nil {
		return err
	}
	_, err := io.Copy(w, io.NewSectionReader(f, pos+11, length-11))
	return err
}

type indexEntry struct {
	size, mtime int64
	idx         *FLVIndex
	stamp       uint64
}
type SeekCache struct {
	mu      sync.Mutex
	clock   uint64
	entries map[string]indexEntry
}

func (c *SeekCache) Index(key string, f *os.File) (*FLVIndex, error) {
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	size, mtime := info.Size(), info.ModTime().UnixNano()
	c.mu.Lock()
	c.clock++
	if old, ok := c.entries[key]; ok && old.size == size && old.mtime == mtime {
		old.stamp = c.clock
		c.entries[key] = old
		c.mu.Unlock()
		return old.idx, nil
	}
	c.mu.Unlock()
	idx, err := IndexFLV(f, size)
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = map[string]indexEntry{}
	}
	if len(c.entries) >= 24 {
		var oldest string
		for id, e := range c.entries {
			if oldest == "" || e.stamp < c.entries[oldest].stamp {
				oldest = id
			}
		}
		delete(c.entries, oldest)
	}
	c.clock++
	c.entries[key] = indexEntry{size, mtime, idx, c.clock}
	return idx, nil
}
