package segments

import (
	"errors"

	"google.golang.org/protobuf/encoding/protowire"
)

var ErrDensity = errors.New("invalid danmaku segment")

// Accumulate parses a bounded provider page without retaining chat bodies.
// Unknown fields are skipped without copying their payloads.
func Accumulate(data []byte, bins []int) error {
	if len(data) > 4<<20 {
		return ErrDensity
	}
	entries := 0
	for len(data) > 0 {
		field, kind, n := protowire.ConsumeTag(data)
		if n <= 0 || kind == protowire.StartGroupType {
			return ErrDensity
		}
		data = data[n:]
		if field != 1 || kind != protowire.BytesType {
			n = protowire.ConsumeFieldValue(field, kind, data)
			if n < 0 {
				return ErrDensity
			}
			data = data[n:]
			continue
		}
		msg, n := protowire.ConsumeBytes(data)
		if n < 0 {
			return ErrDensity
		}
		data = data[n:]
		entries++
		if entries > 50_000 {
			return ErrDensity
		}
		for len(msg) > 0 {
			field, kind, n = protowire.ConsumeTag(msg)
			if n <= 0 || kind == protowire.StartGroupType {
				return ErrDensity
			}
			msg = msg[n:]
			if field == 2 && kind == protowire.VarintType {
				ms, n := protowire.ConsumeVarint(msg)
				if n < 0 {
					return ErrDensity
				}
				i := ms / ChatBinMS
				if i < uint64(len(bins)) {
					bins[i]++
				}
				break
			}
			n = protowire.ConsumeFieldValue(field, kind, msg)
			if n < 0 {
				return ErrDensity
			}
			msg = msg[n:]
		}
	}
	return nil
}
