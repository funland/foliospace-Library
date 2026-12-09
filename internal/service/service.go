package service

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"image"
	"image/color"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"foliospace-reader/internal/archive"
	"foliospace-reader/internal/domain"
	"foliospace-reader/internal/imagecodec"
	"foliospace-reader/internal/launchcatalog"
	"foliospace-reader/internal/scanner"
	"foliospace-reader/internal/store"
)

type Service struct {
	metadataWorkflowMu       sync.Mutex
	metadataWorkflowReceipts map[string]metadataWorkflowReceipt
	videoAvailabilityMu      sync.Mutex
	videoAvailabilityNext    time.Time
	videoWorker              *videoMetadataWorker
	videoCacheMu             sync.Mutex
	videoCachePurgedAt       time.Time
	store                    *store.Store
	scanner                  *scanner.Scanner
	configDir                string
	thumbnailWorker          *thumbnailWorker
	thumbnailCacheStatusMu   sync.Mutex
	thumbnailCacheStatusSnap domain.ThumbnailCacheStatus
	thumbnailCacheStatusTime time.Time
	imageTransforms          chan struct{}
	thumbnailEnqueue         chan domain.ThumbnailJobInput
	thumbnailEnqueueMu       sync.Mutex
	thumbnailEnqueued        map[string]struct{}
	gameCatalogMu            sync.Mutex
	gameCatalogTask          domain.GameCatalogTaskStatus
}

const adminTokenHashSetting = "admin_token_sha256"
const scanWorkersSetting = "scan_workers"
const gameCatalogSettingsSetting = "game_catalog_settings"
const gameCatalogTaskSetting = "game_catalog_last_task"

var errVideoTranscodeBusy = errors.New("another video transcode is running")

const SaveSyncArchiveContentType = "application/vnd.gameemu.save-sync+json"
const maxSaveSyncArchiveBytes = 64 << 20
const maxGamePlaySessionSeconds = 365 * 24 * 60 * 60

var videoTranscodeState = struct {
	sync.Mutex
	videoID int64
	dir     string
}{}

var videoThumbnailState = struct {
	sync.Mutex
	cond   *sync.Cond
	active bool
}{}

type VideoTranscodeStatus struct {
	VideoID      int64  `json:"videoId"`
	Status       string `json:"status"`
	Message      string `json:"message,omitempty"`
	SegmentCount int    `json:"segmentCount"`
}

type VideoTranscodeQueueStatus struct {
	Status        string `json:"status"`
	ActiveVideoID int64  `json:"activeVideoId,omitempty"`
	ActiveTitle   string `json:"activeTitle,omitempty"`
	SegmentCount  int    `json:"segmentCount"`
	Message       string `json:"message,omitempty"`
}

func IsVideoTranscodeBusy(err error) bool {
	return errors.Is(err, errVideoTranscodeBusy)
}

type SetupStatus struct {
	Initialized     bool                       `json:"initialized"`
	AuthEnabled     bool                       `json:"authEnabled"`
	HasLibraries    bool                       `json:"hasLibraries"`
	TokenConfigured bool                       `json:"tokenConfigured"`
	DirectoryRoots  []domain.DirectoryEntry    `json:"directoryRoots"`
	ScanWorkers     int                        `json:"scanWorkers"`
	GameCatalog     domain.GameCatalogSettings `json:"gameCatalog"`
}

type SetupInput struct {
	Token           string                      `json:"token"`
	Name            string                      `json:"name"`
	RootPath        string                      `json:"rootPath"`
	AssetType       string                      `json:"assetType"`
	ExcludePatterns []string                    `json:"excludePatterns"`
	ScanWorkers     int                         `json:"scanWorkers"`
	GameCatalog     *domain.GameCatalogSettings `json:"gameCatalog,omitempty"`
}

type ScanSettings struct {
	ScanWorkers int `json:"scanWorkers"`
}

type ScanRequest struct {
	Path        string `json:"path"`
	Mode        string `json:"mode"`
	RecentLimit int    `json:"recentLimit"`
}

type PageImageOptions struct {
	MaxWidth        int
	RARPageRevision *string
}

func New(store *store.Store) *Service {
	return NewWithConfig(store, "")
}

func NewWithConfig(store *store.Store, configDir string) *Service {
	svc := &Service{
		store: store,
		scanner: scanner.NewWithWorkerCount(store, func() int {
			return scanWorkerCountFromStore(store)
		}),
		configDir:         strings.TrimSpace(configDir),
		imageTransforms:   make(chan struct{}, 2),
		thumbnailEnqueue:  make(chan domain.ThumbnailJobInput, 512),
		thumbnailEnqueued: make(map[string]struct{}),
	}
	_, _ = store.ResetRunningThumbnailJobs()
	svc.thumbnailWorker = newThumbnailWorker(svc)
	svc.scanner.SetCompletionHook(svc.handleCompletedScan)
	go svc.thumbnailEnqueueLoop()
	svc.thumbnailWorker.start()
	_ = svc.PurgeVideoProviderCache(false)
	svc.startVideoMetadataWorker(newTMDBProvider())
	return svc
}

func (s *Service) CreateLibrary(name string, rootPath string) (domain.Library, error) {
	return s.CreateLibraryWithType(name, rootPath, "mixed")
}

func (s *Service) SetupStatus(envTokenConfigured bool) (SetupStatus, error) {
	libraries, err := s.ListLibraries()
	if err != nil {
		return SetupStatus{}, err
	}
	roots, err := s.DirectoryRoots()
	if err != nil {
		return SetupStatus{}, err
	}
	tokenConfigured := envTokenConfigured || s.AdminTokenConfigured()
	hasLibraries := len(libraries) > 0
	return SetupStatus{
		Initialized:     tokenConfigured && hasLibraries,
		AuthEnabled:     tokenConfigured,
		HasLibraries:    hasLibraries,
		TokenConfigured: tokenConfigured,
		DirectoryRoots:  roots,
		ScanWorkers:     s.ScanWorkerCount(),
		GameCatalog:     s.GameCatalogSettings(),
	}, nil
}

func (s *Service) InitializeSetup(input SetupInput, tokenAlreadyConfigured bool) (domain.Library, error) {
	token := strings.TrimSpace(input.Token)
	if token == "" && !tokenAlreadyConfigured {
		return domain.Library{}, fmt.Errorf("access token is required")
	}
	if token != "" {
		if err := s.SetAdminToken(token); err != nil {
			return domain.Library{}, err
		}
	}
	if input.ScanWorkers > 0 {
		if err := s.SaveScanSettings(ScanSettings{ScanWorkers: input.ScanWorkers}); err != nil {
			return domain.Library{}, err
		}
	}
	if input.GameCatalog != nil {
		if err := s.SaveGameCatalogSettings(*input.GameCatalog); err != nil {
			return domain.Library{}, err
		}
	}
	if strings.TrimSpace(input.RootPath) == "" {
		libraries, err := s.ListLibraries()
		if err != nil {
			return domain.Library{}, err
		}
		if len(libraries) > 0 {
			return libraries[0], nil
		}
	}
	return s.CreateLibraryWithOptions(input.Name, input.RootPath, input.AssetType, input.ExcludePatterns)
}

func (s *Service) ScanSettings() ScanSettings {
	return ScanSettings{ScanWorkers: s.ScanWorkerCount()}
}

func (s *Service) SaveScanSettings(settings ScanSettings) error {
	workers := scanner.NormalizeWorkerCount(fmt.Sprintf("%d", settings.ScanWorkers))
	return s.store.UpsertSetting(scanWorkersSetting, fmt.Sprintf("%d", workers))
}

func (s *Service) ScanWorkerCount() int {
	return scanWorkerCountFromStore(s.store)
}

func scanWorkerCountFromStore(st *store.Store) int {
	if value, err := st.Setting(scanWorkersSetting); err == nil && strings.TrimSpace(value) != "" {
		return scanner.NormalizeWorkerCount(value)
	}
	return scanner.NormalizeWorkerCount(os.Getenv("FOLIOSPACE_SCAN_WORKERS"))
}

func (s *Service) AdminTokenConfigured() bool {
	hash, err := s.store.Setting(adminTokenHashSetting)
	return err == nil && strings.TrimSpace(hash) != ""
}

func (s *Service) SetAdminToken(token string) error {
	token = strings.TrimSpace(token)
	if len(token) < 8 {
		return fmt.Errorf("access token must be at least 8 characters")
	}
	sum := sha256.Sum256([]byte(token))
	return s.store.UpsertSetting(adminTokenHashSetting, hex.EncodeToString(sum[:]))
}

func (s *Service) VerifyAdminToken(token string) bool {
	hash, err := s.store.Setting(adminTokenHashSetting)
	if err != nil || strings.TrimSpace(hash) == "" {
		return false
	}
	sum := sha256.Sum256([]byte(strings.TrimSpace(token)))
	return subtle.ConstantTimeCompare([]byte(strings.TrimSpace(hash)), []byte(hex.EncodeToString(sum[:]))) == 1
}

func (s *Service) CreateLibraryWithType(name string, rootPath string, assetType string) (domain.Library, error) {
	return s.CreateLibraryWithOptions(name, rootPath, assetType, nil)
}

func (s *Service) CreateLibraryWithOptions(name string, rootPath string, assetType string, excludePatterns []string) (domain.Library, error) {
	name = strings.TrimSpace(name)
	rootPath = strings.TrimSpace(rootPath)
	if rootPath == "" {
		return domain.Library{}, fmt.Errorf("library root path is required")
	}
	if name == "" {
		name = rootPath
	}
	return s.store.CreateLibraryWithOptions(name, rootPath, normalizeLibraryAssetType(assetType), excludePatterns)
}

func (s *Service) UpdateLibraryExcludePatterns(id int64, excludePatterns []string) (domain.Library, error) {
	return s.store.UpdateLibraryExcludePatterns(id, excludePatterns)
}

func (s *Service) ListDirectories(path string) (domain.DirectoryListing, error) {
	path = strings.TrimSpace(path)
	roots, err := s.DirectoryRoots()
	if err != nil {
		return domain.DirectoryListing{}, err
	}
	if path == "" || path == string(filepath.Separator) {
		return domain.DirectoryListing{
			Path:    string(filepath.Separator),
			Entries: roots,
		}, nil
	}
	if !filepath.IsAbs(path) {
		path = string(filepath.Separator) + path
	}
	path = filepath.Clean(path)
	if !pathWithinDirectoryRoots(path, roots) {
		return domain.DirectoryListing{}, fmt.Errorf("directory %s is outside allowed roots", path)
	}

	info, err := os.Stat(path)
	if err != nil {
		return domain.DirectoryListing{}, err
	}
	if !info.IsDir() {
		return domain.DirectoryListing{}, fmt.Errorf("%s is not a directory", path)
	}
	items, err := os.ReadDir(path)
	if err != nil {
		return domain.DirectoryListing{}, err
	}
	entries := make([]domain.DirectoryEntry, 0)
	for _, item := range items {
		if !item.IsDir() {
			continue
		}
		entries = append(entries, domain.DirectoryEntry{
			Name: item.Name(),
			Path: filepath.Join(path, item.Name()),
		})
	}
	sort.Slice(entries, func(i, j int) bool {
		return strings.ToLower(entries[i].Name) < strings.ToLower(entries[j].Name)
	})
	parent := ""
	if directoryPathIsRoot(path, roots) {
		parent = string(filepath.Separator)
	} else if parentPath := filepath.Dir(path); parentPath != path && pathWithinDirectoryRoots(parentPath, roots) {
		parent = parentPath
	}
	return domain.DirectoryListing{Path: path, Parent: parent, Entries: entries}, nil
}

func (s *Service) DirectoryRoots() ([]domain.DirectoryEntry, error) {
	candidates := []string{os.Getenv("FOLIOSPACE_LIBRARY_DIR")}
	candidates = append(candidates, strings.Split(os.Getenv("FOLIOSPACE_DIRECTORY_ROOTS"), ",")...)
	candidates = append(candidates, "/library", "/games")
	libraries, err := s.store.ListLibraries()
	if err != nil {
		return nil, err
	}
	for _, library := range libraries {
		candidates = append(candidates, library.RootPath)
	}

	seen := map[string]bool{}
	roots := make([]domain.DirectoryEntry, 0)
	for _, candidate := range candidates {
		candidate = strings.TrimSpace(candidate)
		if candidate == "" {
			continue
		}
		if !filepath.IsAbs(candidate) {
			candidate = string(filepath.Separator) + candidate
		}
		candidate = filepath.Clean(candidate)
		info, err := os.Stat(candidate)
		if err != nil || !info.IsDir() || seen[candidate] {
			continue
		}
		seen[candidate] = true
		roots = append(roots, domain.DirectoryEntry{
			Name: directoryRootName(candidate),
			Path: candidate,
		})
	}
	sort.Slice(roots, func(i, j int) bool {
		return strings.ToLower(roots[i].Path) < strings.ToLower(roots[j].Path)
	})
	return roots, nil
}

func (s *Service) ListProfiles() ([]domain.Profile, error) {
	return s.store.ListProfiles()
}

func (s *Service) CreateProfile(name string, avatar string, color string) (domain.Profile, error) {
	return s.store.CreateProfile(name, avatar, color)
}

func (s *Service) RenameProfile(profileID int64, name string) (domain.Profile, error) {
	return s.store.RenameProfile(profileID, name)
}

func (s *Service) UpdateProfile(profileID int64, name string, avatar string, color string) (domain.Profile, error) {
	return s.store.UpdateProfile(profileID, name, avatar, color)
}

func (s *Service) DeleteProfile(profileID int64) error {
	return s.store.DeleteProfile(profileID)
}

func (s *Service) ResolveProfileID(profileID int64) (int64, error) {
	return s.store.ResolveProfileID(profileID)
}

func pathWithinDirectoryRoots(path string, roots []domain.DirectoryEntry) bool {
	path = filepath.Clean(path)
	for _, root := range roots {
		rootPath := filepath.Clean(root.Path)
		if path == rootPath {
			return true
		}
		prefix := rootPath
		if !strings.HasSuffix(prefix, string(filepath.Separator)) {
			prefix += string(filepath.Separator)
		}
		if strings.HasPrefix(path, prefix) {
			return true
		}
	}
	return false
}

func directoryPathIsRoot(path string, roots []domain.DirectoryEntry) bool {
	path = filepath.Clean(path)
	for _, root := range roots {
		if path == filepath.Clean(root.Path) {
			return true
		}
	}
	return false
}

func directoryRootName(path string) string {
	if path == string(filepath.Separator) {
		return path
	}
	name := filepath.Base(path)
	if name == "." || name == string(filepath.Separator) || name == "" {
		return path
	}
	return name
}

func normalizeLibraryAssetType(value string) string {
	if oneOf(value, "mixed", "book", "comic", "game", "video") {
		return value
	}
	return "mixed"
}

func (s *Service) ListLibraries() ([]domain.Library, error) {
	return s.store.ListLibraries()
}

func (s *Service) DeleteLibrary(id int64) error {
	return s.store.DeleteLibrary(id)
}

func (s *Service) ScanLibrary(id int64) (domain.ScanJob, error) {
	lib, err := s.store.LibraryByID(id)
	if err != nil {
		return domain.ScanJob{}, err
	}
	targetPath := filepath.Clean(lib.RootPath)
	if existing, err := s.store.RunningScanJobByLibraryTarget(lib.ID, targetPath); err == nil {
		return existing, nil
	} else if !errors.Is(err, sql.ErrNoRows) {
		return domain.ScanJob{}, err
	}
	return s.scanner.StartScanJob(lib)
}

func (s *Service) ScanLibraryPath(id int64, targetPath string) (domain.ScanJob, error) {
	lib, err := s.store.LibraryByID(id)
	if err != nil {
		return domain.ScanJob{}, err
	}
	targetPath, err = normalizeScanTargetPath(lib, targetPath)
	if err != nil {
		return domain.ScanJob{}, err
	}
	if existing, err := s.store.RunningScanJobByLibraryTarget(lib.ID, targetPath); err == nil {
		return existing, nil
	} else if !errors.Is(err, sql.ErrNoRows) {
		return domain.ScanJob{}, err
	}
	return s.scanner.StartScanJobPath(lib, targetPath)
}

func (s *Service) ScanLibraryRecent(id int64, targetPath string, limit int) (domain.ScanJob, error) {
	lib, err := s.store.LibraryByID(id)
	if err != nil {
		return domain.ScanJob{}, err
	}
	targetPath, err = normalizeScanTargetPath(lib, targetPath)
	if err != nil {
		return domain.ScanJob{}, err
	}
	limit = scanner.NormalizeRecentScanLimit(limit)
	targetLabel := fmt.Sprintf("%s [recent:%d]", filepath.Clean(targetPath), limit)
	if existing, err := s.store.RunningScanJobByLibraryTarget(lib.ID, targetLabel); err == nil {
		return existing, nil
	} else if !errors.Is(err, sql.ErrNoRows) {
		return domain.ScanJob{}, err
	}
	return s.scanner.StartRecentScanJobPath(lib, targetPath, limit)
}

func normalizeScanTargetPath(library domain.Library, targetPath string) (string, error) {
	targetPath = strings.TrimSpace(targetPath)
	if targetPath == "" {
		return filepath.Clean(library.RootPath), nil
	}
	if !filepath.IsAbs(targetPath) {
		targetPath = filepath.Join(library.RootPath, targetPath)
	}
	targetPath = filepath.Clean(targetPath)
	rootPath := filepath.Clean(library.RootPath)
	relPath, err := filepath.Rel(rootPath, targetPath)
	if err != nil {
		return "", fmt.Errorf("resolve target path: %w", err)
	}
	if relPath == ".." || strings.HasPrefix(relPath, ".."+string(filepath.Separator)) || filepath.IsAbs(relPath) {
		return "", fmt.Errorf("target path is outside library root: %s", targetPath)
	}
	if _, err := os.Stat(targetPath); err != nil {
		return "", err
	}
	return targetPath, nil
}

func (s *Service) ListSeries() ([]domain.Series, error) {
	return s.ListSeriesForProfile(0)
}

func (s *Service) ListSeriesForProfile(profileID int64) ([]domain.Series, error) {
	series, err := s.store.ListSeriesForProfile(profileID)
	if err != nil {
		return nil, err
	}
	gameCollections, err := s.store.ListGamePlatformCollections()
	if err != nil {
		return nil, err
	}
	return append(series, gameCollections...), nil
}

func (s *Service) ListSeriesForProfileLimit(profileID int64, limit int) ([]domain.Series, error) {
	series, err := s.store.ListSeriesForProfileLimit(profileID, limit)
	if err != nil {
		return nil, err
	}
	gameCollections, err := s.store.ListGamePlatformCollections()
	if err != nil {
		return nil, err
	}
	return append(series, gameCollections...), nil
}

func (s *Service) ListSeriesPageForProfile(profileID int64, options domain.CollectionListOptions) (domain.CollectionListPage, error) {
	return s.store.ListSeriesPageForProfile(profileID, options)
}

func (s *Service) UpdateCollectionPrivateStateForProfile(seriesID int64, profileID int64, state domain.CollectionPrivateState) (domain.Series, error) {
	profileID, err := s.store.ResolveProfileID(profileID)
	if err != nil {
		return domain.Series{}, err
	}
	if err := s.store.UpdateCollectionPrivateStateForProfile(seriesID, profileID, state); err != nil {
		return domain.Series{}, err
	}
	return s.store.SeriesByIDForProfile(seriesID, profileID)
}

func (s *Service) ListBooks(seriesID int64) ([]domain.Book, error) {
	return s.presentBooks(s.store.ListBooks(seriesID))
}

func (s *Service) ListBooksForProfile(seriesID int64, profileID int64) ([]domain.Book, error) {
	return s.presentBooks(s.store.ListBooksForProfile(seriesID, profileID))
}

func (s *Service) OpenSeriesCover(seriesID int64) (PageStream, error) {
	page, err := s.store.ListBooksPage(domain.BookListOptions{
		SeriesID: seriesID,
		Limit:    1,
		Sort:     "title",
	})
	if err != nil {
		return PageStream{}, err
	}
	if len(page.Items) == 0 {
		return PageStream{}, fmt.Errorf("series has no books")
	}
	return s.OpenCover(page.Items[0].ID)
}

func (s *Service) CollectionAssets(seriesID int64) (domain.CollectionAssets, error) {
	return s.CollectionAssetsForProfile(seriesID, 0)
}

func (s *Service) CollectionAssetsForProfile(seriesID int64, profileID int64) (domain.CollectionAssets, error) {
	if platform := store.PlatformFromGamePlatformCollectionID(seriesID); platform != "" {
		games, err := s.store.ListGamesByPlatform(platform)
		if err != nil {
			return domain.CollectionAssets{}, err
		}
		return domain.CollectionAssets{Books: []domain.Book{}, Games: games}, nil
	}
	series, err := s.store.SeriesByID(seriesID)
	if err != nil {
		return domain.CollectionAssets{}, err
	}
	books, err := s.store.ListBooksForProfile(seriesID, profileID)
	if err != nil {
		return domain.CollectionAssets{}, err
	}
	games, err := s.store.ListGamesByROMSet(series.Title)
	if err != nil {
		return domain.CollectionAssets{}, err
	}
	return domain.CollectionAssets{Books: books, Games: games}, nil
}

func (s *Service) ListManualCollections() ([]domain.ManualCollection, error) {
	return s.store.ListManualCollections()
}

func (s *Service) CreateManualCollection(collection domain.ManualCollection) (domain.ManualCollection, error) {
	return s.store.CreateManualCollection(collection)
}

func (s *Service) UpdateManualCollection(collectionID int64, collection domain.ManualCollection) (domain.ManualCollection, error) {
	return s.store.UpdateManualCollection(collectionID, collection)
}

func (s *Service) DeleteManualCollection(collectionID int64) error {
	return s.store.DeleteManualCollection(collectionID)
}

func (s *Service) ManualCollectionDetails(collectionID int64) (domain.ManualCollectionDetails, error) {
	collection, err := s.store.ManualCollectionByID(collectionID)
	if err != nil {
		return domain.ManualCollectionDetails{}, err
	}
	items, err := s.store.ListManualCollectionItems(collectionID)
	if err != nil {
		return domain.ManualCollectionDetails{}, err
	}
	resolved := make([]domain.ManualCollectionItem, 0, len(items))
	for _, item := range items {
		resolvedItem, err := s.resolveManualCollectionItem(item)
		if err != nil {
			continue
		}
		resolved = append(resolved, resolvedItem)
	}
	collection.ItemCount = int64(len(resolved))
	return domain.ManualCollectionDetails{Collection: collection, Items: resolved}, nil
}

func (s *Service) AddManualCollectionItem(collectionID int64, item domain.ManualCollectionItem) (domain.ManualCollection, error) {
	item.AssetType = normalizeManualCollectionAssetType(item.AssetType)
	if item.AssetType == "" {
		return domain.ManualCollection{}, fmt.Errorf("unsupported manual collection asset type")
	}
	if err := s.ensureManualCollectionAssetExists(item); err != nil {
		return domain.ManualCollection{}, err
	}
	if err := s.store.AddManualCollectionItem(collectionID, item); err != nil {
		return domain.ManualCollection{}, err
	}
	return s.store.ManualCollectionByID(collectionID)
}

func (s *Service) RemoveManualCollectionItem(collectionID int64, assetType string, assetID int64) (domain.ManualCollection, error) {
	assetType = normalizeManualCollectionAssetType(assetType)
	if assetType == "" {
		return domain.ManualCollection{}, fmt.Errorf("unsupported manual collection asset type")
	}
	if err := s.store.RemoveManualCollectionItem(collectionID, assetType, assetID); err != nil {
		return domain.ManualCollection{}, err
	}
	return s.store.ManualCollectionByID(collectionID)
}

func (s *Service) ensureManualCollectionAssetExists(item domain.ManualCollectionItem) error {
	switch item.AssetType {
	case "book":
		_, err := s.store.BookByID(item.AssetID)
		return err
	case "game":
		_, err := s.store.GameByID(item.AssetID)
		return err
	case "video":
		_, err := s.store.VideoByID(item.AssetID)
		return err
	default:
		return fmt.Errorf("unsupported manual collection asset type")
	}
}

func (s *Service) resolveManualCollectionItem(item domain.ManualCollectionItem) (domain.ManualCollectionItem, error) {
	item.AssetType = normalizeManualCollectionAssetType(item.AssetType)
	switch item.AssetType {
	case "book":
		book, err := s.store.BookByID(item.AssetID)
		if err != nil {
			return domain.ManualCollectionItem{}, err
		}
		item.Title = book.Title
		item.Subtitle = strings.TrimSpace(strings.Join([]string{book.CollectionTitle, strings.ToUpper(book.Format)}, " · "))
		item.CoverURL = fmt.Sprintf("/api/books/%d/thumbnail?size=small&v=%s", book.ID, ThumbnailClientCacheVersion())
		item.ManifestURL = fmt.Sprintf("/api/client/books/%d/manifest", book.ID)
	case "game":
		game, err := s.store.GameByID(item.AssetID)
		if err != nil {
			return domain.ManualCollectionItem{}, err
		}
		item.Title = game.Title
		item.Subtitle = strings.TrimSpace(strings.Join(nonEmptyStrings(game.Platform, game.ROMSetName, strings.ToUpper(game.Format)), " · "))
		item.CoverURL = fmt.Sprintf("/api/games/%d/cover", game.ID)
		item.ManifestURL = fmt.Sprintf("/api/client/games/%d/manifest", game.ID)
	case "video":
		video, err := s.store.VideoByID(item.AssetID)
		if err != nil {
			return domain.ManualCollectionItem{}, err
		}
		item.Title = video.Title
		item.Subtitle = strings.ToUpper(video.Format)
		item.CoverURL = fmt.Sprintf("/api/videos/%d/thumbnail?v=%d", video.ID, video.MTime.UnixNano())
		item.ManifestURL = fmt.Sprintf("/api/client/videos/%d/manifest", video.ID)
	default:
		return domain.ManualCollectionItem{}, fmt.Errorf("unsupported manual collection asset type")
	}
	return item, nil
}

func normalizeManualCollectionAssetType(assetType string) string {
	switch strings.ToLower(strings.TrimSpace(assetType)) {
	case "book", "comic":
		return "book"
	case "game":
		return "game"
	case "video":
		return "video"
	default:
		return ""
	}
}

func nonEmptyStrings(values ...string) []string {
	out := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value != "" {
			out = append(out, value)
		}
	}
	return out
}

func (s *Service) ListBooksPage(options domain.BookListOptions) (domain.BookListPage, error) {
	return s.presentBookPage(s.store.ListBooksPage(options))
}

func (s *Service) ListBooksPageForProfile(options domain.BookListOptions, profileID int64) (domain.BookListPage, error) {
	return s.presentBookPage(s.store.ListBooksPageForProfile(options, profileID))
}

func (s *Service) SearchBooks(query string, limit int) ([]domain.Book, error) {
	return s.presentBooks(s.store.SearchBooks(query, limit))
}

func (s *Service) SearchBooksForProfile(query string, profileID int64, limit int) ([]domain.Book, error) {
	return s.presentBooks(s.store.SearchBooksForProfile(query, profileID, limit))
}

func (s *Service) UpdateBookPrivateState(bookID int64, state domain.BookPrivateState) (domain.Book, error) {
	return s.UpdateBookPrivateStateForProfile(bookID, 0, state)
}

func (s *Service) UpdateBookPrivateStateForProfile(bookID int64, profileID int64, state domain.BookPrivateState) (domain.Book, error) {
	state.Status = strings.TrimSpace(state.Status)
	state.Summary = strings.TrimSpace(state.Summary)
	if state.Rating < 0 {
		state.Rating = 0
	}
	if state.Rating > 5 {
		state.Rating = 5
	}
	profileID, err := s.store.ResolveProfileID(profileID)
	if err != nil {
		return domain.Book{}, err
	}
	if err := s.store.UpdateBookPrivateStateForProfile(bookID, profileID, state); err != nil {
		return domain.Book{}, err
	}
	return s.presentBook(s.store.BookByIDForProfile(bookID, profileID))
}

func (s *Service) ClientPreferences() (domain.ClientPreferences, error) {
	return s.store.ClientPreferences()
}

func (s *Service) ClientPreferencesForProfile(profileID int64) (domain.ClientPreferences, error) {
	return s.store.ClientPreferencesForProfile(profileID)
}

func (s *Service) SaveClientPreferences(prefs domain.ClientPreferences) (domain.ClientPreferences, error) {
	return s.SaveClientPreferencesForProfile(0, prefs)
}

func (s *Service) SaveClientPreferencesForProfile(profileID int64, prefs domain.ClientPreferences) (domain.ClientPreferences, error) {
	prefs = normalizeClientPreferences(prefs)
	profileID, err := s.store.ResolveProfileID(profileID)
	if err != nil {
		return domain.ClientPreferences{}, err
	}
	if err := s.store.SaveClientPreferencesForProfile(profileID, prefs); err != nil {
		return domain.ClientPreferences{}, err
	}
	return s.store.ClientPreferencesForProfile(profileID)
}

func normalizeClientPreferences(prefs domain.ClientPreferences) domain.ClientPreferences {
	if !oneOf(prefs.Locale, "zh", "zht", "en", "ja", "ko") {
		prefs.Locale = "zh"
	}
	if !oneOf(prefs.ReaderPageMode, "single", "double", "webtoon") {
		prefs.ReaderPageMode = "single"
	}
	if !oneOf(prefs.EPUBPageMode, "single", "double") {
		prefs.EPUBPageMode = "single"
	}
	if !oneOf(prefs.EPUBTheme, "light", "sepia", "dark") {
		prefs.EPUBTheme = "light"
	}
	if prefs.EPUBFontSize == 0 {
		prefs.EPUBFontSize = 18
	}
	if prefs.EPUBFontSize < 14 {
		prefs.EPUBFontSize = 14
	}
	if prefs.EPUBFontSize > 26 {
		prefs.EPUBFontSize = 26
	}
	return prefs
}

func oneOf(value string, allowed ...string) bool {
	for _, item := range allowed {
		if value == item {
			return true
		}
	}
	return false
}

func (s *Service) ContinueReading(limit int) ([]domain.Book, error) {
	books, err := s.store.ListContinueReading(shelfFetchLimit(limit))
	if err != nil {
		return nil, err
	}
	return s.store.ApplyBookCollectionPresentation(filterCurrentBookFiles(books, limit))
}

func (s *Service) ContinueReadingForProfile(profileID int64, limit int) ([]domain.Book, error) {
	books, err := s.store.ListContinueReadingForProfile(profileID, shelfFetchLimit(limit))
	if err != nil {
		return nil, err
	}
	return s.store.ApplyBookCollectionPresentation(filterCurrentBookFiles(books, limit))
}

func (s *Service) RecentBooks(limit int) ([]domain.Book, error) {
	books, err := s.store.ListRecentBooks(shelfFetchLimit(limit))
	if err != nil {
		return nil, err
	}
	return s.store.ApplyBookCollectionPresentation(filterCurrentBookFiles(books, limit))
}

func (s *Service) RecentBooksForProfile(profileID int64, limit int) ([]domain.Book, error) {
	books, err := s.store.ListRecentBooksForProfile(profileID, shelfFetchLimit(limit))
	if err != nil {
		return nil, err
	}
	return s.store.ApplyBookCollectionPresentation(filterCurrentBookFiles(books, limit))
}

func (s *Service) RecentGames(limit int) ([]domain.GameAsset, error) {
	return s.store.ListRecentGames(limit)
}

func (s *Service) RecentVideos(limit int) ([]domain.VideoAsset, error) {
	return s.store.ListRecentVideos(limit)
}

func (s *Service) ListGamesPage(options domain.GameListOptions) (domain.GameListPage, error) {
	return s.store.ListGamesPage(options)
}

func (s *Service) ListGamesPageForProfile(options domain.GameListOptions, profileID int64) (domain.GameListPage, error) {
	return s.store.ListGamesPageForProfile(options, profileID)
}

func (s *Service) ListGameFacets(options domain.GameListOptions) (domain.GameListFacets, error) {
	return s.store.ListGameFacets(options)
}

func (s *Service) ExportGameGamelistXML(options domain.GameListOptions) ([]byte, error) {
	options.Limit = 200
	options.Offset = 0
	options.Sort = "title"

	var out bytes.Buffer
	out.WriteString(xml.Header)
	out.WriteString("<gameList>\n")
	for {
		page, err := s.store.ListGamesPage(options)
		if err != nil {
			return nil, err
		}
		for _, game := range page.Items {
			writeGamelistGame(&out, game, options.BasePath)
		}
		if !page.HasMore || len(page.Items) == 0 {
			break
		}
		options.Offset += len(page.Items)
	}
	out.WriteString("</gameList>\n")
	return out.Bytes(), nil
}

func writeGamelistGame(out *bytes.Buffer, game domain.GameAsset, basePath string) {
	out.WriteString("  <game>\n")
	writeGamelistElement(out, "path", gamelistDraftPath(game, basePath))
	writeGamelistElement(out, "name", game.Title)
	out.WriteString("  </game>\n")
}

func writeGamelistElement(out *bytes.Buffer, tag string, value string) {
	value = strings.TrimSpace(value)
	if value == "" {
		return
	}
	out.WriteString("    <")
	out.WriteString(tag)
	out.WriteString(">")
	_ = xml.EscapeText(out, []byte(value))
	out.WriteString("</")
	out.WriteString(tag)
	out.WriteString(">\n")
}

func gamelistDraftPath(game domain.GameAsset, basePath string) string {
	relPath := strings.TrimSpace(game.RelPath)
	if relPath == "" {
		relPath = filepath.Base(game.FilePath)
	}
	relPath = strings.TrimPrefix(filepath.ToSlash(relPath), "./")
	basePath = strings.Trim(strings.TrimPrefix(filepath.ToSlash(strings.TrimSpace(basePath)), "./"), "/")
	if basePath != "" {
		prefix := basePath + "/"
		if strings.HasPrefix(strings.ToLower(relPath), strings.ToLower(prefix)) {
			relPath = relPath[len(prefix):]
		}
	}
	return "./" + relPath
}

func (s *Service) ListVideosPage(options domain.VideoListOptions) (domain.VideoListPage, error) {
	return s.store.ListVideosPage(options)
}

func (s *Service) Game(id int64) (domain.GameAsset, error) {
	return s.store.GameByID(id)
}

func (s *Service) GameForProfile(id int64, profileID int64) (domain.GameAsset, error) {
	return s.store.GameByIDForProfile(id, profileID)
}

func (s *Service) UpdateGamePrivateStateForProfile(gameID int64, profileID int64, state domain.GamePrivateState) (domain.GameAsset, error) {
	if err := s.store.UpdateGamePrivateStateForProfile(gameID, profileID, state); err != nil {
		return domain.GameAsset{}, err
	}
	return s.store.GameByIDForProfile(gameID, profileID)
}

func (s *Service) GamePlayStatsForProfile(gameID int64, profileID int64) (domain.GamePlayStats, error) {
	return s.store.GamePlayStatsForProfile(gameID, profileID)
}

func (s *Service) ListPlayedGamesForProfile(options domain.PlayedGameListOptions, profileID int64) (domain.PlayedGameListPage, error) {
	return s.store.ListPlayedGamesForProfile(options, profileID)
}

func (s *Service) ReportGamePlaySessionForProfile(gameID int64, profileID int64, report domain.GamePlaySessionReport) (domain.GamePlayReportResult, error) {
	report.SessionID = strings.TrimSpace(report.SessionID)
	if report.SessionID == "" || len(report.SessionID) > 128 {
		return domain.GamePlayReportResult{}, errors.New("sessionId must contain 1 to 128 characters")
	}
	if report.ElapsedSeconds < 0 || report.ElapsedSeconds > maxGamePlaySessionSeconds {
		return domain.GamePlayReportResult{}, fmt.Errorf("elapsedSeconds must be between 0 and %d", maxGamePlaySessionSeconds)
	}
	return s.store.ReportGamePlaySessionForProfile(gameID, profileID, report)
}

func (s *Service) GameDetails(id int64) (domain.GameDetails, error) {
	return s.store.GameDetails(id)
}

func (s *Service) GameMetadataProviders() []domain.GameMetadataProviderStatus {
	return []domain.GameMetadataProviderStatus{
		{
			ID:           "gamelist",
			Name:         "ES-DE/Batocera gamelist.xml",
			Enabled:      true,
			Configured:   true,
			Free:         true,
			Network:      false,
			Capabilities: []string{"metadata", "artwork", "manuals"},
			Message:      "Imported from local gamelist.xml files during scans.",
		},
		{
			ID:           "libretro",
			Name:         "Libretro Thumbnails",
			Enabled:      true,
			Configured:   true,
			Free:         true,
			Network:      true,
			Capabilities: []string{"artwork"},
			Message:      "Used for artwork fallback when local covers are unavailable.",
		},
		credentialedGameMetadataProvider("hasheous", "Hasheous", false, "", []string{"hash-match", "metadata", "artwork"}, "Free hash metadata lookup; no API key is required for basic use."),
		credentialedGameMetadataProvider("igdb", "IGDB", true, "FOLIOSPACE_IGDB_CLIENT_ID", []string{"metadata", "artwork"}, "Requires Twitch/IGDB client credentials before it can be enabled."),
		credentialedGameMetadataProvider("rawg", "RAWG", true, "FOLIOSPACE_RAWG_API_KEY", []string{"metadata", "artwork"}, "Requires a RAWG API key and upstream usage compliance."),
		credentialedGameMetadataProvider("screenscraper", "ScreenScraper", true, "FOLIOSPACE_SCREENSCRAPER_USER", []string{"metadata", "artwork", "manuals"}, "Requires ScreenScraper account credentials before it can be enabled."),
		credentialedGameMetadataProvider("steamgriddb", "SteamGridDB", true, "FOLIOSPACE_STEAMGRIDDB_API_KEY", []string{"artwork"}, "Requires a SteamGridDB API key before it can be enabled."),
		{
			ID:                  "mobygames",
			Name:                "MobyGames",
			Enabled:             false,
			Configured:          false,
			RequiresCredentials: true,
			Free:                false,
			Network:             true,
			Capabilities:        []string{"metadata", "artwork"},
			Message:             "Not enabled by default because the upstream API is paid.",
		},
	}
}

func credentialedGameMetadataProvider(id string, name string, requiresCredentials bool, envKey string, capabilities []string, message string) domain.GameMetadataProviderStatus {
	configured := true
	if envKey != "" {
		configured = strings.TrimSpace(os.Getenv(envKey)) != ""
	}
	return domain.GameMetadataProviderStatus{
		ID:                  id,
		Name:                name,
		Enabled:             !requiresCredentials || configured,
		Configured:          configured,
		RequiresCredentials: requiresCredentials,
		Free:                true,
		Network:             true,
		Capabilities:        capabilities,
		Message:             message,
	}
}

func (s *Service) RefreshGameMetadata(id int64) (domain.GameMetadataActionResult, error) {
	details, err := s.store.GameDetails(id)
	if err != nil {
		return domain.GameMetadataActionResult{}, err
	}
	if s.GameCatalogSettings().MetadataProvider == "hasheous" {
		return s.refreshGameMetadataFromHasheous(details)
	}
	message := "Local metadata refresh completed."
	if s.GameCatalogSettings().MetadataProvider == "disabled" {
		message = "Online metadata matching is disabled. Existing local metadata was kept."
	}
	return domain.GameMetadataActionResult{
		GameID:         id,
		Action:         "refresh",
		Status:         "completed",
		Message:        message,
		MetadataStatus: details.MetadataStatus,
		Sources:        details.Sources,
		Providers:      s.GameMetadataProviders(),
	}, nil
}

func (s *Service) SelectGameMetadataMatch(id int64, source string, sourceID string) (domain.GameMetadataActionResult, error) {
	source = strings.TrimSpace(source)
	sourceID = strings.TrimSpace(sourceID)
	if source == "" || sourceID == "" {
		return domain.GameMetadataActionResult{}, fmt.Errorf("source and sourceId are required")
	}
	details, err := s.store.GameDetails(id)
	if err != nil {
		return domain.GameMetadataActionResult{}, err
	}
	var selected domain.GameMetadataSource
	for _, item := range details.Sources {
		if item.Source == source && item.SourceID == sourceID {
			selected = item
			break
		}
	}
	if selected.GameID == 0 {
		return domain.GameMetadataActionResult{}, fmt.Errorf("metadata source %s/%s not found for game %d", source, sourceID, id)
	}
	selected.MatchedBy = "manual"
	selected.Confidence = 1
	if _, err := s.store.UpsertGameMetadataSource(selected); err != nil {
		return domain.GameMetadataActionResult{}, err
	}
	if selected.Source == "hasheous" {
		if err := s.applyHasheousMetadata(details, selected.RawJSON); err != nil {
			return domain.GameMetadataActionResult{}, err
		}
	}
	details, err = s.store.GameDetails(id)
	if err != nil {
		return domain.GameMetadataActionResult{}, err
	}
	return domain.GameMetadataActionResult{
		GameID:         id,
		Action:         "select-match",
		Status:         "completed",
		Message:        "Selected existing metadata source as the manual match.",
		MetadataStatus: details.MetadataStatus,
		Sources:        details.Sources,
		Providers:      s.GameMetadataProviders(),
	}, nil
}

func (s *Service) Video(id int64) (domain.VideoAsset, error) {
	return s.store.VideoByID(id)
}

func (s *Service) OpenVideoThumbnail(id int64) (PageStream, error) {
	video, err := s.store.VideoByID(id)
	if err != nil {
		return PageStream{}, err
	}
	if video.FilePath == "" {
		return PageStream{}, fmt.Errorf("video has no indexed file")
	}
	for _, candidate := range localVideoThumbnailCandidates(video.FilePath) {
		if file, contentType, err := openImageFile(candidate); err == nil {
			return PageStream{Body: file, ContentType: contentType}, nil
		}
	}
	cachePath, err := s.videoThumbnailCachePath(video)
	if err != nil {
		return PageStream{}, err
	}
	if file, err := os.Open(cachePath); err == nil {
		return PageStream{Body: file, ContentType: "image/jpeg"}, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if !claimVideoThumbnail(ctx) {
		return PageStream{}, fmt.Errorf("video thumbnail extraction is busy")
	}
	defer releaseVideoThumbnail()
	if err := os.MkdirAll(filepath.Dir(cachePath), 0o755); err != nil {
		return PageStream{}, err
	}
	if err := extractVideoThumbnail(video.FilePath, cachePath, video.DurationSeconds); err != nil {
		_ = os.Remove(cachePath)
		return PageStream{}, err
	}
	file, err := os.Open(cachePath)
	if err != nil {
		return PageStream{}, err
	}
	return PageStream{Body: file, ContentType: "image/jpeg"}, nil
}

func (s *Service) OpenGameCover(id int64) (PageStream, error) {
	game, err := s.store.GameByID(id)
	if err != nil {
		return PageStream{}, err
	}
	for _, candidate := range localGameCoverCandidates(game.FilePath) {
		file, err := os.Open(candidate)
		if err == nil {
			return PageStream{Body: file, ContentType: localImageContentType(candidate)}, nil
		}
	}
	if stream, ok := s.openSelectedGameCover(id); ok {
		return stream, nil
	}
	urls := libretroBoxartCandidates(game)
	if len(urls) == 0 {
		return PageStream{}, fmt.Errorf("game cover source not available")
	}
	cachePath, err := s.gameCoverCachePath(id)
	if err != nil {
		return PageStream{}, err
	}
	if file, err := os.Open(cachePath); err == nil {
		return PageStream{Body: file, ContentType: "image/png"}, nil
	}
	if err := os.MkdirAll(filepath.Dir(cachePath), 0o755); err != nil {
		return PageStream{}, err
	}
	for _, sourceURL := range urls {
		if err := gameCoverDownloader(sourceURL, cachePath); err == nil {
			_, _ = s.store.UpsertGameArtwork(domain.GameArtwork{
				GameID:     game.ID,
				Source:     "libretro",
				Kind:       "cover",
				URL:        sourceURL,
				CachePath:  cachePath,
				Selected:   true,
				Confidence: 1,
			})
			file, err := os.Open(cachePath)
			if err != nil {
				return PageStream{}, err
			}
			return PageStream{Body: file, ContentType: "image/png"}, nil
		}
	}
	return PageStream{}, fmt.Errorf("game cover not found")
}

func (s *Service) openSelectedGameCover(id int64) (PageStream, bool) {
	details, err := s.store.GameDetails(id)
	if err != nil {
		return PageStream{}, false
	}
	for _, artwork := range details.Artwork {
		if !artwork.Selected || artwork.Kind != "cover" || strings.TrimSpace(artwork.CachePath) == "" {
			continue
		}
		file, contentType, err := openImageFile(artwork.CachePath)
		if err == nil {
			return PageStream{Body: file, ContentType: contentType}, true
		}
	}
	return PageStream{}, false
}

func localGameCoverCandidates(gamePath string) []string {
	if strings.TrimSpace(gamePath) == "" {
		return nil
	}
	dir := filepath.Dir(gamePath)
	base := strings.TrimSuffix(filepath.Base(gamePath), filepath.Ext(gamePath))
	names := []string{
		"boxFront.jpg",
		"boxFront.jpeg",
		"boxFront.png",
		"boxFront.webp",
		"boxfront.jpg",
		"boxfront.jpeg",
		"boxfront.png",
		"boxfront.webp",
		"BoxFront.jpg",
		"BoxFront.jpeg",
		"BoxFront.png",
		"BoxFront.webp",
	}
	mediaBases := gameCoverMediaBaseCandidates(base)
	mediaDirs := []string{dir}
	if parent := filepath.Dir(dir); parent != dir {
		mediaDirs = append(mediaDirs, parent)
	}
	candidates := make([]string, 0, len(names)*len(mediaBases)*len(mediaDirs)+32)
	seen := map[string]bool{}
	imageExtensions := []string{".jpg", ".jpeg", ".png", ".webp"}
	for _, coverDir := range []string{dir, filepath.Join(dir, "boxart"), filepath.Join(dir, "covers"), filepath.Join(dir, "boxarts"), filepath.Join(dir, "images")} {
		for _, extension := range imageExtensions {
			path := filepath.Join(coverDir, base+extension)
			if !seen[path] {
				seen[path] = true
				candidates = append(candidates, path)
			}
		}
	}
	for _, path := range normalizedNamedGameCoverCandidates(filepath.Join(dir, "boxart"), base) {
		if !seen[path] {
			seen[path] = true
			candidates = append(candidates, path)
		}
	}
	for _, mediaDir := range mediaDirs {
		for _, mediaBase := range mediaBases {
			for _, name := range names {
				path := filepath.Join(mediaDir, "media", mediaBase, name)
				if !seen[path] {
					seen[path] = true
					candidates = append(candidates, path)
				}
			}
		}
	}
	for _, path := range centralPCFXCoverCandidates(gamePath) {
		if !seen[path] {
			seen[path] = true
			candidates = append(candidates, path)
		}
	}
	return candidates
}

func normalizedNamedGameCoverCandidates(coverDir string, gameBase string) []string {
	entries, err := os.ReadDir(coverDir)
	if err != nil {
		return nil
	}
	targetKeys := map[string]bool{}
	for _, name := range []string{gameBase, stripBracketedTags(gameBase)} {
		if key := localArtworkMatchKey(name); key != "" {
			targetKeys[key] = true
		}
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		ext := strings.ToLower(filepath.Ext(entry.Name()))
		switch ext {
		case ".jpg", ".jpeg", ".png", ".webp":
		default:
			continue
		}
		if targetKeys[localArtworkMatchKey(entry.Name())] {
			return []string{filepath.Join(coverDir, entry.Name())}
		}
	}
	return nil
}

func localArtworkMatchKey(name string) string {
	name = strings.TrimSuffix(name, filepath.Ext(name))
	var out strings.Builder
	for _, r := range strings.ToLower(name) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			out.WriteRune(r)
		}
	}
	return out.String()
}

var pcfxCoverDiscSuffixPattern = regexp.MustCompile(`(?i)\s+CD\s*[0-9]+$`)

func centralPCFXCoverCandidates(gamePath string) []string {
	dir := filepath.Dir(gamePath)
	gameDirName := pcfxCoverDiscSuffixPattern.ReplaceAllString(filepath.Base(dir), "")
	gameDirName = regexp.MustCompile(`\([^)]*\)\s*$`).ReplaceAllString(gameDirName, "")
	gameDirName = strings.TrimSpace(gameDirName)
	if gameDirName == "" {
		return nil
	}
	for current := dir; filepath.Dir(current) != current; current = filepath.Dir(current) {
		coverDir := filepath.Join(current, "PC-FX Covers")
		entries, err := os.ReadDir(coverDir)
		if err != nil {
			continue
		}
		exact := strings.ToLower(gameDirName + " [正面]")
		fallback := ""
		for _, entry := range entries {
			if entry.IsDir() {
				continue
			}
			base := strings.TrimSuffix(entry.Name(), filepath.Ext(entry.Name()))
			lower := strings.ToLower(base)
			if lower == exact {
				return []string{filepath.Join(coverDir, entry.Name())}
			}
			if fallback == "" && strings.HasPrefix(lower, strings.ToLower(gameDirName)+" ") && strings.Contains(lower, "正面") && !strings.Contains(lower, "备选") {
				fallback = filepath.Join(coverDir, entry.Name())
			}
		}
		if fallback != "" {
			return []string{fallback}
		}
	}
	return nil
}

func gameCoverMediaBaseCandidates(base string) []string {
	candidates := []string{base}
	if len(base) > 1 {
		switch base[len(base)-1] {
		case 'A', 'B', 'C', 'D':
			candidates = append(candidates, base[:len(base)-1])
		}
	}
	return candidates
}

func localImageContentType(path string) string {
	if value := mime.TypeByExtension(strings.ToLower(filepath.Ext(path))); strings.HasPrefix(value, "image/") {
		return value
	}
	return "image/jpeg"
}

func (s *Service) gameCoverCachePath(id int64) (string, error) {
	base := s.configDir
	if base == "" {
		base = filepath.Join(os.TempDir(), "foliospace-reader")
	}
	return filepath.Join(base, "cache", "game-covers", fmt.Sprintf("%d.png", id)), nil
}

func (s *Service) videoThumbnailCachePath(video domain.VideoAsset) (string, error) {
	base := s.configDir
	if base == "" {
		base = filepath.Join(os.TempDir(), "foliospace-reader")
	}
	keySource := fmt.Sprintf("%d|%s|%d|%s", video.ID, video.FilePath, video.Size, video.MTime.Format(time.RFC3339Nano))
	sum := sha256.Sum256([]byte(keySource))
	return filepath.Join(base, "cache", "video-thumbnails", fmt.Sprintf("%d-%s.jpg", video.ID, hex.EncodeToString(sum[:])[:12])), nil
}

func (s *Service) OpenGameFile(id int64) (PageStream, error) {
	game, err := s.store.GameByID(id)
	if err != nil {
		return PageStream{}, err
	}
	if game.FilePath == "" {
		return PageStream{}, fmt.Errorf("game has no indexed file")
	}
	if launchcatalog.IsSwitchCatalogContent(game) {
		stream, _, err := s.openSwitchGameFile(game, 0)
		return stream, err
	}
	if game.Format == "m3u" {
		files, err := s.store.GameFiles(id)
		if err != nil {
			return PageStream{}, err
		}
		data := virtualM3UData(files)
		return PageStream{Body: io.NopCloser(bytes.NewReader(data)), ContentType: "application/octet-stream"}, nil
	}
	if isZippedThreeDSImage(game.Platform, game.FilePath, game.Format) {
		files, err := s.store.GameFiles(id)
		if err != nil {
			return PageStream{}, err
		}
		expectedName := ""
		if len(files) == 1 {
			expectedName = files[0].Name
		}
		body, err := openThreeDSImageFromZIP(game.FilePath, expectedName, game.Size)
		if err != nil {
			return PageStream{}, err
		}
		return PageStream{Body: body, ContentType: "application/octet-stream"}, nil
	}
	if game.Platform == "n64" && strings.EqualFold(filepath.Ext(game.FilePath), ".zip") {
		files, err := s.store.GameFiles(id)
		if err != nil {
			return PageStream{}, err
		}
		expectedName := ""
		if len(files) == 1 {
			expectedName = files[0].Name
		}
		body, err := openN64ROMFromZIP(game.FilePath, expectedName, game.Size)
		if err != nil {
			return PageStream{}, err
		}
		return PageStream{Body: body, ContentType: "application/octet-stream"}, nil
	}
	if game.Platform == "pc98" && strings.EqualFold(filepath.Ext(game.FilePath), ".zip") {
		files, err := s.store.GameFiles(id)
		if err != nil {
			return PageStream{}, err
		}
		expectedName := ""
		if len(files) == 1 {
			expectedName = files[0].Name
		}
		body, err := openPC98MediaFromZIP(game.FilePath, expectedName, game.Size)
		if err != nil {
			return PageStream{}, err
		}
		return PageStream{Body: body, ContentType: "application/octet-stream"}, nil
	}
	if isZippedConsoleROM(game) {
		files, err := s.store.GameFiles(id)
		if err != nil {
			return PageStream{}, err
		}
		expectedName := ""
		if len(files) == 1 {
			expectedName = files[0].Name
		}
		body, err := openConsoleROMFromZIP(game.FilePath, expectedName, game.Format, game.Size)
		if err != nil {
			return PageStream{}, err
		}
		return PageStream{Body: body, ContentType: "application/octet-stream"}, nil
	}
	body, err := os.Open(game.FilePath)
	if err != nil {
		return PageStream{}, err
	}
	return PageStream{Body: body, ContentType: "application/octet-stream"}, nil
}

func (s *Service) GameFiles(id int64) ([]domain.GameFile, error) {
	game, err := s.store.GameByID(id)
	if err != nil {
		return nil, err
	}
	files, err := s.store.GameFiles(id)
	if err != nil {
		return nil, err
	}
	if len(files) > 0 {
		if game.Format == "cue" && files[0].Role == "entry" {
			if data, readErr := os.ReadFile(files[0].FilePath); readErr == nil {
				if normalized, normalizeErr := scanner.NormalizeCUEFileReferences(data); normalizeErr == nil {
					files[0].Size = int64(len(normalized))
				}
			}
		}
		if game.Format == "m3u" && files[0].Role == "entry" {
			files[0].Size = int64(len(virtualM3UData(files)))
		}
		return files, nil
	}
	if launchcatalog.IsSwitchCatalogContent(game) {
		return nil, nil
	}
	info, err := os.Stat(game.FilePath)
	if err != nil {
		return nil, err
	}
	return []domain.GameFile{{
		GameID: id, Name: filepath.Base(game.FilePath), FilePath: game.FilePath,
		Size: info.Size(), MTime: info.ModTime(), Role: "entry", Position: 0,
	}}, nil
}

func (s *Service) openSwitchGameFile(game domain.GameAsset, position int) (PageStream, domain.GameFile, error) {
	file, err := s.store.GameFileByPosition(game.ID, position)
	if err != nil {
		return PageStream{}, domain.GameFile{}, err
	}
	if !launchcatalog.IsSwitchPackageFormat(game.Format) || position != 0 || file.Role != "package" ||
		file.FilePath != game.FilePath || file.Size != game.Size || !file.MTime.Equal(game.MTime) {
		return PageStream{}, domain.GameFile{}, fmt.Errorf("Nintendo Switch file requires a valid catalogue scan")
	}
	before, err := os.Lstat(file.FilePath)
	if err != nil {
		return PageStream{}, domain.GameFile{}, err
	}
	if !before.Mode().IsRegular() || before.Size() != file.Size || !before.ModTime().Equal(file.MTime) {
		return PageStream{}, domain.GameFile{}, fmt.Errorf("Nintendo Switch file changed after its catalogue scan")
	}
	body, err := os.Open(file.FilePath)
	if err != nil {
		return PageStream{}, domain.GameFile{}, err
	}
	info, err := body.Stat()
	if err != nil {
		body.Close()
		return PageStream{}, domain.GameFile{}, err
	}
	if !os.SameFile(before, info) || info.Size() != file.Size || !info.ModTime().Equal(file.MTime) {
		body.Close()
		return PageStream{}, domain.GameFile{}, fmt.Errorf("Nintendo Switch file changed after its catalogue scan")
	}
	return PageStream{Body: body, ContentType: "application/octet-stream"}, file, nil
}

func (s *Service) DOSLaunch(id int64) (domain.DOSLaunch, error) {
	return s.store.DOSLaunch(id)
}

func (s *Service) OpenGameFilePart(id int64, position int) (PageStream, domain.GameFile, error) {
	game, err := s.store.GameByID(id)
	if err != nil {
		return PageStream{}, domain.GameFile{}, err
	}
	if launchcatalog.IsSwitchCatalogContent(game) {
		return s.openSwitchGameFile(game, position)
	}
	file, err := s.store.GameFileByPosition(id, position)
	if errors.Is(err, sql.ErrNoRows) && position == 0 {
		info, statErr := os.Stat(game.FilePath)
		if statErr != nil {
			return PageStream{}, domain.GameFile{}, statErr
		}
		file = domain.GameFile{
			GameID: id, Name: filepath.Base(game.FilePath), FilePath: game.FilePath,
			Size: info.Size(), MTime: info.ModTime(), Role: "entry", Position: 0,
		}
	} else if err != nil {
		return PageStream{}, domain.GameFile{}, err
	}
	if game.Format == "cue" && file.Role == "entry" {
		data, err := os.ReadFile(file.FilePath)
		if err != nil {
			return PageStream{}, domain.GameFile{}, err
		}
		normalized, err := scanner.NormalizeCUEFileReferences(data)
		if err != nil {
			return PageStream{}, domain.GameFile{}, err
		}
		file.Size = int64(len(normalized))
		return PageStream{Body: io.NopCloser(bytes.NewReader(normalized)), ContentType: "application/octet-stream"}, file, nil
	}
	if game.Format == "m3u" && file.Role == "entry" {
		files, err := s.store.GameFiles(id)
		if err != nil {
			return PageStream{}, domain.GameFile{}, err
		}
		data := virtualM3UData(files)
		file.Size = int64(len(data))
		return PageStream{Body: io.NopCloser(bytes.NewReader(data)), ContentType: "application/octet-stream"}, file, nil
	}
	if isZippedThreeDSImage(game.Platform, game.FilePath, game.Format) && file.Role == "entry" {
		body, err := openThreeDSImageFromZIP(game.FilePath, file.Name, file.Size)
		if err != nil {
			return PageStream{}, domain.GameFile{}, err
		}
		return PageStream{Body: body, ContentType: "application/octet-stream"}, file, nil
	}
	if game.Platform == "n64" && strings.EqualFold(filepath.Ext(game.FilePath), ".zip") && file.Role == "entry" {
		body, err := openN64ROMFromZIP(game.FilePath, file.Name, file.Size)
		if err != nil {
			return PageStream{}, domain.GameFile{}, err
		}
		return PageStream{Body: body, ContentType: "application/octet-stream"}, file, nil
	}
	if game.Platform == "pc98" && strings.EqualFold(filepath.Ext(file.FilePath), ".zip") {
		body, err := openPC98MediaFromZIP(file.FilePath, file.Name, file.Size)
		if err != nil {
			return PageStream{}, domain.GameFile{}, err
		}
		return PageStream{Body: body, ContentType: "application/octet-stream"}, file, nil
	}
	if isZippedConsoleROM(game) && file.Role == "entry" {
		body, err := openConsoleROMFromZIP(game.FilePath, file.Name, game.Format, file.Size)
		if err != nil {
			return PageStream{}, domain.GameFile{}, err
		}
		return PageStream{Body: body, ContentType: "application/octet-stream"}, file, nil
	}
	body, err := os.Open(file.FilePath)
	if err != nil {
		return PageStream{}, domain.GameFile{}, err
	}
	return PageStream{Body: body, ContentType: "application/octet-stream"}, file, nil
}

func openN64ROMFromZIP(path string, expectedName string, expectedSize int64) (io.ReadCloser, error) {
	reader, err := zip.OpenReader(path)
	if err != nil {
		return nil, err
	}
	var match *zip.File
	for _, file := range reader.File {
		if file.FileInfo().IsDir() || !isN64ROMExtension(filepath.Ext(file.Name)) {
			continue
		}
		if expectedName != "" && !strings.EqualFold(filepath.Base(file.Name), filepath.Base(expectedName)) {
			continue
		}
		if match != nil {
			_ = reader.Close()
			return nil, fmt.Errorf("N64 zip contains multiple matching ROM entries")
		}
		match = file
	}
	if match == nil {
		_ = reader.Close()
		return nil, fmt.Errorf("N64 ROM entry %q not found", expectedName)
	}
	if expectedSize <= 0 || int64(match.UncompressedSize64) != expectedSize {
		_ = reader.Close()
		return nil, fmt.Errorf("N64 ROM entry size is %d, expected %d", match.UncompressedSize64, expectedSize)
	}
	body, err := match.Open()
	if err != nil {
		_ = reader.Close()
		return nil, err
	}
	var header [4]byte
	if _, err := io.ReadFull(body, header[:]); err != nil {
		_ = body.Close()
		_ = reader.Close()
		return nil, fmt.Errorf("read N64 ROM header: %w", err)
	}
	if !matchesN64DownloadHeader(filepath.Ext(match.Name), header) {
		_ = body.Close()
		_ = reader.Close()
		return nil, fmt.Errorf("N64 ROM entry extension does not match its header")
	}
	stream := io.NopCloser(io.MultiReader(bytes.NewReader(header[:]), body))
	return cleanupReadCloser{ReadCloser: stream, cleanup: func() {
		_ = body.Close()
		_ = reader.Close()
	}}, nil
}

func isZippedConsoleROM(game domain.GameAsset) bool {
	if !strings.EqualFold(filepath.Ext(game.FilePath), ".zip") {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(game.Platform)) {
	case "virtualboy", "snes", "nes", "gb", "gbc", "gba", "nds", "md":
		return isConsoleROMFormat(game.Format)
	default:
		return false
	}
}

func isConsoleROMFormat(format string) bool {
	switch strings.ToLower(strings.TrimPrefix(strings.TrimSpace(format), ".")) {
	case "vb", "vboy", "sfc", "smc", "nes", "gb", "gbc", "gba", "nds", "md", "gen", "bin":
		return true
	default:
		return false
	}
}

func openConsoleROMFromZIP(path string, expectedName string, format string, expectedSize int64) (io.ReadCloser, error) {
	reader, err := zip.OpenReader(path)
	if err != nil {
		return nil, err
	}
	wantedExt := "." + strings.ToLower(strings.TrimPrefix(strings.TrimSpace(format), "."))
	var match *zip.File
	for _, file := range reader.File {
		if file.FileInfo().IsDir() || isIgnoredGameArchiveEntry(file.Name) || !strings.EqualFold(filepath.Ext(file.Name), wantedExt) {
			continue
		}
		if expectedName != "" && !strings.EqualFold(filepath.Base(file.Name), filepath.Base(expectedName)) {
			continue
		}
		if match != nil {
			_ = reader.Close()
			return nil, fmt.Errorf("console ROM zip contains multiple matching entries")
		}
		match = file
	}
	if match == nil {
		_ = reader.Close()
		return nil, fmt.Errorf("console ROM entry %q not found", expectedName)
	}
	if expectedSize <= 0 || int64(match.UncompressedSize64) != expectedSize {
		_ = reader.Close()
		return nil, fmt.Errorf("console ROM entry size is %d, expected %d", match.UncompressedSize64, expectedSize)
	}
	body, err := match.Open()
	if err != nil {
		_ = reader.Close()
		return nil, err
	}
	return cleanupReadCloser{ReadCloser: body, cleanup: func() {
		_ = body.Close()
		_ = reader.Close()
	}}, nil
}

func isIgnoredGameArchiveEntry(name string) bool {
	normalized := strings.Trim(strings.ReplaceAll(name, `\`, "/"), "/")
	for _, part := range strings.Split(normalized, "/") {
		if part == "__MACOSX" || part == ".DS_Store" || strings.HasPrefix(part, "._") {
			return true
		}
	}
	return false
}

func isN64ROMExtension(ext string) bool {
	switch strings.ToLower(strings.TrimSpace(ext)) {
	case ".z64", ".v64", ".n64":
		return true
	default:
		return false
	}
}

func matchesN64DownloadHeader(ext string, header [4]byte) bool {
	expected := map[string][4]byte{
		".z64": {0x80, 0x37, 0x12, 0x40},
		".v64": {0x37, 0x80, 0x40, 0x12},
		".n64": {0x40, 0x12, 0x37, 0x80},
	}
	want, ok := expected[strings.ToLower(strings.TrimSpace(ext))]
	return ok && header == want
}

func openPC98MediaFromZIP(path string, expectedName string, expectedSize int64) (io.ReadCloser, error) {
	reader, err := zip.OpenReader(path)
	if err != nil {
		return nil, err
	}
	var match *zip.File
	for _, file := range reader.File {
		decodedName := scanner.DecodePC98ZIPEntryName(file.Name, file.NonUTF8)
		if file.FileInfo().IsDir() || !isPC98MediaExtension(filepath.Ext(decodedName)) {
			continue
		}
		if expectedName != "" && !strings.EqualFold(filepath.Base(decodedName), filepath.Base(expectedName)) {
			continue
		}
		if match != nil {
			_ = reader.Close()
			return nil, fmt.Errorf("PC-98 zip contains multiple matching media entries")
		}
		match = file
	}
	if match == nil {
		_ = reader.Close()
		return nil, fmt.Errorf("PC-98 media entry %q not found", expectedName)
	}
	if expectedSize <= 0 || int64(match.UncompressedSize64) != expectedSize {
		_ = reader.Close()
		return nil, fmt.Errorf("PC-98 media entry size is %d, expected %d", match.UncompressedSize64, expectedSize)
	}
	body, err := match.Open()
	if err != nil {
		_ = reader.Close()
		return nil, err
	}
	return cleanupReadCloser{ReadCloser: body, cleanup: func() {
		_ = body.Close()
		_ = reader.Close()
	}}, nil
}

func isPC98MediaExtension(ext string) bool {
	switch strings.ToLower(strings.TrimSpace(ext)) {
	case ".d88", ".88d", ".d98", ".98d", ".fdi", ".xdf", ".hdm", ".dup", ".2hd", ".tfd", ".nfd", ".hd4", ".hd5", ".hd9", ".fdd", ".h01", ".hdb", ".ddb", ".dd6", ".dcp", ".dcu", ".flp", ".img", ".ima", ".bin", ".fim", ".thd", ".nhd", ".hdi", ".vhd", ".slh", ".hdn", ".cmd":
		return true
	default:
		return false
	}
}

func virtualM3UData(files []domain.GameFile) []byte {
	lines := make([]string, 0)
	for _, file := range files {
		if file.Role != "dependency" {
			continue
		}
		switch strings.ToLower(filepath.Ext(file.Name)) {
		case ".cue", ".ccd", ".toc", ".chd":
			lines = append(lines, file.Name)
		}
	}
	return []byte(strings.Join(lines, "\n") + "\n")
}

func (s *Service) SaveGameSaveSyncArchive(gameID int64, profileID int64, data []byte) error {
	if len(data) == 0 {
		return fmt.Errorf("save sync archive is empty")
	}
	if len(data) > maxSaveSyncArchiveBytes {
		return fmt.Errorf("save sync archive is too large")
	}
	profileID, err := s.store.ResolveProfileID(profileID)
	if err != nil {
		return err
	}
	if _, err := s.store.GameByIDForProfile(gameID, profileID); err != nil {
		return err
	}
	path := s.gameSaveSyncArchivePath(profileID, gameID)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmpPath := path + ".tmp"
	if err := os.WriteFile(tmpPath, data, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}

func (s *Service) OpenGameSaveSyncArchive(gameID int64, profileID int64) (PageStream, error) {
	profileID, err := s.store.ResolveProfileID(profileID)
	if err != nil {
		return PageStream{}, err
	}
	if _, err := s.store.GameByIDForProfile(gameID, profileID); err != nil {
		return PageStream{}, err
	}
	file, err := os.Open(s.gameSaveSyncArchivePath(profileID, gameID))
	if errors.Is(err, os.ErrNotExist) {
		return PageStream{}, sql.ErrNoRows
	}
	if err != nil {
		return PageStream{}, err
	}
	return PageStream{Body: file, ContentType: SaveSyncArchiveContentType}, nil
}

func (s *Service) gameSaveSyncArchivePath(profileID int64, gameID int64) string {
	base := s.configDir
	if base == "" {
		base = filepath.Join(os.TempDir(), "foliospace-reader")
	}
	return filepath.Join(
		base,
		"client-save-sync",
		"profiles",
		strconv.FormatInt(profileID, 10),
		"games",
		fmt.Sprintf("%d.gameemusaves", gameID),
	)
}

func (s *Service) VideoFilePath(id int64) (string, error) {
	video, err := s.store.VideoByID(id)
	if err != nil {
		return "", err
	}
	if video.FilePath == "" {
		return "", fmt.Errorf("video has no indexed file")
	}
	return video.FilePath, nil
}

func (s *Service) EnsureVideoHLS(id int64) (string, error) {
	video, err := s.store.VideoByID(id)
	if err != nil {
		return "", err
	}
	if video.FilePath == "" {
		return "", fmt.Errorf("video has no indexed file")
	}
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		return "", fmt.Errorf("ffmpeg is not installed")
	}
	dir, err := s.videoTranscodeCacheDir(video)
	if err != nil {
		return "", err
	}
	playlist := filepath.Join(dir, "index.m3u8")
	if fileExists(playlist) {
		return playlist, nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	alreadyRunning := currentVideoTranscode(id, dir)
	if !claimVideoTranscode(id, dir) {
		return "", errVideoTranscodeBusy
	}
	startedPath := filepath.Join(dir, ".started")
	if !alreadyRunning {
		if err := os.WriteFile(startedPath, []byte(time.Now().Format(time.RFC3339)), 0o644); err != nil {
			releaseVideoTranscode(id, dir)
			return "", err
		}
		if err := startVideoHLSTranscode(id, video.FilePath, dir); err != nil {
			releaseVideoTranscode(id, dir)
			return "", err
		}
	}
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if fileExists(playlist) {
			return playlist, nil
		}
		time.Sleep(250 * time.Millisecond)
	}
	return "", fmt.Errorf("video transcode is starting")
}

func (s *Service) VideoTranscodeStatus(id int64) (VideoTranscodeStatus, error) {
	video, err := s.store.VideoByID(id)
	if err != nil {
		return VideoTranscodeStatus{}, err
	}
	dir, err := s.videoTranscodeCacheDir(video)
	if err != nil {
		return VideoTranscodeStatus{}, err
	}
	status := VideoTranscodeStatus{VideoID: id}
	playlist := filepath.Join(dir, "index.m3u8")
	status.SegmentCount = countHLSSegments(dir)
	switch {
	case fileExists(playlist):
		status.Status = "ready"
		status.Message = "HLS cache is ready"
	case currentVideoTranscode(id, dir):
		status.Status = "running"
		status.Message = "Transcoding to browser-compatible HLS"
	case otherVideoTranscodeActive():
		status.Status = "queued"
		status.Message = "Waiting for the current video transcode to finish"
	case transcodeLogLooksFailed(filepath.Join(dir, "ffmpeg.log")):
		status.Status = "failed"
		status.Message = "Transcode failed; see ffmpeg.log"
	case fileExists(filepath.Join(dir, ".started")):
		status.Status = "starting"
		status.Message = "Transcode is starting"
	default:
		status.Status = "idle"
		status.Message = "Transcode has not started"
	}
	return status, nil
}

func (s *Service) VideoTranscodeQueueStatus() (VideoTranscodeQueueStatus, error) {
	videoID, dir := activeVideoTranscode()
	if videoID == 0 || dir == "" {
		return VideoTranscodeQueueStatus{Status: "idle", Message: "No active video transcode"}, nil
	}
	status := VideoTranscodeQueueStatus{
		Status:        "running",
		ActiveVideoID: videoID,
		SegmentCount:  countHLSSegments(dir),
		Message:       "Transcoding to browser-compatible HLS",
	}
	video, err := s.store.VideoByID(videoID)
	if err == nil {
		status.ActiveTitle = video.Title
	}
	return status, nil
}

func (s *Service) VideoHLSFilePath(id int64, name string) (string, error) {
	video, err := s.store.VideoByID(id)
	if err != nil {
		return "", err
	}
	dir, err := s.videoTranscodeCacheDir(video)
	if err != nil {
		return "", err
	}
	cleanName := filepath.Base(strings.TrimSpace(name))
	if cleanName != name || cleanName == "." || cleanName == string(filepath.Separator) {
		return "", fmt.Errorf("invalid hls segment path")
	}
	switch filepath.Ext(cleanName) {
	case ".m3u8", ".ts":
	default:
		return "", fmt.Errorf("invalid hls segment extension")
	}
	path := filepath.Join(dir, cleanName)
	if !strings.HasPrefix(path, dir+string(filepath.Separator)) {
		return "", fmt.Errorf("invalid hls segment path")
	}
	return path, nil
}

func (s *Service) videoTranscodeCacheDir(video domain.VideoAsset) (string, error) {
	base := s.configDir
	if base == "" {
		base = os.TempDir()
	}
	keySource := fmt.Sprintf("%d|%s|%d|%s", video.ID, video.FilePath, video.Size, video.MTime.Format(time.RFC3339Nano))
	sum := sha256.Sum256([]byte(keySource))
	return filepath.Join(base, "cache", "video-transcodes", fmt.Sprintf("%d-%s", video.ID, hex.EncodeToString(sum[:])[:12])), nil
}

func startVideoHLSTranscode(videoID int64, inputPath string, outputDir string) error {
	logPath := filepath.Join(outputDir, "ffmpeg.log")
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return err
	}
	args := []string{
		"-hide_banner", "-nostdin", "-y",
		"-i", inputPath,
		"-map", "0:v:0", "-map", "0:a:0?",
		"-vf", "scale=w=min(1920\\,iw):h=-2",
		"-c:v", "libx264", "-preset", "veryfast", "-crf", "23",
		"-c:a", "aac", "-ac", "2",
		"-f", "hls",
		"-hls_time", "6",
		"-hls_list_size", "0",
		"-hls_segment_filename", filepath.Join(outputDir, "segment_%05d.ts"),
		filepath.Join(outputDir, "index.m3u8"),
	}
	cmd := exec.CommandContext(context.Background(), "ffmpeg", args...)
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	if err := cmd.Start(); err != nil {
		_ = logFile.Close()
		return err
	}
	go func() {
		_ = cmd.Wait()
		_ = logFile.Close()
		releaseVideoTranscode(videoID, outputDir)
	}()
	return nil
}

func claimVideoTranscode(videoID int64, dir string) bool {
	videoTranscodeState.Lock()
	defer videoTranscodeState.Unlock()
	if videoTranscodeState.dir != "" && videoTranscodeState.dir != dir {
		return false
	}
	videoTranscodeState.videoID = videoID
	videoTranscodeState.dir = dir
	return true
}

func releaseVideoTranscode(videoID int64, dir string) {
	videoTranscodeState.Lock()
	defer videoTranscodeState.Unlock()
	if videoTranscodeState.videoID == videoID && videoTranscodeState.dir == dir {
		videoTranscodeState.videoID = 0
		videoTranscodeState.dir = ""
	}
}

func currentVideoTranscode(videoID int64, dir string) bool {
	videoTranscodeState.Lock()
	defer videoTranscodeState.Unlock()
	return videoTranscodeState.videoID == videoID && videoTranscodeState.dir == dir
}

func otherVideoTranscodeActive() bool {
	videoTranscodeState.Lock()
	defer videoTranscodeState.Unlock()
	return videoTranscodeState.dir != ""
}

func activeVideoTranscode() (int64, string) {
	videoTranscodeState.Lock()
	defer videoTranscodeState.Unlock()
	return videoTranscodeState.videoID, videoTranscodeState.dir
}

func countHLSSegments(dir string) int {
	matches, err := filepath.Glob(filepath.Join(dir, "segment_*.ts"))
	if err != nil {
		return 0
	}
	return len(matches)
}

func transcodeLogLooksFailed(path string) bool {
	data, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	text := strings.ToLower(string(data))
	return strings.Contains(text, "conversion failed") || strings.Contains(text, "error while") || strings.Contains(text, "invalid data")
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func recentMarker(path string, ttl time.Duration) bool {
	info, err := os.Stat(path)
	if err != nil {
		return false
	}
	return time.Since(info.ModTime()) < ttl
}

func (s *Service) FavoriteBooks(limit int) ([]domain.Book, error) {
	books, err := s.store.ListFavoriteBooks(shelfFetchLimit(limit))
	if err != nil {
		return nil, err
	}
	return s.store.ApplyBookCollectionPresentation(filterCurrentBookFiles(books, limit))
}

func (s *Service) FavoriteBooksForProfile(profileID int64, limit int) ([]domain.Book, error) {
	books, err := s.store.ListFavoriteBooksForProfile(profileID, shelfFetchLimit(limit))
	if err != nil {
		return nil, err
	}
	return s.store.ApplyBookCollectionPresentation(filterCurrentBookFiles(books, limit))
}

func (s *Service) BooksByPrivateStatus(status string, limit int) ([]domain.Book, error) {
	books, err := s.store.ListBooksByPrivateStatus(status, shelfFetchLimit(limit))
	if err != nil {
		return nil, err
	}
	return s.store.ApplyBookCollectionPresentation(filterCurrentBookFiles(books, limit))
}

func (s *Service) BooksByPrivateStatusForProfile(profileID int64, status string, limit int) ([]domain.Book, error) {
	books, err := s.store.ListBooksByPrivateStatusForProfile(profileID, status, shelfFetchLimit(limit))
	if err != nil {
		return nil, err
	}
	return s.store.ApplyBookCollectionPresentation(filterCurrentBookFiles(books, limit))
}

func shelfFetchLimit(limit int) int {
	normalized := shelfLimit(limit)
	fetch := normalized * 4
	if fetch < 24 {
		return 24
	}
	if fetch > 100 {
		return 100
	}
	return fetch
}

func shelfLimit(limit int) int {
	if limit <= 0 {
		return 12
	}
	if limit > 100 {
		return 100
	}
	return limit
}

func filterCurrentBookFiles(books []domain.Book, limit int) []domain.Book {
	maxItems := shelfLimit(limit)
	out := make([]domain.Book, 0, min(maxItems, len(books)))
	for _, book := range books {
		if !bookFileMatchesIndex(book) {
			continue
		}
		out = append(out, book)
		if len(out) >= maxItems {
			break
		}
	}
	return out
}

func bookFileMatchesIndex(book domain.Book) bool {
	if strings.TrimSpace(book.FilePath) == "" || book.FileSize <= 0 || book.FileMTime.IsZero() {
		return false
	}
	info, err := os.Stat(book.FilePath)
	if err != nil || info.IsDir() {
		return false
	}
	if info.Size() != book.FileSize {
		return false
	}
	return absDuration(info.ModTime().Sub(book.FileMTime)) <= time.Second
}

func absDuration(value time.Duration) time.Duration {
	if value < 0 {
		return -value
	}
	return value
}

func libretroBoxartCandidates(game domain.GameAsset) []string {
	playlist, ok := libretroPlaylistForGame(game)
	if !ok {
		return nil
	}
	title := strings.TrimSpace(game.Title)
	if title == "" {
		return nil
	}
	folders := []string{"Named_Boxarts"}
	if strings.EqualFold(strings.TrimSpace(game.Platform), "pc98") || strings.EqualFold(strings.TrimSpace(game.Platform), "pc-98") {
		folders = append(folders, "Named_Titles", "Named_Snaps")
	}
	for _, folder := range folders {
		listing, err := cachedLibretroListing(playlist, folder)
		if err != nil || len(listing) == 0 {
			continue
		}
		if out := libretroArtworkCandidatesFromListing(game, folder, listing); len(out) > 0 {
			return out
		}
	}
	return libretroFallbackBoxartCandidates(game, playlist)
}

func libretroBoxartCandidatesFromListing(game domain.GameAsset, listing []string) []string {
	return libretroArtworkCandidatesFromListing(game, "Named_Boxarts", listing)
}

func libretroArtworkCandidatesFromListing(game domain.GameAsset, artFolder string, listing []string) []string {
	playlist, ok := libretroPlaylistForGame(game)
	if !ok || strings.TrimSpace(game.Title) == "" {
		return nil
	}
	match := findLibretroArtworkMatch(libretroArtworkSearchNames(game), listing)
	if match == "" {
		return nil
	}
	return []string{libretroArtworkURL(playlist, artFolder, match)}
}

func libretroFallbackBoxartCandidates(game domain.GameAsset, playlist string) []string {
	title := strings.TrimSpace(game.Title)
	if title == "" {
		return nil
	}
	names := []string{title}
	if game.Region != "" {
		names = append(names, fmt.Sprintf("%s (%s)", title, strings.TrimSpace(game.Region)))
	}
	if game.Region == "" {
		names = append(names, title+" (USA)", title+" (World)", title+" (Japan)")
	}
	out := make([]string, 0, len(names))
	seen := make(map[string]bool)
	for _, name := range names {
		name = sanitizeLibretroName(name)
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		out = append(out, libretroArtworkURL(playlist, "Named_Boxarts", name+".png"))
	}
	return out
}

func libretroPlaylist(platform string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(platform)) {
	case "nes":
		return "Nintendo - Nintendo Entertainment System", true
	case "snes":
		return "Nintendo - Super Nintendo Entertainment System", true
	case "virtualboy", "virtual-boy", "virtual boy":
		return "Nintendo - Virtual Boy", true
	case "n64", "nintendo64", "nintendo 64":
		return "Nintendo - Nintendo 64", true
	case "gb":
		return "Nintendo - Game Boy", true
	case "gbc":
		return "Nintendo - Game Boy Color", true
	case "gba":
		return "Nintendo - Game Boy Advance", true
	case "nds", "ds":
		return "Nintendo - Nintendo DS", true
	case "3ds", "nintendo-3ds", "nintendo 3ds", "nintendo3ds", "ctr":
		return "Nintendo - Nintendo 3DS", true
	case "3do", "panasonic 3do", "the 3do company - 3do", "3do interactive multiplayer":
		return "The 3DO Company - 3DO", true
	case "md", "genesis", "mega-drive", "megadrive":
		return "Sega - Mega Drive - Genesis", true
	case "ps1", "psx", "playstation":
		return "Sony - PlayStation", true
	case "psp":
		return "Sony - PlayStation Portable", true
	case "pc98", "pc-98", "nec-pc98", "nec pc-98":
		return "NEC - PC-98", true
	default:
		return "", false
	}
}

func libretroPlaylistForGame(game domain.GameAsset) (string, bool) {
	platform := strings.ToLower(strings.TrimSpace(game.Platform))
	romSet := strings.ToLower(strings.TrimSpace(game.ROMSetName))
	relPath := strings.ToLower(filepath.ToSlash(strings.TrimSpace(game.RelPath)))
	filePath := strings.ToLower(filepath.ToSlash(strings.TrimSpace(game.FilePath)))
	if strings.Contains(romSet, "fbneo") && (platform == "arcade" || strings.HasPrefix(relPath, "fbneo/arcade/") || strings.Contains(filePath, "/fbneo/arcade/")) {
		return "FBNeo - Arcade Games", true
	}
	return libretroPlaylist(game.Platform)
}

func libretroArtworkSearchNames(game domain.GameAsset) []string {
	title := strings.TrimSpace(game.Title)
	if title == "" {
		return nil
	}
	names := []string{}
	if strings.EqualFold(strings.TrimSpace(game.Platform), "pc98") || strings.EqualFold(strings.TrimSpace(game.Platform), "pc-98") {
		names = append(names, libretroPC98SearchNames(game)...)
	}
	names = append(names, libretroArchiveSearchNames(game)...)
	if game.Region != "" {
		names = append(names, fmt.Sprintf("%s (%s)", title, strings.TrimSpace(game.Region)))
	}
	names = append(names, title)
	if game.Region == "" {
		names = append(names, title+" (USA)", title+" (World)", title+" (Japan)")
	}
	out := make([]string, 0, len(names))
	seen := map[string]bool{}
	for _, name := range names {
		name = sanitizeLibretroName(name)
		key := strings.ToLower(name)
		if name != "" && !seen[key] {
			seen[key] = true
			out = append(out, name)
		}
	}
	return out
}

func libretroPC98SearchNames(game domain.GameAsset) []string {
	path := strings.TrimSpace(game.FilePath)
	if path == "" {
		return nil
	}

	base := strings.TrimSpace(strings.TrimSuffix(filepath.Base(path), filepath.Ext(path)))
	if !strings.EqualFold(filepath.Ext(path), ".zip") {
		parent := strings.TrimSpace(filepath.Base(filepath.Dir(path)))
		switch strings.ToLower(parent) {
		case "", ".", "pc98", "pc-98", "game.pc98", "原始数据":
		default:
			base = parent
		}
	}
	if base == "" {
		return nil
	}

	names := []string{base}
	translationSuffix := regexp.MustCompile(`(?i)(?:[_ -](?:cn|chs|cht)|\s+(?:ai)?(?:汉化版|中文版|中文))$`)
	if clean := strings.TrimSpace(translationSuffix.ReplaceAllString(base, "")); clean != "" && !strings.EqualFold(clean, base) {
		names = append(names, clean)
	}
	return names
}

func libretroArchiveSearchNames(game domain.GameAsset) []string {
	if strings.ToLower(strings.TrimSpace(game.Format)) != "zip" || strings.TrimSpace(game.FilePath) == "" {
		return nil
	}
	reader, err := zip.OpenReader(game.FilePath)
	if err != nil {
		return nil
	}
	defer reader.Close()

	out := []string{}
	for _, file := range reader.File {
		name := strings.TrimSpace(file.Name)
		if name == "" || file.FileInfo().IsDir() {
			continue
		}
		ext := strings.ToLower(filepath.Ext(name))
		switch ext {
		case ".sfc", ".smc", ".fig", ".swc", ".nes", ".gb", ".gbc", ".gba", ".nds", ".md", ".gen", ".bin", ".z64", ".v64", ".n64", ".vb", ".vboy":
			base := strings.TrimSpace(strings.TrimSuffix(filepath.Base(name), filepath.Ext(name)))
			out = append(out, libretroExpandedRegionNames(base)...)
		}
		if len(out) > 0 {
			break
		}
	}
	return out
}

func libretroExpandedRegionNames(name string) []string {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil
	}
	candidates := []string{name}
	regionNames := map[string]string{
		"J":  "Japan",
		"U":  "USA",
		"E":  "Europe",
		"W":  "World",
		"A":  "Asia",
		"K":  "Korea",
		"F":  "France",
		"G":  "Germany",
		"S":  "Spain",
		"I":  "Italy",
		"JU": "Japan, USA",
		"UE": "USA, Europe",
	}
	for code, region := range regionNames {
		short := "(" + code + ")"
		if strings.Contains(name, short) {
			candidates = append(candidates, strings.ReplaceAll(name, short, "("+region+")"))
		}
	}
	clean := regexp.MustCompile(`\s*\[[^]]*]`).ReplaceAllString(name, "")
	if clean != name {
		candidates = append(candidates, clean)
		for code, region := range regionNames {
			short := "(" + code + ")"
			if strings.Contains(clean, short) {
				candidates = append(candidates, strings.ReplaceAll(clean, short, "("+region+")"))
			}
		}
	}

	if base, regions := libretroGoodSetNameParts(clean); base != "" {
		for _, region := range regions {
			candidates = append(candidates, fmt.Sprintf("%s (%s)", base, region))
		}
		candidates = append(candidates, base)
	}
	return candidates
}

func libretroGoodSetNameParts(name string) (string, []string) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", nil
	}
	first := strings.Index(name, "(")
	if first <= 0 {
		return "", nil
	}
	base := strings.TrimSpace(name[:first])
	tags := regexp.MustCompile(`\(([^)]*)\)`).FindAllStringSubmatch(name[first:], -1)
	if base == "" || len(tags) == 0 {
		return "", nil
	}
	regionNames := map[string]string{
		"J":       "Japan",
		"U":       "USA",
		"E":       "Europe",
		"W":       "World",
		"A":       "Asia",
		"K":       "Korea",
		"F":       "France",
		"G":       "Germany",
		"S":       "Spain",
		"I":       "Italy",
		"JU":      "Japan, USA",
		"UE":      "USA, Europe",
		"Japan":   "Japan",
		"USA":     "USA",
		"Europe":  "Europe",
		"World":   "World",
		"Asia":    "Asia",
		"Korea":   "Korea",
		"France":  "France",
		"Germany": "Germany",
		"Spain":   "Spain",
		"Italy":   "Italy",
	}
	regions := []string{}
	seen := map[string]bool{}
	for _, tag := range tags {
		parts := strings.Split(tag[1], ",")
		for _, part := range parts {
			part = strings.TrimSpace(part)
			if region := regionNames[part]; region != "" && !seen[region] {
				seen[region] = true
				regions = append(regions, region)
			}
		}
	}
	return base, regions
}

func findLibretroArtworkMatch(targets []string, listing []string) string {
	for _, target := range targets {
		target = strings.TrimSuffix(target, filepath.Ext(target))
		for _, filename := range listing {
			if strings.EqualFold(strings.TrimSuffix(filename, filepath.Ext(filename)), target) {
				return filename
			}
		}
	}
	for _, target := range targets {
		targetTokens := libretroMatchTokens(target)
		if len(targetTokens) < 2 {
			continue
		}
		best := ""
		bestScore := 0.0
		for _, filename := range listing {
			score := libretroTokenScore(targetTokens, libretroMatchTokens(filename))
			if score > bestScore {
				bestScore = score
				best = filename
			}
		}
		if bestScore >= 0.85 {
			return best
		}
	}
	return ""
}

func libretroTokenScore(target map[string]bool, candidate map[string]bool) float64 {
	if len(target) == 0 || len(candidate) == 0 {
		return 0
	}
	matches := 0
	for token := range target {
		if candidate[token] {
			matches++
		}
	}
	coverage := float64(matches) / float64(len(target))
	if coverage < 1 {
		return coverage * 0.8
	}
	extra := len(candidate) - matches
	if extra <= 0 {
		return 1
	}
	return 1 - (float64(extra) * 0.03)
}

func libretroMatchTokens(name string) map[string]bool {
	name = strings.TrimSuffix(name, filepath.Ext(name))
	name = stripBracketedTags(name)
	name = strings.ToLower(name)
	replacer := strings.NewReplacer("&", " ", "_", " ", "-", " ", ",", " ", ".", " ", ":", " ", "'", " ", `"`, " ", "/", " ")
	name = replacer.Replace(name)
	out := map[string]bool{}
	for _, token := range strings.Fields(name) {
		if token != "" {
			out[token] = true
		}
	}
	return out
}

func stripBracketedTags(value string) string {
	var out strings.Builder
	depth := 0
	for _, r := range value {
		switch r {
		case '(', '[':
			depth++
		case ')', ']':
			if depth > 0 {
				depth--
			}
		default:
			if depth == 0 {
				out.WriteRune(r)
			}
		}
	}
	return strings.TrimSpace(out.String())
}

func libretroArtworkURL(playlist string, artFolder string, filename string) string {
	return fmt.Sprintf("https://thumbnails.libretro.com/%s/%s/%s", urlPathEscape(playlist), urlPathEscape(artFolder), urlPathEscape(filename))
}

func sanitizeLibretroName(name string) string {
	replacer := strings.NewReplacer("&", "_", "*", "_", ":", "_", "`", "_", "<", "_", ">", "_", "?", "_", `\`, "_", "|", "_", `"`, "_")
	return strings.TrimSpace(replacer.Replace(name))
}

func urlPathEscape(value string) string {
	return strings.ReplaceAll(url.QueryEscape(value), "+", "%20")
}

var libretroListingHrefPattern = regexp.MustCompile(`(?i)href="([^"]+)"`)

type libretroListingCacheEntry struct {
	filenames []string
	expires   time.Time
}

var libretroListingCache = struct {
	sync.Mutex
	items map[string]libretroListingCacheEntry
}{items: map[string]libretroListingCacheEntry{}}

var libretroListingFetcher = fetchLibretroListing

func cachedLibretroListing(playlist string, artFolder string) ([]string, error) {
	key := playlist + "\x00" + artFolder
	now := time.Now()
	libretroListingCache.Lock()
	if entry, ok := libretroListingCache.items[key]; ok && now.Before(entry.expires) {
		out := append([]string(nil), entry.filenames...)
		libretroListingCache.Unlock()
		return out, nil
	}
	libretroListingCache.Unlock()

	filenames, err := libretroListingFetcher(playlist, artFolder)
	if err != nil {
		return nil, err
	}
	libretroListingCache.Lock()
	libretroListingCache.items[key] = libretroListingCacheEntry{
		filenames: append([]string(nil), filenames...),
		expires:   now.Add(6 * time.Hour),
	}
	libretroListingCache.Unlock()
	return filenames, nil
}

func fetchLibretroListing(playlist string, artFolder string) ([]string, error) {
	sourceURL := fmt.Sprintf("https://thumbnails.libretro.com/%s/%s/", urlPathEscape(playlist), urlPathEscape(artFolder))
	client := http.Client{Timeout: 8 * time.Second}
	response, err := client.Get(sourceURL)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("listing source returned %d", response.StatusCode)
	}
	data, err := io.ReadAll(response.Body)
	if err != nil {
		return nil, err
	}
	return parseLibretroListingFilenames(string(data)), nil
}

func parseLibretroListingFilenames(html string) []string {
	matches := libretroListingHrefPattern.FindAllStringSubmatch(html, -1)
	out := make([]string, 0, len(matches))
	seen := map[string]bool{}
	for _, match := range matches {
		if len(match) < 2 {
			continue
		}
		href := strings.TrimSpace(match[1])
		if href == "" || strings.HasSuffix(href, "/") || strings.HasPrefix(href, "../") {
			continue
		}
		filename, err := url.PathUnescape(href)
		if err != nil {
			filename = href
		}
		ext := strings.ToLower(filepath.Ext(filename))
		switch ext {
		case ".png", ".jpg", ".jpeg", ".webp":
		default:
			continue
		}
		if !seen[filename] {
			seen[filename] = true
			out = append(out, filename)
		}
	}
	return out
}

var gameCoverDownloader = downloadGameCover

func downloadGameCover(sourceURL string, cachePath string) error {
	client := http.Client{Timeout: 8 * time.Second}
	response, err := client.Get(sourceURL)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("cover source returned %d", response.StatusCode)
	}
	if contentType := response.Header.Get("Content-Type"); contentType != "" && !strings.HasPrefix(contentType, "image/") {
		return fmt.Errorf("cover source returned %s", contentType)
	}
	tmpPath := cachePath + ".tmp"
	file, err := os.Create(tmpPath)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(file, io.LimitReader(response.Body, 8<<20))
	closeErr := file.Close()
	if copyErr != nil {
		_ = os.Remove(tmpPath)
		return copyErr
	}
	if closeErr != nil {
		_ = os.Remove(tmpPath)
		return closeErr
	}
	return os.Rename(tmpPath, cachePath)
}

func localVideoThumbnailCandidates(videoPath string) []string {
	dir := filepath.Dir(videoPath)
	ext := filepath.Ext(videoPath)
	base := strings.TrimSuffix(filepath.Base(videoPath), ext)
	names := []string{
		base + ".jpg",
		base + ".jpeg",
		base + ".png",
		base + ".webp",
		base + ".poster.jpg",
		base + ".poster.jpeg",
		base + ".poster.png",
		base + ".cover.jpg",
		base + ".cover.jpeg",
		base + ".cover.png",
		"poster.jpg",
		"poster.jpeg",
		"poster.png",
		"cover.jpg",
		"cover.jpeg",
		"cover.png",
	}
	candidates := make([]string, 0, len(names))
	seen := map[string]bool{}
	for _, name := range names {
		path := filepath.Join(dir, name)
		if !seen[path] {
			seen[path] = true
			candidates = append(candidates, path)
		}
	}
	return candidates
}

func openImageFile(path string) (*os.File, string, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, "", err
	}
	header := make([]byte, 512)
	n, readErr := file.Read(header)
	if readErr != nil && readErr != io.EOF {
		_ = file.Close()
		return nil, "", readErr
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		_ = file.Close()
		return nil, "", err
	}
	contentType := http.DetectContentType(header[:n])
	if !strings.HasPrefix(contentType, "image/") {
		_ = file.Close()
		return nil, "", fmt.Errorf("%s is not an image", path)
	}
	return file, contentType, nil
}

func extractVideoThumbnail(inputPath string, outputPath string, durationSeconds float64) error {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		return fmt.Errorf("ffmpeg is not installed")
	}
	seekSeconds := 60
	if durationSeconds > 0 {
		seekSeconds = int(durationSeconds * 0.1)
		if seekSeconds < 10 {
			seekSeconds = 10
		}
		if seekSeconds > 300 {
			seekSeconds = 300
		}
	}
	tmpPath := outputPath + ".tmp.jpg"
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	args := []string{
		"-hide_banner", "-nostdin", "-y",
		"-ss", strconv.Itoa(seekSeconds),
		"-i", inputPath,
		"-frames:v", "1",
		"-vf", "scale=w=640:h=-2",
		"-q:v", "4",
		tmpPath,
	}
	output, err := exec.CommandContext(ctx, "ffmpeg", args...).CombinedOutput()
	if err != nil {
		_ = os.Remove(tmpPath)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("ffmpeg thumbnail failed: %s", strings.TrimSpace(string(output)))
	}
	return os.Rename(tmpPath, outputPath)
}

func claimVideoThumbnail(ctx context.Context) bool {
	videoThumbnailState.Lock()
	defer videoThumbnailState.Unlock()
	if videoThumbnailState.cond == nil {
		videoThumbnailState.cond = sync.NewCond(&videoThumbnailState.Mutex)
	}
	done := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			videoThumbnailState.Lock()
			videoThumbnailState.cond.Broadcast()
			videoThumbnailState.Unlock()
		case <-done:
		}
	}()
	defer close(done)
	if videoThumbnailState.active {
		for videoThumbnailState.active && ctx.Err() == nil {
			videoThumbnailState.cond.Wait()
		}
		if ctx.Err() != nil {
			return false
		}
	}
	videoThumbnailState.active = true
	return true
}

func releaseVideoThumbnail() {
	videoThumbnailState.Lock()
	defer videoThumbnailState.Unlock()
	videoThumbnailState.active = false
	if videoThumbnailState.cond != nil {
		videoThumbnailState.cond.Broadcast()
	}
}

func (s *Service) Book(id int64) (domain.Book, error) {
	return s.presentBook(s.store.BookByID(id))
}

func (s *Service) BookForProfile(id int64, profileID int64) (domain.Book, error) {
	return s.presentBook(s.store.BookByIDForProfile(id, profileID))
}

func (s *Service) AnalyzeBook(id int64) ([]domain.Page, error) {
	indexed, err := s.store.BookByID(id)
	if err != nil {
		return nil, err
	}
	if archive.IsRARFormat(indexed.Format) {
		return s.analyzeRARComicBook(indexed)
	}
	book, err := s.recordBookFileValidation(indexed, archive.ValidateBookFile(indexed.FilePath, filepath.Ext(indexed.FilePath)))
	if err != nil {
		return nil, err
	}
	if book.FilePath == "" {
		return nil, fmt.Errorf("book has no indexed file")
	}
	if book.FileErrorCode != "" {
		return nil, fmt.Errorf("%s", book.FileErrorMessage)
	}
	var pages []domain.Page
	if book.Format == "epub" {
		pages, err = archive.ListEPUBSpine(book.FilePath)
	} else if book.Format == "pdf" {
		pages = []domain.Page{{Index: 0, Name: filepath.Base(book.FilePath)}}
	} else {
		pages, err = archive.ListPages(book.FilePath)
	}
	if err != nil {
		return nil, err
	}
	if err := s.store.ReplacePages(id, pages); err != nil {
		return nil, err
	}
	return s.store.ListPages(id)
}

func (s *Service) Pages(bookID int64) ([]domain.Page, error) {
	pages, err := s.store.ListPages(bookID)
	if err != nil {
		return nil, err
	}
	if len(pages) > 0 {
		return pages, nil
	}
	return s.AnalyzeBook(bookID)
}

func (s *Service) OpenPage(bookID int64, pageIndex int) (PageStream, error) {
	return s.OpenPageWithOptions(bookID, pageIndex, PageImageOptions{})
}

func (s *Service) OpenPageWithOptions(bookID int64, pageIndex int, options PageImageOptions) (PageStream, error) {
	book, err := s.store.BookByID(bookID)
	if err != nil {
		return PageStream{}, err
	}
	if book.FilePath == "" {
		return PageStream{}, fmt.Errorf("book has no indexed file")
	}
	if book.Format == "pdf" {
		if pageIndex != 0 {
			return PageStream{}, fmt.Errorf("page index %d out of range", pageIndex)
		}
		body, err := os.Open(book.FilePath)
		if err != nil {
			return PageStream{}, err
		}
		return PageStream{Body: body, ContentType: "application/pdf"}, nil
	}
	if book.Format == "epub" {
		pages, err := s.Pages(bookID)
		if err != nil {
			return PageStream{}, err
		}
		if pageIndex < 0 || pageIndex >= len(pages) {
			return PageStream{}, fmt.Errorf("page index %d out of range", pageIndex)
		}
		body, contentType, err := archive.OpenEPUBResource(book.FilePath, pages[pageIndex].Name)
		if err != nil {
			return PageStream{}, err
		}
		return PageStream{Body: body, ContentType: contentType}, nil
	}
	body, contentType, err := s.openComicPage(book, pageIndex, options.RARPageRevision)
	if err != nil {
		return PageStream{}, err
	}
	if options.MaxWidth <= 0 || !strings.HasPrefix(contentType, "image/") {
		return PageStream{Body: body, ContentType: contentType}, nil
	}
	return s.downsamplePageStream(body, contentType, options.MaxWidth)
}

func (s *Service) downsamplePageStream(body io.ReadCloser, contentType string, maxWidth int) (PageStream, error) {
	defer body.Close()
	s.imageTransforms <- struct{}{}
	defer func() { <-s.imageTransforms }()

	data, err := readBoundedImage(body, maxPageTransformSourceBytes)
	if err != nil {
		return PageStream{}, err
	}
	config, err := imagecodec.Inspect(bytes.NewReader(data))
	if err != nil {
		return PageStream{Body: io.NopCloser(bytes.NewReader(data)), ContentType: contentType}, nil
	}
	if config.Format == "jpeg" && validateImageDimensions(config.Width, config.Height, maxDecodedImagePixels) != nil {
		preview, err := renderLargeJPEGPreview(context.Background(), data, config.Config, maxWidth)
		if err != nil {
			return PageStream{}, err
		}
		return PageStream{Body: io.NopCloser(bytes.NewReader(preview)), ContentType: "image/jpeg"}, nil
	}
	srcWidth := config.Width
	srcHeight := config.Height
	if srcWidth <= 0 || srcHeight <= 0 || srcWidth <= maxWidth {
		return PageStream{Body: io.NopCloser(bytes.NewReader(data)), ContentType: contentType}, nil
	}
	if err := validateImageDimensions(srcWidth, srcHeight, maxDecodedImagePixels); err != nil {
		return PageStream{Body: io.NopCloser(bytes.NewReader(data)), ContentType: contentType}, nil
	}
	img, _, err := config.Decode(bytes.NewReader(data))
	if err != nil {
		return PageStream{Body: io.NopCloser(bytes.NewReader(data)), ContentType: contentType}, nil
	}
	bounds := img.Bounds()

	dstWidth := boundedOutputWidth(maxWidth, srcWidth, srcHeight, maxPageTransformOutputPixels)
	dstHeight := max(1, int(float64(srcHeight)*float64(dstWidth)/float64(srcWidth)))
	dst := image.NewRGBA(image.Rect(0, 0, dstWidth, dstHeight))
	for y := 0; y < dstHeight; y++ {
		srcY := bounds.Min.Y + y*srcHeight/dstHeight
		for x := 0; x < dstWidth; x++ {
			srcX := bounds.Min.X + x*srcWidth/dstWidth
			dst.Set(x, y, blendOverWhite(img.At(srcX, srcY)))
		}
	}

	var out bytes.Buffer
	if err := jpeg.Encode(&out, dst, &jpeg.Options{Quality: 86}); err != nil {
		return PageStream{}, err
	}
	return PageStream{Body: io.NopCloser(bytes.NewReader(out.Bytes())), ContentType: "image/jpeg"}, nil
}

func blendOverWhite(c color.Color) color.RGBA {
	r, g, b, a := c.RGBA()
	if a == 0xffff {
		return color.RGBA{R: uint8(r >> 8), G: uint8(g >> 8), B: uint8(b >> 8), A: 0xff}
	}
	alpha := float64(a) / 65535
	return color.RGBA{
		R: uint8(float64(r>>8)*alpha + 255*(1-alpha)),
		G: uint8(float64(g>>8)*alpha + 255*(1-alpha)),
		B: uint8(float64(b>>8)*alpha + 255*(1-alpha)),
		A: 0xff,
	}
}

func (s *Service) OpenCover(bookID int64) (PageStream, error) {
	book, err := s.store.BookByID(bookID)
	if err != nil {
		return PageStream{}, err
	}
	if book.FilePath == "" {
		return PageStream{}, fmt.Errorf("book has no indexed file")
	}
	if cover, err := s.calibreCover(book); err == nil {
		return cover, nil
	}
	if book.Format == "epub" {
		body, contentType, err := archive.OpenEPUBCover(book.FilePath)
		if err != nil {
			return PageStream{}, err
		}
		return PageStream{Body: body, ContentType: contentType}, nil
	}
	if book.Format == "pdf" {
		if cover, err := renderPDFCover(book.FilePath, pdfCoverRenderDPI); err == nil {
			return cover, nil
		}
		return PageStream{
			Body:        io.NopCloser(strings.NewReader(pdfCoverPlaceholder())),
			ContentType: "image/svg+xml; charset=utf-8",
		}, nil
	}
	body, contentType, err := s.openArchiveBookCover(book)
	if err != nil {
		return PageStream{}, err
	}
	if contentType == "image/jpeg" {
		info, err := s.archiveBookCoverInfo(book)
		if err == nil && needsLargeJPEGPreview(info.JPEGWidth, info.JPEGHeight) {
			return s.downsamplePageStream(body, contentType, 1200)
		}
	}
	return PageStream{Body: body, ContentType: contentType}, nil
}

const (
	pdfCoverRenderDPI      = 144
	pdfThumbnailRenderDPI  = 96
	pdfCoverRenderTimeout  = 10 * time.Second
	pdfThumbnailSourceMark = "pdf-first-page:pdftoppm:v2"
	pdfPlaceholderMark     = "pdf-placeholder:v1"
)

type cleanupReadCloser struct {
	io.ReadCloser
	cleanup func()
}

func (reader cleanupReadCloser) Close() error {
	err := reader.ReadCloser.Close()
	if reader.cleanup != nil {
		reader.cleanup()
	}
	return err
}

func renderPDFCover(path string, dpi int) (PageStream, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return PageStream{}, fmt.Errorf("pdf path is required")
	}
	binary, err := exec.LookPath("pdftoppm")
	if err != nil {
		return PageStream{}, err
	}
	tmpDir, err := os.MkdirTemp("", "foliospace-pdf-cover-*")
	if err != nil {
		return PageStream{}, err
	}
	cleanup := func() {
		_ = os.RemoveAll(tmpDir)
	}
	outputPrefix := filepath.Join(tmpDir, "cover")
	ctx, cancel := context.WithTimeout(context.Background(), pdfCoverRenderTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, "-f", "1", "-singlefile", "-jpeg", "-r", strconv.Itoa(dpi), path, outputPrefix)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		cleanup()
		if ctx.Err() != nil {
			return PageStream{}, ctx.Err()
		}
		message := strings.TrimSpace(stderr.String())
		if message != "" {
			return PageStream{}, fmt.Errorf("render pdf cover: %w: %s", err, message)
		}
		return PageStream{}, fmt.Errorf("render pdf cover: %w", err)
	}
	file, err := os.Open(outputPrefix + ".jpg")
	if err != nil {
		cleanup()
		return PageStream{}, err
	}
	return PageStream{
		Body:        cleanupReadCloser{ReadCloser: file, cleanup: cleanup},
		ContentType: "image/jpeg",
	}, nil
}

func pdfThumbnailSourceCacheMarker() string {
	if _, err := exec.LookPath("pdftoppm"); err == nil {
		return pdfThumbnailSourceMark
	}
	return pdfPlaceholderMark
}

func pdfCoverPlaceholder() string {
	return `<svg xmlns="http://www.w3.org/2000/svg" width="420" height="600" viewBox="0 0 420 600">
		<rect width="420" height="600" fill="#f5f1e8"/>
		<rect x="34" y="34" width="352" height="532" rx="18" fill="#fffaf0" stroke="#d2c7b4" stroke-width="4"/>
		<text x="210" y="260" text-anchor="middle" font-family="Arial, sans-serif" font-size="42" font-weight="700" fill="#1f2a2e">PDF</text>
		<text x="210" y="316" text-anchor="middle" font-family="Arial, sans-serif" font-size="24" letter-spacing="3" fill="#6d6255">NOW PRINTING</text>
	</svg>`
}

func (s *Service) EPUBManifest(bookID int64) (domain.EPUBManifest, error) {
	book, err := s.ValidateBookFile(bookID)
	if err != nil {
		return domain.EPUBManifest{}, err
	}
	if book.Format != "epub" {
		return domain.EPUBManifest{}, fmt.Errorf("book is not an epub")
	}
	if book.FilePath == "" {
		return domain.EPUBManifest{}, fmt.Errorf("book has no indexed file")
	}
	if book.FileErrorCode != "" {
		return domain.EPUBManifest{}, fmt.Errorf("%s", book.FileErrorMessage)
	}
	return archive.ReadEPUBManifest(book.FilePath)
}

func (s *Service) OpenEPUBResource(bookID int64, resourcePath string) (PageStream, error) {
	book, err := s.store.BookByID(bookID)
	if err != nil {
		return PageStream{}, err
	}
	if book.Format != "epub" {
		return PageStream{}, fmt.Errorf("book is not an epub")
	}
	if book.FilePath == "" {
		return PageStream{}, fmt.Errorf("book has no indexed file")
	}
	body, contentType, err := archive.OpenEPUBResource(book.FilePath, resourcePath)
	if err != nil {
		return PageStream{}, err
	}
	return PageStream{Body: body, ContentType: contentType}, nil
}

func (s *Service) SaveProgress(bookID int64, pageIndex int) error {
	return s.store.SaveProgress(bookID, pageIndex)
}

func (s *Service) SaveProgressDetail(bookID int64, pageIndex int, locator string, progressFraction float64) error {
	return s.SaveProgressDetailForProfile(bookID, 0, pageIndex, locator, progressFraction)
}

func (s *Service) SaveProgressDetailForProfile(bookID int64, profileID int64, pageIndex int, locator string, progressFraction float64) error {
	if progressFraction < 0 {
		progressFraction = 0
	}
	if progressFraction > 1 {
		progressFraction = 1
	}
	return s.store.SaveProgressDetailForProfile(bookID, profileID, pageIndex, locator, progressFraction)
}

func (s *Service) SaveWebtoonReadingPositionForProfile(bookID int64, profileID int64, position domain.ReadingPosition) (domain.ReadingPosition, error) {
	position.Schema = strings.TrimSpace(position.Schema)
	if position.Schema == "" {
		position.Schema = domain.WebtoonPositionSchema
	}
	if position.Schema != domain.WebtoonPositionSchema {
		return domain.ReadingPosition{}, fmt.Errorf("unsupported reading position schema %q", position.Schema)
	}
	if position.PageIndex < 0 {
		position.PageIndex = 0
	}
	position.PageKey = strings.TrimSpace(position.PageKey)
	position.PageYOffsetRatio = clampUnit(position.PageYOffsetRatio)
	position.DocumentProgress = clampUnit(position.DocumentProgress)
	if position.ViewportAnchorRatio <= 0 {
		position.ViewportAnchorRatio = 0.28
	}
	position.ViewportAnchorRatio = clampUnit(position.ViewportAnchorRatio)
	if position.PageCount < 0 {
		position.PageCount = 0
	}
	return s.store.SaveReadingPositionForProfile(bookID, profileID, "webtoon", position)
}

func (s *Service) ReadingPositionsForProfile(bookID int64, profileID int64) (map[string]domain.ReadingPosition, error) {
	return s.store.ReadingPositionsForProfile(bookID, profileID)
}

func (s *Service) Progress(bookID int64) (domain.ReadProgress, error) {
	return s.store.Progress(bookID)
}

func (s *Service) ProgressForProfile(bookID int64, profileID int64) (domain.ReadProgress, error) {
	return s.store.ProgressForProfile(bookID, profileID)
}

func clampUnit(value float64) float64 {
	if value < 0 {
		return 0
	}
	if value > 1 {
		return 1
	}
	return value
}

func (s *Service) ListJobs() ([]domain.ScanJob, error) {
	return s.store.ListScanJobs()
}

func (s *Service) PauseScanJob(jobID int64) (domain.ScanJob, error) {
	job, err := s.store.RequestScanJobPause(jobID)
	if err != nil {
		return domain.ScanJob{}, err
	}
	_ = s.store.AddJobEvent(job.ID, "info", "pause requested")
	return job, nil
}

func (s *Service) CancelScanJob(jobID int64) (domain.ScanJob, error) {
	job, err := s.store.RequestScanJobCancel(jobID)
	if err != nil {
		return domain.ScanJob{}, err
	}
	_ = s.store.AddJobEvent(job.ID, "info", "cancel requested")
	return job, nil
}

func (s *Service) ResumeScanJob(jobID int64) (domain.ScanJob, error) {
	job, err := s.store.ScanJobByID(jobID)
	if err != nil {
		return domain.ScanJob{}, err
	}
	if job.Status != "paused" {
		return domain.ScanJob{}, fmt.Errorf("scan job %d is not paused", jobID)
	}
	lib, err := s.store.LibraryByID(job.LibraryID)
	if err != nil {
		return domain.ScanJob{}, err
	}
	resumed, err := s.scanner.StartScanJob(lib)
	if err != nil {
		return domain.ScanJob{}, err
	}
	_ = s.store.AddJobEvent(job.ID, "info", fmt.Sprintf("resumed as job %d", resumed.ID))
	_ = s.store.AddJobEvent(resumed.ID, "info", fmt.Sprintf("resumed from job %d", job.ID))
	return resumed, nil
}

func (s *Service) JobEvents(jobID int64) ([]domain.JobEvent, error) {
	return s.store.ListJobEvents(jobID)
}

func (s *Service) ListErrors() ([]domain.FileError, error) {
	return s.store.ListFileErrors()
}

func (s *Service) ListErrorsByJob(jobID int64) ([]domain.FileError, error) {
	return s.store.ListFileErrorsByJob(jobID)
}

type PageStream struct {
	Body        io.ReadCloser
	ContentType string
}
