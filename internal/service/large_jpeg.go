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
)

const (
	maxLargeJPEGSourcePixels  int64 = 64_000_000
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
	return validateImageDimensions(width, height, maxLargeJPEGSourcePixels) == nil &&
		int64(width)*int64(height) > maxDecodedImagePixels
}

func renderLargeJPEGPreview(ctx context.Context, data []byte, source image.Config, requestedWidth int) ([]byte, error) {
	if !needsLargeJPEGPreview(source.Width, source.Height) || len(data) > maxPageTransformSourceBytes {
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

	lowres := "1"
	maxWidth := (source.Width + 1) / 2
	if requestedWidth <= (source.Width+3)/4 {
		lowres = "2"
		maxWidth = (source.Width + 3) / 4
	}
	width := boundedOutputWidth(min(requestedWidth, maxWidth), source.Width, source.Height, maxLargeJPEGPreviewPixels)
	height := max(1, source.Height*width/source.Width)
	if err := validateImageDimensions(width, height, maxLargeJPEGPreviewPixels); err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, "ffmpeg",
		"-nostdin", "-hide_banner", "-loglevel", "error", "-xerror",
		"-max_alloc", "134217728", "-protocol_whitelist", "pipe",
		"-f", "image2pipe", "-c:v", "mjpeg", "-threads", "1",
		"-lowres", lowres, "-max_pixels", fmt.Sprint(maxLargeJPEGSourcePixels),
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
	img, format, err := decodeBoundedImage(data, maxDecodedImagePixels)
	if err == nil || format != "jpeg" {
		return img, err
	}
	config, configErr := jpeg.DecodeConfig(bytes.NewReader(data))
	if configErr != nil || !needsLargeJPEGPreview(config.Width, config.Height) {
		return nil, err
	}
	preview, err := renderLargeJPEGPreview(ctx, data, config, 1024)
	if err != nil {
		return nil, err
	}
	return jpeg.Decode(bytes.NewReader(preview))
}
