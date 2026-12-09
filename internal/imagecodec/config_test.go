package imagecodec

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"io"
	"os"
	"testing"
)

func TestProgressiveJPEGWithAsymmetricChroma(t *testing.T) {
	data, err := os.ReadFile("testdata/asymmetric-progressive.jpeg")
	if err != nil {
		t.Fatal(err)
	}
	for _, sample := range []struct {
		name   string
		reader io.Reader
	}{
		{"buffer", bytes.NewReader(data)},
		{"archive member", io.LimitReader(bytes.NewReader(data), int64(len(data)))},
	} {
		t.Run(sample.name, func(t *testing.T) {
			config, err := Inspect(sample.reader)
			if err != nil || config.Format != "jpeg" || config.Width != 19 || config.Height != 21 {
				t.Fatalf("image config = %+v, error %v", config, err)
			}
			decoded, format, err := config.Decode(bytes.NewReader(data))
			if err != nil || format != "jpeg" || decoded.Bounds() != image.Rect(0, 0, 19, 21) {
				t.Fatalf("decoded %v, format %q, error %v", decoded, format, err)
			}
			for _, pixel := range []struct {
				x, y int
				want color.YCbCr
			}{
				{0, 0, color.YCbCr{Y: 100, Cb: 96, Cr: 80}},
				{15, 7, color.YCbCr{Y: 100, Cb: 96, Cr: 80}},
				{16, 7, color.YCbCr{Y: 100, Cb: 160, Cr: 80}},
				{0, 8, color.YCbCr{Y: 100, Cb: 96, Cr: 112}},
				{18, 20, color.YCbCr{Y: 100, Cb: 160, Cr: 144}},
			} {
				if got := decoded.At(pixel.x, pixel.y); got != pixel.want {
					t.Errorf("pixel (%d, %d) = %v, want %v", pixel.x, pixel.y, got, pixel.want)
				}
			}
			if _, _, err := config.Decode(bytes.NewReader(data[:len(data)-2])); err == nil {
				t.Fatal("accepted a JPEG with missing end marker")
			}
			if config.UsesJPEGCompatibility {
				oversized := bytes.Clone(data)
				sof := bytes.Index(oversized, []byte{0xff, 0xc2})
				binary.BigEndian.PutUint16(oversized[sof+5:], 4_000)
				binary.BigEndian.PutUint16(oversized[sof+7:], 4_000)
				if _, err := Inspect(bytes.NewReader(oversized)); err == nil {
					t.Fatal("accepted a JPEG header above the compatibility pixel limit")
				}
				if _, _, err := config.Decode(bytes.NewReader(oversized)); err == nil {
					t.Fatal("decoded a JPEG above the compatibility pixel limit")
				}
			}
		})
	}
}
