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

func TestSingleScanStripGuard(t *testing.T) {
	cfg := image.Config{Width: 3200, Height: 56000}
	good := []byte{0xff, 0xd8, 0xff, 0xe1, 0, 4, 0xff, 0xc2, 0xff, 0xc0, 0, 11, 8, 0xda, 0xc0, 12, 128, 1, 1, 0x11, 0, 0xff, 0xda, 0, 8, 1, 1, 0, 0, 63, 0, 17, 0xff, 0, 0xff, 0xd0, 23, 0xff, 0xd9}
	if !isStripSize(3840, 56020) || !isStripSize(3840, 22092) || !isStripSize(56020, 3840) {
		t.Fatal("wide strip refused")
	}
	if !baselineStrip(good, cfg) {
		t.Fatal("valid layout refused")
	}
	for _, bad := range []int{0, 3, 5, 9, 12, 13, 16, 19, 22, 25, 29, 33, 38} {
		data := bytes.Clone(good)
		data[bad] = 0xc2
		if baselineStrip(data, cfg) {
			t.Fatalf("accepted malformed marker at %d", bad)
		}
	}
	for n := 0; n < len(good); n++ {
		if baselineStrip(good[:n], cfg) {
			t.Fatalf("accepted prefix %d", n)
		}
	}
	if baselineStrip(append(bytes.Clone(good), good...), cfg) {
		t.Fatal("multiple images")
	}
	for _, pair := range [][2]int{{3841, 56000}, {3840, 56251}, {3840, 18000}, {8001, 8001}, {3200, 20000}, {65535, 65535}, {0, 56000}} {
		if isStripSize(pair[0], pair[1]) {
			t.Fatalf("strip bounds %v", pair)
		}
	}
}

func TestStripComicDisplayAndCover(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	var encoded bytes.Buffer
	if err := jpeg.Encode(&encoded, tallJPEGFixture{image.Rect(0, 0, 3200, 56000)}, nil); err != nil {
		t.Fatal(err)
	}
	source := encoded.Bytes()
	if _, _, err := decodeBoundedImage(source, maxDecodedImagePixels); err == nil {
		t.Fatal("full decode")
	}
	root := t.TempDir()
	path := filepath.Join(root, "synthetic-strip.zip")
	if err := makeZipBytesAt(path, map[string][]byte{"001.jpg": source}); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	dbConn, err := db.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer dbConn.Close()
	st := store.New(dbConn)
	lib, err := st.CreateLibrary("Strips", root)
	if err != nil {
		t.Fatal(err)
	}
	series, err := st.UpsertSeries(lib.ID, "Test", "Test")
	if err != nil {
		t.Fatal(err)
	}
	book, err := st.UpsertBook(series.ID, "Test", "zip")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = st.UpsertFile(book.ID, lib.ID, path, filepath.Base(path), info.Size(), info.ModTime(), ".zip"); err != nil {
		t.Fatal(err)
	}
	book, err = st.BookByID(book.ID)
	if err != nil {
		t.Fatal(err)
	}
	svc := NewWithConfig(st, t.TempDir())
	svc.PauseThumbnailWorker()
	original, err := svc.OpenPage(book.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := io.ReadAll(original.Body)
	original.Body.Close()
	if err != nil || !bytes.Equal(source, raw) {
		t.Fatal("changed original")
	}
	check := func(s PageStream, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		defer s.Body.Close()
		im, err := jpeg.Decode(s.Body)
		if err != nil {
			t.Fatal(err)
		}
		w, h := im.Bounds().Dx(), im.Bounds().Dy()
		if w < 660 || h < 11550 || w*h > maxLargeJPEGPreviewPixels {
			t.Fatalf("preview %dx%d", w, h)
		}
		for i := 0; i < 3; i++ {
			r, g, b, _ := im.At(w/2, h*(2*i+1)/6).RGBA()
			if (i == 0 && r <= max(g, b)) || (i == 1 && g <= max(r, b)) || (i == 2 && b <= max(r, g)) {
				t.Fatalf("missing stripe %d", i)
			}
		}
		t.Logf("source 3200x56000 -> %dx%d, all stripes", w, h)
	}
	check(svc.OpenPageWithOptions(book.ID, 0, PageImageOptions{MaxWidth: 1200}))
	check(svc.OpenCover(book.ID))
	old, err := svc.bookThumbnailCacheKeyWithMarker(book, "small", "")
	if err != nil {
		t.Fatal(err)
	}
	oldPath, err := svc.bookThumbnailCachePath(book.ID, "small", old)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.MkdirAll(filepath.Dir(oldPath), 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(oldPath, []byte("old placeholder"), 0600); err != nil {
		t.Fatal(err)
	}
	pending, err := svc.OpenBookThumbnail(book.ID, "small")
	if err != nil {
		t.Fatal(err)
	}
	pending.Body.Close()
	if pending.SourceFallback || !strings.HasPrefix(svc.bookThumbnailSourceCacheMarker(book), stripJPEGMarker) {
		t.Fatal("unsafe fallback")
	}
	svc.ResumeThumbnailWorker()
	if err = svc.ProcessNextThumbnailJobForTest(); err != nil {
		t.Fatal(err)
	}
	hit, err := svc.OpenBookThumbnail(book.ID, "small")
	if err != nil {
		t.Fatal(err)
	}
	defer hit.Body.Close()
	im, err := jpeg.Decode(hit.Body)
	if err != nil || !hit.CacheHit || hit.StaleFallback || hit.GenericFallback || hit.ETag == old || im.Bounds().Dx() != 320 {
		t.Fatalf("thumbnail miss: %v", err)
	}
	assertCenterColorNear(t, im, color.RGBA{30, 160, 70, 255})
	reloaded, err := st.BookByID(book.ID)
	rev := st.BookArtworkRevisions([]int64{book.ID})[book.ID]
	if err != nil || book.ArtworkSuffix != "" || reloaded.ArtworkSuffix != "&art="+hit.ETag ||
		!strings.HasSuffix(rev, reloaded.ArtworkSuffix) || !reloaded.UpdatedAt.Equal(book.UpdatedAt) {
		t.Fatalf("artwork-only revision: %q, %q, %v", reloaded.ArtworkSuffix, rev, err)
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
