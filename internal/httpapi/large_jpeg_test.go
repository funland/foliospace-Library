package httpapi

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"image"
	"image/jpeg"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"foliospace-reader/internal/db"
	"foliospace-reader/internal/service"
	"foliospace-reader/internal/store"
)

func TestLargeJPEGComicHasBoundedCoverAndDisplayPages(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg is required for the large JPEG preview")
	}
	root := t.TempDir()
	source := image.NewGray(image.Rect(0, 0, 6442, 8085))
	for i := range source.Pix {
		source.Pix[i] = 187
	}
	var original bytes.Buffer
	if err := jpeg.Encode(&original, source, nil); err != nil {
		t.Fatal(err)
	}
	file, err := os.Create(filepath.Join(root, "Large.cbz"))
	if err != nil {
		t.Fatal(err)
	}
	z := zip.NewWriter(file)
	for _, name := range []string{"Cover.jpg", "Page02.jpg"} {
		entry, err := z.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Store})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := entry.Write(original.Bytes()); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	conn, err := db.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	st := store.New(conn)
	lib, err := st.CreateLibrary("Test", root)
	if err != nil {
		t.Fatal(err)
	}
	svc := service.NewWithConfig(st, t.TempDir())
	ts := httptest.NewServer(New(svc, nil).Routes())
	defer ts.Close()

	post(t, ts.URL+"/api/libraries/"+itoa(lib.ID)+"/scan", `{"path":"Large.cbz"}`)
	waitFor(t, func() bool {
		jobs, err := st.ListScanJobs()
		return err == nil && len(jobs) == 1 && jobs[0].Status == "completed" && jobs[0].ErrorCount == 0
	})
	series, err := st.ListSeries()
	if err != nil || len(series) != 1 {
		t.Fatalf("series = %+v, %v", series, err)
	}
	books, err := st.ListBooks(series[0].ID)
	if err != nil || len(books) != 1 {
		t.Fatalf("books = %+v, %v", books, err)
	}
	bookPath := "/api/books/" + itoa(books[0].ID)
	var manifest struct {
		Pages []struct {
			URL        string
			DisplayURL string
		}
	}
	if err := json.Unmarshal([]byte(get(t, ts.URL+"/api/client/books/"+itoa(books[0].ID)+"/manifest")), &manifest); err != nil || len(manifest.Pages) != 2 {
		t.Fatalf("manifest = %+v, %v", manifest, err)
	}

	fetch := func(path string) ([]byte, http.Header) {
		t.Helper()
		resp, err := http.Get(ts.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "image/jpeg" {
			t.Fatalf("%s: status=%d, Content-Type=%q", path, resp.StatusCode, resp.Header.Get("Content-Type"))
		}
		body, err := io.ReadAll(io.LimitReader(resp.Body, (8<<20)+1))
		if err != nil || len(body) > 8<<20 {
			t.Fatalf("%s: body bytes=%d, err=%v", path, len(body), err)
		}
		return body, resp.Header
	}
	verify := func(body []byte, width, height int) {
		t.Helper()
		decoded, err := jpeg.Decode(bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		b := decoded.Bounds()
		if b.Dx() != width || b.Dy() != height {
			t.Fatalf("bounds = %v, want %dx%d", b, width, height)
		}
		r, g, blue, _ := decoded.At(width/2, height/2).RGBA()
		for _, channel := range []uint32{r, g, blue} {
			if value := channel >> 8; value < 180 || value > 194 {
				t.Fatalf("rendered JPEG does not match the source color: %d", value)
			}
		}
	}
	for _, page := range manifest.Pages {
		display, _ := fetch(page.DisplayURL)
		verify(display, 1200, 1506)
		raw, _ := fetch(page.URL)
		if !bytes.Equal(raw, original.Bytes()) {
			t.Fatal("original page data changed")
		}
	}
	cover, _ := fetch(bookPath + "/cover")
	verify(cover, 1200, 1506)

	var thumbnail []byte
	waitFor(t, func() bool {
		body, headers := fetch(bookPath + "/thumbnail?size=small")
		if headers.Get("X-FolioSpace-Thumbnail-Fallback") != "" || headers.Get("ETag") == "" {
			return false
		}
		thumbnail = body
		return true
	})
	verify(thumbnail, 320, 443)
}
