package service

import (
	"bytes"
	"encoding/binary"
	"image"
)

// Long comic strips can exceed the progressive decoder's coefficient budget.
// Only accept a single 8-bit baseline scan here. At 1/4 IDCT even 4:4:4
// decodes to at most 13.5 MP. Do not increase ordinary or progressive limits.
const maxStripJPEGSourcePixels int64 = 3840 * 56250
const stripJPEGMarker = largeJPEGThumbnailMarker + "strip-v1:"

func isStripSize(w, h int) bool {
	short, long := min(w, h), max(w, h)
	return short > 0 && short <= 3840 && long <= 56250 && long >= 5*short &&
		int64(short)*int64(long) > maxLargeJPEGSourcePixels
}

func needsBoundedJPEG(w, h int) bool {
	return needsLargeJPEGPreview(w, h) || int64(w)*int64(h) > maxLargeJPEGSourcePixels
}

// A SOF0 tag alone is insufficient: non-interleaved scans can also require
// full image coefficients. Validate frame layout and scan boundaries before
// giving ffmpeg the larger input allowance. Never trust markers inside APPs.
func baselineStrip(data []byte, source image.Config) bool {
	if !isStripSize(source.Width, source.Height) || !bytes.HasPrefix(data, []byte{0xff, 0xd8}) {
		return false
	}
	var ids []byte
	for pos := 2; pos < len(data) && pos < 1<<20; {
		if data[pos] != 0xff {
			return false
		}
		for pos < len(data) && data[pos] == 0xff {
			pos++
		}
		if pos+3 > len(data) {
			return false
		}
		marker := data[pos]
		pos++
		size := int(binary.BigEndian.Uint16(data[pos:]))
		if size < 2 || pos+size > len(data) {
			return false
		}
		body := data[pos+2 : pos+size]
		pos += size
		switch {
		case marker == 0xc0:
			if ids != nil || len(body) < 6 || body[0] != 8 || int(binary.BigEndian.Uint16(body[1:])) != source.Height ||
				int(binary.BigEndian.Uint16(body[3:])) != source.Width {
				return false
			}
			n := int(body[5])
			if (n != 1 && n != 3) || len(body) != 6+3*n {
				return false
			}
			for i := 0; i < n; i++ {
				id, sampling := body[6+i*3], body[7+i*3]
				if bytes.IndexByte(ids, id) >= 0 || (sampling != 0x11 && !(i == 0 && n == 3 && (sampling == 0x22 || sampling == 0x12 || sampling == 0x21))) {
					return false
				}
				ids = append(ids, id)
			}
		case marker == 0xda:
			n := len(ids)
			if n == 0 || len(body) != 4+2*n || int(body[0]) != n || !bytes.Equal(body[1+2*n:], []byte{0, 63, 0}) {
				return false
			}
			for i, id := range ids {
				if body[1+i*2] != id {
					return false
				}
			}
			start := pos
			for pos < len(data) {
				j := bytes.IndexByte(data[pos:], 0xff)
				if j < 0 {
					return false
				}
				pos += j + 1
				for pos < len(data) && data[pos] == 0xff {
					pos++
				}
				if pos >= len(data) {
					return false
				}
				code := data[pos]
				pos++
				if code == 0xd9 {
					return pos == len(data) && pos > start+2
				}
				if code != 0 && (code < 0xd0 || code > 0xd7) {
					return false
				}
			}
			return false
		case marker == 0xc4 || marker == 0xdb || marker == 0xdd || marker == 0xfe || (marker >= 0xe0 && marker <= 0xef):
			// Huffman/quantization tables, restart interval, comment or APP.
		default:
			return false
		}
	}
	return false
}
