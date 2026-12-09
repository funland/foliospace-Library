package httpapi

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"foliospace-reader/internal/db"
	"foliospace-reader/internal/domain"
	"foliospace-reader/internal/service"
	"foliospace-reader/internal/store"
)

func TestRARPageURLsFollowIndexedChapterPage(t *testing.T) {
	conn, err := db.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	st := store.New(conn)
	root, err := filepath.Abs(filepath.Join("..", "archive", "testdata", "rar"))
	if err != nil {
		t.Fatal(err)
	}
	library, err := st.CreateLibrary("Synthetic", root)
	if err != nil {
		t.Fatal(err)
	}
	const filename = "Synthetic progressive JPEG chapter.cbr"
	path := filepath.Join(root, filename)
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	book, err := st.UpsertBasicBookFile(library.ID, "Synthetic", root, "Chapter", "cbr", path, filename, info.Size(), info.ModTime(), ".cbr")
	if err != nil {
		t.Fatal(err)
	}
	router := New(service.New(st), nil).Routes()
	pagePath := "/api/books/" + itoa(book.ID) + "/pages"
	manifestPath := "/api/client/books/" + itoa(book.ID) + "/manifest"
	request := func(path string, status int) *httptest.ResponseRecorder {
		t.Helper()
		response := httptest.NewRecorder()
		router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, path, nil))
		if response.Code != status || response.Header().Get("Cache-Control") != "private, no-cache" {
			t.Fatalf("%s got status %d and Cache-Control %q, want %d and private, no-cache", path, response.Code, response.Header().Get("Cache-Control"), status)
		}
		return response
	}
	pageRefs := func() []clientPageRef {
		t.Helper()
		var pages []clientPageRef
		if err := json.Unmarshal(request(pagePath, http.StatusOK).Body.Bytes(), &pages); err != nil {
			t.Fatal(err)
		}
		var manifest clientBookManifestResponse
		if err := json.Unmarshal(request(manifestPath, http.StatusOK).Body.Bytes(), &manifest); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(pages, manifest.Pages) {
			t.Fatalf("web page refs %+v differ from client refs %+v", pages, manifest.Pages)
		}
		return pages
	}
	before := pageRefs()
	if len(before) != 1 {
		t.Fatalf("got %d fixture pages, want 1", len(before))
	}
	page := before[0]
	originalURL := parseRARTestURL(t, page.URL)
	previewURL := parseRARTestURL(t, page.DisplayURL)
	revision := originalURL.Query().Get(rarPageRevisionParam)
	if revision == "" || previewURL.Query().Get(rarPageRevisionParam) != revision || originalURL.Path != pagePath+"/0" || previewURL.Path != originalURL.Path || previewURL.Query().Get("maxWidth") != "1200" || previewURL.Query().Get("preview") != "2" {
		t.Fatalf("unversioned page references or changed path/preview options: %+v", page)
	}
	original := request(page.URL, http.StatusOK).Body.Bytes()
	stored, err := st.ListPages(book.ID)
	if err != nil || len(stored) != 1 {
		t.Fatalf("stored pages = %v, error = %v", stored, err)
	}
	// Insert a preceding index row to model chapter recovery. Only the
	// fixture's existing page is read from the archive in this test.
	moved := stored[0]
	moved.Index = 1
	layout := []domain.Page{{Name: "recovered-page.png"}, moved}
	if err := st.ReplaceRARComicPages(book.ID, layout, nil); err != nil {
		t.Fatal(err)
	}
	after := pageRefs()
	if len(after) != 2 || after[0].URL == page.URL || after[1].PageKey != page.PageKey {
		t.Fatalf("reordered references = %+v, original page = %+v", after, page)
	}
	movedURL := parseRARTestURL(t, after[1].URL)
	if movedURL.Path != pagePath+"/1" || movedURL.Query().Get(rarPageRevisionParam) != revision {
		t.Fatalf("moved page URL = %s, want new index with same revision", movedURL)
	}
	request(page.URL, http.StatusConflict)
	request(page.DisplayURL, http.StatusConflict)
	request(movedURL.Path+"?"+rarPageRevisionParam+"=", http.StatusConflict)
	for _, path := range []string{after[1].URL, after[1].DisplayURL, movedURL.Path} {
		if current := request(path, http.StatusOK); !bytes.Equal(current.Body.Bytes(), original) {
			t.Fatalf("%s did not return the original chapter image", path)
		}
	}
}

func parseRARTestURL(t *testing.T, path string) *url.URL {
	t.Helper()
	parsed, err := url.ParseRequestURI(path)
	if err != nil {
		t.Fatal(err)
	}
	return parsed
}
