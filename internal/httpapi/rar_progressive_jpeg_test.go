package httpapi

import (
	"bytes"
	"encoding/json"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"foliospace-reader/internal/db"
	"foliospace-reader/internal/service"
	"foliospace-reader/internal/store"
)

func TestRARProgressiveJPEGChapterServesOriginalAndThumbnail(t *testing.T) {
	const filename = "Synthetic progressive JPEG chapter.cbr"
	source, err := os.ReadFile(filepath.Join("..", "archive", "testdata", "rar", filename))
	if err != nil {
		t.Fatal(err)
	}
	original, err := os.ReadFile(filepath.Join("..", "imagecodec", "testdata", "asymmetric-progressive.jpeg"))
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, filename), source, 0600); err != nil {
		t.Fatal(err)
	}
	conn, err := db.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	st := store.New(conn)
	library, err := st.CreateLibrary("Synthetic", root)
	if err != nil {
		t.Fatal(err)
	}
	router := New(service.NewWithConfig(st, t.TempDir()), nil).Routes()
	fetch := func(path string) *httptest.ResponseRecorder {
		t.Helper()
		response := httptest.NewRecorder()
		router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, path, nil))
		if response.Code != http.StatusOK {
			t.Fatalf("%s: got %d, %s", path, response.Code, response.Body.String())
		}
		return response
	}

	request := httptest.NewRequest(http.MethodPost, "/api/libraries/"+itoa(library.ID)+"/scan", strings.NewReader(`{"path":"`+filename+`"}`))
	request.Header.Set("Content-Type", "application/json")
	scan := httptest.NewRecorder()
	router.ServeHTTP(scan, request)
	if scan.Code >= 300 {
		t.Fatalf("scan got %d, %s", scan.Code, scan.Body.String())
	}
	waitFor(t, func() bool {
		jobs, err := st.ListScanJobs()
		return err == nil && len(jobs) == 1 && jobs[0].Status == "completed" && jobs[0].ErrorCount == 0
	})
	series, err := st.ListSeries()
	if err != nil || len(series) != 1 {
		t.Fatalf("series = %+v, error %v", series, err)
	}
	books, err := st.ListBooks(series[0].ID)
	if err != nil || len(books) != 1 {
		t.Fatalf("books = %+v, error %v", books, err)
	}
	bookID := itoa(books[0].ID)
	bookPath := "/api/books/" + bookID
	rawManifest := fetch("/api/client/books/" + bookID + "/manifest")
	var manifest struct {
		Pages []struct {
			URL        string
			DisplayURL string
		}
	}
	if err := json.Unmarshal(rawManifest.Body.Bytes(), &manifest); err != nil || len(manifest.Pages) != 1 {
		t.Fatalf("manifest = %+v, error %v", manifest, err)
	}
	for _, path := range []string{manifest.Pages[0].URL, manifest.Pages[0].DisplayURL, bookPath + "/cover"} {
		response := fetch(path)
		if response.Header().Get("Content-Type") != "image/jpeg" || !bytes.Equal(response.Body.Bytes(), original) {
			t.Fatalf("%s: expected the original JPEG response", path)
		}
	}

	var thumbnail *httptest.ResponseRecorder
	waitFor(t, func() bool {
		response := fetch(bookPath + "/thumbnail?size=small")
		if response.Header().Get("X-FolioSpace-Thumbnail-Fallback") != "" || response.Header().Get("ETag") == "" {
			return false
		}
		thumbnail = response
		return true
	})
	config, err := jpeg.DecodeConfig(bytes.NewReader(thumbnail.Body.Bytes()))
	if err != nil || config.Width <= 0 || config.Width > 19 || config.Height != 21 {
		t.Fatalf("thumbnail dimensions = %+v, error %v", config, err)
	}
}
