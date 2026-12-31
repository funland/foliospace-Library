package service

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"foliospace-reader/internal/db"
	"foliospace-reader/internal/store"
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
		{1700, 40000, false}, // exceeds 64 MP
		{1599, 32956, true},  // the reported cover
		{32956, 1599, true},
		{800, 40000, true}, // over the edge even under 36 MP
		{1, 65535, true},
		{1, 65536, false},
		{1600, 32768, true},
		{1600, 20000, false},
		{65535, 65535, false},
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

func TestLongJPEGPreviewOutputBounds(t *testing.T) {
	for _, source := range []image.Config{
		{Width: 1599, Height: 32956},
		{Width: 32956, Height: 1599},
		{Width: 1, Height: 65535},
		{Width: 65535, Height: 1},
		{Width: 8000, Height: 8000},
	} {
		w, h := largeJPEGPreviewDimensions(source, 32768)
		if err := validateImageDimensions(w, h, maxLargeJPEGPreviewPixels); err != nil {
			t.Fatalf("preview from %dx%d: %v", source.Width, source.Height, err)
		}
	}
	if err := validateImageDimensions(1599, 32956, maxDecodedImagePixels); err == nil {
		t.Fatal("ordinary full-resolution decoder must still reject the reported source")
	}
}

// Draw the exact reported dimensions without allocating a full-size source
// bitmap. The JPEG encoder reads pixels from this synthetic stripe image.
type tallJPEGFixture struct{ bounds image.Rectangle }

func (m tallJPEGFixture) ColorModel() color.Model { return color.RGBAModel }
func (m tallJPEGFixture) Bounds() image.Rectangle { return m.bounds }
func (m tallJPEGFixture) At(x, y int) color.Color {
	if y < m.bounds.Dy()/3 {
		return color.RGBA{230, 30, 50, 255}
	}
	if y < m.bounds.Dy()*2/3 {
		return color.RGBA{30, 160, 70, 255}
	}
	return color.RGBA{30, 50, 220, 255}
}

func TestReportedLongJPEGThumbnail(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	var original bytes.Buffer
	if err := jpeg.Encode(&original, tallJPEGFixture{image.Rect(0, 0, 1599, 32956)}, &jpeg.Options{Quality: 75}); err != nil {
		t.Fatal(err)
	}
	bytesBefore := bytes.Clone(original.Bytes())
	if _, _, err := decodeBoundedImage(original.Bytes(), maxDecodedImagePixels); err == nil {
		t.Fatal("ordinary decoder should refuse the original")
	}
	img, err := decodeThumbnailSource(context.Background(), original.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	b := img.Bounds()
	if err := validateImageDimensions(b.Dx(), b.Dy(), maxLargeJPEGPreviewPixels); err != nil {
		t.Fatal(err)
	}
	thumb := resizeImageToMaxWidth(cropImageToAspect(img, thumbnailTargetAspectRatio), thumbnailMaxWidth("medium"))
	if thumb.Bounds().Dx() > 640 || thumb.Bounds().Dx() <= 0 || thumb.Bounds().Dy() <= 0 {
		t.Fatalf("unexpected final thumbnail dimensions: %v", thumb.Bounds())
	}
	r, g, bl, _ := thumb.At(thumb.Bounds().Dx()/2, thumb.Bounds().Dy()/2).RGBA()
	if g <= r || g <= bl {
		t.Fatal("thumbnail did not use actual source content")
	}
	if !bytes.Equal(bytesBefore, original.Bytes()) {
		t.Fatal("source was modified")
	}

	// Exercise normal CBZ thumbnail queue and cache identity, not just the
	// decoder. The safe marker must suppress the direct 52.7 MP fallback
	// and bypass an old generic thumbnail stored under the unmarked key.
	root := t.TempDir()
	bookPath := filepath.Join(root, "long.cbz")
	if err := makeZipBytesAt(bookPath, map[string][]byte{"001.jpg": original.Bytes()}); err != nil {
		t.Fatal(err)
	}
	archiveBefore, err := os.ReadFile(bookPath)
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(bookPath)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := db.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	st := store.New(conn)
	lib, err := st.CreateLibrary("Comics", root)
	if err != nil {
		t.Fatal(err)
	}
	series, err := st.UpsertSeries(lib.ID, "Long", "Long")
	if err != nil {
		t.Fatal(err)
	}
	book, err := st.UpsertBook(series.ID, "Long", "cbz")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpsertFile(book.ID, lib.ID, bookPath, "long.cbz", info.Size(), info.ModTime(), ".cbz"); err != nil {
		t.Fatal(err)
	}
	book, err = st.BookByID(book.ID)
	if err != nil {
		t.Fatal(err)
	}
	svc := NewWithConfig(st, t.TempDir())
	svc.PauseThumbnailWorker()
	marker := svc.bookThumbnailSourceCacheMarker(book)
	if !strings.HasPrefix(marker, largeJPEGThumbnailMarker) {
		t.Fatalf("large JPEG cache marker = %q", marker)
	}
	oldKey, err := svc.bookThumbnailCacheKeyWithMarker(book, "small", "")
	if err != nil {
		t.Fatal(err)
	}
	newKey, err := svc.bookThumbnailCacheKey(book, "small")
	if err != nil || oldKey == newKey {
		t.Fatalf("failed to invalidate unmarked thumbnail cache: %v", err)
	}
	stream, err := svc.OpenBookThumbnail(book.ID, "small")
	if err != nil {
		t.Fatal(err)
	}
	_ = stream.Body.Close()
	if stream.SourceFallback {
		t.Fatal("oversize source must not be returned as a thumbnail")
	}
	svc.ResumeThumbnailWorker()
	if err := svc.ProcessNextThumbnailJobForTest(); err != nil {
		t.Fatal(err)
	}
	status, err := svc.ThumbnailWorkerStatus()
	if err != nil || status.Ready != 1 || status.Failed != 0 {
		t.Fatalf("thumbnail worker status = %+v; err %v", status, err)
	}
	cached, err := svc.OpenBookThumbnail(book.ID, "small")
	if err != nil {
		t.Fatal(err)
	}
	defer cached.Body.Close()
	actual, err := jpeg.Decode(cached.Body)
	if err != nil || !cached.CacheHit || actual.Bounds().Dx() != 320 {
		t.Fatalf("cached JPEG did not have expected dimensions and cache hit: %v", err)
	}
	assertCenterColorNear(t, actual, color.RGBA{30, 160, 70, 255})
	archiveAfter, err := os.ReadFile(bookPath)
	if err != nil || !bytes.Equal(archiveBefore, archiveAfter) {
		t.Fatal("source CBZ was modified")
	}
}
