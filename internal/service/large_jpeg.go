package service

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"os/exec"
	"time"

	"foliospace-reader/internal/imagecodec"
)

const (
	maxLargeJPEGSourcePixels  int64 = 64_000_000
	maxLargeJPEGSourceEdge          = 65_535 // JPEG SOF dimensions are unsigned 16-bit.
	maxLargeJPEGPreviewPixels       = 8_000_000
	maxLargeJPEGPreviewBytes        = 8 << 20
	largeJPEGPreviewTimeout         = 12 * time.Second
	largeJPEGThumbnailMarker        = "archive-large-jpeg-preview:v1:"
)

// Progressive JPEGs can still require coefficient storage even when decoded
// at a fraction of their full resolution. Serialize this path across readers
// and thumbnail jobs in addition to the regular image-transform limit.
var largeJPEGPreviewSlots = make(chan struct{}, 1)

func needsLargeJPEGPreview(width, height int) bool {
	// The normal decoder still rejects an edge over 32,768 and >36 MP.
	// Only the isolated, single-slot, low-resolution JPEG decoder may
	// accept a longer source edge, with its existing 64 MP input ceiling.
	if width <= 0 || height <= 0 || width > maxLargeJPEGSourceEdge || height > maxLargeJPEGSourceEdge {
		return false
	}
	pixels := int64(width) * int64(height)
	return pixels <= maxLargeJPEGSourcePixels &&
		(width > maxImageDimension || height > maxImageDimension || pixels > maxDecodedImagePixels)
}

func renderLargeJPEGPreview(ctx context.Context, data []byte, source image.Config, requestedWidth int) ([]byte, error) {
	strip := isStripSize(source.Width, source.Height)
	if len(data) > maxPageTransformSourceBytes || (!strip && !needsLargeJPEGPreview(source.Width, source.Height)) {
		return nil, fmt.Errorf("JPEG is outside the large preview limits")
	}
	ctx, cancel := context.WithTimeout(ctx, largeJPEGPreviewTimeout)
	defer cancel()
	select {
	case largeJPEGPreviewSlots <- struct{}{}:
		defer func() { <-largeJPEGPreviewSlots }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}

	pixelLimit := maxLargeJPEGSourcePixels
	if strip {
		if !baselineStrip(data, source) {
			return nil, fmt.Errorf("oversized strip requires a single baseline JPEG scan")
		}
		pixelLimit = maxStripJPEGSourcePixels
	}
	lowres := "1"
	maxWidth := (source.Width + 1) / 2
	if strip || requestedWidth <= (source.Width+3)/4 {
		lowres = "2"
		maxWidth = (source.Width + 3) / 4
	}
	width, height := largeJPEGPreviewDimensions(source, min(requestedWidth, maxWidth))
	if err := validateImageDimensions(width, height, maxLargeJPEGPreviewPixels); err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, "ffmpeg",
		"-nostdin", "-hide_banner", "-loglevel", "error", "-xerror",
		"-max_alloc", "134217728", "-protocol_whitelist", "pipe",
		"-f", "image2pipe", "-c:v", "mjpeg", "-threads", "1",
		"-lowres", lowres, "-max_pixels", fmt.Sprint(pixelLimit),
		"-err_detect", "explode", "-noautorotate", "-i", "pipe:0",
		"-map", "0:v:0", "-frames:v", "1", "-filter_threads", "1",
		"-vf", fmt.Sprintf("scale=%d:%d:flags=area,setsar=1", width, height),
		"-c:v", "mjpeg", "-threads", "1", "-q:v", "5", "-f", "image2pipe", "pipe:1")
	var out previewBuffer
	cmd.Stdin = bytes.NewReader(data)
	cmd.Stdout = &out
	cmd.Stderr = io.Discard
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("render bounded JPEG preview: %w", err)
	}
	result := out.data.Bytes()
	config, err := jpeg.DecodeConfig(bytes.NewReader(result))
	if err != nil || config.Width != width || config.Height != height || !bytes.HasSuffix(result, []byte{0xff, 0xd9}) {
		return nil, fmt.Errorf("invalid JPEG preview output")
	}
	return result, nil
}

// Bound both output edges as well as the pixel count. A 1-pixel wide
// image can only be represented approximately when its aspect exceeds the
// maximum output edge; keep it one pixel wide rather than allocate a tall frame.
func largeJPEGPreviewDimensions(source image.Config, requestedWidth int) (int, int) {
	if source.Width <= 0 || source.Height <= 0 {
		return 1, 1
	}
	width := boundedOutputWidth(min(requestedWidth, maxImageDimension), source.Width, source.Height, maxLargeJPEGPreviewPixels)
	maxWidthForHeight := int(int64(source.Width) * int64(maxImageDimension) / int64(source.Height))
	width = max(1, min(width, maxWidthForHeight))
	height := max(1, min(maxImageDimension, int(int64(source.Height)*int64(width)/int64(source.Width))))
	return width, height
}

type previewBuffer struct {
	data bytes.Buffer
}

func (buffer *previewBuffer) Write(data []byte) (int, error) {
	if len(data) > maxLargeJPEGPreviewBytes-buffer.data.Len() {
		return 0, fmt.Errorf("JPEG preview exceeds %d MiB limit", maxLargeJPEGPreviewBytes>>20)
	}
	return buffer.data.Write(data)
}

func decodeThumbnailSource(ctx context.Context, data []byte) (image.Image, error) {
	config, err := imagecodec.Inspect(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	if config.Format == "jpeg" && needsBoundedJPEG(config.Width, config.Height) {
		preview, err := renderLargeJPEGPreview(ctx, data, config.Config, 1024)
		if err != nil {
			return nil, err
		}
		return jpeg.Decode(bytes.NewReader(preview))
	}
	if err := validateImageDimensions(config.Width, config.Height, maxDecodedImagePixels); err != nil {
		return nil, err
	}
	img, _, err := config.Decode(bytes.NewReader(data))
	return img, err
}
