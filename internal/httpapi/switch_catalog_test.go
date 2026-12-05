package httpapi

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"foliospace-reader/internal/db"
	"foliospace-reader/internal/domain"
	"foliospace-reader/internal/service"
	"foliospace-reader/internal/store"
)

func TestSwitchCatalogScanHTTP(t *testing.T) {
	const token = "switch-catalog-test"
	root := filepath.Join(t.TempDir(), "GameRoms")
	nsp := switchCatalogContainerFixture("PFS0", 24, "fixture.nca", []byte("synthetic NSP data"))
	secure := switchCatalogContainerFixture("HFS0", 64, "fixture.nca", []byte("synthetic XCI data"))
	rootPartition := switchCatalogContainerFixture("HFS0", 64, "secure", secure)
	xci := make([]byte, 0x200, 0x200+len(rootPartition))
	copy(xci[0x100:], "HEAD")
	binary.LittleEndian.PutUint64(xci[0x130:], 0x200)
	binary.LittleEndian.PutUint64(xci[0x138:], uint64(len(rootPartition)-len(secure)))
	xci = append(xci, rootPartition...)
	nro := make([]byte, 0x3000)
	copy(nro[0x10:], "NRO0")
	binary.LittleEndian.PutUint32(nro[0x18:], uint32(len(nro)))
	for segment := range 3 {
		binary.LittleEndian.PutUint32(nro[0x20+segment*8:], uint32(segment*0x1000))
		binary.LittleEndian.PutUint32(nro[0x24+segment*8:], 0x1000)
	}

	assets := make([]byte, 0x38+4)
	copy(assets, "ASET")
	binary.LittleEndian.PutUint64(assets[8:], 0x38)
	binary.LittleEndian.PutUint64(assets[16:], 4)
	copy(assets[0x38:], "demo")
	nro = append(nro, assets...)

	type gameFixture struct {
		path   string
		data   []byte
		format string
	}
	fixtures := []gameFixture{
		{"Switch/Fixture.NSP", nsp, "nsp"},
		{"Switch/Cartridges/Fixture.xci", xci, "xci"},
		{"Switch/Demos/Fixture.NrO", nro, "nro"},
		{"Switch/Updates/Fixture [UPD].nsp", nsp, "nsp"},
		{"Switch/DLC/Fixture [DLC].nsp", nsp, "nsp"},
		{"Switch/truncated.xci", xci[:0x200], ""},
		{"Switch/TruncatedFirstPart.nsp", nsp[:len(nsp)-1], ""},
		{"Switch/TruncatedAssets.nro", nro[:len(nro)-1], ""},
		{"Switch/Split.xci.00", xci[:0x200], ""},
		{"Switch/Split.xci.01", xci[0x200:], ""},
		{"Switch/Compression.nsz", nsp, ""},
		{"Switch/Compression.xcz", xci, ""},
		{"SNES/Legacy.sfc", []byte("synthetic SNES data"), ""},
	}
	wantSwitch := make(map[string]gameFixture)
	for _, fixture := range fixtures {
		path := filepath.Join(root, fixture.path)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, fixture.data, 0o644); err != nil {
			t.Fatal(err)
		}
		if fixture.format != "" {
			wantSwitch[filepath.Base(path)] = fixture
		}
	}
	makeZip(t, filepath.Join(root, "Switch", "Backup.zip"), map[string]string{"fixture.nsp": string(nsp)})
	const sidecarTitle = "Title from local catalog"
	const sidecar = "<gameList><game><path>./Fixture.NSP</path><name>" + sidecarTitle + "</name></game></gameList>"
	if err := os.WriteFile(filepath.Join(root, "Switch", "gamelist.xml"), []byte(sidecar), 0o644); err != nil {
		t.Fatal(err)
	}

	conn, err := db.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	st := store.New(conn)
	library, err := st.CreateLibraryWithType("GameRoms", root, "game")
	if err != nil {
		t.Fatal(err)
	}

	server := httptest.NewServer(NewWithOptions(service.NewWithConfig(st, t.TempDir()), nil, Options{APIToken: token}).Routes())
	defer server.Close()

	getJSON := func(path string, response any) {
		t.Helper()
		body := authGet(t, server.URL+path, token)
		if err := json.Unmarshal([]byte(body), response); err != nil {
			t.Fatalf("decode %s: %v, body %q", path, err, body)
		}
	}
	scan := func(path string) domain.ScanJob {
		t.Helper()
		var job domain.ScanJob
		body := postJSONBodyWithToken(t, fmt.Sprintf("%s/api/libraries/%d/scan", server.URL, library.ID), fmt.Sprintf(`{"path": %q}`, path), token)
		if err := json.Unmarshal([]byte(body), &job); err != nil || job.ID == 0 {
			t.Fatalf("scan-job response %q, decode error %v", body, err)
		}
		var finished domain.ScanJob
		waitFor(t, func() bool {
			var err error
			finished, err = st.ScanJobByID(job.ID)
			if err != nil {
				t.Fatal(err)
			}
			if !finished.FinishedAt.IsZero() && (finished.Status != "completed" || finished.ErrorCount != 3) {
				t.Fatalf("scan failed: %+v", finished)
			}
			return finished.Status == "completed"
		})
		return finished
	}
	loadSwitch := func() clientGameListResponse {
		t.Helper()
		var page clientGameListResponse
		getJSON("/api/client/games?platform=switch", &page)
		if page.Total != int64(len(wantSwitch)) || len(page.Items) != len(wantSwitch) {
			t.Fatalf("Switch query returned %d (%d items), want %d: %+v", page.Total, len(page.Items), len(wantSwitch), page.Items)
		}
		return page
	}

	firstScan := scan("")
	firstIDs := make(map[string]int64)
	launch := domain.GameLaunchResolveRequest{
		Client:   domain.GameLaunchClient{Name: "SpatialEMU.Windows", Version: "1.302", Platform: "windows-x64", Architecture: "x64"},
		Runtimes: []domain.GameRuntimeDescriptor{{ID: "libretro", CoreID: "snes9x"}},
	}
	for _, game := range loadSwitch().Items {
		want, ok := wantSwitch[game.FileName]
		if !ok || game.Platform != "switch" || game.Format != want.format || game.ID == 0 {
			t.Fatalf("unexpected Switch item: %+v", game)
		}
		if game.CatalogRole != "needs-curation" || game.Compatibility != "unsupported" || game.EmulatorHint != "" || game.InstallURL != "" {
			t.Fatalf("Switch item was not catalog-only: %+v", game)
		}
		firstIDs[game.FileName] = game.ID
		if game.FileName == "Fixture.NSP" {
			var metadata clientGameMetadataResponse
			getJSON(fmt.Sprintf("/api/client/games/%d/metadata", game.ID), &metadata)
			if metadata.Metadata.DisplayTitle != sidecarTitle {
				t.Fatalf("Switch sidecar metadata = %+v, want display title %q", metadata, sidecarTitle)
			}
		}
		var manifest clientGameManifestResponse
		getJSON(game.ManifestURL, &manifest)
		if manifest.EntryFile != nil || manifest.FileURL == "" || manifest.FileURL != game.DownloadURL ||
			len(manifest.Files) != 1 || manifest.Files[0].Role != "package" || manifest.Files[0].Name != game.FileName {
			t.Fatalf("unexpected Switch transfer manifest for %s: %+v", game.FileName, manifest)
		}
		for _, fileURL := range []string{manifest.FileURL, manifest.Files[0].URL} {
			if got := authGet(t, server.URL+fileURL, token); got != string(want.data) {
				t.Fatalf("Switch transport %s returned %d bytes, want original %d bytes", fileURL, len(got), len(want.data))
			}
		}
		profiles, err := st.GameLaunchProfiles(game.ID)
		if err != nil || len(profiles) != 0 {
			t.Fatalf("Switch launch profiles for %s = %+v, error %v", game.FileName, profiles, err)
		}
		if resolved := postLaunchResolve(t, server.URL, game.ID, token, launch, nil); resolved.StatusCode != http.StatusConflict {
			t.Fatalf("Switch launch response for %s was %d: %s", game.FileName, resolved.StatusCode, resolved.Body)
		}
	}

	var facets domain.GameListFacets
	getJSON("/api/client/games/facets", &facets)
	facetCounts := make(map[string]int64)
	for _, platform := range facets.Platforms {
		facetCounts[platform.Platform] = platform.Count
		if platform.Platform == "switch" && platform.Title != "Nintendo Switch" {
			t.Fatalf("Web game facet label = %q, want Nintendo Switch", platform.Title)
		}
	}
	wantTotal := int64(len(wantSwitch) + 1)
	if facets.Total != wantTotal || !maps.Equal(facetCounts, map[string]int64{"switch": int64(len(wantSwitch)), "snes": 1}) {
		t.Fatalf("unexpected Web game facets: %+v", facets)
	}

	var platforms domain.GamePlatformCatalog
	getJSON("/api/client/games/platforms", &platforms)
	var switchPlatform domain.GamePlatformDefinition
	for _, platform := range platforms.Items {
		if platform.Platform == "switch" {
			switchPlatform = platform
		}
	}
	if switchPlatform.Title != "Nintendo Switch" || !switchPlatform.Available || switchPlatform.Count != int64(len(wantSwitch)) {
		t.Fatalf("unexpected platform API definition: %+v", switchPlatform)
	}

	var legacy clientGameListResponse
	getJSON("/api/client/games?platform=snes", &legacy)
	if legacy.Total != 1 || len(legacy.Items) != 1 || legacy.Items[0].FileName != "Legacy.sfc" {
		t.Fatalf("legacy console query no longer returns the fixture: %+v", legacy)
	}
	if got := authGet(t, server.URL+legacy.Items[0].DownloadURL, token); got != "synthetic SNES data" {
		t.Fatalf("legacy console download = %q", got)
	}

	secondScan := scan("Switch")
	if secondScan.ID == firstScan.ID || secondScan.IndexedFiles != 0 {
		t.Fatalf("unexpected Switch rescan: %+v", secondScan)
	}
	secondIDs := make(map[string]int64)
	for _, game := range loadSwitch().Items {
		secondIDs[game.FileName] = game.ID
	}
	if len(firstIDs) != len(wantSwitch) || !maps.Equal(firstIDs, secondIDs) {
		t.Fatalf("Switch rescan changed catalog identity: first scan %v, second scan %v", firstIDs, secondIDs)
	}

	t.Run("SourceReplacedBySymlink", func(t *testing.T) {
		source := filepath.Join(root, "Switch", "Fixture.NSP")
		replacement := filepath.Join(t.TempDir(), "replacement.nsp")
		if err := os.Rename(source, replacement); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(replacement, source); err != nil {
			t.Skipf("symlink unavailable: %v", err)
		}
		for _, tail := range []string{"file", "files/0"} {
			url := fmt.Sprintf("%s/api/client/games/%d/%s", server.URL, firstIDs["Fixture.NSP"], tail)
			req, err := http.NewRequest(http.MethodGet, url, nil)
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Authorization", "Bearer "+token)
			response, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			response.Body.Close()
			if response.StatusCode < 400 {
				t.Fatalf("%s transferred a replaced source through a symlink, HTTP %d", tail, response.StatusCode)
			}
		}
	})
}

// switchCatalogContainerFixture builds one unencrypted directory entry with synthetic data.
func switchCatalogContainerFixture(magic string, entrySize int, name string, data []byte) []byte {
	name += "\x00"
	content := make([]byte, 16+entrySize+len(name)+len(data))
	copy(content, magic)
	binary.LittleEndian.PutUint32(content[4:], 1)
	binary.LittleEndian.PutUint32(content[8:], uint32(len(name)))
	binary.LittleEndian.PutUint64(content[24:], uint64(len(data)))
	copy(content[16+entrySize:], name)
	copy(content[16+entrySize+len(name):], data)
	return content
}
