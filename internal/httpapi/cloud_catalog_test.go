package httpapi

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"foliospace-reader/internal/db"
	"foliospace-reader/internal/domain"
	"foliospace-reader/internal/service"
	"foliospace-reader/internal/store"
)

const (
	testCloudCatalogToken = "synthetic-catalog-admin-token"
	testCloudCatalogURL   = "/api/client/cloud-catalog/v1/collections/"
	testCloudCatalogOne   = testCloudCatalogURL + "b55f54df-fe5f-458f-8cef-f53c39307378"
	testCloudCatalogTwo   = testCloudCatalogURL + "eab5874d-5d34-4d4d-a831-8fd86d5957fb"
	testCloudCatalogKey   = "X-FolioSpace-Catalog-Key"
)

func cloudCatalogFixture(t *testing.T) (*service.Service, *store.Store) {
	t.Helper()
	conn, err := db.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	st := store.New(conn)
	return service.NewWithConfig(st, t.TempDir()), st
}

type cloudCatalogHTTPClient struct {
	origin string
	http   *http.Client
	token  string
}

func newCloudCatalogHTTPClient(t *testing.T, origin, token string) cloudCatalogHTTPClient {
	t.Helper()
	transport := &http.Transport{}
	t.Cleanup(transport.CloseIdleConnections)
	return cloudCatalogHTTPClient{
		origin: origin,
		http: &http.Client{
			Transport: transport,
			Timeout:   10 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
		token: token,
	}
}

type cloudCatalogHTTPResponse struct {
	status int
	header http.Header
	body   []byte
}

func (c cloudCatalogHTTPClient) request(method, path, body string, headers map[string]string) (cloudCatalogHTTPResponse, error) {
	req, err := http.NewRequest(method, c.origin+path, strings.NewReader(body))
	if err != nil {
		return cloudCatalogHTTPResponse{}, err
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for name, value := range headers {
		req.Header.Set(name, value)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return cloudCatalogHTTPResponse{}, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	return cloudCatalogHTTPResponse{status: resp.StatusCode, header: resp.Header, body: raw}, err
}

func (c cloudCatalogHTTPClient) expect(t *testing.T, status int, method, path, body string, headers map[string]string) cloudCatalogHTTPResponse {
	t.Helper()
	response, err := c.request(method, path, body, headers)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	if response.status != status {
		t.Fatalf("%s %s: status %d, want %d; body %s", method, path, response.status, status, response.body)
	}
	return response
}

func syntheticCatalogKey(seed byte) string {
	return base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{seed}, 32))
}

func cloudCatalogTestETag(t *testing.T, response cloudCatalogHTTPResponse) string {
	t.Helper()
	etag := response.header.Get("ETag")
	if len(etag) < 3 || etag[0] != '"' || etag[len(etag)-1] != '"' || strings.Contains(etag[1:len(etag)-1], "\"") {
		t.Fatalf("expected a single strong ETag, got %q", etag)
	}
	if response.status == http.StatusNoContent && len(response.body) != 0 {
		t.Fatalf("204 response unexpectedly contains a body: %s", response.body)
	}
	return etag
}

func decodeCloudCatalogTestJSON[T any](t *testing.T, body []byte) T {
	t.Helper()
	var value T
	if err := json.Unmarshal(body, &value); err != nil {
		t.Fatal(err)
	}
	return value
}

func cloudCatalogTestDocument(t *testing.T, title string) string {
	t.Helper()
	var cover bytes.Buffer
	if err := jpeg.Encode(&cover, image.NewRGBA(image.Rect(0, 0, 4, 4)), nil); err != nil {
		t.Fatal(err)
	}
	hash := sha256.Sum256(cover.Bytes())
	coverKey := hex.EncodeToString(hash[:])
	return fmt.Sprintf(`{"version":1,"recursive":true,
		"entries":[
			{"path":["Parts","movie.2D.part01.mp4"],"title":%q,"year":2024,"overview":"Synthetic plot",
			 "tags":["fixture"],"details":{"number":"FAKE-001","provider":"synthetic","releaseDate":"2024-02-29",
			 "actors":["Synthetic actor"],"maker":"Synthetic maker","director":"Synthetic director","runtime":95},"coverKey":%q},
			{"path":["Parts","movie.3D.part02.mp4"],"title":"A different segment","tags":[],"coverKey":%q}],
		"artwork":{%q:%q}}`, title, coverKey, coverKey, coverKey, base64.StdEncoding.EncodeToString(cover.Bytes()))
}

func assertCloudCatalogTestDocument(t *testing.T, response cloudCatalogHTTPResponse, expected, etag string) {
	t.Helper()
	if got := cloudCatalogTestETag(t, response); got != etag {
		t.Fatalf("GET ETag = %q, want %q", got, etag)
	}
	if cc := response.header.Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("GET Cache-Control = %q, want no-store", cc)
	}
	actual := decodeCloudCatalogTestJSON[any](t, response.body)
	want := decodeCloudCatalogTestJSON[any](t, []byte(expected))
	if !reflect.DeepEqual(actual, want) {
		t.Fatalf("GET document = %s, want %s", response.body, expected)
	}
}

func TestCloudCatalogHTTPFeatureAndAuthentication(t *testing.T) {
	key := syntheticCatalogKey(0xa1)
	body := cloudCatalogTestDocument(t, "Feature gate")
	for _, tc := range []struct {
		name           string
		enabled        bool
		optionToken    string
		persistedToken string
		wantCapability bool
	}{
		{name: "default off", optionToken: testCloudCatalogToken},
		{name: "anonymous despite opt in", enabled: true},
		{name: "configured auth and opt in", enabled: true, optionToken: testCloudCatalogToken, wantCapability: true},
		{name: "stored auth and opt in", enabled: true, persistedToken: testCloudCatalogToken, wantCapability: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc, _ := cloudCatalogFixture(t)
			if tc.persistedToken != "" {
				if err := svc.SetAdminToken(tc.persistedToken); err != nil {
					t.Fatal(err)
				}
			}
			server := httptest.NewServer(NewWithOptions(svc, nil, Options{
				APIToken: tc.optionToken, EnableCloudCatalogSync: tc.enabled,
			}).Routes())
			t.Cleanup(server.Close)
			authEnabled := tc.optionToken != "" || tc.persistedToken != ""
			client := newCloudCatalogHTTPClient(t, server.URL, "")
			headers := map[string]string{testCloudCatalogKey: key, "If-None-Match": "*"}
			if authEnabled {
				client.expect(t, http.StatusUnauthorized, http.MethodGet, "/api/client/info", "", nil)
				client.expect(t, http.StatusUnauthorized, http.MethodGet, testCloudCatalogOne, "", headers)
				client.expect(t, http.StatusUnauthorized, http.MethodPut, testCloudCatalogOne, body, headers)
				client.token = "invalid-synthetic-admin-token"
				client.expect(t, http.StatusUnauthorized, http.MethodPut, testCloudCatalogOne, body, headers)
				client.token = testCloudCatalogToken
			}
			info := client.expect(t, http.StatusOK, http.MethodGet, "/api/client/info", "", nil)
			value := decodeCloudCatalogTestJSON[struct {
				Capabilities map[string]bool `json:"capabilities"`
			}](t, info.body)
			if value.Capabilities["cloudCatalogSyncV1"] != tc.wantCapability || value.Capabilities["cloudCatalogShortPairingV1"] != tc.wantCapability || !value.Capabilities["videoPlaybackStateV1"] {
				t.Fatalf("unexpected client capabilities: %+v", value.Capabilities)
			}
			client.expect(t, http.StatusNotFound, http.MethodGet, testCloudCatalogOne, "", headers)
			for _, path := range []string{
				strings.TrimSuffix(testCloudCatalogURL, "/"),
				strings.Replace(testCloudCatalogOne, "/collections/", "/collections//", 1),
				strings.Replace(testCloudCatalogOne, "/api/client/", "/api//client/", 1),
			} {
				response := client.expect(t, http.StatusNotFound, http.MethodGet, path+"?catalogKey="+url.QueryEscape(key), "", nil)
				if response.header.Get("Location") != "" || bytes.Contains(response.body, []byte(key)) {
					t.Fatal("malformed cloud catalog path reflected the query")
				}
			}
			if tc.wantCapability {
				client.expect(t, http.StatusNoContent, http.MethodPut, testCloudCatalogOne, body, headers)
			} else {
				client.expect(t, http.StatusNotFound, http.MethodPut, testCloudCatalogOne, body, headers)
			}
		})
	}
}

func TestCloudCatalogHTTPTwoDevicesAndConditionalWrites(t *testing.T) {
	svc, st := cloudCatalogFixture(t)
	profile, err := st.CreateProfile("Synthetic second profile", "", "")
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(NewWithOptions(svc, nil, Options{
		APIToken: testCloudCatalogToken, EnableCloudCatalogSync: true,
	}).Routes())
	t.Cleanup(server.Close)
	first := newCloudCatalogHTTPClient(t, server.URL, testCloudCatalogToken)
	second := newCloudCatalogHTTPClient(t, server.URL, testCloudCatalogToken)
	firstKey := syntheticCatalogKey(0xa1)
	secondKey := syntheticCatalogKey(0xb2)
	pair := map[string]string{testCloudCatalogKey: firstKey}
	create := map[string]string{testCloudCatalogKey: firstKey, "If-None-Match": "*"}
	body := cloudCatalogTestDocument(t, "Folder A")
	etag := cloudCatalogTestETag(t, first.expect(t, http.StatusNoContent, http.MethodPut, testCloudCatalogOne, body, create))
	assertCloudCatalogTestDocument(t, second.expect(t, http.StatusOK, http.MethodGet, testCloudCatalogOne, "", pair), body, etag)

	absent := second.expect(t, http.StatusNotFound, http.MethodGet, testCloudCatalogTwo, "", pair)
	if body := decodeCloudCatalogTestJSON[map[string]string](t, absent.body); body["code"] != "catalog_not_found" {
		t.Fatalf("unexpected not-found code: %s", absent.body)
	}
	verifyHidden := func(method, path, raw string, headers map[string]string) {
		t.Helper()
		hidden := second.expect(t, http.StatusNotFound, method, path, raw, headers)
		if !bytes.Equal(absent.body, hidden.body) || hidden.header.Get("ETag") != "" {
			t.Fatalf("hidden collection has a distinct response: %s", hidden.body)
		}
	}
	for _, key := range []string{"", firstKey + "=", secondKey} {
		headers := map[string]string{testCloudCatalogKey: key, "X-FolioSpace-Profile-Id": fmt.Sprint(profile.ID)}
		verifyHidden(http.MethodGet, testCloudCatalogOne, "", headers)
		headers["If-None-Match"] = "*"
		verifyHidden(http.MethodPut, testCloudCatalogOne, body, headers)
		delete(headers, "If-None-Match")
		headers["If-Match"] = etag
		verifyHidden(http.MethodPut, testCloudCatalogOne, body, headers)
		verifyHidden(http.MethodPut, testCloudCatalogTwo, body, headers)
	}
	verifyHidden(http.MethodGet, testCloudCatalogOne+"?profileId="+fmt.Sprint(profile.ID), "", nil)
	verifyHidden(http.MethodGet, testCloudCatalogOne+"?catalogKey="+url.QueryEscape(firstKey), "", nil)
	verifyHidden(http.MethodPut, testCloudCatalogOne, body, map[string]string{"If-None-Match": "*"})
	verifyHidden(http.MethodPut, testCloudCatalogOne, body, map[string]string{"If-Match": etag})
	second.expect(t, http.StatusPreconditionFailed, http.MethodPut, testCloudCatalogOne, body, create)
	second.expect(t, http.StatusPreconditionRequired, http.MethodPut, testCloudCatalogOne, body, pair)
	for _, conditions := range []map[string]string{
		{"If-Match": "W/" + etag}, {"If-Match": "*"}, {"If-Match": etag + ", " + etag},
		{"If-None-Match": etag}, {"If-Match": etag, "If-None-Match": "*"},
	} {
		conditions[testCloudCatalogKey] = firstKey
		second.expect(t, http.StatusBadRequest, http.MethodPut, testCloudCatalogOne, body, conditions)
	}
	secondBody := cloudCatalogTestDocument(t, "Unrelated folder with identical filenames")
	otherPair := map[string]string{testCloudCatalogKey: secondKey}
	otherCreate := map[string]string{testCloudCatalogKey: secondKey, "If-None-Match": "*"}
	otherETag := cloudCatalogTestETag(t, second.expect(t, http.StatusNoContent, http.MethodPut, testCloudCatalogTwo, secondBody, otherCreate))
	verifyHidden(http.MethodGet, testCloudCatalogTwo, "", pair)
	assertCloudCatalogTestDocument(t, first.expect(t, http.StatusOK, http.MethodGet, testCloudCatalogTwo, "", otherPair), secondBody, otherETag)

	update := map[string]string{testCloudCatalogKey: firstKey, "If-Match": etag}
	updates := []string{cloudCatalogTestDocument(t, "First device edit"), cloudCatalogTestDocument(t, "Second device edit")}
	type result struct {
		index    int
		response cloudCatalogHTTPResponse
		err      error
	}
	start := make(chan struct{})
	results := make(chan result, 2)
	for i, client := range []cloudCatalogHTTPClient{first, second} {
		go func() {
			<-start
			resp, err := client.request(http.MethodPut, testCloudCatalogOne, updates[i], update)
			results <- result{index: i, response: resp, err: err}
		}()
	}
	close(start)
	winner := -1
	var latestETag string
	for range updates {
		r := <-results
		if r.err != nil {
			t.Fatal(r.err)
		}
		switch r.response.status {
		case http.StatusNoContent:
			if winner != -1 {
				t.Fatal("both concurrent writes were accepted")
			}
			winner = r.index
			latestETag = cloudCatalogTestETag(t, r.response)
		case http.StatusPreconditionFailed:
		default:
			t.Fatalf("conditional writer returned status %d: %s", r.response.status, r.response.body)
		}
	}
	if winner < 0 || latestETag == etag {
		t.Fatalf("expected one winner with a changed ETag; winner %d, ETag %q", winner, latestETag)
	}
	conflict := first.expect(t, http.StatusPreconditionFailed, http.MethodPut, testCloudCatalogOne, updates[1-winner], update)
	if body := decodeCloudCatalogTestJSON[map[string]string](t, conflict.body); body["code"] != "catalog_conflict" {
		t.Fatalf("unexpected conflict code: %s", conflict.body)
	}
	assertCloudCatalogTestDocument(t, second.expect(t, http.StatusOK, http.MethodGet, testCloudCatalogOne, "", pair), updates[winner], latestETag)
	assertCloudCatalogTestDocument(t, second.expect(t, http.StatusOK, http.MethodGet, testCloudCatalogTwo, "", otherPair), secondBody, otherETag)
}

func TestCloudCatalogHTTPRejectsInvalidDocuments(t *testing.T) {
	svc, _ := cloudCatalogFixture(t)
	handler := NewWithOptions(svc, nil, Options{APIToken: testCloudCatalogToken, EnableCloudCatalogSync: true}).Routes()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	client := newCloudCatalogHTTPClient(t, server.URL, testCloudCatalogToken)
	key := syntheticCatalogKey(0xa1)
	create := map[string]string{testCloudCatalogKey: key, "If-None-Match": "*"}
	entry := `{"path":["movie.mp4"],"title":"Synthetic","tags":[]}`
	document := func(entry, artwork string) string {
		return fmt.Sprintf(`{"version":1,"recursive":true,"entries":[%s],"artwork":%s}`, entry, artwork)
	}
	for _, tc := range []struct{ name, body string }{
		{"absolute", strings.Replace(entry, `"movie.mp4"`, `"/movie.mp4"`, 1)},
		{"traversal", strings.Replace(entry, `"movie.mp4"`, `"..","movie.mp4"`, 1)},
		{"dot", strings.Replace(entry, `"movie.mp4"`, `".","movie.mp4"`, 1)},
		{"path separator", strings.Replace(entry, `"movie.mp4"`, `"folder/movie.mp4"`, 1)},
		{"windows separator", strings.Replace(entry, `"movie.mp4"`, `"folder\\movie.mp4"`, 1)},
		{"windows drive", strings.Replace(entry, `"movie.mp4"`, `"C:","movie.mp4"`, 1)},
		{"empty component", strings.Replace(entry, `"movie.mp4"`, `"","movie.mp4"`, 1)},
		{"credentials", strings.TrimSuffix(entry, "}") + `,"apiKey":"synthetic-marker"}`},
		{"source URL", strings.TrimSuffix(entry, "}") + `,"source":"smb://example.invalid/movie.mp4"}`},
		{"playback history", strings.TrimSuffix(entry, "}") + `,"positionSeconds":28}`},
		{"nested unknown field", strings.TrimSuffix(entry, "}") + `,"details":{"provider":"synthetic","number":"1","actors":[],"account":"fixture"}}`},
		{"duplicate paths", entry + "," + entry},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client.expect(t, http.StatusBadRequest, http.MethodPut, testCloudCatalogOne, document(tc.body, "{}"), create)
		})
	}
	valid := document(entry, "{}")
	client.expect(t, http.StatusUnsupportedMediaType, http.MethodPut, testCloudCatalogOne, valid, map[string]string{
		testCloudCatalogKey: key, "If-None-Match": "*", "Content-Encoding": "gzip",
	})
	for _, invalid := range []string{
		strings.TrimSuffix(valid, "}") + `,"pendingConfirmation":[]}`,
		strings.Replace(valid, `"version":1`, `"version":2`, 1),
		valid + ` {}`,
		document(entry, `{"deadbeef":"https://example.invalid/cover.jpg"}`),
	} {
		client.expect(t, http.StatusBadRequest, http.MethodPut, testCloudCatalogOne, invalid, create)
	}
	client.expect(t, http.StatusNotFound, http.MethodGet, testCloudCatalogOne, "", map[string]string{testCloudCatalogKey: key})

	artwork := bytes.Repeat([]byte{0xff}, 512*1024+1)
	hash := sha256.Sum256(artwork)
	tooLargeArtwork := fmt.Sprintf(`{%q:%q}`, hex.EncodeToString(hash[:]), base64.StdEncoding.EncodeToString(artwork))
	client.expect(t, http.StatusRequestEntityTooLarge, http.MethodPut, testCloudCatalogOne, document(entry, tooLargeArtwork), create)

	const requestLimit = 96 * 1024 * 1024
	req := httptest.NewRequest(http.MethodPut, testCloudCatalogOne, strings.NewReader(valid))
	req.ContentLength = requestLimit + 1
	req.Header.Set("Authorization", "Bearer "+testCloudCatalogToken)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(testCloudCatalogKey, key)
	req.Header.Set("If-None-Match", "*")
	out := httptest.NewRecorder()
	handler.ServeHTTP(out, req)
	if out.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized request status %d, want 413: %s", out.Code, out.Body)
	}

	saved := client.expect(t, http.StatusNoContent, http.MethodPut, testCloudCatalogOne, valid, create)
	stored := client.expect(t, http.StatusOK, http.MethodGet, testCloudCatalogOne, "", map[string]string{testCloudCatalogKey: key})
	assertCloudCatalogTestDocument(t, stored, valid, cloudCatalogTestETag(t, saved))
}

func TestCloudCatalogHTTPPreservesPreferencesAndPlaybackState(t *testing.T) {
	svc, st := cloudCatalogFixture(t)
	library, err := st.CreateLibraryWithType("Synthetic video library", t.TempDir(), "video")
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(NewWithOptions(svc, nil, Options{
		APIToken: testCloudCatalogToken, EnableCloudCatalogSync: true,
	}).Routes())
	t.Cleanup(server.Close)
	client := newCloudCatalogHTTPClient(t, server.URL, testCloudCatalogToken)
	prefsPath := "/api/client/preferences"
	client.expect(t, http.StatusOK, http.MethodPut, prefsPath, `{"locale":"zht","readerPageMode":"webtoon"}`, nil)
	beforePreferences := client.expect(t, http.StatusOK, http.MethodGet, prefsPath, "", nil)
	beforePlayback := make(map[string]domain.VideoPlaybackState)
	for i, basename := range []string{"movie.2D.part01.mp4", "movie.3D.part02.mp4"} {
		relative := filepath.Join("Parts", basename)
		video, err := st.UpsertVideo(domain.VideoAsset{
			LibraryID: library.ID, FilePath: filepath.Join(library.RootPath, relative),
			RelPath: filepath.ToSlash(relative), Title: basename, Format: "mp4", MTime: time.Unix(100, 0),
		})
		if err != nil {
			t.Fatal(err)
		}
		path := fmt.Sprintf("/api/client/videos/%d", video.ID)
		initial := client.expect(t, http.StatusOK, http.MethodGet, path+"/playback-state", "", nil)
		state := decodeCloudCatalogTestJSON[domain.VideoPlaybackState](t, initial.body)
		event := domain.VideoPlaybackEvent{
			EventID: fmt.Sprintf("fixture-%d", i), SessionID: "synthetic-device", ClientSequence: 1,
			MediaKey: state.MediaKey, EventKind: "progress", PositionSeconds: float64(20 + i), DurationSeconds: 100,
		}
		raw, err := json.Marshal(event)
		if err != nil {
			t.Fatal(err)
		}
		resp := client.expect(t, http.StatusOK, http.MethodPost, path+"/playback-events", string(raw), nil)
		beforePlayback[path+"/playback-state"] = decodeCloudCatalogTestJSON[domain.VideoPlaybackState](t, resp.body)
	}
	key := syntheticCatalogKey(0xa1)
	pair := map[string]string{testCloudCatalogKey: key}
	create := map[string]string{testCloudCatalogKey: key, "If-None-Match": "*"}
	initial := client.expect(t, http.StatusNoContent, http.MethodPut, testCloudCatalogOne, cloudCatalogTestDocument(t, "Initial metadata"), create)
	update := map[string]string{testCloudCatalogKey: key, "If-Match": cloudCatalogTestETag(t, initial)}
	edited := cloudCatalogTestDocument(t, "Edited metadata")
	final := client.expect(t, http.StatusNoContent, http.MethodPut, testCloudCatalogOne, edited, update)
	pulled := client.expect(t, http.StatusOK, http.MethodGet, testCloudCatalogOne, "", pair)
	assertCloudCatalogTestDocument(t, pulled, edited, cloudCatalogTestETag(t, final))

	if prefs := client.expect(t, http.StatusOK, http.MethodGet, prefsPath, "", nil); !bytes.Equal(prefs.body, beforePreferences.body) {
		t.Fatalf("preferences changed after sync: %s -> %s", beforePreferences.body, prefs.body)
	}
	seenMediaKeys := make(map[string]bool)
	for path, before := range beforePlayback {
		resp := client.expect(t, http.StatusOK, http.MethodGet, path, "", nil)
		after := decodeCloudCatalogTestJSON[domain.VideoPlaybackState](t, resp.body)
		if after != before || after.PositionSeconds <= 0 || after.MediaKey == "" || seenMediaKeys[after.MediaKey] {
			t.Errorf("playback state changed or collided for %s: %+v -> %+v", path, before, after)
		}
		seenMediaKeys[after.MediaKey] = true
	}
}
