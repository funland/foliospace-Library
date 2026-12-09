package service

import (
	"bytes"
	"image/jpeg"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDownsampleAsymmetricProgressiveJPEG(t *testing.T) {
	original, err := os.ReadFile(filepath.Join("..", "imagecodec", "testdata", "asymmetric-progressive.jpeg"))
	if err != nil {
		t.Fatal(err)
	}
	s := Service{imageTransforms: make(chan struct{}, 1)}
	display, err := s.downsamplePageStream(io.NopCloser(bytes.NewReader(original)), "image/jpeg", 10)
	if err != nil {
		t.Fatal(err)
	}
	defer display.Body.Close()
	config, err := jpeg.DecodeConfig(display.Body)
	if err != nil || display.ContentType != "image/jpeg" || config.Width != 10 || config.Height != 11 {
		t.Fatalf("display image dimensions = %+v, format %s, error %v", config, display.ContentType, err)
	}
}

func TestLargeJPEGPreviewLimits(t *testing.T) {
	for _, tt := range []struct {
		width, height int
		allowed       bool
	}{
		{6442, 8085, true},
		{6000, 6000, false},
		{8000, 8000, true},
		{8000, 8001, false},
		{1700, 40000, false},
		{0, 10000, false},
	} {
		if got := needsLargeJPEGPreview(tt.width, tt.height); got != tt.allowed {
			t.Fatalf("large image route for %dx%d = %v, want %v", tt.width, tt.height, got, tt.allowed)
		}
	}
	var out previewBuffer
	source := io.LimitReader(strings.NewReader(strings.Repeat("x", maxLargeJPEGPreviewBytes+1)), maxLargeJPEGPreviewBytes+1)
	if n, err := io.Copy(&out, source); err == nil || n != maxLargeJPEGPreviewBytes || out.data.Len() != maxLargeJPEGPreviewBytes {
		t.Fatalf("copied %d bytes into %d byte buffer with error %v", n, out.data.Len(), err)
	}
}
