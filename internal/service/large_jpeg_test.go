package service

import (
	"io"
	"strings"
	"testing"
)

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
