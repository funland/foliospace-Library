import { bookFileIssueLabel, bookFileIssueReason, bookHealthCopy } from "./book-health";
import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import { ComicBrowser, ComicTitleRules } from "./ComicBrowser";
import { ComicPageJump } from "./ComicPageJump";
import { VideoLibrary } from "./VideoLibrary";
import { VideoPoster } from "./VideoPoster";
import { bookCollectionTitle, bookDisplayCreator, collectionCountScope, collectionDisplayTitle, displayText, distinctMetadata, gameIssueDescription, gameStateLabel, gameTaskActionLabel, gameTaskSummary, hasThumbnailCacheDetails, loadedDiscCount, mergeThumbnailStatus, ownershipPreviewCopy, presentationCopy, scanJobDescription } from "./library-presentation";
import { groupGamesForPresentation } from "./game-presentation";
import { isContinueReading, readingProgress, shouldRestoreWebtoonPosition } from "./reading-progress";
import { resolveEpubProgress } from "./epub-progress";
import { ReaderProgressSessions } from "./reader-progress-session";
import { homeLibrarySections, isReadingOrGameCollection } from "./home-library";
import type { CSSProperties, FormEvent, MouseEvent, ReactNode, SyntheticEvent, TouchEvent } from "react";
import { GlobalWorkerOptions, getDocument } from "pdfjs-dist";
import type { PDFDocumentProxy } from "pdfjs-dist";
import pdfWorkerURL from "pdfjs-dist/build/pdf.worker.mjs?url";
import { api, request, Book, BookPrivateState, clearAuthToken, ClientInfo, ClientPreferences, CollectionPrivateState, ComicChapter, DirectoryEntry, DirectoryListing, EpubManifest, EpubTocItem, FileError, GameAsset, GameCatalogSettings, GameCatalogTaskStatus, GameCurationItem, GameCurationSummary, GameDetails, GameMetadata, GamePlatformFacet, GamePrivateState, getActiveProfileId, getAuthToken, JobEvent, Library, ManualCollection, Page, Profile, ScanJob, Series, setActiveProfileId as persistActiveProfileId, setAuthToken, SetupStatus, ScanSettings, ThumbnailWorkerStatus, VideoAsset, VideoTranscodeQueueStatus, VideoTranscodeStatus } from "./api";
import {
  DEFAULT_WEBTOON_ANCHOR_RATIO,
  WEBTOON_POSITION_SCHEMA,
  buildWebtoonPosition,
  resolveWebtoonRestoreTarget,
  stabilizeWebtoonDocumentProgress,
  type WebtoonPageMetric,
  type WebtoonPosition,
} from "./webtoon-position";
import { fullscreenImageFit } from "./reader-fit";
import {
  adjacentComicAnchor, comicDirectionalAction, comicDirectionPreferenceKey, comicPageIndexes,
  comicReadingDirection, comicSpreadPreferenceKey, type ComicReadingDirection,
} from "./comic-spread";
import {
  normalizeReaderDevicePreferences,
  pagePathWithMaxWidth,
  readerDisplayMaxWidth,
  type ReaderControlLayout,
  type ReaderDevicePreferences,
  type ReaderImageDisplayMode,
} from "./reader-layout";
import { epubChapterLabel, epubFragment, findEpubFragment, isEpubInlineGlyph, normalizeEPUBLink, resolveEpubHrefIndex, resolveEpubOpenPosition, type EpubChapterOpenPosition, type EpubNavigationRequest } from "./epub-navigation";
import { bindReaderKeyboard, readerKeyboardAction } from "./reader-keyboard";
import { observeEpubViewport } from "./epub-viewport";
import { placeEpubPage } from "./epub-layout";
import { gamePlatformFilterOptions, gamePlatformFilterOptionsFromFacets } from "./game-platform-options";
import { setupOnboardingCopy, setupOnboardingLinks } from "./setup-onboarding";

GlobalWorkerOptions.workerSrc = pdfWorkerURL;

type View = "library" | "favorites" | "reader" | "games" | "game-curation" | "videos" | "jobs" | "errors" | "about" | "settings";
type ReaderPageMode = "single" | "double" | "webtoon";
type EpubPageMode = "single" | "double";
type EpubTheme = "light" | "sepia" | "dark";
const WEBTOON_RENDER_RADIUS = 2;
const WEBTOON_PLACEHOLDER_HEIGHT = 2200;
const PDF_WEBTOON_RENDER_RADIUS = 2;
const PDF_WEBTOON_PLACEHOLDER_HEIGHT = 1600;
const PDF_WEBTOON_MAX_CANVAS_PIXELS = 6_000_000;
const BOOTSTRAP_TIMEOUT_MS = 12_000;
type BookSort = "title" | "recently_added" | "last_read" | "progress" | "unread";
type CollectionSort = "title" | "recently_added" | "count" | "type";
type SortDirection = "asc" | "desc";
type GameCatalogSort = "platform" | "title" | "recently_added";
type VideoCatalogSort = "title" | "recently_added";
type Locale = "zh" | "zht" | "en" | "ja" | "ko";
type LibraryAssetType = "mixed" | "book" | "comic" | "game" | "video";
type ReaderImageSize = { width: number; height: number };
const bookPageSize = 30;
const collectionPageSize = 60;
const catalogPageSize = 200;
const gameCatalogPageSize = 80;
const gameCurationPageSize = 60;
const defaultGameCatalogSettings: GameCatalogSettings = {
  autoAnalyzeAfterScan: true,
  enableLibretroCovers: true,
  fbneoDatPath: "/config/policies/fbneo-arcade.dat",
  mameListXmlPath: "/config/policies/mame0288lx.zip",
  fbneoTargetsPath: "/config/policies/fbneo-mobile-targets.json",
  mameTargetsPath: "/config/policies/mame-mobile-targets.json",
  launchTargetsPath: "/config/policies/targets.json",
  mamePlatforms: "arcade,mame,model2,cps,cps1,cps2,cps3,neogeo",
  metadataProvider: "local",
};

export function App() {
  const initialPreferences = useRef(readLocalPreferences()).current;
  const initialReaderDevicePreferences = useRef(readReaderDevicePreferences()).current;
  const [view, setView] = useState<View>("library");
  const [libraries, setLibraries] = useState<Library[]>([]);
  const [series, setSeries] = useState<Series[]>([]);
  const [collectionTotal, setCollectionTotal] = useState(0);
  const [collectionType, setCollectionType] = useState("book");
  const [collectionFormat, setCollectionFormat] = useState("");
  const [volumeFormat, setVolumeFormat] = useState("");
  const [collectionLibrary, setCollectionLibrary] = useState(0);
  const [collectionHasMore, setCollectionHasMore] = useState(false);
  const [collectionLoading, setCollectionLoading] = useState(false);
  const [allCollectionsLoaded, setAllCollectionsLoaded] = useState(false);
  const [books, setBooks] = useState<Book[]>([]);
  const [comicRevision, setComicRevision] = useState(0);
  const [continueBooks, setContinueBooks] = useState<Book[]>([]);
  const [recentBooks, setRecentBooks] = useState<Book[]>([]);
  const [favoriteBooks, setFavoriteBooks] = useState<Book[]>([]);
  const [wantBooks, setWantBooks] = useState<Book[]>([]);
  const [gameShelf, setGameShelf] = useState<GameAsset[]>([]);
  const [videoShelf, setVideoShelf] = useState<VideoAsset[]>([]);
  const [manualCollections, setManualCollections] = useState<ManualCollection[]>([]);
  const [gameCatalog, setGameCatalog] = useState<GameAsset[]>([]);
  const [gamePlatformFacets, setGamePlatformFacets] = useState<GamePlatformFacet[]>([]);
  const [videoCatalog, setVideoCatalog] = useState<VideoAsset[]>([]);
  const [gameCatalogTotal, setGameCatalogTotal] = useState(0);
  const [videoCatalogTotal, setVideoCatalogTotal] = useState(0);
  const [gameCatalogHasMore, setGameCatalogHasMore] = useState(false);
  const [videoCatalogHasMore, setVideoCatalogHasMore] = useState(false);
  const [gameCatalogLoading, setGameCatalogLoading] = useState(false);
  const [gamePlatformFacetsLoading, setGamePlatformFacetsLoading] = useState(false);
  const [gameCurationSummary, setGameCurationSummary] = useState<GameCurationSummary | null>(null);
  const [gameCurationItems, setGameCurationItems] = useState<GameCurationItem[]>([]);
  const [gameCurationTotal, setGameCurationTotal] = useState(0);
  const [gameCurationHasMore, setGameCurationHasMore] = useState(false);
  const [gameCurationLoading, setGameCurationLoading] = useState(false);
  const [gameCurationSummaryLoading, setGameCurationSummaryLoading] = useState(false);
  const [gameCurationSettingsLoading, setGameCurationSettingsLoading] = useState(false);
  const [gameCurationTaskLoading, setGameCurationTaskLoading] = useState(false);
  const [gameCurationState, setGameCurationState] = useState("needs-curation");
  const [gameCatalogTask, setGameCatalogTask] = useState<GameCatalogTaskStatus | null>(null);
  const [compatibilityRebuildScope, setCompatibilityRebuildScope] = useState<"all" | "platform">("all");
  const [compatibilityRebuildPlatform, setCompatibilityRebuildPlatform] = useState("");
  const [compatibilityRebuildForce, setCompatibilityRebuildForce] = useState(false);
  const [gameCatalogSettings, setGameCatalogSettings] = useState<GameCatalogSettings>(defaultGameCatalogSettings);
  const [gameCatalogSettingsSaving, setGameCatalogSettingsSaving] = useState(false);
  const [editingGameDetails, setEditingGameDetails] = useState<GameDetails | null>(null);
  const [gameMetadataDraft, setGameMetadataDraft] = useState<GameMetadata | null>(null);
  const [videoCatalogLoading, setVideoCatalogLoading] = useState(false);
  const [clientInfo, setClientInfo] = useState<ClientInfo | null>(null);
  const [selectedVideo, setSelectedVideo] = useState<VideoAsset | null>(null);
  const [showLegacyVideoFiles, setShowLegacyVideoFiles] = useState(false);
  const [videoTranscodeStatus, setVideoTranscodeStatus] = useState<VideoTranscodeStatus | null>(null);
  const [videoTranscodeQueueStatus, setVideoTranscodeQueueStatus] = useState<VideoTranscodeQueueStatus | null>(null);
  const [videoPlaybackReloadKey, setVideoPlaybackReloadKey] = useState(0);
  const [jobs, setJobs] = useState<ScanJob[]>([]);
  const [thumbnailWorkerStatus, setThumbnailWorkerStatus] = useState<ThumbnailWorkerStatus | null>(null);
  const [thumbnailWorkerBusy, setThumbnailWorkerBusy] = useState(false);
  const [errors, setErrors] = useState<FileError[]>([]);
  const [jobEvents, setJobEvents] = useState<JobEvent[]>([]);
  const [jobErrors, setJobErrors] = useState<FileError[]>([]);
  const [selectedJob, setSelectedJob] = useState<ScanJob | null>(null);
  const [selectedSeries, setSelectedSeries] = useState<Series | null>(null);
  const [selectedBook, setSelectedBook] = useState<Book | null>(null);
  const [pages, setPages] = useState<Page[]>([]);
  const [bookTotal, setBookTotal] = useState(0);
  const [bookHasMore, setBookHasMore] = useState(false);
  const [bookListLoading, setBookListLoading] = useState(false);
  const [globalBooks, setGlobalBooks] = useState<Book[]>([]);
  const [globalSearchLoading, setGlobalSearchLoading] = useState(false);
  const [epubManifest, setEpubManifest] = useState<EpubManifest | null>(null);
  const [pageIndex, setPageIndex] = useState(0);
  const [displayedPageIndex, setDisplayedPageIndex] = useState(0);
  const [query, setQuery] = useState("");
  const [bookSort, setBookSort] = useState<BookSort>("title");
  const [collectionSort, setCollectionSort] = useState<CollectionSort>("title");
  const [collectionSortDirection, setCollectionSortDirection] = useState<SortDirection>("asc");
  const [gameCatalogSort, setGameCatalogSort] = useState<GameCatalogSort>("platform");
  const [gameCatalogPlatform, setGameCatalogPlatform] = useState("");
  const [videoCatalogSort, setVideoCatalogSort] = useState<VideoCatalogSort>("title");
  const [status, setStatus] = useState("Ready");
  const [nowTick, setNowTick] = useState(Date.now());
  const [authChecked, setAuthChecked] = useState(false);
  const [authEnabled, setAuthEnabled] = useState(false);
  const [authRequired, setAuthRequired] = useState(false);
  const [authInput, setAuthInput] = useState("");
  const [authError, setAuthError] = useState("");
  const [authMessage, setAuthMessage] = useState("Checking access settings.");
  const [setupStatus, setSetupStatus] = useState<SetupStatus | null>(null);
  const [setupRequired, setSetupRequired] = useState(false);
  const [setupToken, setSetupToken] = useState("");
  const [setupName, setSetupName] = useState("");
  const [setupPath, setSetupPath] = useState("");
  const [setupAssetType, setSetupAssetType] = useState<LibraryAssetType>("mixed");
  const [setupScanWorkers, setSetupScanWorkers] = useState(2);
  const [setupGameCatalog, setSetupGameCatalog] = useState<GameCatalogSettings>(defaultGameCatalogSettings);
  const [setupError, setSetupError] = useState("");
  const [scanSettings, setScanSettings] = useState<ScanSettings>({ scanWorkers: 1 });
  const [scanWorkerDraft, setScanWorkerDraft] = useState(1);
  const [scanSettingsSaving, setScanSettingsSaving] = useState(false);
  const [quickScanLibraryId, setQuickScanLibraryId] = useState(0);
  const [quickScanPath, setQuickScanPath] = useState("");
  const [quickScanRunning, setQuickScanRunning] = useState(false);
  const [recentScanLimit, setRecentScanLimit] = useState(20);
  const [recentScanRunning, setRecentScanRunning] = useState(false);
  const [activeTask, setActiveTask] = useState<string | null>(null);
  const [profiles, setProfiles] = useState<Profile[]>([]);
  const [activeProfileId, setActiveProfileId] = useState(0);
  const [profileSaving, setProfileSaving] = useState(false);
  const [profileMenuOpen, setProfileMenuOpen] = useState(false);
  const [readerLoadState, setReaderLoadState] = useState<"idle" | "loading" | "ready" | "error">("idle");
  const [readerRetryKey, setReaderRetryKey] = useState(0);
  const [readerPageMode, setReaderPageMode] = useState<ReaderPageMode>(initialPreferences.readerPageMode);
  const [comicSpreadShifted, setComicSpreadShifted] = useState(false);
  const [comicDirection, setComicDirection] = useState<ComicReadingDirection>("ltr");
  const hasPagedComicDirection = !!selectedBook && selectedBook.format !== "epub" && selectedBook.format !== "pdf"
    && readerPageMode !== "webtoon";
  const pagedComicDirection = hasPagedComicDirection ? comicDirection : "ltr";
  const [readerImageDisplayMode, setReaderImageDisplayMode] = useState<ReaderImageDisplayMode>(initialReaderDevicePreferences.imageDisplayMode);
  const [readerControlLayout, setReaderControlLayout] = useState<ReaderControlLayout>(initialReaderDevicePreferences.controlLayout);
  const [readerViewport, setReaderViewport] = useState({ width: 1200, height: 800 });
  const [readerFullscreen, setReaderFullscreen] = useState(false);
  const [epubPageMode, setEpubPageMode] = useState<EpubPageMode>(initialPreferences.epubPageMode);
  const [epubFontSize, setEpubFontSize] = useState(initialPreferences.epubFontSize);
  const [epubTheme, setEpubTheme] = useState<EpubTheme>(initialPreferences.epubTheme);
  const [epubPagePosition, setEpubPagePosition] = useState(0);
  const [epubPageCount, setEpubPageCount] = useState(1);
  const [epubTocOpen, setEpubTocOpen] = useState(false);
  const [comicTocOpen, setComicTocOpen] = useState(false);
  const [comicChapters, setComicChapters] = useState<ComicChapter[]>([]);
  const [epubNavigation, setEpubNavigation] = useState<EpubNavigationRequest | null>(null);
  const [epubReturnStack, setEpubReturnStack] = useState<{ pageIndex: number; pagePosition: number }[]>([]);
  const [pdfPageCount, setPdfPageCount] = useState(1);
  const [webtoonProgress, setWebtoonProgress] = useState(0);
  const [webtoonPosition, setWebtoonPosition] = useState<WebtoonPosition | null>(null);
  const [webtoonRestorePosition, setWebtoonRestorePosition] = useState<WebtoonPosition | null>(null);
  const [webtoonPageHeights, setWebtoonPageHeights] = useState<Record<number, number>>({});
  const [readerImageSizes, setReaderImageSizes] = useState<Record<number, ReaderImageSize>>({});
  const [newLibraryName, setNewLibraryName] = useState("");
  const [newLibraryPath, setNewLibraryPath] = useState("");
  const [newLibraryAssetType, setNewLibraryAssetType] = useState<LibraryAssetType>("mixed");
  const [newLibraryExcludes, setNewLibraryExcludes] = useState(defaultExcludePatternsText());
  const [libraryExcludeDrafts, setLibraryExcludeDrafts] = useState<Record<number, string>>({});
  const [directoryPickerOpen, setDirectoryPickerOpen] = useState(false);
  const [directoryListing, setDirectoryListing] = useState<DirectoryListing | null>(null);
  const [directoryPickerLoading, setDirectoryPickerLoading] = useState(false);
  const [directoryPickerError, setDirectoryPickerError] = useState("");
  const [privateDraft, setPrivateDraft] = useState<BookPrivateState>(emptyPrivateState());
  const [privateSaving, setPrivateSaving] = useState(false);
  const [bookDetailsOpen, setBookDetailsOpen] = useState(false);
  const [locale, setLocale] = useState<Locale>(initialPreferences.locale);
  const t = translations[locale];
  const setupCopy = setupOnboardingCopy(locale);
  const setupLinks = setupOnboardingLinks(locale);
  const serviceURL = window.location.origin;
  const activeProfile = useMemo(
    () => profiles.find((profile) => profile.id === activeProfileId) ?? profiles.find((profile) => profile.isDefault) ?? profiles[0] ?? null,
    [activeProfileId, profiles],
  );
  const activeProfileLabel = activeProfile ? profileDisplayName(activeProfile, t) : t.defaultProfile;
  const imageCache = useRef<Set<string>>(new Set());
  const readerRef = useRef<HTMLElement | null>(null);
  const pageStageRef = useRef<HTMLDivElement | null>(null);
  const pageSpreadRef = useRef<HTMLDivElement | null>(null);
  const webtoonRef = useRef<HTMLDivElement | null>(null);
  const bookLoadMoreRef = useRef<HTMLDivElement | null>(null);
  const collectionLoadMoreRef = useRef<HTMLDivElement | null>(null);
  const collectionSectionsRef = useRef<HTMLDivElement | null>(null);
  const collectionContentRef = useRef<HTMLElement | null>(null);
  const videoPlayerRef = useRef<HTMLVideoElement | null>(null);
  const previousVideoTranscodeStatus = useRef<string>("");
  const collectionScrollTop = useRef(0);
  const bookListRequest = useRef(0);
  const collectionListRequest = useRef(0);
  const gameCatalogRequest = useRef(0);
  const gameCurationRequest = useRef(0);
  const swipeStart = useRef<{ x: number; y: number } | null>(null);
  const epubRestorePosition = useRef<number | null>(null);
  const epubChapterOpenPosition = useRef<EpubChapterOpenPosition>("start");
  const epubNavigationSequence = useRef(0);
  const readerProgressSessions = useRef(new ReaderProgressSessions());
  const readerOpenIntent = useRef(0);
  const readerTransition = useRef(false);
  const webtoonRestoring = useRef(false);
  const webtoonUserActivated = useRef(false);
  const webtoonUserScrollUntil = useRef(0);
  const suppressPagedProgressSave = useRef(false);
  const preferencesLoaded = useRef(false);

  function applyClientPreferences(preferences: ClientPreferences) {
    const normalized = normalizeClientPreferences(preferences);
    setLocale(normalized.locale);
    setReaderPageMode(normalized.readerPageMode);
    setEpubPageMode(normalized.epubPageMode);
    setEpubTheme(normalized.epubTheme);
    setEpubFontSize(normalized.epubFontSize);
    writeLocalPreferences(normalized);
  }

  async function refreshAll(showProgress = false) {
    if (showProgress) {
      setActiveTask("Refreshing library");
    }
    try {
      const nextProfiles = await api.profiles({ timeoutMs: BOOTSTRAP_TIMEOUT_MS });
      const profileList = arrayOrEmpty(nextProfiles);
      const resolvedProfile = resolveActiveProfile(profileList, getActiveProfileId());
      setProfiles(profileList);
      setActiveProfileId(resolvedProfile?.id ?? 0);
      if (resolvedProfile) {
        persistActiveProfileId(resolvedProfile.id);
      } else {
        persistActiveProfileId("");
      }
      let completedRequests = 0;
      const failures: unknown[] = [];
      const settle = async <T,>(request: Promise<T>, apply: (value: T) => void) => {
        try {
          apply(await request);
          completedRequests += 1;
        } catch (error) {
          failures.push(error);
        }
      };
      await Promise.all([
        settle(api.clientPreferences({ timeoutMs: BOOTSTRAP_TIMEOUT_MS }), (preferences) => {
          applyClientPreferences(preferences);
          preferencesLoaded.current = true;
        }),
        settle(api.clientInfo({ timeoutMs: BOOTSTRAP_TIMEOUT_MS }), setClientInfo),
        settle(api.scanSettings({ timeoutMs: BOOTSTRAP_TIMEOUT_MS }), (nextScanSettings) => {
          setScanSettings(nextScanSettings);
          setScanWorkerDraft(nextScanSettings.scanWorkers);
        }),
        settle(api.libraries({ timeoutMs: BOOTSTRAP_TIMEOUT_MS }), (nextLibraries) => setLibraries(arrayOrEmpty(nextLibraries))),
        settle(api.clientHome(12, { timeoutMs: BOOTSTRAP_TIMEOUT_MS }), (home) => {
          setContinueBooks(arrayOrEmpty(home.continueReading).filter(isContinueReading));
          setRecentBooks(arrayOrEmpty(home.recentBooks));
          setFavoriteBooks(arrayOrEmpty(home.favoriteBooks));
          setWantBooks(arrayOrEmpty(home.wantToRead));
          setGameShelf(arrayOrEmpty(home.gameShelf));
          setVideoShelf(arrayOrEmpty(home.videoShelf));
        }),
        settle(api.manualCollections({ timeoutMs: BOOTSTRAP_TIMEOUT_MS }), (nextManualCollections) => setManualCollections(arrayOrEmpty(nextManualCollections))),
      ]);
      const authorizationFailure = failures.find(isUnauthorized);
      if (authorizationFailure) {
        throw authorizationFailure;
      }
      if (completedRequests === 0 && failures.length > 0) {
        throw failures[0];
      }
      if (failures.length > 0) {
        setStatus(`Library overview partially loaded (${failures.length} unavailable)`);
      }
    } finally {
      if (showProgress) {
        setActiveTask(null);
      }
    }
  }

  async function refreshJobs() {
    const nextJobs = arrayOrEmpty(await api.jobs({ timeoutMs: 10_000 }));
    setJobs(nextJobs);
    return nextJobs;
  }

  const loadCollectionsPage = useCallback(async (offset = 0, replace = offset === 0) => {
    const requestID = ++collectionListRequest.current;
    setCollectionLoading(true);
    try {
      const page = await api.collectionsPage(
        {
          limit: collectionPageSize,
          offset,
          q: query.trim() || undefined,
          primaryType: collectionType,
          format: collectionFormat,
          libraryId: collectionLibrary,
          sort: collectionSort,
          direction: collectionSortDirection,
        },
        { timeoutMs: BOOTSTRAP_TIMEOUT_MS },
      );
      if (requestID !== collectionListRequest.current) return;
      const items = arrayOrEmpty(page.items);
      setSeries((current) => replace ? items : mergeCollections(current, items));
      setCollectionTotal(page.total);
      setCollectionHasMore(page.hasMore);
      setAllCollectionsLoaded(false);
    } catch (error) {
      if (requestID === collectionListRequest.current) {
        handleAPIError(error);
      }
    } finally {
      if (requestID === collectionListRequest.current) {
        setCollectionLoading(false);
      }
    }
  }, [activeProfileId, collectionSort, collectionSortDirection, collectionType, collectionFormat, collectionLibrary, query]);

  async function openFavorites() {
    setView("favorites");
    if (allCollectionsLoaded) return;
    const requestID = ++collectionListRequest.current;
    setCollectionLoading(true);
    setActiveTask("Loading favorites");
    try {
      const items = arrayOrEmpty(await api.series({ timeoutMs: 20_000 }));
      if (requestID !== collectionListRequest.current) return;
      setSeries(items);
      setCollectionTotal(items.length);
      setCollectionHasMore(false);
      setAllCollectionsLoaded(true);
    } catch (error) {
      if (requestID === collectionListRequest.current) {
        handleAPIError(error);
      }
    } finally {
      if (requestID === collectionListRequest.current) {
        setCollectionLoading(false);
        setActiveTask(null);
      }
    }
  }

  async function openJobsView() {
    setView("jobs");
    setActiveTask("Loading jobs");
    try {
      await refreshJobs();
    } catch (error) {
      handleAPIError(error);
    } finally {
      setActiveTask(null);
    }
  }

  async function openErrorsView() {
    setView("errors");
    setActiveTask("Loading errors");
    try {
      setErrors(arrayOrEmpty(await api.errors({ timeoutMs: 10_000 })));
    } catch (error) {
      handleAPIError(error);
    } finally {
      setActiveTask(null);
    }
  }

  async function openGameCatalog() {
    setView("games");
    const requests: Promise<unknown>[] = [];
    if (gamePlatformFacets.length === 0 && !gamePlatformFacetsLoading) {
      requests.push(loadGamePlatformFacets());
    }
    if (gameCatalog.length === 0 && !gameCatalogLoading) {
      requests.push(loadGameCatalogPage(0, true));
    }
    await Promise.allSettled(requests);
  }

  async function loadGamePlatformFacets() {
    setGamePlatformFacetsLoading(true);
    try {
      const facets = await api.clientGameFacets();
      setGamePlatformFacets(arrayOrEmpty(facets.platforms));
    } catch {
      // Older servers do not expose facets; keep the legacy collection fallback.
    } finally {
      setGamePlatformFacetsLoading(false);
    }
  }

  async function openGameCuration() {
    setView("game-curation");
    void loadGamePlatformFacets();
    await refreshGameCuration(gameCurationState);
  }

  async function refreshGameCuration(state = gameCurationState) {
    const requestID = ++gameCurationRequest.current;
    setGameCurationLoading(true);
    setGameCurationSummaryLoading(true);
    setGameCurationSettingsLoading(true);
    setGameCurationTaskLoading(true);
    const reportFailure = (error: unknown, fallback: string) => {
      setStatus(error instanceof Error ? error.message : fallback);
    };
    await Promise.allSettled([
      api.gameCurationSummary()
        .then(setGameCurationSummary)
        .catch((error) => reportFailure(error, "Failed to load game curation summary"))
        .finally(() => setGameCurationSummaryLoading(false)),
      api.gameCurationPage({ limit: gameCurationPageSize, state })
        .then((page) => {
          if (requestID !== gameCurationRequest.current) return;
          setGameCurationItems(arrayOrEmpty(page.items));
          setGameCurationTotal(page.total);
          setGameCurationHasMore(page.hasMore);
        })
        .catch((error) => reportFailure(error, "Failed to load game curation entries"))
        .finally(() => {
          if (requestID === gameCurationRequest.current) setGameCurationLoading(false);
        }),
      api.gameCatalogSettings()
        .then(setGameCatalogSettings)
        .catch((error) => reportFailure(error, "Failed to load game catalog settings"))
        .finally(() => setGameCurationSettingsLoading(false)),
      api.gameCurationTask()
        .then(setGameCatalogTask)
        .catch((error) => reportFailure(error, "Failed to load game curation task"))
        .finally(() => setGameCurationTaskLoading(false)),
    ]);
  }

  async function loadMoreGameCuration() {
    if (gameCurationLoading || !gameCurationHasMore) return;
    setGameCurationLoading(true);
    try {
      const page = await api.gameCurationPage({ limit: gameCurationPageSize, offset: gameCurationItems.length, state: gameCurationState });
      setGameCurationItems((current) => mergeCurationByID(current, arrayOrEmpty(page.items)));
      setGameCurationTotal(page.total);
      setGameCurationHasMore(page.hasMore);
    } catch (error) {
      setStatus(error instanceof Error ? error.message : "Failed to load more curation entries");
    } finally {
      setGameCurationLoading(false);
    }
  }

  async function changeGameCurationState(state: string) {
    setGameCurationState(state);
    const requestID = ++gameCurationRequest.current;
    setGameCurationLoading(true);
    try {
      const page = await api.gameCurationPage({ limit: gameCurationPageSize, state });
      if (requestID !== gameCurationRequest.current) return;
      setGameCurationItems(arrayOrEmpty(page.items));
      setGameCurationTotal(page.total);
      setGameCurationHasMore(page.hasMore);
    } catch (error) {
      setStatus(error instanceof Error ? error.message : "Failed to load game curation entries");
    } finally {
      if (requestID === gameCurationRequest.current) setGameCurationLoading(false);
    }
  }

  async function runGameCompatibilityRebuild(gameId?: number) {
    const force = gameId ? false : compatibilityRebuildForce;
    if (force && !window.confirm(locale === "zh" || locale === "zht"
      ? "强制全量重建会重新执行兼容性审计，可能耗时较长。确定继续吗？"
      : "A forced rebuild reruns the complete compatibility audit and may take a long time. Continue?")) return;
    try {
      const task = await api.rebuildGameCompatibility(gameId
        ? { scope: "game", gameId }
        : {
            scope: compatibilityRebuildScope,
            ...(compatibilityRebuildScope === "platform" ? { platform: compatibilityRebuildPlatform } : {}),
            force,
          });
      setGameCatalogTask(task);
      setStatus(locale === "zh" || locale === "zht" ? "兼容数据补齐任务已启动" : "Compatibility rebuild started");
    } catch (error) {
      setStatus(error instanceof Error ? error.message : "Failed to start compatibility rebuild");
    }
  }

  async function runGameCoverMatch(includeNetwork: boolean) {
    try {
      const task = await api.matchGameCovers(includeNetwork);
      setGameCatalogTask(task);
      setStatus(includeNetwork ? "Libretro cover matching started" : "Local cover matching started");
    } catch (error) {
      setStatus(error instanceof Error ? error.message : "Failed to start cover matching");
    }
  }

  async function saveGameCatalogSettings() {
    setGameCatalogSettingsSaving(true);
    try {
      const saved = await api.saveGameCatalogSettings(gameCatalogSettings);
      setGameCatalogSettings(saved);
      setStatus("Game catalog settings saved");
      await refreshGameCuration(gameCurationState);
    } catch (error) {
      setStatus(error instanceof Error ? error.message : "Failed to save game catalog settings");
    } finally {
      setGameCatalogSettingsSaving(false);
    }
  }

  async function editGameMetadata(gameId: number) {
    try {
      const details = await api.gameDetails(gameId);
      setEditingGameDetails(details);
      setGameMetadataDraft({
        ...details.metadata,
        gameId,
        displayTitle: details.metadata.displayTitle || details.game.title,
        genres: arrayOrEmpty(details.metadata.genres),
        developers: arrayOrEmpty(details.metadata.developers),
        publishers: arrayOrEmpty(details.metadata.publishers),
        externalLinks: arrayOrEmpty(details.metadata.externalLinks),
      });
    } catch (error) {
      setStatus(error instanceof Error ? error.message : "Failed to load game metadata");
    }
  }

  async function saveManualGameMetadata(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (!editingGameDetails || !gameMetadataDraft) return;
    try {
      await api.saveGameMetadata(editingGameDetails.game.id, gameMetadataDraft);
      setEditingGameDetails(null);
      setGameMetadataDraft(null);
      setStatus("Game metadata saved");
      await refreshGameCuration(gameCurationState);
    } catch (error) {
      setStatus(error instanceof Error ? error.message : "Failed to save game metadata");
    }
  }

  async function refreshEditingGameMetadata() {
    if (!editingGameDetails) return;
    setActiveTask("Matching game metadata");
    try {
      const result = await api.refreshGameMetadata(editingGameDetails.game.id);
      setStatus(result.message);
      await editGameMetadata(editingGameDetails.game.id);
      await refreshGameCuration(gameCurationState);
    } catch (error) {
      setStatus(error instanceof Error ? error.message : "Metadata matching failed");
    } finally {
      setActiveTask(null);
    }
  }

  async function selectEditingGameMetadataSource(source: string, sourceId: string) {
    if (!editingGameDetails) return;
    setActiveTask("Applying game metadata");
    try {
      const result = await api.selectGameMetadataMatch(editingGameDetails.game.id, source, sourceId);
      setStatus(result.message);
      await editGameMetadata(editingGameDetails.game.id);
      await refreshGameCuration(gameCurationState);
    } catch (error) {
      setStatus(error instanceof Error ? error.message : "Metadata selection failed");
    } finally {
      setActiveTask(null);
    }
  }

  async function loadGameCatalogPage(offset: number, reset = false) {
    const requestID = reset ? ++gameCatalogRequest.current : gameCatalogRequest.current;
    if (!reset && gameCatalogLoading) return;
    setGameCatalogLoading(true);
    try {
      const page = await api.clientGames({ limit: gameCatalogPageSize, offset, sort: gameCatalogSort, platform: gameCatalogPlatform });
      if (requestID !== gameCatalogRequest.current) return;
      const items = arrayOrEmpty(page.items);
      setGameCatalog((current) => reset ? items : mergeByID(current, items));
      setGameCatalogTotal(page.total);
      setGameCatalogHasMore(page.hasMore);
    } catch (error) {
      if (requestID !== gameCatalogRequest.current) return;
      setStatus(error instanceof Error ? error.message : "Failed to load games");
    } finally {
      if (requestID === gameCatalogRequest.current) {
        setGameCatalogLoading(false);
      }
    }
  }

  async function openVideoCatalog() {
    setView("videos");
    if (videoCatalog.length > 0 || videoCatalogLoading) return;
    await loadVideoCatalogPage(0, true);
  }

  async function loadVideoCatalogPage(offset: number, reset = false) {
    if (videoCatalogLoading) return;
    setVideoCatalogLoading(true);
    try {
      const page = await api.clientVideos({ limit: catalogPageSize, offset, sort: videoCatalogSort });
      const items = arrayOrEmpty(page.items);
      setVideoCatalog((current) => reset ? items : mergeByID(current, items));
      setVideoCatalogTotal(page.total);
      setVideoCatalogHasMore(page.hasMore);
    } catch (error) {
      setStatus(error instanceof Error ? error.message : "Failed to load videos");
    } finally {
      setVideoCatalogLoading(false);
    }
  }

  function changeGameCatalogSort(nextSort: GameCatalogSort) {
    setGameCatalogSort(nextSort);
    reloadGameCatalog(nextSort, gameCatalogPlatform);
  }

  function changeGameCatalogPlatform(nextPlatform: string) {
    setGameCatalogPlatform(nextPlatform);
    reloadGameCatalog(gameCatalogSort, nextPlatform);
  }

  function reloadGameCatalog(sort: GameCatalogSort, platform: string) {
    setGameCatalog([]);
    setGameCatalogTotal(0);
    setGameCatalogHasMore(false);
    void loadGameCatalogPageForOptions(sort, platform);
  }

  async function loadGameCatalogPageForOptions(sort: GameCatalogSort, platform: string) {
    const requestID = ++gameCatalogRequest.current;
    setGameCatalogLoading(true);
    try {
      const page = await api.clientGames({ limit: gameCatalogPageSize, offset: 0, sort, platform });
      if (requestID !== gameCatalogRequest.current) return;
      const items = arrayOrEmpty(page.items);
      setGameCatalog(items);
      setGameCatalogTotal(page.total);
      setGameCatalogHasMore(page.hasMore);
    } catch (error) {
      if (requestID !== gameCatalogRequest.current) return;
      setStatus(error instanceof Error ? error.message : "Failed to load games");
    } finally {
      if (requestID === gameCatalogRequest.current) {
        setGameCatalogLoading(false);
      }
    }
  }

  function changeVideoCatalogSort(nextSort: VideoCatalogSort) {
    setVideoCatalogSort(nextSort);
    setVideoCatalog([]);
    setVideoCatalogTotal(0);
    setVideoCatalogHasMore(false);
    setTimeout(() => {
      void loadVideoCatalogPageForSort(nextSort);
    }, 0);
  }

  async function loadVideoCatalogPageForSort(sort: VideoCatalogSort) {
    setVideoCatalogLoading(true);
    try {
      const page = await api.clientVideos({ limit: catalogPageSize, offset: 0, sort });
      const items = arrayOrEmpty(page.items);
      setVideoCatalog(items);
      setVideoCatalogTotal(page.total);
      setVideoCatalogHasMore(page.hasMore);
    } catch (error) {
      setStatus(error instanceof Error ? error.message : "Failed to load videos");
    } finally {
      setVideoCatalogLoading(false);
    }
  }

  function changeCollectionSort(nextSort: CollectionSort) {
    setCollectionSort(nextSort);
    setCollectionSortDirection(nextSort === "recently_added" || nextSort === "count" ? "desc" : "asc");
  }

  useEffect(() => {
    async function bootstrap() {
      try {
        setAuthMessage("Checking setup status.");
        const setup = await api.setupStatus({ timeoutMs: BOOTSTRAP_TIMEOUT_MS });
        setSetupStatus(setup);
        if (!setup.initialized) {
          setSetupRequired(true);
          setAuthEnabled(setup.authEnabled);
          setSetupScanWorkers(setup.scanWorkers || 2);
          setSetupGameCatalog(setup.gameCatalog || defaultGameCatalogSettings);
          const firstRoot = setup.directoryRoots[0];
          if (firstRoot) {
            setSetupPath(firstRoot.path);
            setSetupName(firstRoot.name);
          }
          setStatus("Setup required");
          return;
        }
        setAuthMessage("Checking authentication mode.");
        const auth = await api.authStatus({ timeoutMs: BOOTSTRAP_TIMEOUT_MS });
        setAuthEnabled(auth.enabled);
        const storedToken = getAuthToken();
        if (auth.enabled && !storedToken) {
          setAuthRequired(true);
          setStatus("Authentication required");
          return;
        }
        if (auth.enabled) {
          setAuthMessage("Checking saved access token.");
          await api.authCheck(storedToken, { timeoutMs: BOOTSTRAP_TIMEOUT_MS });
        }
        setAuthChecked(true);
        setAuthMessage("Loading library overview.");
        await refreshAll(true);
        void refreshJobs().catch((error) => {
          if (isUnauthorized(error)) {
            handleAPIError(error);
          }
        });
      } catch (error) {
        if (isUnauthorized(error)) {
          clearAuthToken();
          setAuthRequired(true);
          setStatus("Authentication required");
          return;
        }
        const message = error instanceof Error ? error.message : "Failed to load";
        setAuthError(message);
        setStatus(message);
      } finally {
        setAuthChecked(true);
        setActiveTask(null);
      }
    }

    bootstrap();
  }, []);

  useEffect(() => {
    if (!authChecked || authRequired || setupRequired || view !== "library") return;
    const timer = window.setTimeout(() => {
      void loadCollectionsPage(0, true);
    }, 250);
    return () => window.clearTimeout(timer);
  }, [authChecked, authRequired, loadCollectionsPage, setupRequired, view]);

  useEffect(() => {
    writeLocalPreferences({
      locale,
      readerPageMode,
      epubPageMode,
      epubTheme,
      epubFontSize,
    });
    if (!preferencesLoaded.current || authRequired) {
      return;
    }
    const timer = window.setTimeout(() => {
      api.saveClientPreferences({
        locale,
        readerPageMode,
        epubPageMode,
        epubTheme,
        epubFontSize,
      }).catch((error) => {
        setStatus(error instanceof Error ? error.message : "Failed to save preferences");
      });
    }, 300);
    return () => window.clearTimeout(timer);
  }, [locale, readerPageMode, epubPageMode, epubTheme, epubFontSize, authRequired]);

  useEffect(() => {
    writeReaderDevicePreferences({
      imageDisplayMode: readerImageDisplayMode,
      controlLayout: readerControlLayout,
    });
  }, [readerImageDisplayMode, readerControlLayout]);

  useEffect(() => {
    if (view !== "reader" || !selectedBook) return;
    const stage = pageStageRef.current;
    if (!stage) return;
    const observedStage = stage;

    function updateReaderViewport() {
      const bounds = observedStage.getBoundingClientRect();
      if (bounds.width <= 0 || bounds.height <= 0) return;
      setReaderViewport((current) => {
        const next = { width: Math.round(bounds.width), height: Math.round(bounds.height) };
        return current.width === next.width && current.height === next.height ? current : next;
      });
    }

    updateReaderViewport();
    const observer = typeof ResizeObserver === "undefined" ? null : new ResizeObserver(updateReaderViewport);
    observer?.observe(observedStage);
    window.addEventListener("resize", updateReaderViewport);
    return () => {
      observer?.disconnect();
      window.removeEventListener("resize", updateReaderViewport);
    };
  }, [view, selectedBook?.id, readerFullscreen]);

  useEffect(() => {
    pageSpreadRef.current?.scrollTo({ top: 0, left: 0 });
  }, [selectedBook?.id, displayedPageIndex, readerImageDisplayMode]);

  useEffect(() => {
    const value = query.trim();
    if (value.length < 2 || view !== "library") {
      setGlobalBooks([]);
      setGlobalSearchLoading(false);
      return;
    }
    let cancelled = false;
    setGlobalSearchLoading(true);
    const timer = window.setTimeout(() => {
      api.search(value, 12)
        .then((result) => {
          if (!cancelled) {
            setGlobalBooks(result.books ?? []);
          }
        })
        .catch((error) => {
          if (!cancelled) {
            setStatus(error instanceof Error ? error.message : "Search failed");
            setGlobalBooks([]);
          }
        })
        .finally(() => {
          if (!cancelled) {
            setGlobalSearchLoading(false);
          }
        });
    }, 220);
    return () => {
      cancelled = true;
      window.clearTimeout(timer);
    };
  }, [query, view]);

  useEffect(() => {
    if (!selectedBook) {
      setPrivateDraft(emptyPrivateState());
      return;
    }
    setPrivateDraft(privateStateFromBook(selectedBook));
    setBookDetailsOpen(false);
  }, [selectedBook]);

  useEffect(() => {
    setLibraryExcludeDrafts((current) => {
      const next: Record<number, string> = {};
      for (const library of libraries) {
        next[library.id] = current[library.id] ?? (library.excludePatterns ?? []).join("\n");
      }
      return next;
    });
  }, [libraries]);

  useEffect(() => {
    if (view !== "game-curation" || gameCatalogTask?.status !== "running") return;
    const timer = window.setInterval(async () => {
      try {
        const task = await api.gameCurationTask();
        setGameCatalogTask(task);
        if (task.status !== "running") {
          await refreshGameCuration(gameCurationState);
        }
      } catch {
        // Keep the current task snapshot; the next poll can recover.
      }
    }, 1500);
    return () => window.clearInterval(timer);
  }, [view, gameCatalogTask?.status, gameCurationState]);

  async function submitAuth(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const token = authInput.trim();
    if (!token) return;
    setAuthError("");
    setActiveTask("Unlocking library");
    try {
      await api.authCheck(token);
      setAuthToken(token);
      setAuthRequired(false);
      setAuthInput("");
      setStatus("Ready");
      await refreshAll(true);
    } catch (error) {
      clearAuthToken();
      setAuthError(error instanceof Error ? error.message : "Invalid access token");
    } finally {
      setActiveTask(null);
      setAuthChecked(true);
    }
  }

  async function submitSetup(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const token = setupToken.trim();
    if (!setupPath.trim() && !setupStatus?.hasLibraries) return;
    if (!setupStatus?.authEnabled && !token) {
      setSetupError("Access token is required");
      return;
    }
    setSetupError("");
    setActiveTask("Initializing FolioSpace Library");
    try {
      if (setupStatus?.authEnabled && token) {
        setAuthToken(token);
      }
      await api.setupInitialize({
        token: setupStatus?.authEnabled ? "" : token,
        name: setupName,
        rootPath: setupPath,
        assetType: setupAssetType,
        excludePatterns: parseExcludePatterns(defaultExcludePatternsText()),
        scanWorkers: setupScanWorkers,
        gameCatalog: setupGameCatalog,
      });
      if (!setupStatus?.authEnabled) {
        setAuthToken(token);
      }
      setSetupRequired(false);
      setAuthRequired(false);
      setAuthEnabled(true);
      setSetupToken("");
      setStatus("Ready");
      await refreshAll(true);
    } catch (error) {
      if (setupStatus?.authEnabled) {
        clearAuthToken();
      }
      setSetupError(error instanceof Error ? error.message : "Setup failed");
    } finally {
      setAuthChecked(true);
      setActiveTask(null);
    }
  }

  async function saveScanSettings() {
    const nextWorkers = clampScanWorkers(scanWorkerDraft);
    setScanSettingsSaving(true);
    try {
      const saved = await api.saveScanSettings({ scanWorkers: nextWorkers });
      setScanSettings(saved);
      setScanWorkerDraft(saved.scanWorkers);
      setStatus(t.scanWorkersSaved(saved.scanWorkers));
    } catch (error) {
      handleAPIError(error);
    } finally {
      setScanSettingsSaving(false);
    }
  }

  function lockApp() {
    api.authLogout().catch(() => undefined);
    clearAuthToken();
    setAuthRequired(true);
    setAuthInput("");
    setStatus("Authentication required");
  }

  function handleAPIError(error: unknown) {
    if (isUnauthorized(error)) {
      lockApp();
      return;
    }
    setStatus(error instanceof Error ? error.message : "Request failed");
  }

  const activeScan = jobs.find((job) => isActiveScanStatus(job.status)) ?? null;
  const quickScanLibrary = libraries.find((item) => item.id === quickScanLibraryId) ?? libraries[0] ?? null;
  const quickScanTargetPath = quickScanLibrary ? normalizeQuickScanTarget(quickScanLibrary, quickScanPath) : "";
  const recentScanTargetPath = quickScanLibrary ? recentScanTargetLabel(normalizeQuickScanTarget(quickScanLibrary, quickScanPath) || quickScanLibrary.rootPath, recentScanLimit) : "";
  const activeQuickScanJob = quickScanTargetPath
    ? jobs.find((job) => job.libraryId === quickScanLibrary?.id && job.targetPath === quickScanTargetPath && isActiveScanStatus(job.status)) ?? null
    : null;
  const activeRecentScanJob = recentScanTargetPath
    ? jobs.find((job) => job.libraryId === quickScanLibrary?.id && job.targetPath === recentScanTargetPath && isActiveScanStatus(job.status)) ?? null
    : null;

  useEffect(() => {
    if (quickScanLibraryId === 0 && libraries.length > 0) {
      setQuickScanLibraryId(libraries[0].id);
    }
  }, [quickScanLibraryId, libraries]);

  useEffect(() => {
    if (!activeScan) return;

    setNowTick(Date.now());
    const timer = window.setInterval(() => {
      setNowTick(Date.now());
    }, 1000);

    return () => window.clearInterval(timer);
  }, [activeScan?.id]);

  useEffect(() => {
    if (!activeScan) return;

    let cancelled = false;
    let timer: number | undefined;
    const poll = async () => {
      try {
        const nextJobs = await refreshJobs();
        if (cancelled) return;
        const current = nextJobs.find((job) => job.id === activeScan.id);
        if (!current || !isActiveScanStatus(current.status)) {
          void refreshAll().catch(handleAPIError);
          void loadCollectionsPage(0, true);
          return;
        }
      } catch (error) {
        if (!cancelled) {
          handleAPIError(error);
        }
      }
      if (!cancelled) {
        timer = window.setTimeout(poll, 1500);
      }
    };
    timer = window.setTimeout(poll, 1500);
    return () => {
      cancelled = true;
      if (timer) window.clearTimeout(timer);
    };
  }, [activeScan?.id]);

  useEffect(() => {
    if (view !== "reader" && readerProgressSessions.current.current) {
      void finishReaderSession().then((intent) => {
        if (intent !== null && intent === readerOpenIntent.current) {
          readerTransition.current = false;
          setActiveTask(null);
        }
      });
    }
  }, [view]);

  // Only explicit navigation makes a session dirty. Layout, restoration and
  // metadata changes can finish a pending save, but cannot create one.
  useEffect(() => {
    if (view !== "reader" || !selectedBook || readerLoadState !== "ready") return;
    const sessions = readerProgressSessions.current;
    if (!sessions.canSave(sessions.current, selectedBook.id, getActiveProfileId())) return;
    const isWebtoon = selectedBook.format !== "epub" && selectedBook.format !== "pdf" && readerPageMode === "webtoon";
    if (isWebtoon && (!webtoonPosition || !webtoonUserActivated.current)) return;
    if (selectedBook.format !== "epub" && !isWebtoon && suppressPagedProgressSave.current) {
      suppressPagedProgressSave.current = false;
      return;
    }
    const timer = window.setTimeout(() => { void savePendingReaderProgress(); }, isWebtoon ? 650 : 450);
    return () => window.clearTimeout(timer);
  }, [view, selectedBook, pageIndex, pages.length, pdfPageCount, readerPageMode, readerLoadState, webtoonPosition, webtoonProgress, epubPagePosition, epubPageCount]);

  function savePendingReaderProgress(): Promise<void> {
    const sessions = readerProgressSessions.current;
    const session = sessions.current;
    if (!session) return Promise.resolve();
    if (!selectedBook || (selectedBook.format === "epub" && readerLoadState !== "ready") || !sessions.canSave(session, selectedBook.id, getActiveProfileId())) return sessions.whenIdle(session);
    const book = selectedBook;
    const isEpub = book.format === "epub";
    const isWebtoon = !isEpub && book.format !== "pdf" && readerPageMode === "webtoon";
    if (isWebtoon && (!webtoonPosition || !webtoonUserActivated.current)) return sessions.whenIdle(session);
    const position = isWebtoon ? webtoonPosition : null;
    const totalPages = book.format === "pdf" ? pdfPageCount : pages.length;
    const index = position?.pageIndex ?? pageIndex;
    const fraction = position?.documentProgress ?? (isEpub
      ? epubPageCount > 1 ? epubPagePosition / (epubPageCount - 1) : 0
      : totalPages > 1 ? pageIndex / (totalPages - 1) : 0);
    const locator = position ? `webtoon:${fraction}` : isEpub ? String(epubPagePosition) : "";
    // Consume before queuing: a later user action must remain dirty while this
    // snapshot is in flight. Saves for the same book/profile run in order.
    if (!sessions.consume(session)) return sessions.whenIdle(session);
    const revision = session.revision;
    return sessions.enqueueSave(session, async () => {
      if (getActiveProfileId() !== session.profileId) return;
      try {
        if (position) {
          try {
            await api.saveWebtoonReadingPosition(book.id, position);
          } catch (error) {
            if (!sessions.isCurrent(session) || getActiveProfileId() !== session.profileId) throw error;
            await api.progressDetail(book.id, index, locator, fraction);
          }
        } else {
          await api.progressDetail(book.id, index, locator, fraction);
        }
        if (sessions.isCurrent(session) && getActiveProfileId() === session.profileId) updateReadingShelf(book, index, fraction, locator);
      } catch {
        sessions.restoreDirtyAfterFailure(session, revision);
      }
    });
  }

  async function finishReaderSession() {
    const intent = ++readerOpenIntent.current;
    readerTransition.current = true;
    const sessions = readerProgressSessions.current;
    const session = sessions.current;
    await savePendingReaderProgress();
    if (session) await sessions.whenIdle(session);
    if (intent !== readerOpenIntent.current) return null;
    if (sessions.isCurrent(session)) sessions.invalidate();
    return intent;
  }

  async function scan(library: Library) {
    const existingJob = jobs.find((job) => job.libraryId === library.id && job.targetPath === normalizeQuickScanTarget(library, library.rootPath) && isActiveScanStatus(job.status));
    if (existingJob) {
      setSelectedJob(existingJob);
      setStatus(t.quickScanAlreadyRunning(existingJob.id));
      return;
    }
    setStatus(`Scanning ${library.rootPath}`);
    setActiveTask("Scanning library");
    try {
      const job = await api.scan(library.id);
      setStatus(`Scan queued: job #${job.id}`);
      setJobs((items) => upsertScanJob(items, job));
    } finally {
      setActiveTask(null);
    }
  }

  async function quickScan() {
    const library = quickScanLibrary;
    const path = quickScanPath.trim();
    if (!library || !path) return;
    if (activeQuickScanJob) {
      setSelectedJob(activeQuickScanJob);
      setStatus(t.quickScanAlreadyRunning(activeQuickScanJob.id));
      return;
    }
    setStatus(t.quickScanStarting(path));
    setQuickScanRunning(true);
    setActiveTask(t.quickScan);
    try {
      const job = await api.scan(library.id, path);
      setStatus(t.quickScanQueued(job.id));
      setJobs((items) => upsertScanJob(items, job));
    } catch (error) {
      handleAPIError(error);
    } finally {
      setQuickScanRunning(false);
      setActiveTask(null);
    }
  }

  async function recentScan() {
    const library = quickScanLibrary;
    if (!library) return;
    if (activeRecentScanJob) {
      setSelectedJob(activeRecentScanJob);
      setStatus(t.quickScanAlreadyRunning(activeRecentScanJob.id));
      return;
    }
    const path = quickScanPath.trim();
    setStatus(t.recentScanStarting(path || library.rootPath, recentScanLimit));
    setRecentScanRunning(true);
    setActiveTask(t.recentScan);
    try {
      const job = await api.scan(library.id, { path, mode: "recent", recentLimit: recentScanLimit });
      setStatus(t.recentScanQueued(job.id));
      setJobs((items) => upsertScanJob(items, job));
    } catch (error) {
      handleAPIError(error);
    } finally {
      setRecentScanRunning(false);
      setActiveTask(null);
    }
  }

  async function controlJob(job: ScanJob, action: "pause" | "cancel" | "resume") {
    setActiveTask(`${action} job #${job.id}`);
    try {
      const updated =
        action === "pause"
          ? await api.pauseJob(job.id)
          : action === "cancel"
            ? await api.cancelJob(job.id)
            : await api.resumeJob(job.id);
      setSelectedJob(updated);
      setJobs((items) => upsertScanJob(items, updated));
      setStatus(`Job #${job.id}: ${action}`);
      await openJob(updated);
    } catch (error) {
      handleAPIError(error);
    } finally {
      setActiveTask(null);
    }
  }

  async function refreshThumbnailWorkerStatus() {
    try {
      setThumbnailWorkerStatus(await api.thumbnailWorkerStatus({ detail: "full", timeoutMs: 15_000 }));
    } catch (error) {
      handleAPIError(error);
    }
  }

  async function controlThumbnailWorker(action: "pause" | "resume" | "cancel" | "cleanupOrphans") {
    setThumbnailWorkerBusy(true);
    setActiveTask(`${action} thumbnail worker`);
    try {
      const nextStatus =
        action === "pause"
          ? await api.pauseThumbnailWorker()
          : action === "resume"
            ? await api.resumeThumbnailWorker()
            : action === "cancel"
              ? await api.cancelThumbnailJobs()
              : await api.cleanupThumbnailOrphans();
      setThumbnailWorkerStatus(previous => mergeThumbnailStatus(previous, nextStatus));
      setStatus(`${t.thumbnailWorker}: ${jobStatusLabel(nextStatus.status, locale)}`);
    } catch (error) {
      handleAPIError(error);
    } finally {
      setThumbnailWorkerBusy(false);
      setActiveTask(null);
    }
  }

  async function deleteLibrary(library: Library) {
    const confirmed = window.confirm(`Remove "${library.name}" from FolioSpace Library? Files on disk will not be deleted.`);
    if (!confirmed) return;

    setActiveTask(`Removing ${library.name}`);
    try {
      await api.deleteLibrary(library.id);
      setStatus(`Library removed: ${library.rootPath}`);
      setSelectedSeries(null);
      setBooks([]);
      setBookTotal(0);
      setBookHasMore(false);
      await refreshAll();
      await loadCollectionsPage(0, true);
    } catch (error) {
      setStatus(error instanceof Error ? error.message : "Failed to remove library");
    } finally {
      setActiveTask(null);
    }
  }

  async function addLibrary(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    setActiveTask("Adding library");
    try {
      const library = await api.createLibrary(newLibraryName, newLibraryPath, newLibraryAssetType, parseExcludePatterns(newLibraryExcludes));
      setStatus(`Library added: ${library.rootPath}`);
      setNewLibraryName("");
      setNewLibraryPath("");
      setNewLibraryAssetType("mixed");
      setNewLibraryExcludes(defaultExcludePatternsText());
      await refreshAll();
      await loadCollectionsPage(0, true);
    } catch (error) {
      setStatus(error instanceof Error ? error.message : "Failed to add library");
    } finally {
      setActiveTask(null);
    }
  }

  async function saveLibraryExcludes(library: Library) {
    setActiveTask(`Updating excludes for ${library.name}`);
    try {
      const updated = await api.updateLibraryExcludes(library.id, parseExcludePatterns(libraryExcludeDrafts[library.id] ?? ""));
      setLibraries((items) => items.map((item) => (item.id === updated.id ? updated : item)));
      setStatus(`${t.excludePatternsSaved}: ${library.name}`);
    } catch (error) {
      setStatus(error instanceof Error ? error.message : "Failed to update exclude patterns");
    } finally {
      setActiveTask(null);
    }
  }

  async function openDirectoryPicker(path = newLibraryPath || "/") {
    setDirectoryPickerOpen(true);
    await loadDirectory(path);
  }

  async function loadDirectory(path: string) {
    setDirectoryPickerLoading(true);
    setDirectoryPickerError("");
    try {
      setDirectoryListing(await api.directories(path));
    } catch (error) {
      setDirectoryPickerError(error instanceof Error ? error.message : "Failed to load directory");
    } finally {
      setDirectoryPickerLoading(false);
    }
  }

  function selectDirectory(path: string) {
    setNewLibraryPath(path);
    if (!newLibraryName.trim()) {
      const name = path.split("/").filter(Boolean).pop();
      if (name) setNewLibraryName(name);
    }
    setDirectoryPickerOpen(false);
  }

  function selectSetupRoot(root: DirectoryEntry) {
    setSetupPath(root.path);
    if (!setupName.trim()) {
      setSetupName(root.name);
    }
  }

  async function openJob(job: ScanJob) {
    setActiveTask(`Loading job #${job.id}`);
    setSelectedJob(job);
    try {
      const [events, scopedErrors] = await Promise.all([api.jobEvents(job.id), api.jobErrors(job.id)]);
      setJobEvents(events);
      setJobErrors(scopedErrors);
    } finally {
      setActiveTask(null);
    }
  }

  function openSeries(item: Series, format = "") {
    setVolumeFormat(format);
    setStatus(`Loading ${item.title}`);
    const isSameSeries = selectedSeries?.id === item.id;
    setView("library");
    setSelectedSeries(item);
    setQuery("");
    setBooks([]);
    setBookTotal(0);
    setBookHasMore(false);
    if (isSameSeries && format === volumeFormat) {
      void loadBooksPage(item, 0, true, "");
    }
  }

  function scrollCollectionContentIntoView() {
    const scroll = (behavior: ScrollBehavior) => {
      const node = collectionContentRef.current;
      if (!node) return;
      const targetTop = Math.max(0, node.getBoundingClientRect().top + window.scrollY - 12);
      window.scrollTo({ top: targetTop, behavior });
    };
    window.requestAnimationFrame(() => {
      window.requestAnimationFrame(() => scroll("smooth"));
    });
    window.setTimeout(() => scroll("auto"), 300);
  }

  const loadBooksPage = useCallback(
    async (seriesItem: Series, offset: number, reset: boolean, queryOverride?: string) => {
      const requestID = ++bookListRequest.current;
      setBookListLoading(true);
      try {
        const page = await api.booksPage(seriesItem.id, {
          limit: bookPageSize,
          offset,
          q: queryOverride ?? query.trim(),
          sort: bookSort,
          format: volumeFormat,
        });
        if (requestID !== bookListRequest.current) return;
        const pageItems = page.items ?? [];
        setBooks((currentBooks) => {
          const nextBooks = reset ? pageItems : [...currentBooks, ...pageItems];
          const seen = new Set<number>();
          return nextBooks.filter((book) => {
            if (seen.has(book.id)) return false;
            seen.add(book.id);
            return true;
          });
        });
        setBookTotal(page.total);
        setBookHasMore(page.hasMore);
        setStatus("Ready");
        if (reset && offset === 0) {
          scrollCollectionContentIntoView();
        }
      } catch (error) {
        if (requestID !== bookListRequest.current) return;
        setStatus(error instanceof Error ? error.message : "Failed to load volumes");
      } finally {
        if (requestID === bookListRequest.current) {
          setBookListLoading(false);
        }
      }
    },
    [bookSort, query, volumeFormat],
  );

  useEffect(() => {
    if (!selectedSeries) return;
    setBooks([]);
    setBookTotal(0);
    setBookHasMore(false);
    void loadBooksPage(selectedSeries, 0, true);
  }, [loadBooksPage, selectedSeries]);

  function resetProfileScopedViewState() {
    ++readerOpenIntent.current;
    readerTransition.current = false;
    readerProgressSessions.current.invalidate();
    setView("library");
    setSelectedBook(null);
    setSelectedVideo(null);
    setVideoTranscodeStatus(null);
    setVideoTranscodeQueueStatus(null);
    setPages([]);
    setEpubManifest(null);
    setEpubNavigation(null);
    setEpubReturnStack([]);
    setBookDetailsOpen(false);
    setPrivateDraft(emptyPrivateState());
    setPageIndex(0);
    setDisplayedPageIndex(0);
    setEpubPagePosition(0);
    setEpubPageCount(1);
    setPdfPageCount(1);
    setWebtoonProgress(0);
    setWebtoonPosition(null);
    setWebtoonRestorePosition(null);
    webtoonRestoring.current = false;
    webtoonUserActivated.current = false;
    webtoonUserScrollUntil.current = 0;
    suppressPagedProgressSave.current = false;
    epubChapterOpenPosition.current = "start";
    setReaderImageSizes({});
    setEpubTocOpen(false);
    setReaderLoadState("idle");
    setBooks([]);
    setBookTotal(0);
    setBookHasMore(false);
    setContinueBooks([]);
    setRecentBooks([]);
    setFavoriteBooks([]);
    setWantBooks([]);
    setGlobalBooks([]);
  }

  async function leaveProfileScopedSurface(expectedReaderIntent?: number) {
    try {
      if (document.fullscreenElement) {
        await document.exitFullscreen();
      }
    } catch {
      // The profile switch still needs to continue and return to Home.
    }
    if (expectedReaderIntent !== undefined && expectedReaderIntent !== readerOpenIntent.current) return;
    setReaderFullscreen(false);
    resetProfileScopedViewState();
  }

  async function reloadSelectedSeries() {
    if (!selectedSeries) return;
    await loadBooksPage(selectedSeries, 0, true);
  }

  async function switchProfile(profileID: number) {
    if (!profileID || profileID === activeProfileId || profileSaving) return;
    const targetProfile = profiles.find((profile) => profile.id === profileID) ?? null;
    setProfileMenuOpen(false);
    setProfileSaving(true);
    const intent = await finishReaderSession();
    if (intent === null) {
      setProfileSaving(false);
      return;
    }
    persistActiveProfileId(profileID);
    setActiveProfileId(profileID);
    await leaveProfileScopedSurface(intent);
    setStatus(t.profileSwitching);
    try {
      await refreshAll(true);
      await reloadSelectedSeries();
      setStatus(t.profileSwitched(targetProfile?.name ?? t.defaultProfile));
    } catch (error) {
      handleAPIError(error);
    } finally {
      setProfileSaving(false);
    }
  }

  async function createProfile() {
    const name = window.prompt(t.createProfilePrompt, "");
    const trimmedName = name?.trim();
    if (!trimmedName) return;
    setProfileSaving(true);
    try {
      const preset = profilePresetForIndex(profiles.length);
      const profile = await api.createProfile(trimmedName, preset.avatar, preset.color);
      const intent = await finishReaderSession();
      if (intent === null) return;
      persistActiveProfileId(profile.id);
      setActiveProfileId(profile.id);
      await leaveProfileScopedSurface(intent);
      await refreshAll(true);
      await reloadSelectedSeries();
      setStatus(t.profileCreated(profile.name));
    } catch (error) {
      handleAPIError(error);
    } finally {
      setProfileSaving(false);
    }
  }

  async function renameActiveProfile() {
    if (!activeProfile || profileSaving) return;
    const name = window.prompt(t.renameProfilePrompt(activeProfile.name), activeProfile.name);
    const trimmedName = name?.trim();
    if (!trimmedName || trimmedName === activeProfile.name) return;
    setProfileSaving(true);
    try {
      const profile = await api.renameProfile(activeProfile.id, trimmedName);
      setProfiles((items) => items.map((item) => item.id === profile.id ? profile : item));
      setStatus(t.profileRenamed(profile.name));
    } catch (error) {
      handleAPIError(error);
    } finally {
      setProfileSaving(false);
    }
  }

  async function updateActiveProfileStyle(avatar: string, color: string) {
    if (!activeProfile || profileSaving) return;
    setProfileSaving(true);
    try {
      const profile = await api.updateProfile(activeProfile.id, { name: activeProfile.name, avatar, color });
      setProfiles((items) => items.map((item) => item.id === profile.id ? profile : item));
      setStatus(t.profileStyled(profile.name));
    } catch (error) {
      handleAPIError(error);
    } finally {
      setProfileSaving(false);
    }
  }

  useEffect(() => {
    if (!selectedVideo) return;
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key === "Escape") {
        setSelectedVideo(null);
      }
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [selectedVideo]);

  useEffect(() => {
    previousVideoTranscodeStatus.current = "";
    setVideoTranscodeStatus(null);
    setVideoTranscodeQueueStatus(null);
    if (view !== "videos" || !selectedVideo || selectedVideo.playbackMode !== "hls") {
      return;
    }
    let cancelled = false;
    let timer: number | undefined;

    const poll = async () => {
      try {
        const [nextStatus, nextQueueStatus] = await Promise.all([
          api.videoTranscodeStatus(selectedVideo.id),
          api.videoTranscodeQueueStatus(),
        ]);
        if (cancelled) return;
        const previousStatus = previousVideoTranscodeStatus.current;
        previousVideoTranscodeStatus.current = nextStatus.status;
        setVideoTranscodeStatus(nextStatus);
        setVideoTranscodeQueueStatus(nextQueueStatus);
        if (nextStatus.status === "ready" && previousStatus && previousStatus !== "ready") {
          setVideoPlaybackReloadKey((key) => key + 1);
        }
        if (nextStatus.status !== "ready" && nextStatus.status !== "failed") {
          timer = window.setTimeout(poll, 2000);
        }
      } catch (error) {
        if (!cancelled) {
          setVideoTranscodeStatus({
            videoId: selectedVideo.id,
            status: "failed",
            message: error instanceof Error ? error.message : t.videoTranscodeStatusFailed,
            segmentCount: 0,
          });
        }
      }
    };

    void poll();
    return () => {
      cancelled = true;
      if (timer) window.clearTimeout(timer);
    };
  }, [selectedVideo, t.videoTranscodeStatusFailed, view]);

  useEffect(() => {
    if (view !== "videos" || !selectedVideo || !videoPlayerRef.current) return;
    const player = videoPlayerRef.current;
    const source = videoPlaybackSource(selectedVideo);
    if (!source) return;
    let disposed = false;
    let hls: { destroy: () => void; loadSource: (source: string) => void; attachMedia: (media: HTMLMediaElement) => void } | null = null;
    player.removeAttribute("src");
    if (selectedVideo.playbackMode === "hls") {
      if (player.canPlayType("application/vnd.apple.mpegurl")) {
        player.src = source;
        player.load();
      } else {
        void import("hls.js").then(({ default: Hls }) => {
          if (disposed) return;
          if (Hls.isSupported()) {
            hls = new Hls({ enableWorker: true });
            hls.loadSource(source);
            hls.attachMedia(player);
          } else {
            player.src = source;
            player.load();
          }
        });
      }
    } else {
      player.src = source;
      player.load();
    }
    return () => {
      disposed = true;
      hls?.destroy();
    };
  }, [selectedVideo, videoPlaybackReloadKey, view]);

  useEffect(() => {
    const node = bookLoadMoreRef.current;
    if (!node || !selectedSeries || !bookHasMore || bookListLoading) return;
    const observer = new IntersectionObserver(
      (entries) => {
        if (entries.some((entry) => entry.isIntersecting)) {
          void loadBooksPage(selectedSeries, books.length, false);
        }
      },
      { rootMargin: "220px 0px" },
    );
    observer.observe(node);
    return () => observer.disconnect();
  }, [bookHasMore, bookListLoading, books.length, loadBooksPage, selectedSeries]);

  useEffect(() => {
    const node = collectionLoadMoreRef.current;
    if (!node || view !== "library" || !collectionHasMore || collectionLoading) return;
    const observer = new IntersectionObserver(
      (entries) => {
        if (entries.some((entry) => entry.isIntersecting)) {
          void loadCollectionsPage(series.length, false);
        }
      },
      { root: collectionSectionsRef.current, rootMargin: "240px 0px" },
    );
    observer.observe(node);
    return () => observer.disconnect();
  }, [collectionHasMore, collectionLoading, loadCollectionsPage, series.length, view]);

  useEffect(() => {
    if (view !== "jobs" || authRequired) return;
    let cancelled = false;
    const refresh = async () => {
      try {
        const nextStatus = await api.thumbnailWorkerStatus({ timeoutMs: 4_000 });
        if (!cancelled) setThumbnailWorkerStatus(previous => mergeThumbnailStatus(previous, nextStatus));
      } catch (error) {
        if (!cancelled) setStatus(error instanceof Error ? error.message : "Failed to load thumbnail worker");
      }
    };
    void refresh();
    const timer = window.setInterval(refresh, 2500);
    return () => {
      cancelled = true;
      window.clearInterval(timer);
    };
  }, [authRequired, view]);

  async function openBook(book: Book) {
    if (book.fileErrorCode) {
      setStatus(bookFileIssueReason(book.fileErrorCode, locale));
      await openErrorsView();
      return;
    }
    const intent = ++readerOpenIntent.current;
    readerTransition.current = true;
    const sessions = readerProgressSessions.current;
    const previousSession = sessions.current;
    setActiveTask(`Opening ${book.title}`);
    await savePendingReaderProgress();
    if (previousSession) await sessions.whenIdle(previousSession);
    if (intent !== readerOpenIntent.current) return;
    const session = sessions.start(book.id, getActiveProfileId());
    const isCurrentOpen = () => sessions.isCurrent(session) && intent === readerOpenIntent.current && getActiveProfileId() === session.profileId;
    const isComic = book.format !== "epub" && book.format !== "pdf";
    const spreadPreferenceKey = isComic ? comicSpreadPreferenceKey(session.profileId, book.id) : null;
    setComicSpreadShifted(spreadPreferenceKey !== null && readLocalStorage(spreadPreferenceKey) === "1");
    const directionPreferenceKey = isComic ? comicDirectionPreferenceKey(session.profileId, book.id) : null;
    setComicDirection(comicReadingDirection(directionPreferenceKey ? readLocalStorage(directionPreferenceKey) : null));
    // Do not interpret the other book's page list with this book's alignment.
    if (isComic) setPages([]);
    setSelectedBook(book);
    setView("reader");
    setEpubManifest(null);
    setEpubNavigation(null);
    setEpubReturnStack([]);
    setPageIndex(0);
    setDisplayedPageIndex(0);
    setEpubPagePosition(0);
    setEpubPageCount(1);
    setPdfPageCount(1);
    setWebtoonProgress(0);
    setWebtoonPosition(null);
    setWebtoonRestorePosition(null);
    webtoonRestoring.current = false;
    webtoonUserActivated.current = false;
    webtoonUserScrollUntil.current = 0;
    suppressPagedProgressSave.current = false;
    setReaderImageSizes({});
    setEpubTocOpen(false);
    setComicTocOpen(false);
    setComicChapters([]);
    setReaderLoadState("loading");
    try {
      await nextFrame();
      if (!isCurrentOpen()) return;
      const nextPages = await api.pages(book.id);
      if (!isCurrentOpen()) return;
      if (!isComic) setPages(nextPages);
      if (book.format === "epub") {
        const [manifestResult, progressResult] = await Promise.allSettled([api.epubManifest(book.id), api.readProgress(book.id)]);
        if (!isCurrentOpen()) return;
        if (progressResult.status === "rejected") throw progressResult.reason;
        const manifest = manifestResult.status === "fulfilled" ? manifestResult.value : fallbackEpubManifest(book, nextPages);
        const restored = resolveEpubProgress(progressResult.value, manifest);
        epubRestorePosition.current = restored.locatorKind === "page" ? restored.pagePosition : null;
        epubChapterOpenPosition.current = "start";
        setEpubManifest(manifest);
        setPageIndex(restored.chapterIndex);
        setDisplayedPageIndex(restored.chapterIndex);
        setEpubPagePosition(restored.pagePosition);
        if (restored.fragment) {
          setEpubNavigation({ id: ++epubNavigationSequence.current, pageIndex: restored.chapterIndex, fragment: restored.fragment });
        }
        if (manifestResult.status === "rejected") {
          setStatus(`EPUB metadata fallback: ${manifestResult.reason instanceof Error ? manifestResult.reason.message : "manifest unavailable"}`);
        }
        setReaderLoadState("ready");
      } else {
        const format = book.sourceFormat ?? book.format;
        const chapterRequest = format === "rar" || format === "cbr" ? api.comicChapters(book.id) : Promise.resolve([]);
        const [progressResult, positionsResult, chaptersResult] = await Promise.allSettled([
          api.readProgress(book.id), api.readingPositions(book.id), chapterRequest,
        ]);
        if (!isCurrentOpen()) return;
        if (chaptersResult.status === "fulfilled") setComicChapters(chaptersResult.value);
        if (progressResult.status === "rejected") throw progressResult.reason;
        const progress = progressResult.value;
        // Publish the comic pages and restored page anchor together.
        if (isComic) setPages(nextPages);
        const candidateWebtoonPosition = book.format !== "pdf" && positionsResult.status === "fulfilled" ? positionsResult.value.positions.webtoon ?? null : null;
        const restoredWebtoonPosition = shouldRestoreWebtoonPosition(progress, candidateWebtoonPosition, readerPageMode) ? candidateWebtoonPosition : null;
        const restoredPage = book.format === "pdf" ? Math.max(0, progress.pageIndex) : Math.max(0, Math.min(progress.pageIndex, Math.max(0, nextPages.length - 1)));
        if (restoredWebtoonPosition) {
          const restoredWebtoonPage = webtoonInitialPageIndex(restoredWebtoonPosition, nextPages);
          setWebtoonPosition(restoredWebtoonPosition);
          setWebtoonRestorePosition(restoredWebtoonPosition);
          setWebtoonProgress(restoredWebtoonPosition.documentProgress);
          setPageIndex(restoredWebtoonPage);
          setDisplayedPageIndex(restoredWebtoonPage);
        } else {
          const restoredWebtoonProgress = readerPageMode === "webtoon" && book.format !== "pdf" ? readWebtoonLocator(progress.locator) : null;
          if (restoredWebtoonProgress !== null) {
            const legacyWebtoonPosition = legacyWebtoonProgressPosition(restoredWebtoonProgress, nextPages.length);
            const restoredWebtoonPage = webtoonInitialPageIndex(legacyWebtoonPosition, nextPages);
            setWebtoonProgress(restoredWebtoonProgress);
            setWebtoonPosition(legacyWebtoonPosition);
            setWebtoonRestorePosition(legacyWebtoonPosition);
            setPageIndex(restoredWebtoonPage);
            setDisplayedPageIndex(restoredWebtoonPage);
          } else {
            if (readerPageMode === "webtoon" && book.format !== "pdf") {
              const position = webtoonPositionForPage(restoredPage, nextPages);
              setWebtoonPosition(position);
              setWebtoonRestorePosition(position);
              setWebtoonProgress(position.documentProgress);
            }
            setPageIndex(restoredPage);
            setDisplayedPageIndex(restoredPage);
          }
        }
        setReaderLoadState("ready");
      }
      sessions.markReady(session);
    } catch (error) {
      if (!isCurrentOpen()) return;
      setPages([]);
      setReaderLoadState("error");
      setStatus(error instanceof Error ? error.message : `Failed to open ${book.title}`);
    } finally {
      if (sessions.isCurrent(session) && intent === readerOpenIntent.current) {
        readerTransition.current = false;
        setActiveTask(null);
      }
    }
  }

  function updateReadingShelf(book: Book, currentPage: number, progressFraction: number, progressLocator: string) {
    const updated = { ...book, currentPage, progressFraction, progressLocator, lastReadAt: new Date().toISOString() };
    setContinueBooks(items => replaceBook(items, updated).filter(isContinueReading));
    setRecentBooks(items => replaceBook(items, updated));
  }

  function mergeBookState(updatedBook: Book) {
    setSelectedBook((currentBook) => (currentBook?.id === updatedBook.id ? updatedBook : currentBook));
    setBooks((items) => replaceBook(items, updatedBook));
    setContinueBooks((items) => replaceBook(items, updatedBook).filter(isContinueReading));
    setRecentBooks((items) => replaceBook(items, updatedBook));
    setFavoriteBooks((items) => mergeShelfBook(items, updatedBook, (book) => book.favorite));
    setWantBooks((items) => mergeShelfBook(items, updatedBook, (book) => book.privateStatus === "want"));
    setGlobalBooks((items) => replaceBook(items, updatedBook));
  }

  function mergeCollectionState(updatedCollection: Series) {
    setSeries((items) => replaceSeries(items, updatedCollection));
    setSelectedSeries((current) => (current?.id === updatedCollection.id ? updatedCollection : current));
  }

  function mergeGameState(updatedGame: GameAsset) {
    setGameShelf((items) => replaceGame(items, updatedGame));
    setGameCatalog((items) => replaceGame(items, updatedGame));
  }

  async function updateCollectionState(collection: Series, patch: Partial<CollectionPrivateState>) {
    const nextState = {
      favorite: patch.favorite ?? collection.favorite,
      liked: patch.liked ?? collection.liked,
    };
    try {
      const updatedCollection = await api.collectionPrivateState(collection.id, nextState);
      mergeCollectionState({ ...updatedCollection, title: collection.title });
      setComicRevision(n => n + 1);
      setStatus(t.collectionStateSaved);
    } catch (error) {
      setStatus(error instanceof Error ? error.message : t.collectionStateFailed);
    }
  }

  async function updateGameState(game: GameAsset, patch: Partial<GamePrivateState>) {
    const nextState = {
      favorite: patch.favorite ?? game.favorite,
      liked: patch.liked ?? game.liked,
    };
    try {
      const updatedGame = await api.gamePrivateState(game.id, nextState);
      mergeGameState(updatedGame);
      setStatus(t.gameStateSaved);
    } catch (error) {
      setStatus(error instanceof Error ? error.message : t.gameStateFailed);
    }
  }

  async function addAssetToManualCollection(assetType: "book" | "game" | "video", assetId: number, title: string) {
    const collectionNames = manualCollections.map((collection) => collection.name).join(", ");
    const name = window.prompt(t.manualCollectionPrompt(title, collectionNames), manualCollections[0]?.name ?? "");
    const normalizedName = name?.trim();
    if (!normalizedName) return;
    try {
      let collection = manualCollections.find((item) => item.name.toLowerCase() === normalizedName.toLowerCase());
      if (!collection) {
        collection = await api.createManualCollection({ name: normalizedName });
      }
      await api.addManualCollectionItem(collection.id, { assetType, assetId });
      const nextCollections = await api.manualCollections();
      setManualCollections(arrayOrEmpty(nextCollections));
      setStatus(t.manualCollectionSaved(normalizedName));
    } catch (error) {
      setStatus(error instanceof Error ? error.message : t.manualCollectionFailed);
    }
  }

  async function savePrivateState() {
    if (!selectedBook) return;
    setPrivateSaving(true);
    try {
      const updatedBook = await api.privateState(selectedBook.id, {
        ...privateDraft,
        tags: normalizeDraftTags(privateDraft.tags),
      });
      mergeBookState(updatedBook);
      setStatus("Private state saved");
    } catch (error) {
      setStatus(error instanceof Error ? error.message : "Failed to save private state");
    } finally {
      setPrivateSaving(false);
    }
  }

  async function setReaderPage(book: Book, nextIndex: number) {
    if (readerTransition.current) return;
    readerProgressSessions.current.markUserChange();
    const totalPages = book.format === "pdf" ? pdfPageCount : pages.length;
    const clamped = Math.max(0, Math.min(nextIndex, Math.max(0, totalPages - 1)));
    if (book.format === "epub") {
      epubChapterOpenPosition.current = "start";
      setEpubPagePosition(0);
      setEpubPageCount(1);
    }
    if (readerPageMode === "webtoon" && book.format !== "epub" && book.format !== "pdf") {
      const position = webtoonPositionForPage(clamped, pages);
      // The target is the start of this page, including on the final page.
      position.documentProgress = clamped / Math.max(totalPages, 1);
      webtoonUserActivated.current = true;
      webtoonUserScrollUntil.current = 0;
      webtoonRestoring.current = true;
      setWebtoonPosition(position);
      setWebtoonProgress(position.documentProgress);
      setWebtoonRestorePosition(position);
      setPageIndex(clamped);
      return;
    }
    suppressPagedProgressSave.current = false;
    if (clamped !== pageIndex) {
      setReaderLoadState("loading");
    }
    setPageIndex(clamped);
  }

  function changeComicReadingDirection(value: string) {
    const session = readerProgressSessions.current.current;
    if (!hasPagedComicDirection || !selectedBook || readerTransition.current || !session?.ready
        || session.bookId !== selectedBook.id || session.profileId !== getActiveProfileId()) return;
    const direction = comicReadingDirection(value);
    setComicDirection(direction);
    const key = comicDirectionPreferenceKey(session.profileId, session.bookId);
    if (key) writeLocalStorage(key, direction);
  }

  function toggleComicSpreadAlignment() {
    const session = readerProgressSessions.current.current;
    if (!selectedBook || selectedBook.format === "epub" || selectedBook.format === "pdf" ||
        readerPageMode !== "double" || pages.length < 2 || readerTransition.current ||
        displayedPageIndex !== pageIndex || !session?.ready || session.bookId !== selectedBook.id ||
        session.profileId !== getActiveProfileId()) return;
    const next = !comicSpreadShifted;
    setComicSpreadShifted(next);
    const key = comicSpreadPreferenceKey(session.profileId, session.bookId);
    if (key) {
      if (next) writeLocalStorage(key, "1");
      else {
        try { window.localStorage.removeItem(key); } catch { /* Best-effort, like other browser-only preferences. */ }
      }
    }
  }

  function changeComicReaderPageMode(nextMode: ReaderPageMode) {
    if (readerPageMode === nextMode) return;
    if (nextMode === "webtoon" && selectedBook && selectedBook.format !== "epub" && selectedBook.format !== "pdf") {
      const currentPageKey = webtoonPageKey(pages[pageIndex]);
      const canReuseWebtoonPosition =
        webtoonPosition !== null &&
        ((currentPageKey !== "" && webtoonPosition.pageKey === currentPageKey) || webtoonPosition.pageIndex === pageIndex);
      const nextPosition = canReuseWebtoonPosition ? webtoonPosition : webtoonPositionForPage(pageIndex, pages);
      const nextPageIndex = webtoonInitialPageIndex(nextPosition, pages);
      setWebtoonPosition(nextPosition);
      setWebtoonProgress(nextPosition.documentProgress);
      setWebtoonRestorePosition(nextPosition);
      setPageIndex(nextPageIndex);
      setDisplayedPageIndex(nextPageIndex);
      webtoonRestoring.current = true;
      webtoonUserActivated.current = false;
      webtoonUserScrollUntil.current = 0;
      setReaderLoadState("ready");
    } else {
      setWebtoonRestorePosition(null);
      webtoonRestoring.current = false;
      webtoonUserScrollUntil.current = 0;
      if (nextMode !== "webtoon") {
        suppressPagedProgressSave.current = true;
      }
    }
    setReaderPageMode(nextMode);
  }

  useEffect(() => {
    if (!selectedBook || pages.length === 0 || selectedBook.format === "epub" || selectedBook.format === "pdf") return;
    if (readerPageMode === "webtoon") {
      setDisplayedPageIndex(pageIndex);
      setReaderLoadState("ready");
      return;
    }

    let cancelled = false;
    const targetIndex = pageIndex;
    setReaderLoadState("loading");

    preloadVisiblePages(selectedBook.id, targetIndex, pages.length, readerPageMode)
      .then(() => {
        if (cancelled) return;
        setDisplayedPageIndex(targetIndex);
        setReaderLoadState("ready");
        prefetchNeighborPages(selectedBook.id, targetIndex, pages.length, readerPageMode);
      })
      .catch(() => {
        if (cancelled) return;
        setReaderLoadState("error");
        setStatus(`Failed to load page ${targetIndex + 1}`);
      });

    return () => {
      cancelled = true;
    };
  }, [selectedBook?.id, pageIndex, pages.length, readerRetryKey, readerPageMode, comicSpreadShifted, readerImageDisplayMode, readerViewport.width, readerViewport.height]);

  useEffect(() => {
    if (view !== "reader" || !selectedBook || readerPageMode !== "webtoon" || selectedBook.format === "epub" || selectedBook.format === "pdf") return;
    const target = webtoonRestorePosition;
    if (target === null) return;
    let frame: number | undefined;
    const timer = window.setTimeout(() => {
      const node = webtoonRef.current;
      if (!node) return;
      const targetPageIndex = webtoonInitialPageIndex(target, pages);
      const restoreTarget = resolveWebtoonRestoreTarget({
        position: target,
        pages: collectWebtoonPageMetrics(node, pages),
        viewportHeight: node.clientHeight,
      });
      if (!restoreTarget) return;
      webtoonRestoring.current = true;
      node.scrollTo({ top: restoreTarget.scrollTop, behavior: "instant" });
      setPageIndex((value) => (value === restoreTarget.pageIndex ? value : restoreTarget.pageIndex));
      setDisplayedPageIndex((value) => (value === restoreTarget.pageIndex ? value : restoreTarget.pageIndex));
      // Position the placeholder now and re-align when the image gets its height.
      if (!isWebtoonRestoreTargetReady(node, targetPageIndex)) return;
      frame = window.requestAnimationFrame(() => {
        setWebtoonRestorePosition(null);
        webtoonRestoring.current = false;
      });
    }, 120);
    return () => {
      window.clearTimeout(timer);
      if (frame !== undefined) window.cancelAnimationFrame(frame);
    };
  }, [view, selectedBook?.id, readerPageMode, webtoonRestorePosition, pages, webtoonPageHeights]);

  useEffect(() => {
    setWebtoonPageHeights({});
  }, [selectedBook?.id, readerPageMode]);

  useEffect(() => {
    function onFullscreenChange() {
      setReaderFullscreen(document.fullscreenElement === readerRef.current);
    }

    document.addEventListener("fullscreenchange", onFullscreenChange);
    return () => document.removeEventListener("fullscreenchange", onFullscreenChange);
  }, []);

  useEffect(() => {
    if (view !== "reader" || !selectedBook) return;

    return bindReaderKeyboard(window, handleReaderKeyDown);
  }, [view, selectedBook, pageIndex, pages.length, pdfPageCount, readerPageMode, comicSpreadShifted, pagedComicDirection, readerFullscreen, epubPagePosition, epubPageCount]);

  function handleReaderKeyDown(event: KeyboardEvent) {
    const action = readerKeyboardAction(event);
    if (!action) return;
    event.preventDefault();
    if (action === "fullscreen") toggleReaderFullscreen();
    else goReaderPhysical(action);
  }

  useEffect(() => {
    if (view !== "reader" || !selectedBook) return;

    function onMouseUp(event: globalThis.MouseEvent) {
      finishReaderSwipe(event.clientX, event.clientY);
    }

    function onTouchEnd(event: globalThis.TouchEvent) {
      const touch = event.changedTouches[0];
      if (touch) {
        finishReaderSwipe(touch.clientX, touch.clientY);
      }
    }

    window.addEventListener("mouseup", onMouseUp);
    window.addEventListener("touchend", onTouchEnd);
    return () => {
      window.removeEventListener("mouseup", onMouseUp);
      window.removeEventListener("touchend", onTouchEnd);
    };
  }, [view, selectedBook, pageIndex, pages.length, pdfPageCount, readerPageMode, comicSpreadShifted, pagedComicDirection, epubPagePosition, epubPageCount]);

  function comicPageDisplayPath(bookID: number, page: Page | undefined, index: number) {
    const path = page?.displayUrl || page?.url || `/api/books/${bookID}/pages/${index}`;
    const displayMode = readerPageMode === "single" ? readerImageDisplayMode : "contain";
    const maxWidth = readerDisplayMaxWidth(
      displayMode,
      readerViewport.width,
      readerViewport.height,
      typeof window === "undefined" ? 1 : window.devicePixelRatio || 1,
    );
    return pagePathWithMaxWidth(path, maxWidth);
  }

  function preloadPage(bookID: number, index: number) {
    const src = authenticatedResourcePath(comicPageDisplayPath(bookID, pages[index], index));
    if (imageCache.current.has(src)) {
      return Promise.resolve();
    }

    return new Promise<void>((resolve, reject) => {
      const image = new Image();
      image.onload = () => {
        const decode = "decode" in image ? image.decode() : Promise.resolve();
        decode
          .catch(() => undefined)
          .then(() => {
            imageCache.current.add(src);
            resolve();
          });
      };
      image.onerror = () => reject(new Error(`Failed to load ${src}`));
      image.src = src;
    });
  }

  function preloadVisiblePages(bookID: number, index: number, total: number, mode: ReaderPageMode) {
    const visible = comicPageIndexes(index, total, mode, comicSpreadShifted);
    return Promise.all(visible.map((next) => preloadPage(bookID, next)));
  }

  function prefetchNeighborPages(bookID: number, index: number, total: number, mode: ReaderPageMode) {
    for (const turn of [1, -1] as const) {
      const next = adjacentComicAnchor(index, total, mode, comicSpreadShifted, turn);
      if (next !== null) preloadVisiblePages(bookID, next, total, mode).catch(() => undefined);
    }
  }

  function readerStep() {
    if (selectedBook?.format === "epub") return 1;
    if (readerPageMode === "webtoon") return 1;
    return readerPageMode === "double" ? 2 : 1;
  }

  function goReaderPrevious() {
    if (readerTransition.current) return;
    if (!selectedBook) return;
    if (selectedBook.format === "epub") {
      if (epubPagePosition > 0) {
        readerProgressSessions.current.markUserChange();
        epubChapterOpenPosition.current = "start";
        setEpubPagePosition((value) => Math.max(0, value - 1));
        return;
      }
      setEpubChapter(pageIndex - 1, "end");
      return;
    }
    if (readerPageMode === "webtoon" && selectedBook.format !== "pdf") {
      scrollWebtoonByPage(-1);
      return;
    }
    if (readerPageMode === "double" && selectedBook.format !== "pdf") {
      const previousOrNextSpread = adjacentComicAnchor(pageIndex, pages.length, "double", comicSpreadShifted, -1);
      if (previousOrNextSpread !== null) void setReaderPage(selectedBook, previousOrNextSpread);
      return;
    }
    setReaderPage(selectedBook, pageIndex - readerStep());
  }

  function goReaderNext() {
    if (readerTransition.current) return;
    if (!selectedBook) return;
    if (selectedBook.format === "epub") {
      if (epubPagePosition < epubPageCount - 1) {
        readerProgressSessions.current.markUserChange();
        epubChapterOpenPosition.current = "start";
        setEpubPagePosition((value) => Math.min(epubPageCount - 1, value + 1));
        return;
      }
      setEpubChapter(pageIndex + 1);
      return;
    }
    if (readerPageMode === "webtoon" && selectedBook.format !== "pdf") {
      scrollWebtoonByPage(1);
      return;
    }
    if (readerPageMode === "double" && selectedBook.format !== "pdf") {
      const previousOrNextSpread = adjacentComicAnchor(pageIndex, pages.length, "double", comicSpreadShifted, 1);
      if (previousOrNextSpread !== null) void setReaderPage(selectedBook, previousOrNextSpread);
      return;
    }
    setReaderPage(selectedBook, pageIndex + readerStep());
  }

  function setEpubChapter(nextIndex: number, openPosition: EpubChapterOpenPosition = "start") {
    if (readerTransition.current) return;
    const chapterCount = epubManifest?.spine.length || pages.length;
    if (chapterCount <= 0) return;
    const clamped = Math.max(0, Math.min(nextIndex, chapterCount - 1));
    if (clamped === pageIndex) return;
    readerProgressSessions.current.markUserChange();
    epubChapterOpenPosition.current = openPosition;
    setEpubPagePosition(0);
    setEpubPageCount(1);
    setReaderLoadState("loading");
    setPageIndex(clamped);
  }

  function scrollWebtoonByPage(direction: 1 | -1) {
    const node = webtoonRef.current;
    if (!node) return;
    markWebtoonUserScroll();
    node.scrollBy({ top: direction * Math.max(320, node.clientHeight * 0.88), behavior: "smooth" });
  }

  function markWebtoonUserScroll() {
    if (readerTransition.current) return;
    if (webtoonRestorePosition !== null) {
      setWebtoonRestorePosition(null);
      webtoonRestoring.current = false;
    }
    webtoonUserScrollUntil.current = Date.now() + 1200;
  }

  function handleWebtoonScroll() {
    if (webtoonRestoring.current || webtoonRestorePosition !== null) return;
    if (Date.now() > webtoonUserScrollUntil.current) return;
    updateWebtoonPosition(true);
  }

  function updateWebtoonPosition(userInitiated = false) {
    if (userInitiated && readerTransition.current) return;
    const node = webtoonRef.current;
    if (!node) return;
    if (webtoonRestorePosition !== null && !userInitiated) return;
    const metrics = collectWebtoonPageMetrics(node, pages);
    if (metrics.length === 0) return;
    const position = stabilizeWebtoonDocumentProgress(
      buildWebtoonPosition({
        pages: metrics,
        scrollTop: node.scrollTop,
        viewportHeight: node.clientHeight,
      }),
      webtoonPosition,
      metrics,
    );
    if (userInitiated) {
      readerProgressSessions.current.markUserChange();
      webtoonUserActivated.current = true;
      setWebtoonPosition(position);
      setPageIndex((value) => (value === position.pageIndex ? value : position.pageIndex));
      setDisplayedPageIndex((value) => (value === position.pageIndex ? value : position.pageIndex));
    }
    setWebtoonProgress(position.documentProgress);
  }

  function handleWebtoonImageSettled(event: SyntheticEvent<HTMLImageElement>, page: Page) {
    recordReaderImageSize(page, event.currentTarget);
    const height = Math.max(1, Math.ceil(event.currentTarget.getBoundingClientRect().height));
    setWebtoonPageHeights((items) => (items[page.index] === height ? items : { ...items, [page.index]: height }));
    updateWebtoonPosition();
  }

  function recordReaderImageSize(page: Page | undefined, image: HTMLImageElement) {
    if (!page || image.naturalWidth <= 0 || image.naturalHeight <= 0) return;
    const next = { width: image.naturalWidth, height: image.naturalHeight };
    setReaderImageSizes((items) => {
      const current = items[page.index];
      if (current?.width === next.width && current.height === next.height) return items;
      return { ...items, [page.index]: next };
    });
  }

  function webtoonImageFitStyle(page: Page): CSSProperties {
    if (!readerFullscreen) return {};
    const size = readerImageSizes[page.index];
    if (!size) return {};
    const fit = fullscreenImageFit({
      naturalWidth: size.width,
      naturalHeight: size.height,
      devicePixelRatio: typeof window === "undefined" ? 1 : window.devicePixelRatio || 1,
      mode: "webtoon",
    });
    return {
      "--reader-fit-width": `${fit.maxCssWidth}px`,
      "--reader-fit-height": `${fit.maxCssHeight}px`,
    } as CSSProperties;
  }

  function jumpToEpubChapter(item: EpubTocItem) {
    if (!selectedBook || !epubManifest) return;
    jumpToEpubHref(item.href, item.label, item.index);
  }

  function requestEpubNavigation(target: Omit<EpubNavigationRequest, "id">) {
    if (readerTransition.current) return;
    readerProgressSessions.current.markUserChange();
    setReaderLoadState("loading");
    epubRestorePosition.current = null;
    epubChapterOpenPosition.current = "start";
    setEpubTocOpen(false);
    if (target.pageIndex !== pageIndex) {
      setEpubPagePosition(0);
      setEpubPageCount(1);
      setReaderLoadState("loading");
    }
    setEpubNavigation({ ...target, id: ++epubNavigationSequence.current });
    setDisplayedPageIndex(target.pageIndex);
    setPageIndex(target.pageIndex);
  }

  function jumpToEpubHref(href: string, label?: string, fallbackIndex?: number, rememberPosition = false) {
    if (readerTransition.current) return;
    if (!epubManifest) return;
    const index = resolveEpubHrefIndex(epubManifest, href, fallbackIndex);
    if (index === null) {
      setStatus(t.epubLinkUnavailable);
      return;
    }
    if (rememberPosition) {
      setEpubReturnStack((items) => [...items.slice(-31), { pageIndex, pagePosition: epubPagePosition }]);
    }
    requestEpubNavigation({ pageIndex: index, fragment: epubFragment(href) });
    setStatus(`Opening ${label || href}`);
  }

  function returnFromEpubLink() {
    if (readerTransition.current) return;
    const target = epubReturnStack[epubReturnStack.length - 1];
    if (!target) return;
    setEpubReturnStack((items) => items.slice(0, -1));
    requestEpubNavigation(target);
  }

  async function returnToLibrary() {
    const intent = await finishReaderSession();
    if (intent === null) return;
    try {
      if (document.fullscreenElement) {
        await document.exitFullscreen();
      }
    } catch (error) {
      setStatus(error instanceof Error ? `Fullscreen unavailable: ${error.message}` : "Fullscreen unavailable");
    } finally {
      if (intent === readerOpenIntent.current) {
        readerTransition.current = false;
        setActiveTask(null);
        setReaderFullscreen(false);
        setView("library");
      }
    }
  }

  async function toggleReaderFullscreen() {
    if (!readerRef.current) return;
    try {
      if (document.fullscreenElement === readerRef.current) {
        await document.exitFullscreen();
        setReaderFullscreen(false);
        return;
      }
      if (readerFullscreen) {
        setReaderFullscreen(false);
        return;
      }
      if (readerRef.current.requestFullscreen) {
        await readerRef.current.requestFullscreen();
        setReaderFullscreen(true);
      } else {
        setReaderFullscreen(true);
      }
    } catch (error) {
      setReaderFullscreen((value) => !value);
      setStatus(error instanceof Error ? `Using in-app fullscreen: ${error.message}` : "Using in-app fullscreen");
    }
  }

  function startReaderSwipe(x: number, y: number) {
    swipeStart.current = { x, y };
  }

  function goReaderPhysical(action: "previous" | "next") {
    if (comicDirectionalAction(action, pagedComicDirection) === "previous") goReaderPrevious();
    else goReaderNext();
  }

  function finishReaderSwipe(x: number, y: number) {
    const start = swipeStart.current;
    swipeStart.current = null;
    if (!start) return;

    const deltaX = x - start.x;
    const deltaY = y - start.y;
    if (Math.abs(deltaX) < 48 || Math.abs(deltaX) < Math.abs(deltaY) * 1.2) return;

    goReaderPhysical(deltaX < 0 ? "next" : "previous");
  }

  function handleReaderMouseDown(event: MouseEvent<HTMLDivElement>) {
    startReaderSwipe(event.clientX, event.clientY);
  }

  function handleReaderTouchStart(event: TouchEvent<HTMLDivElement>) {
    const touch = event.changedTouches[0];
    if (touch) {
      startReaderSwipe(touch.clientX, touch.clientY);
    }
  }

  const filteredSeries = useMemo(() => {
    const value = query.trim().toLowerCase();
    return series.filter((item) => isReadingOrGameCollection(item, libraries) && (!value || item.title.toLowerCase().includes(value)));
  }, [query, series, libraries]);
  const sortedSeries = useMemo(() => {
    return [...filteredSeries].sort((left, right) => compareCollections(left, right, collectionSort, collectionSortDirection));
  }, [collectionSort, collectionSortDirection, filteredSeries]);
  const collectionSections = useMemo(() => {
    const sections = [
      { key: "comic", title: t.comicCollections, items: [] as Series[] },
      { key: "book", title: t.bookCollections, items: [] as Series[] },
      { key: "game", title: t.gameCollections, items: [] as Series[] },
      { key: "video", title: t.videoCollections, items: [] as Series[] },
    ];
    for (const item of sortedSeries) {
      const kind = collectionKind(item, libraries);
      const section = sections.find((candidate) => candidate.key === kind);
      section?.items.push(item);
    }
    return sections.filter((section) => (collectionType !== "comic" || collectionFormat !== "") && section.items.length > 0);
  }, [sortedSeries, libraries, t, collectionType, collectionFormat]);
  const favoriteCollections = useMemo(() => series.filter((item) => item.favorite), [series]);
  const likedCollections = useMemo(() => series.filter((item) => item.liked), [series]);
  const favoritePageItemCount = favoriteCollections.length + likedCollections.length + favoriteBooks.length;
  const gameCatalogSections = useMemo(() => groupGamesByPlatform(gameCatalog), [gameCatalog]);
  const gamePlatformOptions = useMemo(
    () => gamePlatformFacets.length > 0
      ? gamePlatformFilterOptionsFromFacets(gamePlatformFacets)
      : gamePlatformFilterOptions(series),
    [gamePlatformFacets, series],
  );
  const gameCatalogLoadStages = [
    { loading: gamePlatformFacetsLoading && gamePlatformFacets.length === 0, label: locale === "zh" || locale === "zht" ? "机种统计" : "platforms" },
    { loading: gameCatalogLoading && gameCatalog.length === 0, label: locale === "zh" || locale === "zht" ? "游戏清单" : "game list" },
  ];
  const gameCatalogPendingStages = gameCatalogLoadStages.filter((stage) => stage.loading);
  const gameCatalogInitialLoading = gameCatalogPendingStages.length > 0;
  const gameCatalogLoadProgress = ((gameCatalogLoadStages.length - gameCatalogPendingStages.length) / gameCatalogLoadStages.length) * 100;
  const gameCurationLoadStages = [
    { loading: gameCurationSummaryLoading, label: locale === "zh" || locale === "zht" ? "统计" : "summary" },
    { loading: gameCurationSettingsLoading, label: locale === "zh" || locale === "zht" ? "设置" : "settings" },
    { loading: gameCurationTaskLoading, label: locale === "zh" || locale === "zht" ? "任务状态" : "task status" },
    { loading: gameCurationLoading && gameCurationItems.length === 0, label: locale === "zh" || locale === "zht" ? "游戏清单" : "game list" },
  ];
  const gameCurationPendingStages = gameCurationLoadStages.filter((stage) => stage.loading);
  const gameCurationInitialLoading = gameCurationPendingStages.length > 0;
  const gameCurationLoadProgress = ((gameCurationLoadStages.length - gameCurationPendingStages.length) / gameCurationLoadStages.length) * 100;

  useEffect(() => {
    const node = collectionSectionsRef.current;
    if (!node) return;
    if (node.scrollTop !== collectionScrollTop.current) {
      node.scrollTop = collectionScrollTop.current;
    }
  }, [collectionSections]);

  const scanProgressLabel = activeScan
    ? `${t.indexed} ${activeScan.indexedFiles} · ${t.skipped} ${activeScan.skippedFiles} · ${t.errors} ${activeScan.errorCount}`
    : null;
  const activeScanElapsed = activeScan ? formatElapsed(activeScan, nowTick) : null;
  const selectedJobLatest = selectedJob ? jobs.find((job) => job.id === selectedJob.id) ?? selectedJob : null;
  const useWebtoonReader = selectedBook ? readerPageMode === "webtoon" && selectedBook.format !== "epub" : false;
  const selectedBookReaderClass = selectedBook
    ? selectedBook.format === "pdf"
      ? "pdfBookReader"
      : `${selectedBook.format}Reader`
    : "";
  const showReaderThumbControls = Boolean(selectedBook) && readerControlLayout !== "balanced" && !useWebtoonReader;
  const showComicSpreadAlignment = Boolean(selectedBook && selectedBook.format !== "epub" && selectedBook.format !== "pdf" && readerPageMode === "double");
  const showComicPageJump = Boolean(selectedBook && selectedBook.format !== "epub" && selectedBook.format !== "pdf" && pages.length > 0);
  const visibleComicPages = comicPageIndexes(displayedPageIndex, pages.length, readerPageMode, comicSpreadShifted);
  const leftTurnLabel = pagedComicDirection === "rtl" ? t.next : t.previous;
  const rightTurnLabel = pagedComicDirection === "rtl" ? t.previous : t.next;
  const readerClassName = selectedBook
    ? `reader ${selectedBookReaderClass} controlLayout-${readerControlLayout}${selectedBook.format === "epub" ? ` epubTheme-${epubTheme}` : ""}${useWebtoonReader ? " webtoonMode" : ""}${readerFullscreen ? " immersiveMode" : ""}`
    : "reader";
  const visibleContinueBooks = continueBooks.slice(0, 4);
  // A video-only library must not surface stale book records from a former
  // mixed scan (for example a subtitle ZIP) as recently added reading material.
  const showRecentBooks = recentBooks.length > 0 && libraries.some(library => library.assetType !== "video");
  const hasPersonalShelves = visibleContinueBooks.length > 0 || favoriteBooks.length > 0 || wantBooks.length > 0;
  const hasRecentShelves = gameShelf.length > 0 || videoShelf.length > 0 || showRecentBooks;
  const homeSections = homeLibrarySections(libraries, videoShelf.length > 0);

  return (
    <main className={view === "reader" ? "app readerMode" : "app"}>
      <aside className="sidebar">
        <div className="brand">FolioSpace Library</div>
        <button className={view === "library" ? "active" : ""} onClick={() => { setSelectedSeries(null); void returnToLibrary(); }}>
          {t.library}
        </button>
        <button className={view === "favorites" ? "active" : ""} onClick={openFavorites}>
          {t.favorites}
        </button>
        <button className={view === "reader" ? "active" : ""} onClick={() => selectedBook && view !== "reader" ? void openBook(selectedBook) : setView("reader")}>
          {t.reader}
        </button>
        <button className={view === "games" ? "active" : ""} onClick={openGameCatalog}>
          {t.gameShelf}
        </button>
        <button className={view === "game-curation" ? "active" : ""} onClick={openGameCuration}>
          {locale === "zh" || locale === "zht" ? "游戏整理" : "Game Curation"}
        </button>
        <button className={view === "videos" ? "active" : ""} onClick={openVideoCatalog}>
          {t.videoShelf}
        </button>
        <button className={view === "jobs" ? "active" : ""} onClick={openJobsView}>
          {t.jobs}
        </button>
        <button className={view === "errors" ? "active" : ""} onClick={openErrorsView}>
          {t.errors}
        </button>
        <button className={view === "settings" ? "active" : ""} onClick={() => setView("settings")}>{t.settings}</button>
        <button className={view === "about" ? "active" : ""} onClick={() => setView("about")}>
          {t.about}
        </button>
        {authEnabled && !authRequired && (
          <button className="lockButton" onClick={lockApp}>
            {t.lock}
          </button>
        )}
      </aside>

      <section className="workspace">
        {activeTask && (
          <div className="globalProgress" role="status" aria-live="polite">
            <div className="progressBar" />
            <span>{activeTask}</span>
          </div>
        )}

        {directoryPickerOpen && (
          <section className="modalOverlay" role="dialog" aria-modal="true" aria-label={t.directoryPickerTitle}>
            <div className="directoryPicker">
              <div className="directoryPickerHeader">
                <div>
                  <h1>{t.directoryPickerTitle}</h1>
                  <small>{t.directoryPickerHint}</small>
                </div>
                <button type="button" onClick={() => setDirectoryPickerOpen(false)}>{t.close}</button>
              </div>
              <code>{directoryListing?.path || "/"}</code>
              <div className="directoryPickerActions">
                <button
                  type="button"
                  disabled={!directoryListing?.parent || directoryPickerLoading}
                  onClick={() => directoryListing?.parent && loadDirectory(directoryListing.parent)}
                >
                  {t.parentDirectory}
                </button>
                <button
                  type="button"
                  disabled={!directoryListing || directoryPickerLoading}
                  onClick={() => directoryListing && selectDirectory(directoryListing.path)}
                >
                  {t.selectThisDirectory}
                </button>
              </div>
              {directoryPickerError && <p className="directoryPickerError">{directoryPickerError}</p>}
              <div className="directoryList">
                {directoryPickerLoading ? (
                  <span>{t.loadingDirectories}</span>
                ) : directoryListing && directoryListing.entries.length > 0 ? (
                  directoryListing.entries.map((entry) => (
                    <button type="button" key={entry.path} onClick={() => loadDirectory(entry.path)}>
                      <span>{entry.name}</span>
                      <small>{entry.path}</small>
                    </button>
                  ))
                ) : (
                  <span>{t.noDirectories}</span>
                )}
              </div>
            </div>
          </section>
        )}

        <header className="topbar">
          <input value={query} onChange={(event) => setQuery(event.target.value)} placeholder={t.searchLibrary} />
          <div className="profileControls" aria-label={t.profile}>
            <button
              type="button"
              className="profileMenuButton"
              onClick={() => setProfileMenuOpen((value) => !value)}
              disabled={profileSaving || profiles.length === 0}
              aria-label={t.profile}
              aria-expanded={profileMenuOpen}
            >
              {activeProfile ? <ProfileAvatar profile={activeProfile} /> : <ProfileAvatar profile={fallbackProfile(t.defaultProfile)} />}
              <span>{activeProfileLabel}</span>
              <svg viewBox="0 0 24 24" focusable="false" aria-hidden="true">
                <path d="m6 9 6 6 6-6" />
              </svg>
            </button>
            {profileMenuOpen && (
              <div className="profilePanel" role="menu">
                <div className="profilePanelHeader">
                  <strong>{t.profile}</strong>
                  <small>{t.profileSharedLibrary}</small>
                </div>
                <div className="profileGrid">
                  {profiles.map((profile) => (
                    <button
                      type="button"
                      key={profile.id}
                      className={profile.id === activeProfile?.id ? "profileCard selected" : "profileCard"}
                      onClick={() => switchProfile(profile.id)}
                      disabled={profileSaving}
                    >
                      <ProfileAvatar profile={profile} />
                      <span>{profileDisplayName(profile, t)}</span>
                    </button>
                  ))}
                </div>
                {activeProfile && (
                  <div className="profileStylePanel">
                    <small>{t.profileStyle}</small>
                    <div className="profilePresetGrid">
                      {profilePresets.map((preset) => (
                        <button
                          type="button"
                          key={`${preset.avatar}-${preset.color}`}
                          className={activeProfile.avatar === preset.avatar && activeProfile.color === preset.color ? "selected" : ""}
                          onClick={() => updateActiveProfileStyle(preset.avatar, preset.color)}
                          disabled={profileSaving}
                          title={preset.label}
                        >
                          <ProfileAvatar profile={{ ...activeProfile, avatar: preset.avatar, color: preset.color }} />
                        </button>
                      ))}
                    </div>
                  </div>
                )}
              </div>
            )}
            <button type="button" className="profileIconButton" onClick={createProfile} disabled={profileSaving} title={t.newProfile} aria-label={t.newProfile}>
              +
            </button>
            <button type="button" className="profileRenameButton" onClick={renameActiveProfile} disabled={profileSaving || !activeProfile} title={t.renameProfile} aria-label={t.renameProfile}>
              <svg viewBox="0 0 24 24" focusable="false" aria-hidden="true">
                <path d="M12 20h9" />
                <path d="M16.5 3.5a2.1 2.1 0 0 1 3 3L7 19l-4 1 1-4Z" />
              </svg>
            </button>
          </div>
          <select className="localeSelect" value={locale} onChange={(event) => setLocale(event.target.value as Locale)} aria-label={t.language}>
            <option value="zh">中文</option>
            <option value="zht">繁體中文</option>
            <option value="en">English</option>
            <option value="ja">日本語</option>
            <option value="ko">한국어</option>
          </select>
          <span className="statusText">{activeScan ? `${t.scanning}: ${scanProgressLabel} · ${t.elapsed} ${activeScanElapsed}` : status === "Ready" ? t.ready : status}</span>
        </header>

        {activeScan && (
          <section className="scanProgress" role="status" aria-live="polite">
            <div>
              <strong>Scan job #{activeScan.id}</strong>
              <small>
                {scanProgressLabel} · {t.elapsed} {activeScanElapsed}
              </small>
            </div>
            <div className="scanMeter">
              <div />
            </div>
          </section>
        )}

        {view === "library" && (
          <div className="libraryDashboard">
            {query.trim().length >= 2 && (
              <section className="globalSearch panel wide" aria-label="Global search results">
                <div className="globalSearchHeader">
                  <div>
                    <h1>{t.searchResults}</h1>
                    <small>{globalSearchLoading ? t.searching : t.matchingVolumes(globalBooks.length)}</small>
                  </div>
                  <button onClick={() => setQuery("")}>{t.clear}</button>
                </div>
                {globalBooks.length > 0 ? (
                  <div className="searchResults">
                    {globalBooks.map((book) => (
                      <button className="searchResult" key={`search-${book.id}`} onClick={() => openBook(book)} title={book.title}>
                        <span className="searchCover">
                          <BookCover book={book} locale={locale} />
                          <span className="coverBadge">{book.format.toUpperCase()}</span>
                        </span>
                        <span>
                          <strong>{displayText(book.title)}</strong>
                          <small>{distinctMetadata([bookCollectionTitle(book) || t.library, privateMeta(book, t) || t.noPrivateState], [book.title])}</small>
                        </span>
                      </button>
                    ))}
                  </div>
                ) : (
                  <div className="coverEmpty compact">
                    <strong>{globalSearchLoading ? t.searching : t.noMatchingVolumes}</strong>
                    <small>{t.searchHelp}</small>
                  </div>
                )}
              </section>
            )}

            {libraries.length === 0 && <section className="panel wide"><h1>{t.libraries}</h1><button onClick={() => setView("settings")}>{t.manageLibraries}</button></section>}

            {!selectedSeries && (hasPersonalShelves || hasRecentShelves) && (
              <section className={`homeRows quickShelfPanel panel wide${hasPersonalShelves && hasRecentShelves ? "" : " singleColumn"}`} aria-label="Reading shortcuts">
                {hasPersonalShelves && <div className="quickShelfColumn">
                  {visibleContinueBooks.length > 0 && (
                    <BookShelf
                      locale={locale}
                      title={t.continueReading}
                      subtitle={t.continueSubtitle}
                      books={visibleContinueBooks}
                      onOpen={openBook}
                      meta={(book) => continueMeta(book, t)}
                      largeCovers={visibleContinueBooks.length < 4}
                      labels={t}
                      onAddToCollection={(book) => addAssetToManualCollection("book", book.id, book.title)}
                      progress
                    />
                  )}
                  {favoriteBooks.length > 0 && (
                    <BookShelf
                      locale={locale}
                      title={t.favorites}
                      subtitle={t.favoriteSubtitle}
                      books={favoriteBooks.slice(0, 4)}
                      onOpen={openBook}
                      meta={(book) => privateShelfMeta(book, t)}
                      labels={t}
                      onAddToCollection={(book) => addAssetToManualCollection("book", book.id, book.title)}
                    />
                  )}
                  {wantBooks.length > 0 && (
                    <BookShelf
                      locale={locale}
                      title={t.wantToRead}
                      subtitle={t.wantSubtitle}
                      books={wantBooks.slice(0, 4)}
                      onOpen={openBook}
                      meta={(book) => privateShelfMeta(book, t)}
                      labels={t}
                      onAddToCollection={(book) => addAssetToManualCollection("book", book.id, book.title)}
                    />
                  )}
                </div>}
                {hasPersonalShelves && hasRecentShelves && <span className="quickShelfDivider" aria-hidden="true" />}
                {hasRecentShelves && <div className="quickShelfColumn">
                  {gameShelf.length > 0 && (
                    <GameShelf
                      title={t.gameShelf}
                      subtitle={t.gameShelfSubtitle}
                      games={gameShelf.slice(0, 4)}
                      meta={(game) => gameMeta(game, t, locale)}
                      moreLabel={t.more}
                      onMore={openGameCatalog}
                      labels={t}
                      onStateChange={updateGameState}
                      onAddToCollection={(game) => addAssetToManualCollection("game", game.id, game.title)}
                    />
                  )}
                  {videoShelf.length > 0 && (
                    <VideoShelf
                      title={t.videoShelf}
                      subtitle={t.recentSubtitle}
                      videos={videoShelf.slice(0, 4)}
                      meta={(video) => videoMeta(video, t)}
                      onOpen={(video) => {
                        setSelectedVideo(video);
                        void openVideoCatalog();
                      }}
                      moreLabel={t.more}
                      onMore={openVideoCatalog}
                      labels={t}
                      onAddToCollection={(video) => addAssetToManualCollection("video", video.id, video.displayTitle || video.title)}
                    />
                  )}
                  {showRecentBooks && (
                    <BookShelf
                      locale={locale}
                      title={t.recentlyAddedTitle}
                      subtitle={t.recentSubtitle}
                      books={recentBooks.slice(0, 4)}
                      onOpen={openBook}
                      meta={(book) => recentMeta(book, t)}
                      labels={t}
                      onAddToCollection={(book) => addAssetToManualCollection("book", book.id, book.title)}
                    />
                  )}
                </div>}
              </section>
            )}

            {!selectedSeries && homeSections.video && (
              <VideoLibrary presentation="home" key={`home-videos-${activeProfileId}`} locale={locale} onPlay={(video) => {
                setSelectedVideo(video);
                void openVideoCatalog();
              }} />
            )}

            {homeSections.legacy && <>
            <section className="collectionPanel panel" style={{ display: selectedSeries ? "none" : undefined }}>
              <div className="collectionPanelHeader">
                <div>
                  <h1>{t.collections}</h1>
                  {!(collectionType === "comic" && !collectionFormat) && <small>{t.catalogLoadedCount(filteredSeries.length, collectionTotal)}</small>}
                </div>
                <div className="collectionSortTools">
                  <label><span>{t.collectionTypeFilter}</span><select value={collectionType} onChange={event => {
                    ++collectionListRequest.current;
                    setCollectionType(event.target.value); setCollectionLibrary(0); setCollectionFormat("");
                    setSeries([]); setCollectionTotal(0); setCollectionHasMore(false);
                  }}>
                    <option value="book">{t.ebooks}</option><option value="comic">{t.comicCollections}</option>
                    <option value="all">{t.allCollectionTypes}</option>
                  </select></label>
                  <label><span>{t.collectionFormatFilter}</span><select value={collectionFormat} onChange={event => {
                    ++collectionListRequest.current;
                    setCollectionFormat(event.target.value); setSeries([]); setCollectionTotal(0); setCollectionHasMore(false);
                  }}><option value="">{t.allCollectionFormats}</option><option value="epub">EPUB</option><option value="pdf">PDF</option></select></label>
                  {!(collectionType === "comic" && !collectionFormat) && <label><span>{t.collectionLibraryFilter}</span><select value={collectionLibrary} onChange={event => {
                    ++collectionListRequest.current;
                    setCollectionLibrary(Number(event.target.value)); setSeries([]); setCollectionTotal(0); setCollectionHasMore(false);
                  }}><option value="0">{t.allCollectionLibraries}</option>{libraries.filter(l => collectionType === "all" || l.assetType === collectionType || l.assetType === "mixed").map(l => <option key={l.id} value={l.id}>{l.name}</option>)}</select></label>}
                  {!(collectionType === "comic" && !collectionFormat) && <label>
                    <span>{t.sort}</span>
                    <select value={collectionSort} onChange={(event) => changeCollectionSort(event.target.value as CollectionSort)}>
                      <option value="title">{t.sortTitle}</option>
                      <option value="recently_added">{t.sortRecentlyAdded}</option>
                      <option value="count">{t.sortCount}</option>
                      <option value="type">{t.sortType}</option>
                    </select>
                  </label>}
                  {!(collectionType === "comic" && !collectionFormat) && <select value={collectionSortDirection} onChange={(event) => setCollectionSortDirection(event.target.value as SortDirection)} aria-label={t.sortDirection}>
                    <option value="asc">{t.sortAscending}</option>
                    <option value="desc">{t.sortDescending}</option>
                  </select>}
                </div>
              </div>
              {collectionType === "comic" && !collectionFormat && <ComicBrowser libraries={libraries} locale={locale} onOpen={openSeries} refreshKey={`${activeProfileId}-${comicRevision}-${jobs[0]?.status || ""}`} renderCover={(id, url) => <ThumbnailImage src={url || `/api/books/${id}/thumbnail?size=small`} thumbnailStatus="pending" alt="" loading="lazy" />} />}
              <div
                className="collectionSections"
                ref={collectionSectionsRef}
                onScroll={(event) => {
                  collectionScrollTop.current = event.currentTarget.scrollTop;
                }}
              >
                {!(collectionType === "comic" && !collectionFormat) && collectionLoading && (
                  <div className="catalogInitialProgress collectionLoadProgress" role="status" aria-live="polite">
                    <div>
                      <strong>{series.length === 0 ? `${t.collections}...` : t.loadingMoreVolumes}</strong>
                      <span>{t.catalogLoadedCount(series.length, collectionTotal)}</span>
                    </div>
                    <div className="catalogInitialProgressTrack">
                      <span
                        style={{
                          width: collectionTotal > 0
                            ? `${Math.max(8, Math.min(100, (series.length / collectionTotal) * 100))}%`
                            : "28%",
                        }}
                      />
                    </div>
                  </div>
                )}
                {!(collectionType === "comic" && !collectionFormat) && !collectionLoading && series.length === 0 && <p role="status">{t.noMatchingCollections}</p>}
                {collectionSections.map((section) => (
                  <section className="collectionSection" key={section.key} aria-label={section.title}>
                    <h2>{section.title}</h2>
                    <div className="collectionGrid">
                      {section.items.map((item) => (
                        <CollectionCard
                          key={item.id}
                          item={item}
                          library={libraries.find(library => library.id === item.libraryId)}
                          locale={locale}
                          selected={selectedSeries?.id === item.id}
                          labels={t}
                          onOpen={item => openSeries(item, collectionFormat)}
                          onStateChange={updateCollectionState}
                        />
                      ))}
                    </div>
                  </section>
                ))}
                {!(collectionType === "comic" && !collectionFormat) && collectionHasMore && (
                  <div className="collectionLoadMore" ref={collectionLoadMoreRef}>
                    <button
                      className="catalogLoadMore"
                      type="button"
                      disabled={collectionLoading}
                      onClick={() => loadCollectionsPage(series.length, false)}
                    >
                      {collectionLoading ? t.loadingMoreVolumes : t.loadMore}
                    </button>
                  </div>
                )}
              </div>
            </section>

            {selectedSeries && <section className="coverWall panel collectionContent" ref={collectionContentRef}>
              <button className="collectionBack" onClick={() => setSelectedSeries(null)}>← {t.collections}</button>
              <div className="collectionDetailActions">
                <label>{t.collectionFormatFilter} <select value={volumeFormat} onChange={event => setVolumeFormat(event.target.value)}><option value="">{t.allCollectionFormats}</option><option value="epub">EPUB</option><option value="pdf">PDF</option></select></label>
                <button aria-pressed={selectedSeries.favorite} title={t.favorite} onClick={() => void updateCollectionState(selectedSeries, { favorite: !selectedSeries.favorite })}>★ {t.favorite}</button>
                <button aria-pressed={selectedSeries.liked} title={t.collectionLike} onClick={() => void updateCollectionState(selectedSeries, { liked: !selectedSeries.liked })}>♥ {t.collectionLike}</button>
              </div>
              <div className="coverWallHeader">
                <div>
                  <h1>{collectionDisplayTitle(selectedSeries, libraries.find(library => library.id === selectedSeries.libraryId))}</h1>
                  <small>
                    {selectedSeries ? `${selectedSeries.collectionType === "directory" ? `${collectionCountScope("collection", locale)} · ` : ""}${loadedCollectionCountLabel(selectedSeries, books.length, 0, 0, t)}` : t.selectCollection}
                  </small>
                </div>
                <div className="coverWallTools">
                  {selectedSeries && <span>{collectionCountLabel(selectedSeries, t)}</span>}
                  {selectedSeries && (
                    <label>
                      <span>{t.sort}</span>
                      <select value={bookSort} onChange={(event) => setBookSort(event.target.value as BookSort)}>
                        <option value="title">{t.sortTitle}</option>
                        <option value="recently_added">{t.sortRecentlyAdded}</option>
                        <option value="last_read">{t.sortLastRead}</option>
                        <option value="progress">{t.sortProgress}</option>
                        <option value="unread">{t.sortUnread}</option>
                      </select>
                    </label>
                  )}
                </div>
              </div>
              {selectedSeries && books.length > 0 ? (
                <div className="books">
                  {books.map((book) => (
                    <button className="book" key={book.id} onClick={() => openBook(book)} title={book.title}>
                      <span className="coverFrame">
                        <BookCover book={book} locale={locale} />
                        <span className="coverBadge">{book.format.toUpperCase()}</span>
                      </span>
                      <strong>{displayText(book.title)}</strong>
                      {bookDisplayCreator(book) && <small className="bookCreator">{bookDisplayCreator(book)}</small>}
                      <small>
                        {t.singleVolume} · {book.pageCount ? t.pageCount(book.pageCount) : t.notAnalyzed}
                      </small>
                      {book.description && <small className="bookDescription">{book.description}</small>}
                      {privateMeta(book, t) && <small className="privateMeta">{privateMeta(book, t)}</small>}
                    </button>
                  ))}
                  <div className="bookLoadMore" ref={bookLoadMoreRef} aria-live="polite">
                    {bookListLoading
                      ? t.loadingMoreVolumes
                      : bookHasMore
                        ? t.scrollToLoadMore
                        : t.volumesLoaded(books.length)}
                  </div>
                </div>
              ) : (
                <div className="coverEmpty">
                  <strong>{selectedSeries ? (bookListLoading ? t.loadingVolumes : t.noMatchingVolumes) : t.noCollectionSelected}</strong>
                  <small>
                    {selectedSeries ? t.clearSearchHint : t.chooseCollectionHint}
                  </small>
                </div>
              )}
            </section>}
            </>}
          </div>
        )}

        {view === "settings" && <div className="libraryDashboard">
            <section className="libraryDirectory panel">
              <h1>{t.libraries}</h1>
              <form className="libraryForm" onSubmit={addLibrary}>
                <input
                  value={newLibraryName}
                  onChange={(event) => setNewLibraryName(event.target.value)}
                  placeholder={t.name}
                />
                <input
                  className="libraryPathInput"
                  value={newLibraryPath}
                  readOnly
                  placeholder="/volume2/ComicCenter"
                  onClick={() => openDirectoryPicker()}
                />
                <button type="button" onClick={() => openDirectoryPicker()}>{t.chooseDirectory}</button>
                <select value={newLibraryAssetType} onChange={(event) => setNewLibraryAssetType(event.target.value as LibraryAssetType)} aria-label={t.libraryAssetType}>
                  <option value="mixed">{t.assetTypeMixed}</option>
                  <option value="comic">{t.assetTypeComic}</option>
                  <option value="book">{t.assetTypeBook}</option>
                  <option value="game">{t.assetTypeGame}</option>
                  <option value="video">{t.assetTypeVideo}</option>
                </select>
                <button disabled={!newLibraryPath.trim()}>{t.add}</button>
                <label className="libraryExcludeField">
                  <span>{t.excludePatterns}</span>
                  <textarea
                    value={newLibraryExcludes}
                    onChange={(event) => setNewLibraryExcludes(event.target.value)}
                    placeholder={t.excludePatternsPlaceholder}
                    rows={3}
                  />
                  <small>{t.excludePatternsHint}</small>
                </label>
              </form>
              <div className="libraryRows">
                {libraries.map((library) => (
                  <article className="libraryCard" key={library.id} aria-labelledby={`library-name-${library.id}`}>
                    <header className="libraryCardHeader">
                      <h2 id={`library-name-${library.id}`}>{displayText(library.name)}</h2>
                      <small>{library.rootPath} · {libraryAssetTypeLabel(library.assetType, t)}</small>
                    </header>
                    <label className="libraryExcludeEditor">
                      <span>{t.excludePatterns}</span>
                      <textarea
                        value={libraryExcludeDrafts[library.id] ?? ""}
                        onChange={(event) => setLibraryExcludeDrafts((drafts) => ({ ...drafts, [library.id]: event.target.value }))}
                        placeholder={t.excludePatternsInlinePlaceholder}
                        rows={3}
                      />
                    </label>
                    <div className="libraryCardActions">
                      <button onClick={() => scan(library)}>{t.scan}</button>
                      <button onClick={() => saveLibraryExcludes(library)}>{t.saveExcludes}</button>
                      <button className="danger" onClick={() => deleteLibrary(library)}>{t.delete}</button>
                    </div>
                    <LibraryOwnershipPreview library={library} libraries={libraries} locale={locale} />
                  </article>
                ))}
              </div>
            </section>

            <ComicTitleRules libraries={libraries} locale={locale} onSaved={() => {
              setComicRevision(n => n + 1);
              setAllCollectionsLoaded(false);
              void loadCollectionsPage(0, true);
              void refreshAll().catch(handleAPIError);
            }} />
        </div>}

        {view === "favorites" && (
          <section className="favoritesPage">
            <div className="catalogHeader">
              <div>
                <h1>{t.favorites}</h1>
                <small>{t.favoriteSubtitle}</small>
              </div>
              <span>{t.catalogLoadedCount(favoritePageItemCount, favoritePageItemCount)}</span>
            </div>

            <div className="favoritesSections">
              <section className="panel favoriteSection">
                <h2>{t.favoriteCollections}</h2>
                {favoriteCollections.length > 0 ? (
                  <div className="collectionGrid">
                    {favoriteCollections.map((item) => (
                      <CollectionCard
                        key={`favorite-collection-${item.id}`}
                        item={item}
                        library={libraries.find(library => library.id === item.libraryId)}
                        locale={locale}
                        selected={selectedSeries?.id === item.id}
                        labels={t}
                        onOpen={openSeries}
                        onStateChange={updateCollectionState}
                      />
                    ))}
                  </div>
                ) : (
                  <div className="coverEmpty compact">
                    <strong>{t.noFavorites}</strong>
                    <small>{t.chooseCollectionHint}</small>
                  </div>
                )}
              </section>

              <section className="panel favoriteSection">
                <h2>{t.likedCollections}</h2>
                {likedCollections.length > 0 ? (
                  <div className="collectionGrid">
                    {likedCollections.map((item) => (
                      <CollectionCard
                        key={`liked-collection-${item.id}`}
                        item={item}
                        library={libraries.find(library => library.id === item.libraryId)}
                        locale={locale}
                        selected={selectedSeries?.id === item.id}
                        labels={t}
                        onOpen={openSeries}
                        onStateChange={updateCollectionState}
                      />
                    ))}
                  </div>
                ) : (
                  <div className="coverEmpty compact">
                    <strong>{t.noFavorites}</strong>
                    <small>{t.chooseCollectionHint}</small>
                  </div>
                )}
              </section>

              <section className="panel favoriteSection wide">
                <h2>{t.favoriteBooks}</h2>
                {favoriteBooks.length > 0 ? (
                  <div className="books">
                    {favoriteBooks.map((book) => (
                      <button className="book" key={`favorite-book-${book.id}`} onClick={() => openBook(book)} title={book.title}>
                        <span className="coverFrame">
                          <BookCover book={book} locale={locale} />
                          <span className="coverBadge">{book.format.toUpperCase()}</span>
                        </span>
                        <strong>{displayText(book.title)}</strong>
                        {bookDisplayCreator(book) && <small className="bookCreator">{bookDisplayCreator(book)}</small>}
                        <small>{privateShelfMeta(book, t, false)}</small>
                      </button>
                    ))}
                  </div>
                ) : (
                  <div className="coverEmpty compact">
                    <strong>{t.noFavorites}</strong>
                    <small>{t.favoriteSubtitle}</small>
                  </div>
                )}
              </section>
            </div>
          </section>
        )}

        {view === "games" && (
          <CatalogPage
            title={t.gameShelf}
            subtitle={t.gameCatalogSubtitle}
            countLabel={gameCatalogLoading && gameCatalog.length === 0 ? t.loadingGames : t.catalogLoadedCount(gameCatalog.length, gameCatalogTotal)}
            tools={(
              <>
                <label className="catalogSortControl">
                  <span>{t.platformFilter}</span>
                  <select value={gameCatalogPlatform} onChange={(event) => changeGameCatalogPlatform(event.target.value)}>
                    <option value="">{t.allPlatforms}</option>
                    {gamePlatformOptions.map((option) => (
                      <option value={option.value} key={`game-platform-filter-${option.value}`}>
                        {option.label} ({option.count})
                      </option>
                    ))}
                  </select>
                </label>
                <label className="catalogSortControl">
                  <span>{t.sort}</span>
                  <select value={gameCatalogSort} onChange={(event) => changeGameCatalogSort(event.target.value as GameCatalogSort)}>
                    <option value="platform">{t.sortPlatform}</option>
                    <option value="title">{t.sortTitle}</option>
                    <option value="recently_added">{t.sortRecentlyAdded}</option>
                  </select>
                </label>
              </>
            )}
          >
            <div className="gamePlatformList">
              {gameCatalogInitialLoading && (
                <div className="catalogInitialProgress" role="status" aria-live="polite">
                  <div><strong>{locale === "zh" || locale === "zht" ? "正在载入游戏库" : "Loading game library"}</strong><span>{gameCatalogPendingStages.map((stage) => stage.label).join(" · ")}</span></div>
                  <div className="catalogInitialProgressTrack"><span style={{ width: `${gameCatalogLoadProgress}%` }} /></div>
                </div>
              )}
              {gameCatalogLoading && gameCatalog.length === 0 && (
                <div className="catalogGrid games gameCatalogSkeletonGrid" aria-hidden="true">
                  {Array.from({ length: 10 }, (_, index) => (
                    <div className="gameCatalogSkeleton" key={`game-catalog-skeleton-${index}`}>
                      <span />
                      <i />
                      <i />
                    </div>
                  ))}
                </div>
              )}
              {gameCatalogSections.map((section) => (
                <section className="gamePlatformGroup" key={`game-platform-${section.platform}`}>
                  <div className="gamePlatformHeader">
                    <h2>{section.title}</h2>
                    <small>{gamePlatformOptions.some(option => option.value === section.platform) ? t.catalogLoadedCount(section.items.length, gamePlatformOptions.find(option => option.value === section.platform)!.count) : `${presentationCopy(locale).loaded} ${t.gameCount(section.items.length)}`}</small>
                  </div>
                  <div className="catalogGrid games">
                    {groupGamesForPresentation(section.items).map(group => group.multidisc ? (
                      <details className="gameDiscGroup" key={group.key}>
                        <summary><strong>{displayText(group.title)}</strong><small>{loadedDiscCount(group.items.length, locale)}</small></summary>
                        <div className="catalogGrid games">
                          {group.items.map(game => <GameTile key={`catalog-game-${game.id}`} game={game} meta={gameMeta(game, t, locale)} labels={t} onStateChange={updateGameState} onAddToCollection={item => addAssetToManualCollection("game", item.id, item.title)} />)}
                        </div>
                      </details>
                    ) : (
                      <GameTile key={`catalog-game-${group.items[0].id}`} game={group.items[0]} meta={gameMeta(group.items[0], t, locale)} labels={t} onStateChange={updateGameState} onAddToCollection={item => addAssetToManualCollection("game", item.id, item.title)} />
                    ))}
                  </div>
                </section>
              ))}
              {gameCatalogHasMore && (
                <button className="catalogLoadMore gamePlatformLoadMore" type="button" disabled={gameCatalogLoading} onClick={() => loadGameCatalogPage(gameCatalog.length)}>
                  {gameCatalogLoading ? t.loadingGames : t.loadMore}
                </button>
              )}
            </div>
          </CatalogPage>
        )}

        {view === "game-curation" && (
          <section className="catalogPage gameCurationPage">
            <div className="catalogHeader gameCurationHeader">
              <div>
                <h1>{locale === "zh" || locale === "zht" ? "游戏整理中心" : "Game Curation"}</h1>
                <small>{locale === "zh" || locale === "zht" ? "扫描结果、兼容性审计、封面和元数据在这里统一处理。" : "Review scan results, compatibility audits, covers, and metadata."}</small>
              </div>
              <div className="curationActions">
                <button type="button" disabled={gameCatalogTask?.status === "running"} onClick={() => runGameCoverMatch(false)}>
                  {locale === "zh" || locale === "zht" ? "匹配本地封面" : "Match local covers"}
                </button>
                <button type="button" disabled={gameCatalogTask?.status === "running" || !gameCatalogSettings.enableLibretroCovers} onClick={() => runGameCoverMatch(true)}>
                  {locale === "zh" || locale === "zht" ? "补全 Libretro 封面" : "Match Libretro covers"}
                </button>
              </div>
            </div>

            {gameCurationInitialLoading && (
              <div className="curationInitialProgress" role="status" aria-live="polite">
                <div><strong>{locale === "zh" || locale === "zht" ? "正在载入游戏整理数据" : "Loading game curation"}</strong><span>{gameCurationPendingStages.map((stage) => stage.label).join(" · ")}</span></div>
                <div className="curationInitialProgressTrack"><span style={{ width: `${gameCurationLoadProgress}%` }} /></div>
              </div>
            )}

            <section className="curationRebuild">
              <div className="curationRebuildHeading">
                <div><strong>{locale === "zh" || locale === "zht" ? "补齐兼容数据" : "Complete compatibility data"}</strong><small>{locale === "zh" || locale === "zht" ? "默认只补缺失校验和，再用已安装策略刷新 Launch Profiles。" : "Fills missing checksums first, then refreshes Launch Profiles using installed policies."}</small></div>
                <button type="button" disabled={gameCatalogTask?.status === "running" || (compatibilityRebuildScope === "platform" && !compatibilityRebuildPlatform)} onClick={() => runGameCompatibilityRebuild()}>{locale === "zh" || locale === "zht" ? "开始补齐" : "Start"}</button>
              </div>
              <div className="curationRebuildControls">
                <div className="curationScopeSegment" aria-label="Compatibility rebuild scope">
                  <button type="button" className={compatibilityRebuildScope === "all" ? "active" : ""} onClick={() => setCompatibilityRebuildScope("all")}>{locale === "zh" || locale === "zht" ? "全库" : "All games"}</button>
                  <button type="button" className={compatibilityRebuildScope === "platform" ? "active" : ""} onClick={() => setCompatibilityRebuildScope("platform")}>{locale === "zh" || locale === "zht" ? "指定机种" : "Platform"}</button>
                </div>
                {compatibilityRebuildScope === "platform" && <select aria-label="Platform" value={compatibilityRebuildPlatform} onChange={(event) => setCompatibilityRebuildPlatform(event.target.value)}><option value="">{locale === "zh" || locale === "zht" ? "选择机种" : "Select platform"}</option>{gamePlatformOptions.map((option) => <option value={option.value} key={`curation-rebuild-${option.value}`}>{option.label} ({option.count})</option>)}</select>}
                <label className="curationForceToggle"><input type="checkbox" checked={compatibilityRebuildForce} onChange={(event) => setCompatibilityRebuildForce(event.target.checked)} />{locale === "zh" || locale === "zht" ? "强制全量重建" : "Force full rebuild"}</label>
              </div>
            </section>

            {gameCurationSummary && (
              <div className="curationSummaryGrid">
                <button type="button" className={gameCurationState === "" ? "active" : ""} onClick={() => changeGameCurationState("")}><strong>{gameCurationSummary.total}</strong><span>{locale === "zh" || locale === "zht" ? "全部" : "All"}</span></button>
                <button type="button" className={gameCurationState === "game" ? "active" : ""} onClick={() => changeGameCurationState("game")}><strong>{gameCurationSummary.ready}</strong><span>{locale === "zh" || locale === "zht" ? "已发布" : "Ready"}</span></button>
                <button type="button" className={gameCurationState === "needs-curation" ? "active warning" : "warning"} onClick={() => changeGameCurationState("needs-curation")}><strong>{gameCurationSummary.needsCuration}</strong><span>{locale === "zh" || locale === "zht" ? "待整理" : "Needs curation"}</span></button>
                <button type="button" className={gameCurationState === "dependency" ? "active" : ""} onClick={() => changeGameCurationState("dependency")}><strong>{gameCurationSummary.dependencies}</strong><span>{locale === "zh" || locale === "zht" ? "依赖文件" : "Dependencies"}</span></button>
                <div><strong>{gameCurationSummary.artworkReady}</strong><span>{locale === "zh" || locale === "zht" ? "已有封面" : "With artwork"}</span></div>
                <div><strong>{gameCurationSummary.metadataReady}</strong><span>{locale === "zh" || locale === "zht" ? "已有元数据" : "With metadata"}</span></div>
                <div><strong>{gameCurationSummary.checksummed}</strong><span>{locale === "zh" || locale === "zht" ? "文件已校验" : "Checksummed files"}</span></div>
                <div className={gameCurationSummary.checksumPending > 0 ? "warning" : ""}><strong>{gameCurationSummary.checksumPending}</strong><span>{locale === "zh" || locale === "zht" ? "等待校验" : "Pending checksums"}</span></div>
              </div>
            )}
            {gameCurationSummaryLoading && !gameCurationSummary && (
              <div className="curationSummaryGrid loading" aria-hidden="true">
                {Array.from({ length: 8 }, (_, index) => <div className="curationSummarySkeleton" key={`curation-summary-skeleton-${index}`} />)}
              </div>
            )}

            {gameCatalogTask?.status && (
              <div className={`curationTask ${gameCatalogTask.status}`}>
                <div>
                  <strong>{gameTaskActionLabel(gameCatalogTask.action, locale)}</strong>
                  <span>{jobStatusLabel(gameCatalogTask.status, locale)}</span>
                </div>
                <small>{gameTaskSummary(gameCatalogTask, locale).text}</small>
                {gameTaskSummary(gameCatalogTask, locale).hint && <small>{gameTaskSummary(gameCatalogTask, locale).hint}</small>}
                {gameCatalogTask.message && <details><summary>{t.jobDetail}</summary><code>{gameCatalogTask.message}</code></details>}
                {gameCatalogTask.status === "running" && <div className={`curationTaskProgress ${gameCatalogTask.total > 0 ? "determinate" : "indeterminate"}`}><span style={gameCatalogTask.total > 0 ? { width: `${Math.min(100, (gameCatalogTask.processed / gameCatalogTask.total) * 100)}%` } : undefined} /></div>}
                {gameCatalogTask.errors && gameCatalogTask.errors.length > 0 && <details className="curationTaskErrors"><summary>{locale === "zh" || locale === "zht" ? `查看错误 (${gameCatalogTask.errors.length})` : `Errors (${gameCatalogTask.errors.length})`}</summary>{gameCatalogTask.errors.map((message, index) => <code key={`curation-task-error-${index}`}>{message}</code>)}</details>}
              </div>
            )}

            <section className="curationSettings">
              <div className="curationSettingsTitle">
                <div><strong>{locale === "zh" || locale === "zht" ? "兼容性与元数据设置" : "Compatibility and metadata settings"}</strong><small>{locale === "zh" || locale === "zht" ? "策略文件只读取，不会修改 ROM。" : "Policy files are read-only; ROM files are never modified."}</small></div>
                <button type="button" disabled={gameCatalogSettingsSaving || gameCurationSettingsLoading} onClick={saveGameCatalogSettings}>{gameCatalogSettingsSaving ? "Saving…" : (locale === "zh" || locale === "zht" ? "保存" : "Save")}</button>
              </div>
              <div className="curationSettingsGrid">
                <label><span>FBNeo DAT</span><input value={gameCatalogSettings.fbneoDatPath} onChange={(event) => setGameCatalogSettings((value) => ({ ...value, fbneoDatPath: event.target.value }))} /></label>
                <label><span>MAME listxml</span><input value={gameCatalogSettings.mameListXmlPath} onChange={(event) => setGameCatalogSettings((value) => ({ ...value, mameListXmlPath: event.target.value }))} /></label>
                <label><span>FBNeo runtime targets</span><input value={gameCatalogSettings.fbneoTargetsPath} onChange={(event) => setGameCatalogSettings((value) => ({ ...value, fbneoTargetsPath: event.target.value }))} /></label>
                <label><span>MAME runtime targets</span><input value={gameCatalogSettings.mameTargetsPath} onChange={(event) => setGameCatalogSettings((value) => ({ ...value, mameTargetsPath: event.target.value }))} /></label>
                <label><span>{locale === "zh" || locale === "zht" ? "旧版目标配置（兼容回退）" : "Legacy targets fallback"}</span><input value={gameCatalogSettings.launchTargetsPath} onChange={(event) => setGameCatalogSettings((value) => ({ ...value, launchTargetsPath: event.target.value }))} /></label>
                <label><span>{locale === "zh" || locale === "zht" ? "在线元数据" : "Online metadata"}</span><select value={gameCatalogSettings.metadataProvider} onChange={(event) => setGameCatalogSettings((value) => ({ ...value, metadataProvider: event.target.value as GameCatalogSettings["metadataProvider"] }))}><option value="local">Local only</option><option value="hasheous">Hasheous (optional)</option><option value="disabled">Disabled</option></select></label>
              </div>
              <div className="curationToggles">
                <label><input type="checkbox" checked={gameCatalogSettings.autoAnalyzeAfterScan} onChange={(event) => setGameCatalogSettings((value) => ({ ...value, autoAnalyzeAfterScan: event.target.checked }))} />{locale === "zh" || locale === "zht" ? "扫描完成后自动分析" : "Analyze after scans"}</label>
                <label><input type="checkbox" checked={gameCatalogSettings.enableLibretroCovers} onChange={(event) => setGameCatalogSettings((value) => ({ ...value, enableLibretroCovers: event.target.checked }))} />{locale === "zh" || locale === "zht" ? "允许 Libretro 封面匹配" : "Allow Libretro cover matching"}</label>
              </div>
              <div className="policyStatusList">
                {gameCurationSummary?.policies.map((policy) => <span className={policy.available ? "ready" : "missing"} key={policy.id}><strong>{policy.id}</strong>{policy.available ? t.ready : t.missing}<code>{policy.path}</code></span>)}
              </div>
            </section>

            <div className="curationList">
              {gameCurationLoading && gameCurationItems.length === 0 && (
                <div className="curationListLoading" role="status">
                  <strong>{locale === "zh" || locale === "zht" ? "正在载入待整理游戏" : "Loading curation entries"}</strong>
                  {Array.from({ length: 5 }, (_, index) => <span key={`curation-row-skeleton-${index}`} />)}
                </div>
              )}
              {gameCurationItems.map((item) => (
                <article className="curationRow" key={`curation-${item.game.id}`}>
                  <img src={`/api/games/${item.game.id}/cover`} alt="" loading="lazy" />
                  <div className="curationIdentity"><strong>{displayText(item.game.title)}</strong><small>{distinctMetadata([item.game.platform || gameStateLabel("unknown", locale), item.game.romSetName || item.game.format, gameStateLabel(item.game.catalogRole || "game", locale)])}</small><code>{item.game.sha1 ? item.game.sha1.slice(0, 12) : "no sha1"}</code></div>
                  <div className="curationState"><span className={item.mobileReady ? "ready" : "muted"}>{item.mobileReady ? (locale === "zh" || locale === "zht" ? "移动端就绪" : "Mobile ready") : (locale === "zh" || locale === "zht" ? "移动端待处理" : "Mobile blocked")}</span><span>{locale === "zh" || locale === "zht" ? "文件校验" : "Checksums"} {item.checksummed} / {item.fileCount}</span><span>{locale === "zh" || locale === "zht" ? "启动配置" : "Profiles"} {item.readyProfiles} · {locale === "zh" || locale === "zht" ? "封面" : "Cover"} {gameStateLabel(item.artworkStatus, locale)} · {locale === "zh" || locale === "zht" ? "元数据" : "Metadata"} {gameStateLabel(item.metadataStatus, locale)}</span></div>
                  <div className="curationIssue"><strong>{gameStateLabel(item.issueCode || "ready", locale)}</strong><small>{gameIssueDescription(item.issueCode, item.issueMessage, locale)}</small></div>
                  <div className="curationRowActions">
                    {!item.mobileReady && <button type="button" disabled={gameCatalogTask?.status === "running"} onClick={() => runGameCompatibilityRebuild(item.game.id)}>{locale === "zh" || locale === "zht" ? "补齐兼容数据" : "Repair compatibility"}</button>}
                    <button type="button" onClick={() => editGameMetadata(item.game.id)}>{locale === "zh" || locale === "zht" ? "编辑" : "Edit"}</button>
                  </div>
                </article>
              ))}
              {!gameCurationLoading && gameCurationItems.length === 0 && <div className="coverEmpty compact"><strong>{locale === "zh" || locale === "zht" ? "没有符合条件的条目" : "No matching entries"}</strong></div>}
            </div>
            <div className="curationListFooter">
              <small>{gameCurationItems.length} / {gameCurationTotal}</small>
              {gameCurationHasMore && <button type="button" disabled={gameCurationLoading} onClick={loadMoreGameCuration}>{gameCurationLoading ? "Loading…" : (locale === "zh" || locale === "zht" ? "加载更多" : "Load more")}</button>}
            </div>
          </section>
        )}

        {editingGameDetails && gameMetadataDraft && (
          <section className="modalOverlay" role="dialog" aria-modal="true" aria-label="Edit game metadata">
            <form className="gameMetadataEditor" onSubmit={saveManualGameMetadata}>
              <div className="gameMetadataEditorHeader"><div><h2>{editingGameDetails.game.title}</h2><small>{editingGameDetails.game.platform} · {editingGameDetails.game.romSetName}</small></div><button type="button" onClick={() => { setEditingGameDetails(null); setGameMetadataDraft(null); }}>×</button></div>
              <label><span>{locale === "zh" || locale === "zht" ? "显示名称" : "Display title"}</span><input value={gameMetadataDraft.displayTitle} onChange={(event) => setGameMetadataDraft((value) => value ? ({ ...value, displayTitle: event.target.value }) : value)} /></label>
              <label><span>{locale === "zh" || locale === "zht" ? "简介" : "Summary"}</span><textarea rows={5} value={gameMetadataDraft.summary} onChange={(event) => setGameMetadataDraft((value) => value ? ({ ...value, summary: event.target.value }) : value)} /></label>
              <div className="gameMetadataEditorGrid">
                <label><span>{locale === "zh" || locale === "zht" ? "发布日期" : "Release date"}</span><input value={gameMetadataDraft.releaseDate} onChange={(event) => setGameMetadataDraft((value) => value ? ({ ...value, releaseDate: event.target.value }) : value)} /></label>
                <label><span>{locale === "zh" || locale === "zht" ? "玩家数" : "Players"}</span><input value={gameMetadataDraft.players} onChange={(event) => setGameMetadataDraft((value) => value ? ({ ...value, players: event.target.value }) : value)} /></label>
                <label><span>{locale === "zh" || locale === "zht" ? "类型（逗号分隔）" : "Genres"}</span><input value={gameMetadataDraft.genres.join(", ")} onChange={(event) => setGameMetadataDraft((value) => value ? ({ ...value, genres: splitCommaList(event.target.value) }) : value)} /></label>
                <label><span>{locale === "zh" || locale === "zht" ? "开发商（逗号分隔）" : "Developers"}</span><input value={gameMetadataDraft.developers.join(", ")} onChange={(event) => setGameMetadataDraft((value) => value ? ({ ...value, developers: splitCommaList(event.target.value) }) : value)} /></label>
                <label><span>{locale === "zh" || locale === "zht" ? "发行商（逗号分隔）" : "Publishers"}</span><input value={gameMetadataDraft.publishers.join(", ")} onChange={(event) => setGameMetadataDraft((value) => value ? ({ ...value, publishers: splitCommaList(event.target.value) }) : value)} /></label>
                <label><span>{locale === "zh" || locale === "zht" ? "外部链接（逗号分隔）" : "External links"}</span><input value={gameMetadataDraft.externalLinks.join(", ")} onChange={(event) => setGameMetadataDraft((value) => value ? ({ ...value, externalLinks: splitCommaList(event.target.value) }) : value)} /></label>
                <label><span>{locale === "zh" || locale === "zht" ? "评分（0-5）" : "Rating (0-5)"}</span><input type="number" min="0" max="5" step="0.1" value={gameMetadataDraft.rating} onChange={(event) => setGameMetadataDraft((value) => value ? ({ ...value, rating: Number(event.target.value) }) : value)} /></label>
              </div>
              {editingGameDetails.sources.length > 0 && (
                <div className="gameMetadataSources">
                  <strong>{locale === "zh" || locale === "zht" ? "匹配候选" : "Metadata matches"}</strong>
                  {editingGameDetails.sources.map((source) => (
                    <div key={`${source.source}-${source.sourceId}`}>
                      <span>{source.source} · {source.sourceId}</span>
                      <small>{Math.round(source.confidence * 100)}%</small>
                      <button type="button" onClick={() => selectEditingGameMetadataSource(source.source, source.sourceId)}>{locale === "zh" || locale === "zht" ? "采用" : "Use"}</button>
                    </div>
                  ))}
                </div>
              )}
              <div className="gameMetadataEditorActions">
                <button type="button" onClick={refreshEditingGameMetadata} disabled={gameCatalogSettings.metadataProvider === "disabled"}>
                  {gameCatalogSettings.metadataProvider === "hasheous"
                    ? (locale === "zh" || locale === "zht" ? "按哈希在线匹配" : "Match by hash")
                    : (locale === "zh" || locale === "zht" ? "刷新本地元数据" : "Refresh local metadata")}
                </button>
                <button type="submit">{locale === "zh" || locale === "zht" ? "保存元数据" : "Save metadata"}</button>
              </div>
            </form>
          </section>
        )}

        {view === "videos" && (
          <section className="catalogPage videoCatalogPage">
            <VideoLibrary key={`catalog-videos-${activeProfileId}`} locale={locale} onPlay={setSelectedVideo} />
            <button aria-expanded={showLegacyVideoFiles} onClick={() => setShowLegacyVideoFiles(v => !v)}>{locale.startsWith("zh") ? "旧版文件浏览与收藏" : "Legacy file browser & collections"}</button>
            {showLegacyVideoFiles && (
            <div className="catalogHeader">
              <div>
                <h1>{t.videoShelf}</h1>
                <small>{videoCatalogLoading && videoCatalog.length === 0 ? t.loadingVideos : t.catalogLoadedCount(videoCatalog.length, videoCatalogTotal)}</small>
                <span>{t.videoCoverHint}</span>
              </div>
              <label className="catalogSortControl">
                <span>{t.sort}</span>
                <select value={videoCatalogSort} onChange={(event) => changeVideoCatalogSort(event.target.value as VideoCatalogSort)}>
                  <option value="title">{t.sortTitle}</option>
                  <option value="recently_added">{t.sortRecentlyAdded}</option>
                </select>
              </label>
            </div>
            )}
            {selectedVideo && (
              <div className="inlineVideoPlayer">
                <div>
                  <strong>{selectedVideo.displayTitle || selectedVideo.title}</strong>
                  <small>{videoMeta(selectedVideo, t)}</small>
                </div>
                <video
                  ref={videoPlayerRef}
                  key={`${selectedVideo.id}-${videoPlaybackReloadKey}`}
                  className="videoPlayer"
                  controls
                  preload="metadata"
                  poster={selectedVideo.thumbnailUrl}
                />
                {!selectedVideo.directPlayable && (
                  <div className="videoTranscodePanel">
                    <span className={`videoTranscodeStatus ${videoTranscodeStatus?.status || "idle"}`}>
                      {videoTranscodeLabel(videoTranscodeStatus, t)}
                    </span>
                    <small className="videoTranscodeHint">
                      {selectedVideo.playbackReason || t.videoTranscodeHint}
                    </small>
                    {videoTranscodeQueueStatus?.activeVideoId && videoTranscodeQueueStatus.activeVideoId !== selectedVideo.id && (
                      <small className="videoTranscodeHint">
                        {t.videoCurrentTranscode(videoTranscodeQueueStatus.activeTitle || `#${videoTranscodeQueueStatus.activeVideoId}`)}
                      </small>
                    )}
                    <button type="button" onClick={() => setVideoPlaybackReloadKey((key) => key + 1)}>
                      {t.videoReloadPlayback}
                    </button>
                  </div>
                )}
              </div>
            )}
            {showLegacyVideoFiles && <div className="catalogGrid videos">
              {videoCatalog.map((video) => (
                <VideoTile
                  className={selectedVideo?.id === video.id ? "book selected" : "book"}
                  key={`catalog-video-${video.id}`}
                  video={video}
                  meta={videoMeta(video, t)}
                  onOpen={setSelectedVideo}
                  labels={t}
                  onAddToCollection={(item) => addAssetToManualCollection("video", item.id, item.title)}
                />
              ))}
              {videoCatalogHasMore && (
                <button className="catalogLoadMore" type="button" disabled={videoCatalogLoading} onClick={() => loadVideoCatalogPage(videoCatalog.length)}>
                  {videoCatalogLoading ? t.loadingVideos : t.loadMore}
                </button>
              )}
            </div>}
          </section>
        )}

        {view === "about" && (
          <section className="aboutPage panel">
            <div className="aboutHero">
              <span className="aboutMark">FS</span>
              <div>
                <h1>{clientInfo?.serviceName || "FolioSpace Library"}</h1>
                <p>{t.aboutSubtitle}</p>
              </div>
            </div>
            <div className="aboutGrid">
              <div>
                <span>{t.version}</span>
                <strong>{clientInfo?.serviceVersion || "0.90"}</strong>
              </div>
              <div>
                <span>{t.apiVersion}</span>
                <strong>{clientInfo?.apiVersion || "v1"}</strong>
              </div>
              <div>
                <span>{t.copyright}</span>
                <strong>Copyright © 2026 funland co.,Ltd.</strong>
              </div>
            </div>
            <section className="aboutSection">
              <h2>{t.supportedFormats}</h2>
              <div className="formatChips">
                {(clientInfo?.supportedFormats || ["cbz", "zip", "epub", "pdf", "mp4", "mkv"]).map((format) => (
                  <span key={format}>{format.toUpperCase()}</span>
                ))}
              </div>
            </section>
            <section className="aboutSection">
              <h2>{t.capabilities}</h2>
              <div className="capabilityList">
                {Object.entries(clientInfo?.capabilities || {})
                  .filter(([, enabled]) => enabled)
                  .slice(0, 18)
                  .map(([name]) => (
                    <span key={name}>{formatCapabilityName(name)}</span>
                  ))}
              </div>
            </section>
            <section className="aboutSection" aria-label="TMDB attribution">
              <h2>TMDB</h2>
              <a href="https://www.themoviedb.org" target="_blank" rel="noreferrer">
                <img src="/tmdb.svg" width="130" height="32" alt="The Movie Database (TMDB)" />
              </a>
              <p>This product uses the TMDB API but is not endorsed or certified by TMDB.</p>
              <a href="https://github.com/funland/foliospace-Library/blob/main/docs/tmdb-setup.md" target="_blank" rel="noreferrer">TMDB setup / 自备令牌与许可说明</a>
            </section>
          </section>
        )}

        {view === "reader" && (
          <section className={readerClassName} ref={readerRef}>
            {selectedBook ? (
              <>
                <div className={showComicPageJump ? "readerHeader pageJumpHeader" : "readerHeader"}>
                  <div className="readerTitle">
                    <strong>{selectedBook.title}</strong>
                    {selectedBook.creator && <em>{selectedBook.creator}</em>}
                    {showComicPageJump ? (
                      <ComicPageJump
                        key={selectedBook.id}
                        pageIndex={pageIndex}
                        total={pages.length}
                        label={t.comicPageNumber}
                        action={t.comicPageGo}
                        rangeError={t.comicPageRange(pages.length)}
                        onJump={(index) => void setReaderPage(selectedBook, index)}
                      />
                    ) : <span>
                      {selectedBook.format === "epub"
                        ? epubChapterLabel(epubManifest, pageIndex) || t.epubChapter(pageIndex + 1)
                        : <>{pageIndex + 1}{readerPageMode === "double" && pageIndex + 1 < readerTotalPages(selectedBook, pages.length, pdfPageCount)
                            ? `-${pageIndex + 2}` : ""} / {Math.max(readerTotalPages(selectedBook, pages.length, pdfPageCount), 1)}</>}
                    </span>}
                  </div>
                  <div className="readerToolbar" aria-label="Reader options">
                    <button onClick={returnToLibrary}>{t.backToShelf}</button>
                    {comicChapters.length > 0 && (
                      <button type="button" aria-expanded={comicTocOpen} aria-controls="comic-chapter-list"
                        onClick={() => setComicTocOpen((value) => !value)}>{t.contents}</button>
                    )}
                    {selectedBook.format === "epub" ? (
                      <>
                        <button className="epubContentsButton" onClick={() => setEpubTocOpen((value) => !value)}>{t.contents}</button>
                        <div className="segmentedControl epubPageModeControl" role="group" aria-label="EPUB page mode">
                          <button
                            className={epubPageMode === "single" ? "selected" : ""}
                            onClick={() => {
                              epubChapterOpenPosition.current = "start";
                              setEpubPageMode("single");
                              setEpubPagePosition(0);
                            }}
                          >
                            {t.single}
                          </button>
                          <button
                            className={epubPageMode === "double" ? "selected" : ""}
                            onClick={() => {
                              epubChapterOpenPosition.current = "start";
                              setEpubPageMode("double");
                              setEpubPagePosition(0);
                            }}
                          >
                            {t.double}
                          </button>
                        </div>
                        <select value={epubTheme} onChange={(event) => setEpubTheme(event.target.value as EpubTheme)}>
                          <option value="light">{t.light}</option>
                          <option value="sepia">{t.sepia}</option>
                          <option value="dark">{t.dark}</option>
                        </select>
                        <label className="fontControl">
                          <span>{t.text}</span>
                          <input
                            type="range"
                            min="14"
                            max="26"
                            value={epubFontSize}
                            onChange={(event) => setEpubFontSize(Number(event.target.value))}
                          />
                        </label>
                      </>
                    ) : (
                      <>
                        <div className="segmentedControl" role="group" aria-label="Page mode">
                          <button
                            className={readerPageMode === "single" ? "selected" : ""}
                            onClick={() => changeComicReaderPageMode("single")}
                          >
                            {t.single}
                          </button>
                          <button
                            className={readerPageMode === "double" ? "selected" : ""}
                            onClick={() => changeComicReaderPageMode("double")}
                          >
                            {t.double}
                          </button>
                          <button
                            className={readerPageMode === "webtoon" ? "selected" : ""}
                            onClick={() => changeComicReaderPageMode("webtoon")}
                          >
                            {t.webtoon}
                          </button>
                        </div>
                        {hasPagedComicDirection && (
                          <select
                            className="readerComicDirection"
                            aria-label={t.comicDirection}
                            title={t.comicDirection}
                            value={comicDirection}
                            disabled={readerTransition.current || !readerProgressSessions.current.current?.ready}
                            onChange={(event) => changeComicReadingDirection(event.target.value)}
                          >
                            <option value="ltr">{t.comicDirectionLTR}</option>
                            <option value="rtl">{t.comicDirectionRTL}</option>
                          </select>
                        )}
                        {showComicSpreadAlignment && (
                          <button
                            type="button"
                            className="readerSpreadAlignmentButton"
                            aria-pressed={comicSpreadShifted}
                            disabled={pages.length < 2 || displayedPageIndex !== pageIndex}
                            title={t.comicSpreadAlignmentHint}
                            onClick={toggleComicSpreadAlignment}
                          >
                            {t.comicSpreadAlignment}
                          </button>
                        )}
                        {selectedBook.format !== "pdf" && readerPageMode === "single" && (
                          <select
                            className="readerFitSelect"
                            aria-label={t.displayMode}
                            title={t.displayMode}
                            value={readerImageDisplayMode}
                            onChange={(event) => setReaderImageDisplayMode(event.target.value as ReaderImageDisplayMode)}
                          >
                            <option value="contain">{t.fitContain}</option>
                            <option value="width">{t.fitWidth}</option>
                            <option value="height">{t.fitHeight}</option>
                          </select>
                        )}
                      </>
                    )}
                    <select
                      className="readerControlLayoutSelect"
                      aria-label={t.controlLayout}
                      title={t.controlLayout}
                      value={readerControlLayout}
                      onChange={(event) => setReaderControlLayout(event.target.value as ReaderControlLayout)}
                    >
                      <option value="balanced">{t.controlBalanced}</option>
                      <option value="left">{t.controlLeft}</option>
                      <option value="right">{t.controlRight}</option>
                    </select>
                    <button className="readerFullscreenButton" onClick={toggleReaderFullscreen}>{readerFullscreen ? t.exitFullscreen : t.fullscreen}</button>
                  </div>
                </div>
                {readerFullscreen && (
                  <button className="readerFullscreenExit" onClick={toggleReaderFullscreen}>
                    {t.exitFullscreen}
                  </button>
                )}
                <div className="readerStateBar">
                  <label>
                    <span>{t.privateStatus}</span>
                    <select
                      value={privateDraft.status}
                      onChange={(event) => setPrivateDraft((draft) => ({ ...draft, status: event.target.value }))}
                    >
                      <option value="">{t.none}</option>
                      <option value="want">{t.want}</option>
                      <option value="reading">{t.reading}</option>
                      <option value="finished">{t.finished}</option>
                      <option value="dropped">{t.dropped}</option>
                    </select>
                  </label>
                  <label className="inlineCheck">
                    <input
                      type="checkbox"
                      checked={privateDraft.favorite}
                      onChange={(event) => setPrivateDraft((draft) => ({ ...draft, favorite: event.target.checked }))}
                    />
                    {t.favorite}
                  </label>
                  <label>
                    <span>{t.rating}</span>
                    <input
                      type="number"
                      min="0"
                      max="5"
                      value={privateDraft.rating}
                      onChange={(event) => setPrivateDraft((draft) => ({ ...draft, rating: Number(event.target.value) }))}
                    />
                  </label>
                  <label className="wideStateField">
                    <span>{t.tags}</span>
                    <input
                      value={privateDraft.tags.join(", ")}
                      onChange={(event) => setPrivateDraft((draft) => ({ ...draft, tags: event.target.value.split(",") }))}
                      placeholder={t.tagsPlaceholder}
                    />
                  </label>
                  <label className="wideStateField">
                    <span>{t.note}</span>
                    <input
                      value={privateDraft.summary}
                      onChange={(event) => setPrivateDraft((draft) => ({ ...draft, summary: event.target.value }))}
                      placeholder={t.privateNote}
                    />
                  </label>
                  <button onClick={savePrivateState} disabled={privateSaving}>
                    {privateSaving ? t.saving : t.save}
                  </button>
                </div>
                {(selectedBook.creator || selectedBook.description) && (
                  <section className={bookDetailsOpen ? "bookDetails open" : "bookDetails"}>
                    <button onClick={() => setBookDetailsOpen((value) => !value)}>
                      {bookDetailsOpen ? t.hideBookDetails : t.showBookDetails}
                    </button>
                    <div>
                      {selectedBook.creator && <strong>{selectedBook.creator}</strong>}
                      {selectedBook.description && <p>{selectedBook.description}</p>}
                    </div>
                  </section>
                )}
                <div
                  ref={pageStageRef}
                  className={`pageStage ${selectedBook.format === "epub" ? "epub" : selectedBook.format === "pdf" ? `pdf ${readerPageMode === "webtoon" ? "webtoon" : ""}` : `${readerPageMode}${readerPageMode === "single" ? ` fit-${readerImageDisplayMode}` : ""}`}`}
                  onMouseDownCapture={handleReaderMouseDown}
                  onTouchStartCapture={handleReaderTouchStart}
                >
                  <button className="pageEdge previous" aria-label={leftTurnLabel} onClick={() => goReaderPhysical("previous")} />
                  <button className="pageEdge next" aria-label={rightTurnLabel} onClick={() => goReaderPhysical("next")} />
                  {showReaderThumbControls && (
                    <div className={`readerThumbControls ${readerControlLayout}`} aria-label={t.controlLayout}>
                      <button aria-label={leftTurnLabel} title={leftTurnLabel} onClick={() => goReaderPhysical("previous")}>‹</button>
                      <button aria-label={rightTurnLabel} title={rightTurnLabel} onClick={() => goReaderPhysical("next")}>›</button>
                    </div>
                  )}
                  {readerLoadState === "loading" && selectedBook.format !== "epub" && selectedBook.format !== "pdf" && pageIndex !== displayedPageIndex && (
                    <div className="pageLoading floating" role="status" aria-live="polite">
                      <div className="pageProgress"><div /></div>
                      <span>{t.loadingPage(pageIndex + 1)}</span>
                    </div>
                  )}
                  {readerLoadState === "error" && (
                    <div className="pageLoading errorState" role="alert">
                      <strong>{t.pageFailed(pageIndex + 1)}</strong>
                      <button onClick={() => readerProgressSessions.current.current?.ready ? setReaderRetryKey((value) => value + 1) : void openBook(selectedBook)}>{t.retry}</button>
                    </div>
                  )}
                  {comicTocOpen && comicChapters.length > 0 && (
                    <nav id="comic-chapter-list" className="epubToc comicChapterList" aria-label={t.contents}>
                      {comicChapters[0].startIndex > 0 && (
                        <button type="button" className={pageIndex < comicChapters[0].startIndex ? "active" : ""}
                          onClick={() => { setComicTocOpen(false); void setReaderPage(selectedBook, 0); }}>
                          {t.comicOuterPages}
                        </button>
                      )}
                      {comicChapters.map((chapter, index) => (
                        <div key={`${index}-${chapter.name}`}>
                          <button type="button" disabled={chapter.pageCount === 0}
                            className={pageIndex >= chapter.startIndex && pageIndex < chapter.startIndex + chapter.pageCount ? "active" : ""}
                            onClick={() => { setComicTocOpen(false); void setReaderPage(selectedBook, chapter.startIndex); }}>
                            {chapter.name}
                          </button>
                          {chapter.warning && <small>{chapter.warning}</small>}
                        </div>
                      ))}
                    </nav>
                  )}
                  {selectedBook.format === "epub" ? (
                    <>
                      {epubTocOpen && epubManifest && (
                        <div className="epubToc">
                          {((epubManifest.toc?.length ?? 0) > 0
                            ? epubManifest.toc
                            : epubManifest.spine.map((item) => ({
                                label: t.epubChapter(item.index + 1),
                                href: item.href,
                                index: item.index,
                              }))
                          ).map((item) => (
                            <button
                              className={item.index === pageIndex ? "active" : ""}
                              key={`${item.index}-${item.href}`}
                              onClick={() => jumpToEpubChapter(item)}
                            >
                              {item.label}
                            </button>
                          ))}
                        </div>
                      )}
                      {epubReturnStack.length > 0 && (
                        <button className="epubReturnButton" onClick={returnFromEpubLink}>{t.epubReturnToText}</button>
                      )}
                      <EpubFrame
                        book={selectedBook}
                        onKeyDown={handleReaderKeyDown}
                        manifest={epubManifest}
                        pageIndex={pageIndex}
                        pageMode={epubPageMode}
                        fontSize={epubFontSize}
                        theme={epubTheme}
                        pagePosition={epubPagePosition}
                        navigation={epubNavigation}
                        onNavigate={(href, label) => jumpToEpubHref(href, label, undefined, true)}
                        onNavigationUnavailable={() => setStatus(t.epubLinkUnavailable)}
                        onMetrics={(count, position) => {
                          const restoredPosition = epubRestorePosition.current;
                          if (restoredPosition !== null) {
                            if (count > restoredPosition) {
                              epubRestorePosition.current = null;
                            }
                            setEpubPageCount(Math.max(count, restoredPosition + 1));
                            setEpubPagePosition(Math.max(0, restoredPosition));
                            setReaderLoadState("ready");
                            return;
                          }
                          const openPosition = epubChapterOpenPosition.current;
                          if (openPosition !== "start") {
                            const resolvedPosition = resolveEpubOpenPosition(openPosition, count);
                            setEpubPageCount(count);
                            setEpubPagePosition(resolvedPosition);
                            setReaderLoadState("ready");
                            return;
                          }
                          setEpubPageCount(count);
                          setEpubPagePosition(position);
                          setReaderLoadState("ready");
                        }}
                      />
                    </>
                  ) : selectedBook.format === "pdf" ? (
                    <PdfReader
                      book={selectedBook}
                      pageIndex={pageIndex}
                      pageMode={readerPageMode}
                      onPageCount={(count) => setPdfPageCount(count)}
                      onUserNavigate={() => { if (!readerTransition.current) readerProgressSessions.current.markUserChange(); }}
                      onPageChange={(nextIndex) => {
                        if (readerTransition.current) return;
                        setPageIndex((value) => (value === nextIndex ? value : nextIndex));
                        setDisplayedPageIndex((value) => (value === nextIndex ? value : nextIndex));
                      }}
                    />
                  ) : useWebtoonReader ? (
                    <div
                      ref={webtoonRef}
                      className="webtoonReader"
                      onScroll={handleWebtoonScroll}
                      onWheel={markWebtoonUserScroll}
                      onTouchStart={markWebtoonUserScroll}
                      onPointerDown={markWebtoonUserScroll}
                      aria-live="polite"
                    >
                      {pages.map((page) => {
                        const shouldRenderImage = Math.abs(page.index - pageIndex) <= WEBTOON_RENDER_RADIUS;
                        const measuredHeight = webtoonPageHeights[page.index] || WEBTOON_PLACEHOLDER_HEIGHT;
                        return (
                          <div
                            className={shouldRenderImage ? "webtoonPage" : "webtoonPage unloaded"}
                            data-page-index={page.index}
                            data-page-key={webtoonPageKey(page)}
                            key={`${selectedBook.id}-${page.index}`}
                            style={{ ...(shouldRenderImage ? {} : { minHeight: measuredHeight }), ...webtoonImageFitStyle(page) }}
                          >
                            {shouldRenderImage ? (
                              <img
                                src={authenticatedResourcePath(comicPageDisplayPath(selectedBook.id, page, page.index))}
                                alt={page.name}
                                draggable={false}
                                loading="eager"
                                onLoad={(event) => handleWebtoonImageSettled(event, page)}
                                onError={(event) => handleWebtoonImageSettled(event, page)}
                              />
                            ) : (
                              <span className="webtoonPlaceholder" aria-hidden="true" />
                            )}
                          </div>
                        );
                      })}
                    </div>
                  ) : (
                    <div ref={pageSpreadRef} className="pageSpread" data-reading-direction={pagedComicDirection} aria-live="polite">
                      {visibleComicPages.map((visibleIndex) => (
                        <img
                          key={`${selectedBook.id}-${visibleIndex}`}
                          src={authenticatedResourcePath(comicPageDisplayPath(selectedBook.id, pages[visibleIndex], visibleIndex))}
                          alt={pages[visibleIndex]?.name ?? ""}
                          draggable={false}
                        />
                      ))}
                    </div>
                  )}
                </div>
                {!useWebtoonReader && (
                  <div className="readerControls">
                    <button className="readerControlPrevious" onClick={goReaderPrevious}>{t.previous}</button>
                    {selectedBook.format === "epub" && (
                      <span className="epubProgress">
                        {t.epubChapterPageLabel(Math.min(epubPagePosition + 1, epubPageCount), epubPageCount)}
                      </span>
                    )}
                    <input
                      type="range"
                      aria-label={selectedBook.format === "epub" ? t.epubChapterSlider : t.pageSlider}
                      min="0"
                      max={Math.max(0, readerTotalPages(selectedBook, pages.length, pdfPageCount) - 1)}
                      value={pageIndex}
                      onChange={(event) => setReaderPage(selectedBook, Number(event.target.value))}
                    />
                    <button className="readerControlNext" onClick={goReaderNext}>{t.next}</button>
                  </div>
                )}
              </>
            ) : (
              <div className="empty">{t.selectBook}</div>
            )}
          </section>
        )}

        {view === "jobs" && (
          <div className="jobLayout">
            <section className="panel">
              <h1>{t.jobs}</h1>
              <div className="scanSettings">
                <div>
                  <strong>{t.scanWorkers}</strong>
                  <small>{t.scanWorkersHint}</small>
                </div>
                <input
                  type="range"
                  min="1"
                  max="8"
                  value={scanWorkerDraft}
                  onChange={(event) => setScanWorkerDraft(Number(event.target.value))}
                />
                <span>{scanWorkerDraft}</span>
                <button onClick={saveScanSettings} disabled={scanSettingsSaving || scanWorkerDraft === scanSettings.scanWorkers}>
                  {scanSettingsSaving ? t.saving : t.save}
                </button>
              </div>
              <div className="thumbnailWorkerPanel">
                <div className="thumbnailWorkerHeader">
                  <div>
                    <strong>{t.thumbnailWorker}</strong>
                    <small>{t.thumbnailWorkerHint}</small>
                  </div>
                  <span className={`workerBadge ${thumbnailWorkerStatus?.status || "idle"}`}>{jobStatusLabel(thumbnailWorkerStatus?.status || "idle", locale)}</span>
                </div>
                <small>{presentationCopy(locale).jobCount}</small>
                <div className="thumbnailStats">
                  <span>{t.thumbnailQueued}<strong>{thumbnailWorkerStatus?.queued ?? 0}</strong></span>
                  <span>{t.thumbnailRunning}<strong>{thumbnailWorkerStatus?.running ?? 0}</strong></span>
                  <span>{t.thumbnailReady}<strong>{thumbnailWorkerStatus?.ready ?? 0}</strong></span>
                  <span>{t.thumbnailFailed}<strong>{thumbnailWorkerStatus?.failed ?? 0}</strong></span>
                  <span>{t.thumbnailCancelled}<strong>{thumbnailWorkerStatus?.cancelled ?? 0}</strong></span>
                </div>
                {hasThumbnailCacheDetails(thumbnailWorkerStatus) && thumbnailWorkerStatus?.cache && (
                  <div className="thumbnailCachePanel">
                    <div className="thumbnailCacheHeader">
                      <strong>{t.thumbnailCache}</strong>
                      <small>
                        {t.thumbnailCacheHint(
                          thumbnailWorkerStatus.cache.algorithmVersion,
                          thumbnailWorkerStatus.cache.smallWidth,
                          thumbnailWorkerStatus.cache.mediumWidth,
                        )}
                      </small>
                    </div>
                    <div className="thumbnailStats">
                      <span>{t.thumbnailCacheFiles}<strong>{thumbnailWorkerStatus.cache.files}</strong></span>
                      <span>{t.thumbnailCacheSize}<strong>{formatBytes(thumbnailWorkerStatus.cache.bytes)}</strong></span>
                      <span>{t.thumbnailCacheReady}<strong>{thumbnailWorkerStatus.cache.readyFiles}</strong></span>
                      <span>{t.thumbnailCacheMissing}<strong>{thumbnailWorkerStatus.cache.missingFiles}</strong></span>
                      <span>{t.thumbnailCacheStale}<strong>{thumbnailWorkerStatus.cache.staleFiles}</strong></span>
                      <span>{t.thumbnailCacheOrphans}<strong>{thumbnailWorkerStatus.cache.orphanFiles}</strong></span>
                    </div>
                  </div>
                )}
                <small>{hasThumbnailCacheDetails(thumbnailWorkerStatus) ? presentationCopy(locale).cacheHint : presentationCopy(locale).cacheUnchecked}</small>
                {thumbnailWorkerStatus?.activeJob?.bookTitle && (
                  <small className="thumbnailActive">
                    {t.thumbnailActive}: {thumbnailWorkerStatus.activeJob.bookTitle} · {thumbnailWorkerStatus.activeJob.size}
                  </small>
                )}
                {thumbnailWorkerStatus?.lastError && <small className="thumbnailError">{thumbnailWorkerStatus.lastError}</small>}
                <div className="jobActions">
                  {thumbnailWorkerStatus?.paused ? (
                    <button onClick={() => controlThumbnailWorker("resume")} disabled={thumbnailWorkerBusy}>{t.resume}</button>
                  ) : (
                    <button onClick={() => controlThumbnailWorker("pause")} disabled={thumbnailWorkerBusy}>{t.pause}</button>
                  )}
                  <button className="danger" onClick={() => controlThumbnailWorker("cancel")} disabled={thumbnailWorkerBusy || !thumbnailWorkerStatus?.queued}>{t.cancel}</button>
                  <button onClick={() => controlThumbnailWorker("cleanupOrphans")} disabled={thumbnailWorkerBusy || !thumbnailWorkerStatus?.cache?.orphanFiles}>{t.cleanupThumbnailOrphans}</button>
                  <button onClick={refreshThumbnailWorkerStatus} disabled={thumbnailWorkerBusy}>{t.refreshThumbnailWorker}</button>
                </div>
              </div>
              <div className="quickScanBox">
                <div>
                  <strong>{t.quickScan}</strong>
                  <small>{t.quickScanHint}</small>
                </div>
                <select
                  value={quickScanLibraryId || libraries[0]?.id || 0}
                  onChange={(event) => setQuickScanLibraryId(Number(event.target.value))}
                  aria-label={t.libraries}
                >
                  {libraries.map((library) => (
                    <option value={library.id} key={library.id}>
                      {library.name}
                    </option>
                  ))}
                </select>
                <input
                  value={quickScanPath}
                  onChange={(event) => setQuickScanPath(event.target.value)}
                  placeholder="/library/韩漫/某作品/Chap.263.zip"
                />
                <button onClick={quickScan} disabled={quickScanRunning || !!activeQuickScanJob || !quickScanPath.trim() || libraries.length === 0}>
                  {activeQuickScanJob ? t.quickScanAlreadyRunning(activeQuickScanJob.id) : quickScanRunning ? t.quickScanRunning : t.quickScanAction}
                </button>
                <select
                  value={recentScanLimit}
                  onChange={(event) => setRecentScanLimit(Number(event.target.value))}
                  aria-label={t.recentScanLimit}
                >
                  {[10, 20, 50, 100, 200].map((limit) => (
                    <option value={limit} key={limit}>
                      {t.recentScanLimitOption(limit)}
                    </option>
                  ))}
                </select>
                <button onClick={recentScan} disabled={recentScanRunning || !!activeRecentScanJob || libraries.length === 0}>
                  {activeRecentScanJob ? t.quickScanAlreadyRunning(activeRecentScanJob.id) : recentScanRunning ? t.quickScanRunning : t.recentScanAction}
                </button>
                {activeQuickScanJob && <small>{t.quickScanAlreadyRunningHint(activeQuickScanJob.id)}</small>}
                {activeRecentScanJob && <small>{t.recentScanAlreadyRunningHint(activeRecentScanJob.id)}</small>}
              </div>
              <small>{presentationCopy(locale).recentJobs}</small>
              {jobs.map((job) => (
                <button className="jobRow" key={job.id} onClick={() => openJob(job)}>
                  <strong>{t.job} #{job.id} · {scanJobDescription(job, libraries.find(library => library.id === job.libraryId), locale)}</strong>
                  <small>
                    {jobStatusLabel(job.status, locale)} · {t.discovered} {job.discoveredFiles} · {t.indexed} {job.indexedFiles} · {t.skipped} {job.skippedFiles} ·{" "}
                    {t.errors} {job.errorCount} · {t.metadata} {job.metadataUpdatedFiles} · {t.moved} {job.reclassifiedFiles} · {t.elapsed} {formatElapsed(job, nowTick)}
                  </small>
                  {job.currentPath && <span>{job.currentPath}</span>}
                </button>
              ))}
            </section>

            <section className="panel">
              <h1>{selectedJobLatest ? `${t.job} #${selectedJobLatest.id}` : t.jobDetail}</h1>
              {selectedJobLatest ? (
                <div className="jobDetail">
                  <div className="statGrid">
                    <span>{t.jobStatus}<strong>{jobStatusLabel(selectedJobLatest.status, locale)}</strong></span>
                    <span>{t.discovered}<strong>{selectedJobLatest.discoveredFiles}</strong></span>
                    <span>{t.indexed}<strong>{selectedJobLatest.indexedFiles}</strong></span>
                    <span>{t.skipped}<strong>{selectedJobLatest.skippedFiles}</strong></span>
                    <span>{t.errors}<strong>{selectedJobLatest.errorCount}</strong></span>
                    <span>{t.metadata}<strong>{selectedJobLatest.metadataUpdatedFiles}</strong></span>
                    <span>{t.moved}<strong>{selectedJobLatest.reclassifiedFiles}</strong></span>
                    <span>{t.elapsed}<strong>{formatElapsed(selectedJobLatest, nowTick)}</strong></span>
                  </div>
                  <div className="jobActions">
                    {canPauseJob(selectedJobLatest) && <button onClick={() => controlJob(selectedJobLatest, "pause")}>{t.pause}</button>}
                    {canResumeJob(selectedJobLatest) && <button onClick={() => controlJob(selectedJobLatest, "resume")}>{t.resume}</button>}
                    {canCancelJob(selectedJobLatest) && <button className="danger" onClick={() => controlJob(selectedJobLatest, "cancel")}>{t.cancel}</button>}
                  </div>
                  <small>{presentationCopy(locale).target}: {selectedJobLatest.targetPath || libraries.find(library => library.id === selectedJobLatest.libraryId)?.rootPath || "—"}</small>
                  {selectedJobLatest.currentPath && <code className="currentPath">{selectedJobLatest.currentPath}</code>}
                  <h2>{t.events}</h2>
                  <div className="eventList">
                    {jobEvents.map((event) => (
                      <div className={`event ${event.level}`} key={event.id}>
                        <code>{event.level}</code>
                        <span>{event.message}</span>
                      </div>
                    ))}
                  </div>
                  <h2>{t.errors}</h2>
                  <div className="table compact">
                    {jobErrors.map((item) => (
                      <div className="errorRow" key={item.id}>
                        <code>{item.resolved ? bookHealthCopy(locale).resolved : bookFileIssueLabel(item.code, locale)}</code>
                        <span className="errorPath" title={item.path}>{item.path}</span>
                        <small>{bookFileIssueReason(item.code, locale)}<br />{item.message}</small>
                      </div>
                    ))}
                  </div>
                </div>
              ) : (
                <div className="empty">{t.selectJob}</div>
              )}
            </section>
          </div>
        )}

        {view === "errors" && (
          <section className="panel">
            <h1>{t.errors}</h1>
            <p>{bookHealthCopy(locale).hint}</p>
            <div className="table">
              {errors.map((item) => (
                <div className="errorRow" key={item.id}>
                  <code>{item.resolved ? bookHealthCopy(locale).resolved : bookFileIssueLabel(item.code, locale)}</code>
                  <span className="errorPath" title={item.path}>{item.path}</span>
                  <small>{bookFileIssueReason(item.code, locale)}<br />{item.message}</small>
                </div>
              ))}
            </div>
          </section>
        )}
      </section>
      {setupRequired && (
        <div className="authOverlay setupOverlay" role="dialog" aria-modal="true" aria-labelledby="setup-title">
          <form className="authPanel setupPanel" onSubmit={submitSetup}>
            <div className="setupHeader">
              <div>
                <h1 id="setup-title">{setupCopy.title}</h1>
                <small>{setupStatus?.hasLibraries ? setupCopy.existingSummary : setupCopy.freshSummary}</small>
              </div>
              <label className="setupLanguage">
                <span>{setupCopy.language}</span>
                <select value={locale} onChange={(event) => setLocale(event.target.value as Locale)}>
                  <option value="zh">中文</option>
                  <option value="zht">繁體中文</option>
                  <option value="en">English</option>
                  <option value="ja">日本語</option>
                  <option value="ko">한국어</option>
                </select>
              </label>
            </div>
            <section className="setupPrimer" aria-labelledby="setup-spatialemu-title">
              <strong id="setup-spatialemu-title">{setupCopy.optionalTitle}</strong>
              <p>{setupCopy.optionalBody}</p>
              <ul>
                <li>{setupCopy.hostRequirement}</li>
                <li>{setupCopy.configurationRequirement}</li>
              </ul>
              <div className="setupLinks">
                <a href={setupLinks.setupGuide} target="_blank" rel="noreferrer">{setupCopy.setupGuide}</a>
                <a href={setupLinks.learnMore} target="_blank" rel="noreferrer">{setupCopy.learnMore}</a>
              </div>
            </section>
            <label>
              <span>{setupStatus?.authEnabled ? setupCopy.existingToken : setupCopy.newToken}</span>
              <input
                autoFocus
                type="password"
                value={setupToken}
                onChange={(event) => setSetupToken(event.target.value)}
                placeholder={setupStatus?.authEnabled ? setupCopy.existingToken : setupCopy.tokenPlaceholder}
                autoComplete={setupStatus?.authEnabled ? "current-password" : "new-password"}
              />
            </label>
            <label>
              <span>{setupCopy.libraryName}</span>
              <input value={setupName} onChange={(event) => setSetupName(event.target.value)} placeholder={setupCopy.libraryNamePlaceholder} />
            </label>
            <label>
              <span>{setupCopy.containerPath}</span>
              <input value={setupPath} onChange={(event) => setSetupPath(event.target.value)} placeholder={setupCopy.containerPathPlaceholder} />
            </label>
            {setupStatus?.directoryRoots && setupStatus.directoryRoots.length > 0 && (
              <div className="setupRootGrid">
                {setupStatus.directoryRoots.map((root) => (
                  <button
                    type="button"
                    key={root.path}
                    className={setupPath === root.path ? "selected" : ""}
                    aria-pressed={setupPath === root.path}
                    onClick={() => selectSetupRoot(root)}
                  >
                    <strong>{root.name}</strong>
                    <small>{root.path}</small>
                  </button>
                ))}
              </div>
            )}
            <label>
              <span>{setupCopy.assetType}</span>
              <select value={setupAssetType} onChange={(event) => setSetupAssetType(event.target.value as LibraryAssetType)}>
                <option value="mixed">{t.assetTypeMixed}</option>
                <option value="comic">{t.assetTypeComic}</option>
                <option value="book">{t.assetTypeBook}</option>
                <option value="game">{t.assetTypeGame}</option>
                <option value="video">{t.assetTypeVideo}</option>
              </select>
            </label>
            <label>
              <span>{setupCopy.scanWorkers}</span>
              <input
                type="number"
                min="1"
                max="8"
                value={setupScanWorkers}
                onChange={(event) => setSetupScanWorkers(clampScanWorkers(Number(event.target.value)))}
              />
            </label>
            <details className="setupCatalogOptions">
              <summary>{setupCopy.advancedCatalog}</summary>
              <div className="setupCatalogBody">
                <label className="setupCheck">
                  <input type="checkbox" checked={setupGameCatalog.autoAnalyzeAfterScan} onChange={(event) => setSetupGameCatalog((value) => ({ ...value, autoAnalyzeAfterScan: event.target.checked }))} />
                  <span>{setupCopy.catalogAutomation}</span>
                </label>
                <label className="setupCheck">
                  <input type="checkbox" checked={setupGameCatalog.enableLibretroCovers} onChange={(event) => setSetupGameCatalog((value) => ({ ...value, enableLibretroCovers: event.target.checked }))} />
                  <span>{setupCopy.coverLookup}</span>
                </label>
                <details className="setupPolicyFiles">
                  <summary>{setupCopy.policyFiles}</summary>
                  <label><span>FBNeo DAT</span><input value={setupGameCatalog.fbneoDatPath} onChange={(event) => setSetupGameCatalog((value) => ({ ...value, fbneoDatPath: event.target.value }))} /></label>
                  <label><span>MAME listxml</span><input value={setupGameCatalog.mameListXmlPath} onChange={(event) => setSetupGameCatalog((value) => ({ ...value, mameListXmlPath: event.target.value }))} /></label>
                  <label><span>FBNeo runtime targets</span><input value={setupGameCatalog.fbneoTargetsPath} onChange={(event) => setSetupGameCatalog((value) => ({ ...value, fbneoTargetsPath: event.target.value }))} /></label>
                  <label><span>MAME runtime targets</span><input value={setupGameCatalog.mameTargetsPath} onChange={(event) => setSetupGameCatalog((value) => ({ ...value, mameTargetsPath: event.target.value }))} /></label>
                  <label><span>Legacy targets fallback</span><input value={setupGameCatalog.launchTargetsPath} onChange={(event) => setSetupGameCatalog((value) => ({ ...value, launchTargetsPath: event.target.value }))} /></label>
                </details>
              </div>
            </details>
            <p className="setupHint">{setupCopy.mountHint}</p>
            <p className="setupNextStep">
              {setupCopy.nextStepPrefix} <code>{serviceURL}</code> {setupCopy.nextStepSuffix}
            </p>
            {setupError && <span className="authError">{setupError}</span>}
            <button type="submit" disabled={(!setupPath.trim() && !setupStatus?.hasLibraries) || !setupToken.trim()}>
              {setupStatus?.hasLibraries ? setupCopy.saveSetup : setupCopy.initialize}
            </button>
          </form>
        </div>
      )}
      {(!authChecked || authRequired || authError) && (
        <div className="authOverlay" role="dialog" aria-modal="true" aria-labelledby="auth-title">
          <form className="authPanel" onSubmit={submitAuth}>
            <div>
              <h1 id="auth-title">FolioSpace Library</h1>
              <small>
                {authChecked ? setupCopy.authPrompt : authMessage}
              </small>
            </div>
            {authRequired && (
              <>
                <label className="authTokenField">
                  <span>{setupCopy.accessToken}</span>
                  <input
                    autoFocus
                    type="password"
                    value={authInput}
                    onChange={(event) => setAuthInput(event.target.value)}
                    placeholder={setupCopy.accessToken}
                    autoComplete="current-password"
                  />
                </label>
                {authError && <span className="authError">{authError}</span>}
                <button disabled={!authInput.trim()}>{setupCopy.unlock}</button>
              </>
            )}
            {!authRequired && authError && (
              <>
                <span className="authError">{authError}</span>
                <button type="button" onClick={() => window.location.reload()}>
                  Retry
                </button>
              </>
            )}
          </form>
        </div>
      )}
    </main>
  );
}

function CollectionCover({ series }: { series: Series }) {
  const rootRef = useRef<HTMLSpanElement | null>(null);
  const [thumbnail, setThumbnail] = useState<{ url: string; status: string } | null>(
    series.thumbnailUrl ? { url: series.thumbnailUrl, status: series.thumbnailStatus || "pending" } : null,
  );
  const [failed, setFailed] = useState(false);

  useEffect(() => {
    setThumbnail(series.thumbnailUrl ? { url: series.thumbnailUrl, status: series.thumbnailStatus || "pending" } : null);
    setFailed(false);
  }, [series.thumbnailStatus, series.thumbnailUrl]);

  useEffect(() => {
    if (series.thumbnailUrl) return;
    const node = rootRef.current;
    if (!node || thumbnail || failed) return;

    let cancelled = false;
    const load = async () => {
      try {
        const page = await api.booksPage(series.id, { limit: 1, offset: 0, sort: "title" });
        if (!cancelled) {
          const book = page.items[0];
          setThumbnail(book ? {
            url: book.thumbnailUrl || `/api/books/${book.id}/thumbnail?size=small`,
            status: book.thumbnailStatus || "pending",
          } : null);
          setFailed(!book);
        }
      } catch {
        if (!cancelled) setFailed(true);
      }
    };

    if (!("IntersectionObserver" in window)) {
      void load();
      return () => {
        cancelled = true;
      };
    }

    const observer = new IntersectionObserver(
      (entries) => {
        if (entries.some((entry) => entry.isIntersecting)) {
          observer.disconnect();
          void load();
        }
      },
      { rootMargin: "240px" },
    );
    observer.observe(node);
    return () => {
      cancelled = true;
      observer.disconnect();
    };
  }, [failed, series.id, series.thumbnailUrl, thumbnail]);

  return (
    <span ref={rootRef} className="collectionCoverSlot" aria-hidden="true">
      {thumbnail && !failed && (
        <ThumbnailImage
          src={thumbnail.url}
          thumbnailStatus={thumbnail.status}
          alt=""
          loading="lazy"
          onError={() => setFailed(true)}
        />
      )}
    </span>
  );
}

function BookShelf({
  locale,
  title,
  subtitle,
  books,
  onOpen,
  meta,
  labels,
  onAddToCollection,
  largeCovers = false,
  progress = false,
}: {
  locale: string;
  title: string;
  subtitle: string;
  books: Book[];
  onOpen: (book: Book) => void;
  meta: (book: Book) => string;
  labels: Translation;
  onAddToCollection: (book: Book) => void;
  largeCovers?: boolean;
  progress?: boolean;
}) {
  return (
    <div className="bookShelf">
      <div className="bookShelfHeader">
        <div>
          <h1>{title}</h1>
          <small>{subtitle}</small>
        </div>
      </div>
      <div className="shelfScroller">
        {books.map((book) => (
          <div className="shelfBookShell" key={`${title}-${book.id}`}>
            <button className="shelfBook" onClick={() => onOpen(book)} title={book.title}>
              <span className="shelfCover">
                <BookCover book={book} locale={locale} largeCover={largeCovers} />
                <span className="coverBadge">{book.format.toUpperCase()}</span>
              </span>
              <span>
                <strong>{displayText(book.title)}</strong>
                <small>{meta(book)}</small>
                {progress && (
                  <span className="shelfProgress" aria-label={`${readingProgress(book)} percent read`}>
                    <span style={{ width: `${readingProgress(book)}%` }} />
                  </span>
                )}
              </span>
            </button>
            <button
              type="button"
              className="manualCollectionAction"
              onClick={() => onAddToCollection(book)}
              title={labels.addToManualCollection}
              aria-label={labels.addToManualCollection}
            >
              +
            </button>
          </div>
        ))}
      </div>
    </div>
  );
}

type OwnershipPreview = {
  libraryId: number;
  excludedRoots: { libraryId: number; rootPath: string }[];
  conflictingRecords: number;
  examples: { assetType: string; assetId: number; path: string; currentLibraryId: number; expectedLibraryId: number }[];
};

function LibraryOwnershipPreview({ library, libraries, locale }: { library: Library; libraries: Library[]; locale: Locale }) {
  const copy = ownershipPreviewCopy(locale);
  const [preview, setPreview] = useState<OwnershipPreview | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  async function inspect() {
    setBusy(true);
    setError("");
    setPreview(null);
    try {
      setPreview(await request<OwnershipPreview>(`/api/libraries/${library.id}/ownership-preview`));
    } catch (error) {
      setError(error instanceof Error ? error.message : String(error));
    } finally {
      setBusy(false);
    }
  }
  const name = (id: number) => displayText(libraries.find(item => item.id === id)?.name) || `#${id}`;
  return <div className="libraryOwnership">
    <button type="button" disabled={busy} onClick={() => void inspect()}>{busy ? copy.loading : copy.preview}</button>
    {error && <small role="alert">{error}</small>}
    {preview && <div className="libraryOwnershipResult" role="status">
      <small>{copy.hint}</small>
      <strong>{copy.conflicts}: {preview.conflictingRecords}</strong>
      <details><summary>{copy.excluded} ({preview.excludedRoots.length})</summary>
        {preview.excludedRoots.length ? <ul>{preview.excludedRoots.map(root => <li key={root.libraryId}>{name(root.libraryId)} · <code>{root.rootPath}</code></li>)}</ul> : <small>{copy.none}</small>}
      </details>
      {preview.examples.length > 0 && <details><summary>{copy.examples}</summary><ul>{preview.examples.map(item => <li key={`${item.assetType}-${item.assetId}`}><code>{item.path}</code><small>{copy.current}: {name(item.currentLibraryId)} → {copy.expected}: {name(item.expectedLibraryId)}</small></li>)}</ul></details>}
    </div>}
  </div>;
}

function CollectionCard({
  item,
  library,
  locale,
  selected,
  labels,
  onOpen,
  onStateChange,
}: {
  item: Series;
  library?: Library;
  locale: Locale;
  selected: boolean;
  labels: Translation;
  onOpen: (item: Series) => void;
  onStateChange: (item: Series, patch: Partial<CollectionPrivateState>) => void;
}) {
  const title = collectionDisplayTitle(item, library);
  return (
    <div className="collectionCardShell">
      <button
        className={selected ? "collectionCard selected" : "collectionCard"}
        onClick={() => onOpen(item)}
        onMouseDown={(event) => event.preventDefault()}
        title={title}
      >
        <span className={collectionThumbClass(item)}>
          {item.collectionType !== "game_platform" && (
            <CollectionCover series={item} />
          )}
          <span className="collectionInitials">{collectionInitials(title)}</span>
        </span>
        <strong>{title}</strong>
        <em>{item.collectionType === "directory" ? `${collectionCountScope("collection", locale)} · ` : ""}{collectionCountLabel(item, labels)}</em>
      </button>
      <div className="collectionActions">
        <button
          type="button"
          className={item.favorite ? "collectionAction active" : "collectionAction"}
          onClick={() => onStateChange(item, { favorite: !item.favorite })}
          title={labels.collectionFavorite}
          aria-label={labels.collectionFavorite}
        >
          ★
        </button>
        <button
          type="button"
          className={item.liked ? "collectionAction active" : "collectionAction"}
          onClick={() => onStateChange(item, { liked: !item.liked })}
          title={labels.collectionLike}
          aria-label={labels.collectionLike}
        >
          ♥
        </button>
      </div>
    </div>
  );
}

function BookCover({ book, locale, largeCover = false }: { book: Book; locale: string; largeCover?: boolean }) {
  const src = book.thumbnailUrl || `/api/books/${book.id}/thumbnail?size=small`;
  return (
    <>
      <ThumbnailImage
        src={src}
        thumbnailStatus={book.thumbnailStatus || "pending"}
        alt=""
        loading="lazy"
        revealOnLoad
      />
      <SourceCoverOverlay sourceCoverUrl={largeCover ? book.coverUrl || `/api/books/${book.id}/cover` : undefined} />
      {book.fileErrorCode && <span className="bookHealthBadge" title={bookFileIssueReason(book.fileErrorCode, locale)}>{bookFileIssueLabel(book.fileErrorCode, locale)}</span>}
    </>
  );
}

const thumbnailFallbackImage = "/bookshelf-bg-v2.jpg";

function SourceCoverOverlay({ sourceCoverUrl }: { sourceCoverUrl?: string }) {
  const [sourceCoverLoaded, setSourceCoverLoaded] = useState(false);
  const [sourceCoverFailed, setSourceCoverFailed] = useState(false);

  useEffect(() => {
    setSourceCoverLoaded(false);
    setSourceCoverFailed(false);
  }, [sourceCoverUrl]);

  if (!sourceCoverUrl || sourceCoverFailed) return null;

  return (
    <img
      className={`sourceCoverImage${sourceCoverLoaded ? " loaded" : ""}`}
      src={authenticatedResourcePath(sourceCoverUrl)}
      alt=""
      loading="lazy"
      data-thumbnail-status={sourceCoverLoaded ? "source-cover" : "source-cover-loading"}
      onLoad={() => setSourceCoverLoaded(true)}
      onError={() => setSourceCoverFailed(true)}
    />
  );
}

function ThumbnailImage({
  src,
  thumbnailStatus,
  alt,
  loading,
  onError,
  revealOnLoad = false,
}: {
  src: string;
  thumbnailStatus?: string;
  alt: string;
  loading?: "eager" | "lazy";
  onError?: () => void;
  revealOnLoad?: boolean;
}) {
  const [refreshNonce, setRefreshNonce] = useState(0);
  const [fallbackVisible, setFallbackVisible] = useState(false);
  const coverImage = useRef<HTMLImageElement>(null);
  const [coverReveal, setCoverReveal] = useState<"loading" | "immediate" | "fade">("loading");

  useEffect(() => {
    setRefreshNonce(0);
    setFallbackVisible(false);
  }, [src, thumbnailStatus]);

  useEffect(() => {
    if (!src || (thumbnailStatus === "ready" && !fallbackVisible)) return;
    let cancelled = false;
    let timer: number | null = null;
    let attempts = 0;
    let consecutiveErrors = 0;

    const poll = async () => {
      try {
        const pollUrl = authenticatedResourcePath(withThumbnailRefreshParam(src, attempts + 1));
        const response = await fetch(pollUrl, { method: "HEAD" });
        const contentType = response.headers.get("Content-Type") || "";
        if (!cancelled && response.ok && contentType.toLowerCase().startsWith("image/")) {
          const fallbackKind = response.headers.get("X-FolioSpace-Thumbnail-Fallback") || "";
          consecutiveErrors = 0;
          setFallbackVisible(false);
          if (!fallbackKind || attempts === 0 || fallbackVisible) {
            setRefreshNonce((value) => value + 1);
          }
          if (!fallbackKind) return;
        } else if (!cancelled && !response.ok) {
          consecutiveErrors += 1;
          if (consecutiveErrors >= 3) setFallbackVisible(true);
        }
      } catch {
        consecutiveErrors += 1;
        if (!cancelled && consecutiveErrors >= 3) setFallbackVisible(true);
      }
      attempts += 1;
      if (!cancelled && attempts < 60) {
        timer = window.setTimeout(poll, 1800);
      } else if (!cancelled) {
        setFallbackVisible(true);
      }
    };

    timer = window.setTimeout(poll, fallbackVisible ? 200 : 1200);
    return () => {
      cancelled = true;
      if (timer !== null) window.clearTimeout(timer);
    };
  }, [fallbackVisible, src, thumbnailStatus]);

  const resolvedSrc = refreshNonce > 0 ? withThumbnailRefreshParam(src, refreshNonce) : src;
  const imageSrc = fallbackVisible ? thumbnailFallbackImage : authenticatedResourcePath(resolvedSrc);
  const revealCover = revealOnLoad && !fallbackVisible;

  useLayoutEffect(() => {
    if (!revealCover) return;
    const image = coverImage.current;
    // An image already available at commit can be visible on the first paint.
    setCoverReveal(image?.complete && image.naturalWidth > 0 ? "immediate" : "loading");
  }, [imageSrc, revealCover]);

  return (
    <img
      ref={revealCover ? coverImage : undefined}
      src={imageSrc}
      alt={alt}
      loading={loading}
      data-thumbnail-status={fallbackVisible ? "fallback" : thumbnailStatus || "pending"}
      data-cover-reveal={revealCover ? coverReveal : undefined}
      onLoad={revealCover ? () => setCoverReveal((value) => value === "immediate" ? value : "fade") : undefined}
      onError={() => {
        if (!fallbackVisible) {
          setFallbackVisible(true);
          return;
        }
        onError?.();
      }}
    />
  );
}

function PdfReader({
  book,
  pageIndex,
  pageMode,
  onPageCount,
  onPageChange,
  onUserNavigate,
}: {
  book: Book;
  pageIndex: number;
  pageMode: ReaderPageMode;
  onPageCount: (count: number) => void;
  onPageChange?: (pageIndex: number) => void;
  onUserNavigate?: () => void;
}) {
  const containerRef = useRef<HTMLDivElement | null>(null);
  const canvasRefs = useRef<Record<number, HTMLCanvasElement | null>>({});
  const renderTasksRef = useRef<Record<number, { cancel: () => void } | null>>({});
  const scrollFrameRef = useRef<number | null>(null);
  const [documentProxy, setDocumentProxy] = useState<PDFDocumentProxy | null>(null);
  const [renderError, setRenderError] = useState("");
  const [sizeTick, setSizeTick] = useState(0);
  const [pdfWebtoonPageHeights, setPDFWebtoonPageHeights] = useState<Record<number, number>>({});

  useEffect(() => {
    const node = containerRef.current;
    if (!node) return;
    const observer = new ResizeObserver(() => setSizeTick((value) => value + 1));
    observer.observe(node);
    return () => observer.disconnect();
  }, []);

  useEffect(() => {
    let cancelled = false;
    setDocumentProxy(null);
    setRenderError("");
    setPDFWebtoonPageHeights({});
    Object.values(canvasRefs.current).forEach((canvas) => releasePDFCanvas(canvas));
    canvasRefs.current = {};
    Object.values(renderTasksRef.current).forEach((task) => task?.cancel());
    renderTasksRef.current = {};
    const token = getAuthToken();
    const task = getDocument({
      url: authenticatedResourcePath(`/api/books/${book.id}/pages/0`),
      httpHeaders: token ? { Authorization: `Bearer ${token}` } : undefined,
      withCredentials: true,
    });

    task.promise
      .then((pdf) => {
        if (cancelled) {
          void pdf.destroy();
          return;
        }
        setDocumentProxy(pdf);
        onPageCount(pdf.numPages);
      })
      .catch((error) => {
        if (!cancelled) setRenderError(error instanceof Error ? error.message : "PDF failed to load");
      });

    return () => {
      cancelled = true;
      Object.values(canvasRefs.current).forEach((canvas) => releasePDFCanvas(canvas));
      canvasRefs.current = {};
      void task.destroy();
    };
  }, [book.id]);

  const renderPageIndex = pageIndex;

  useEffect(() => {
    if (!documentProxy || !containerRef.current) return;
    let cancelled = false;
    const pdf = documentProxy;
    const container = containerRef.current;
    Object.values(renderTasksRef.current).forEach((task) => task?.cancel());
    renderTasksRef.current = {};
    const rect = container.getBoundingClientRect();
    const isWebtoonMode = pageMode === "webtoon";
    const gap = pageMode === "double" ? 18 : 0;
    const pagesToRender = pdfRenderablePages(renderPageIndex, pdf.numPages, pageMode);
    const renderableSet = new Set(pagesToRender);
    Object.entries(canvasRefs.current).forEach(([key, canvas]) => {
      const pageNumber = Number(key);
      if (!renderableSet.has(pageNumber)) {
        releasePDFCanvas(canvas);
        delete canvasRefs.current[pageNumber];
      }
    });
    const slotWidth = isWebtoonMode
      ? Math.max(160, Math.min(rect.width - 32, 840))
      : Math.max(120, (rect.width - gap) / Math.max(1, pagesToRender.length));
    const slotHeight = Math.max(160, rect.height);

    async function render() {
      try {
        for (const pageNumber of pagesToRender) {
          const canvas = canvasRefs.current[pageNumber];
          if (!canvas) continue;
          const page = await pdf.getPage(pageNumber);
          if (cancelled) return;
          try {
            const baseViewport = page.getViewport({ scale: 1 });
            const rawDpr = Math.max(1, window.devicePixelRatio || 1);
            const dpr = isWebtoonMode ? 1 : rawDpr;
            const cssScale = isWebtoonMode
              ? slotWidth / baseViewport.width
              : Math.min(slotWidth / baseViewport.width, slotHeight / baseViewport.height);
            const desiredRenderScale = cssScale * dpr;
            const maxRenderScale = isWebtoonMode
              ? Math.sqrt(PDF_WEBTOON_MAX_CANVAS_PIXELS / Math.max(1, baseViewport.width * baseViewport.height))
              : desiredRenderScale;
            const renderScale = Math.min(desiredRenderScale, maxRenderScale);
            const viewport = page.getViewport({ scale: renderScale });
            const context = canvas.getContext("2d");
            if (!context) continue;
            renderTasksRef.current[pageNumber]?.cancel();
            releasePDFCanvas(canvas);
            canvas.width = Math.max(1, Math.floor(viewport.width));
            canvas.height = Math.max(1, Math.floor(viewport.height));
            const cssWidth = Math.max(1, Math.floor(baseViewport.width * cssScale));
            const cssHeight = Math.max(1, Math.floor(baseViewport.height * cssScale));
            canvas.style.width = `${cssWidth}px`;
            canvas.style.height = `${cssHeight}px`;
            if (isWebtoonMode) {
              setPDFWebtoonPageHeights((items) => (items[pageNumber] === cssHeight ? items : { ...items, [pageNumber]: cssHeight }));
            }
            const task = page.render({ canvasContext: context, viewport });
            renderTasksRef.current[pageNumber] = task;
            await task.promise;
            if (renderTasksRef.current[pageNumber] === task) {
              renderTasksRef.current[pageNumber] = null;
            }
          } finally {
            try {
              page.cleanup();
            } catch {
              // PDF.js can reject cleanup while a cancelled render task is still unwinding.
            }
          }
        }
        if (!cancelled) setRenderError("");
      } catch (error) {
        if (!cancelled && !isPDFRenderCancelled(error)) {
          setRenderError(error instanceof Error ? error.message : "PDF page failed to render");
        }
      }
    }

    void render();
    return () => {
      cancelled = true;
      Object.values(renderTasksRef.current).forEach((task) => task?.cancel());
      renderTasksRef.current = {};
      if (pageMode === "webtoon") {
        Object.values(canvasRefs.current).forEach((canvas) => releasePDFCanvas(canvas));
      }
    };
  }, [documentProxy, renderPageIndex, pageMode, sizeTick]);

  useEffect(() => {
    return () => {
      if (scrollFrameRef.current !== null) {
        window.cancelAnimationFrame(scrollFrameRef.current);
      }
    };
  }, []);

  const pages = documentProxy ? pdfLayoutPages(renderPageIndex, documentProxy.numPages, pageMode) : [];
  const renderablePages = new Set(documentProxy ? pdfRenderablePages(renderPageIndex, documentProxy.numPages, pageMode) : []);

  function updatePDFWebtoonPosition() {
    if (pageMode !== "webtoon" || !containerRef.current || !onPageChange) return;
    if (scrollFrameRef.current !== null) {
      window.cancelAnimationFrame(scrollFrameRef.current);
    }
    scrollFrameRef.current = window.requestAnimationFrame(() => {
      scrollFrameRef.current = null;
      const node = containerRef.current;
      if (!node) return;
      const markers = Array.from(node.querySelectorAll<HTMLElement>("[data-page-index]"));
      const viewportAnchor = node.scrollTop + node.clientHeight * 0.28;
      let current = 0;
      for (const marker of markers) {
        if (marker.offsetTop <= viewportAnchor) {
          current = Number(marker.dataset.pageIndex ?? 0);
        } else {
          break;
        }
      }
      if (Number.isFinite(current)) {
        onPageChange(current);
      }
    });
  }

  return (
    <div ref={containerRef} className={`pdfReader ${pageMode}`} onScroll={updatePDFWebtoonPosition} onWheel={onUserNavigate} onTouchStart={onUserNavigate} onPointerDown={onUserNavigate}>
      {renderError && <div className="pdfReaderError">{renderError}</div>}
      {pages.map((pageNumber) => {
        const shouldRenderCanvas = pageMode !== "webtoon" || renderablePages.has(pageNumber);
        return shouldRenderCanvas ? (
          <canvas
            key={`${book.id}-${pageNumber}`}
            ref={(node) => {
              canvasRefs.current[pageNumber] = node;
            }}
            data-page-index={pageNumber - 1}
            aria-label={`PDF page ${pageNumber}`}
          />
        ) : (
          <div
            className="pdfPagePlaceholder"
            data-page-index={pageNumber - 1}
            key={`${book.id}-${pageNumber}-placeholder`}
            style={{ minHeight: pdfWebtoonPageHeights[pageNumber] || PDF_WEBTOON_PLACEHOLDER_HEIGHT }}
            aria-label={`PDF page ${pageNumber} placeholder`}
          />
        );
      })}
    </div>
  );
}

function pdfLayoutPages(index: number, total: number, mode: ReaderPageMode) {
  const first = Math.max(1, Math.min(total, index + 1));
  if (mode === "webtoon") return Array.from({ length: total }, (_, offset) => offset + 1);
  if (mode === "single") return [first];
  return [first, first + 1].filter((page) => page >= 1 && page <= total);
}

function pdfRenderablePages(index: number, total: number, mode: ReaderPageMode) {
  const first = Math.max(1, Math.min(total, index + 1));
  if (mode !== "webtoon") return pdfLayoutPages(index, total, mode);
  const start = Math.max(1, first - PDF_WEBTOON_RENDER_RADIUS);
  const end = Math.min(total, first + PDF_WEBTOON_RENDER_RADIUS);
  return Array.from({ length: end - start + 1 }, (_, offset) => start + offset);
}

function isPDFRenderCancelled(error: unknown) {
  return error instanceof Error && error.name === "RenderingCancelledException";
}

function releasePDFCanvas(canvas: HTMLCanvasElement | null | undefined) {
  if (!canvas) return;
  const context = canvas.getContext("2d");
  context?.clearRect(0, 0, canvas.width, canvas.height);
  canvas.width = 0;
  canvas.height = 0;
}

function CatalogPage({
  title,
  subtitle,
  countLabel,
  tools,
  children,
}: {
  title: string;
  subtitle: string;
  countLabel: string;
  tools?: ReactNode;
  children: ReactNode;
}) {
  return (
    <section className="catalogPage">
      <div className="catalogHeader">
        <div>
          <h1>{title}</h1>
          <small>{subtitle}</small>
        </div>
        <div className="catalogHeaderActions">
          <span>{countLabel}</span>
          {tools}
        </div>
      </div>
      {children}
    </section>
  );
}

function GameShelf({
  title,
  subtitle,
  games,
  meta,
  moreLabel,
  onMore,
  labels,
  onStateChange,
  onAddToCollection,
}: {
  title: string;
  subtitle: string;
  games: GameAsset[];
  meta: (game: GameAsset) => string;
  moreLabel: string;
  onMore: () => void;
  labels: Translation;
  onStateChange: (game: GameAsset, patch: Partial<GamePrivateState>) => void;
  onAddToCollection: (game: GameAsset) => void;
}) {
  const sortedGames = [...games].sort(compareGamesByPlatform);

  return (
    <div className="bookShelf gameShelf">
      <div className="bookShelfHeader">
        <div>
          <h1>{title}</h1>
          <small>{subtitle}</small>
        </div>
        <button type="button" className="textButton" onClick={onMore}>{moreLabel}</button>
      </div>
      <div className="shelfScroller">
        {sortedGames.map((game) => (
          <GameTile className="shelfBook" key={`game-${game.id}`} game={game} meta={meta(game)} labels={labels} onStateChange={onStateChange} onAddToCollection={onAddToCollection} />
        ))}
      </div>
    </div>
  );
}

function GameTile({
  game,
  meta,
  labels,
  onStateChange,
  onAddToCollection,
  className = "book",
}: {
  game: GameAsset;
  meta: string;
  labels: Translation;
  onStateChange: (game: GameAsset, patch: Partial<GamePrivateState>) => void;
  onAddToCollection: (game: GameAsset) => void;
  className?: string;
}) {
  const [coverFailed, setCoverFailed] = useState(false);
  const [coverLoaded, setCoverLoaded] = useState(false);
  const hasCover = Boolean(game.coverUrl && !coverFailed);

  useEffect(() => {
    setCoverFailed(false);
    setCoverLoaded(false);
  }, [game.coverUrl]);

  return (
    <div className={`${className} gameCard`} title={game.title}>
      <button className="gameCardButton" type="button">
        <span className={`shelfCover gameCover${hasCover ? " hasCover" : ""}${hasCover && !coverLoaded ? " loadingCover" : ""}`}>
          {hasCover ? <img className={coverLoaded ? "loaded" : ""} src={authenticatedResourcePath(game.coverUrl)} alt="" loading="lazy" onLoad={() => setCoverLoaded(true)} onError={() => { setCoverFailed(true); setCoverLoaded(false); }} /> : null}
          <span className="gameCoverPlatform">{gamePlatformLabel(game)}</span>
          <span className="gameCoverTitle">Now Printing</span>
          <span className="gameCoverFormat">{game.format.toUpperCase()}</span>
        </span>
        <strong>{displayText(game.title)}</strong>
        <small>{meta}</small>
      </button>
      <div className="gameCardActions">
        <button
          type="button"
          className={game.favorite ? "gameCardAction active" : "gameCardAction"}
          onClick={() => onStateChange(game, { favorite: !game.favorite })}
          title={labels.gameFavorite}
          aria-label={labels.gameFavorite}
        >
          ★
        </button>
        <button
          type="button"
          className={game.liked ? "gameCardAction active" : "gameCardAction"}
          onClick={() => onStateChange(game, { liked: !game.liked })}
          title={labels.gameLike}
          aria-label={labels.gameLike}
        >
          ♥
        </button>
        <button
          type="button"
          className="gameCardAction"
          onClick={() => onAddToCollection(game)}
          title={labels.addToManualCollection}
          aria-label={labels.addToManualCollection}
        >
          +
        </button>
      </div>
    </div>
  );
}

function VideoShelf({
  title,
  subtitle,
  videos,
  meta,
  onOpen,
  moreLabel,
  onMore,
  labels,
  onAddToCollection,
}: {
  title: string;
  subtitle: string;
  videos: VideoAsset[];
  meta: (video: VideoAsset) => string;
  onOpen: (video: VideoAsset) => void;
  moreLabel: string;
  onMore: () => void;
  labels: Translation;
  onAddToCollection: (video: VideoAsset) => void;
}) {
  return (
    <div className="bookShelf videoShelf">
      <div className="bookShelfHeader">
        <div>
          <h1>{title}</h1>
          <small>{subtitle}</small>
        </div>
        <button type="button" className="textButton" onClick={onMore}>{moreLabel}</button>
      </div>
      <div className="shelfScroller">
        {videos.map((video) => (
          <VideoTile className="shelfBook" key={`video-${video.id}`} video={video} meta={meta(video)} onOpen={onOpen} labels={labels} onAddToCollection={onAddToCollection} />
        ))}
      </div>
    </div>
  );
}

function VideoTile({
  video,
  meta,
  onOpen,
  labels,
  onAddToCollection,
  className = "book",
}: {
  video: VideoAsset;
  meta: string;
  onOpen: (video: VideoAsset) => void;
  labels: Translation;
  onAddToCollection: (video: VideoAsset) => void;
  className?: string;
}) {
  return (
    <div className={`${className} videoCard`} title={(video.displayTitle || video.title)}>
      <button className="videoCardButton" type="button" onClick={() => onOpen(video)}>
        <span className="shelfCover videoCover">
          <VideoPoster videoId={video.id} />
          <span className="videoCoverFormat">{video.format.toUpperCase()}</span>
        </span>
        <strong>{(video.displayTitle || video.title)}</strong>
        <small>{meta}</small>
      </button>
      <button
        type="button"
        className="manualCollectionAction"
        onClick={() => onAddToCollection(video)}
        title={labels.addToManualCollection}
        aria-label={labels.addToManualCollection}
      >
        +
      </button>
    </div>
  );
}

function compareVideosByTitle(a: VideoAsset, b: VideoAsset) {
  return (a.displayTitle || a.title).localeCompare(b.displayTitle || b.title, undefined, { sensitivity: "base", numeric: true });
}

function compareGamesByPlatform(a: GameAsset, b: GameAsset) {
  const platformDelta = platformSortRank(a.platform) - platformSortRank(b.platform);
  if (platformDelta !== 0) return platformDelta;
  const platformNameDelta = (a.platform || "").localeCompare(b.platform || "");
  if (platformNameDelta !== 0) return platformNameDelta;
  return a.title.localeCompare(b.title, undefined, { sensitivity: "base", numeric: true });
}

function groupGamesByPlatform(games: GameAsset[]) {
  const sections = new Map<string, { platform: string; title: string; items: GameAsset[] }>();
  for (const game of [...games].sort(compareGamesByPlatform)) {
    const platform = (game.platform || "unknown").toLowerCase();
    const existing = sections.get(platform);
    if (existing) {
      existing.items.push(game);
      continue;
    }
    sections.set(platform, {
      platform,
      title: gamePlatformLabel(game),
      items: [game],
    });
  }
  return Array.from(sections.values());
}

function platformSortRank(platform: string) {
  switch ((platform || "").toLowerCase()) {
    case "nes":
      return 10;
    case "snes":
      return 20;
    case "virtualboy":
    case "virtual-boy":
      return 25;
    case "gb":
      return 30;
    case "gbc":
      return 40;
    case "gba":
      return 50;
    case "switch":
      return 58;
    case "md":
    case "genesis":
    case "mega-drive":
    case "megadrive":
      return 60;
    case "32x":
      return 65;
    case "saturn":
      return 70;
    case "n64":
      return 72;
    case "ps2":
      return 73;
	case "konami-python1":
	  return 735;
    case "ngc":
      return 74;
    case "dreamcast":
      return 75;
    case "pc-fx":
      return 76;
    case "pc98":
      return 77;
    case "dos":
      return 79;
    case "psp":
      return 78;
    case "neogeo":
      return 80;
    case "model2":
      return 84;
    case "model3":
      return 85;
    case "naomi":
      return 86;
    case "arcade":
      return 90;
    case "mame":
      return 91;
    default:
      return 999;
  }
}

function gamePlatformLabel(game: GameAsset) {
  switch ((game.platform || "").toLowerCase()) {
    case "switch":
      return "Nintendo Switch";
    case "md":
      return "MEGA DRIVE";
    case "virtualboy":
    case "virtual-boy":
      return "Virtual Boy";
    case "neogeo":
      return "NEO GEO";
    case "model2":
      return "MODEL 2";
    case "model3":
      return "MODEL 3";
    case "dreamcast":
      return "Dreamcast";
    case "n64":
      return "Nintendo 64";
    case "psp":
      return "PSP";
    case "ngc":
      return "Nintendo GameCube";
    case "ps2":
      return "PlayStation 2";
	case "konami-python1":
	  return "Konami Python 1";
    case "pc-fx":
      return "PC-FX";
    case "pc98":
      return "NEC PC-98";
    case "dos":
      return "DOS";
    case "mame":
      return "MAME";
    default:
      return (game.platform || game.format || "game").toUpperCase();
  }
}

function collectionCountLabel(item: Series, labels: Translation) {
  if (item.primaryType === "video") return labels.videoCount(item.bookCount);
  return item.collectionType === "game_platform" ? labels.gameCount(item.bookCount) : labels.volumeCount(item.bookCount);
}

function collectionThumbClass(item: Series) {
  if (item.collectionType === "game_platform") return "collectionThumb game";
  return item.thumbnailUrl ? "collectionThumb withCover" : "collectionThumb";
}

function collectionKind(item: Series, libraries: Library[]) {
  if (item.primaryType === "book" || item.primaryType === "comic" || item.primaryType === "game" || item.primaryType === "video") {
    return item.primaryType;
  }
  if (item.collectionType === "game_platform") return "game";
  const library = libraries.find((candidate) => candidate.id === item.libraryId);
  if (library?.assetType === "book") return "book";
  return "comic";
}

function loadedCollectionCountLabel(item: Series, bookCount: number, gameCount: number, videoCount: number, labels: Translation) {
  if (item.primaryType === "video") return labels.videoCount(videoCount);
  if (item.collectionType === "game_platform") return labels.gameCount(gameCount);
  if (videoCount > 0) return `${labels.volumeCount(bookCount)} · ${labels.videoCount(videoCount)}`;
  if (gameCount > 0) return `${labels.volumeCount(bookCount)} · ${labels.gameCount(gameCount)}`;
  return labels.loadedVolumes(bookCount, item.bookCount);
}

function collectionInitials(title: string) {
  const compact = title.trim().replace(/\s+/g, " ");
  if (!compact) return "FS";
  const parts = compact.split(" ").filter(Boolean);
  if (parts.length >= 2 && /^[\x00-\x7F]+$/.test(compact)) {
    return `${parts[0][0] ?? ""}${parts[1][0] ?? ""}`.toUpperCase();
  }
  return Array.from(compact).slice(0, 2).join("").toUpperCase();
}

function EpubFrame({
  onKeyDown,
  book,
  manifest,
  pageIndex,
  pageMode,
  fontSize,
  theme,
  pagePosition,
  navigation,
  onNavigate,
  onNavigationUnavailable,
  onMetrics,
}: {
  onKeyDown: (event: KeyboardEvent) => void;
  book: Book;
  manifest: EpubManifest | null;
  pageIndex: number;
  pageMode: ReaderPageMode;
  fontSize: number;
  theme: EpubTheme;
  pagePosition: number;
  navigation: EpubNavigationRequest | null;
  onNavigate: (href: string, label?: string) => void;
  onNavigationUnavailable: () => void;
  onMetrics: (pageCount: number, pagePosition: number) => void;
}) {
  const iframeRef = useRef<HTMLIFrameElement | null>(null);
  const loadedDocument = useRef<Document | null>(null);
  const appliedNavigation = useRef<number | null>(null);
  const layoutFrame = useRef(0);
  const callbacks = useRef({ onNavigate, onNavigationUnavailable, onMetrics, onKeyDown });
  callbacks.current = { onNavigate, onNavigationUnavailable, onMetrics, onKeyDown };
  const unbindKeyboard = useRef<(() => void) | null>(null);
  useEffect(() => () => unbindKeyboard.current?.(), []);
  const spineItem = manifest?.spine[pageIndex] ?? null;

  useEffect(() => {
    applyEpubLayout();
    const timer = window.setTimeout(applyEpubLayout, 80);
    const frame = iframeRef.current;
    const stopObserving = frame ? observeEpubViewport(frame, applyEpubLayout) : undefined;
    return () => {
      window.clearTimeout(timer);
      stopObserving?.();
      window.cancelAnimationFrame(layoutFrame.current);
    };
  }, [pageMode, fontSize, theme, pagePosition, spineItem?.href, navigation]);

  function applyEpubLayout() {
    const frame = iframeRef.current;
    const doc = frame?.contentDocument;
    const win = frame?.contentWindow;
    if (!frame || !doc?.body || !win || !spineItem || loadedDocument.current !== doc) return;

    const viewportWidth = Math.max(320, frame.clientWidth);
    const viewportHeight = Math.max(320, frame.clientHeight);
    const isCompactViewport = viewportWidth <= 760;
    const isDoublePage = pageMode === "double" && !isCompactViewport;
    const horizontalPadding = isCompactViewport ? 24 : isDoublePage ? 34 : 52;
    const verticalPadding = isCompactViewport ? 24 : isDoublePage ? 34 : 42;
    const gap = isDoublePage
      ? Math.min(34, Math.max(22, Math.round(viewportWidth * 0.022)))
      : horizontalPadding * 2;
    const dividerWidth = isDoublePage ? 2 : 0;
    const readableWidth = Math.max(260, viewportWidth - horizontalPadding * 2);
    const columnWidth = isDoublePage
      ? Math.max(220, Math.floor((readableWidth - gap) / 2))
      : readableWidth;
    const pageWidth = isDoublePage ? (columnWidth + gap) * 2 : columnWidth + gap;
    const palette = epubThemePalette(theme);
    const style = doc.getElementById("foliospace-epub-style") ?? doc.createElement("style");
    style.id = "foliospace-epub-style";
    style.textContent = `
      html {
        width: ${viewportWidth}px !important;
        min-width: ${viewportWidth}px !important;
        height: ${viewportHeight}px !important;
        margin: 0 !important;
        overflow: hidden !important;
        background: ${palette.background} !important;
        color: ${palette.text} !important;
      }
      body {
        width: ${viewportWidth}px !important;
        min-width: ${viewportWidth}px !important;
        height: ${viewportHeight}px !important;
        margin: 0 !important;
        overflow: visible !important;
        background: ${palette.background} !important;
        color: ${palette.text} !important;
      }
      body {
        box-sizing: border-box !important;
        padding: ${verticalPadding}px ${horizontalPadding}px !important;
        font-size: ${fontSize}px !important;
        line-height: 1.72 !important;
        column-count: ${isDoublePage ? 2 : 1} !important;
        column-width: ${columnWidth}px !important;
        column-gap: ${gap}px !important;
        column-fill: auto !important;
        position: relative !important;
        transform-origin: top left !important;
        transform: translateX(0) !important;
        transition: transform 140ms ease !important;
      }
      html::before {
        content: "" !important;
        display: block !important;
        position: fixed !important;
        top: 0 !important;
        right: 0 !important;
        bottom: 0 !important;
        width: ${horizontalPadding}px !important;
        background: ${palette.background} !important;
        box-shadow: -${viewportWidth - horizontalPadding}px 0 0 ${palette.background} !important;
        pointer-events: none !important;
        z-index: 2147483646 !important;
      }
      html::after {
        content: "" !important;
        display: ${isDoublePage ? "block" : "none"} !important;
        position: fixed !important;
        top: ${verticalPadding}px !important;
        bottom: ${verticalPadding}px !important;
        left: 50% !important;
        width: ${dividerWidth}px !important;
        margin-left: -${Math.floor(dividerWidth / 2)}px !important;
        background: ${palette.divider} !important;
        box-shadow: 0 0 10px ${palette.gutter} !important;
        pointer-events: none !important;
        z-index: 2147483647 !important;
      }
      body, p, li {
        color: ${palette.text} !important;
      }
      body * {
        column-count: auto !important;
        column-width: auto !important;
        column-gap: normal !important;
      }
      a {
        color: ${palette.link} !important;
      }
      img, svg {
        max-width: 100% !important;
        height: auto !important;
      }
      img[data-foliospace-inline-glyph="true"] {
        display: inline !important;
        height: 1em !important;
        width: auto !important;
        margin: 0 !important;
        padding: 0 !important;
        vertical-align: -0.12em !important;
        break-inside: avoid !important;
      }
    `;
    if (!style.parentElement) {
      doc.head.appendChild(style);
    }

    for (const image of Array.from(doc.images)) {
      const hasTextContext = Boolean(image.closest("p, li")?.textContent?.trim());
      if (isEpubInlineGlyph(image.naturalWidth, image.naturalHeight, hasTextContext)) {
        image.dataset.foliospaceInlineGlyph = "true";
      }
    }

    for (const anchor of Array.from(doc.querySelectorAll<HTMLAnchorElement>("a[href]"))) {
      if (anchor.dataset.foliospaceLinkBound === "true") continue;
      anchor.dataset.foliospaceLinkBound = "true";
      anchor.addEventListener("click", (event) => {
        const href = anchor.getAttribute("href");
        if (!href) return;
        event.preventDefault();
        event.stopPropagation();
        const destination = normalizeEPUBLink(spineItem.href, href, window.location.origin);
        if (destination === null) {
          callbacks.current.onNavigationUnavailable();
          return;
        }
        callbacks.current.onNavigate(destination, anchor.textContent?.trim() || undefined);
      });
    }

    window.cancelAnimationFrame(layoutFrame.current);
    layoutFrame.current = window.requestAnimationFrame(() => {
      if (iframeRef.current?.contentDocument !== doc) return;
      const pendingNavigation = navigation && navigation.pageIndex === pageIndex && appliedNavigation.current !== navigation.id ? navigation : null;
      const target = pendingNavigation?.fragment ? findEpubFragment(doc, pendingNavigation.fragment) : null;
      const { pageCount, pagePosition: nextPosition } = placeEpubPage(doc, {
        viewportWidth,
        pageWidth,
        pagePosition: pendingNavigation ? pendingNavigation.pagePosition ?? 0 : pagePosition,
        target,
      });
      if (pendingNavigation) {
        if (pendingNavigation.fragment && !target) callbacks.current.onNavigationUnavailable();
        appliedNavigation.current = pendingNavigation.id;
      }
      win.scrollTo({ left: 0, top: 0, behavior: "auto" });
      callbacks.current.onMetrics(pageCount, nextPosition);
    });
  }

  if (!manifest || !spineItem) {
    return (
      <div className="epubEmpty" role="status">
        Loading EPUB
      </div>
    );
  }

  return (
    <iframe
      ref={iframeRef}
      key={`${book.id}-${spineItem.href}`}
      className={`epubFrame ${pageMode === "double" ? "epubDoublePage" : ""}`}
      title={`${book.title} · ${epubChapterLabel(manifest, pageIndex) || pageIndex + 1}`}
      src={authenticatedResourcePath(`/api/books/${book.id}/epub/spine/${pageIndex}`)}
      onLoad={() => {
        unbindKeyboard.current?.();
        loadedDocument.current = iframeRef.current?.contentDocument ?? null;
        unbindKeyboard.current = loadedDocument.current
          ? bindReaderKeyboard(loadedDocument.current, (event) => callbacks.current.onKeyDown(event))
          : null;
        applyEpubLayout();
      }}
    />
  );
}

function epubThemePalette(theme: EpubTheme) {
  if (theme === "dark") {
    return {
      background: "#161b1d",
      text: "#edf4f6",
      link: "#85d5e3",
      gutter: "#0f1315",
      divider: "rgba(255, 255, 255, 0.16)",
    };
  }
  if (theme === "sepia") {
    return {
      background: "#f4ecd9",
      text: "#33291c",
      link: "#7b5a24",
      gutter: "#e5dac4",
      divider: "rgba(76, 55, 31, 0.18)",
    };
  }
  return {
    background: "#ffffff",
    text: "#20282c",
    link: "#337f92",
    gutter: "#edf2f4",
    divider: "rgba(31, 42, 46, 0.16)",
  };
}

function fallbackEpubManifest(book: Book, pages: Page[]): EpubManifest {
  return {
    title: book.title,
    creator: book.creator ?? "",
    description: book.description ?? "",
    coverHref: "",
    spine: pages.map((page) => ({
      index: page.index,
      id: `page-${page.index}`,
      href: page.name,
      mediaType: "application/xhtml+xml",
    })),
    toc: pages.map((page) => ({
      label: page.name || `EPUB section ${page.index + 1}`,
      href: page.name,
      index: page.index,
    })),
  };
}

function readWebtoonLocator(locator: string) {
  if (!locator.startsWith("webtoon:")) return null;
  const value = Number.parseFloat(locator.slice("webtoon:".length));
  if (!Number.isFinite(value)) return null;
  return Math.max(0, Math.min(1, value));
}

function webtoonPageKey(page: Page | undefined) {
  if (!page) return "";
  return page.pageKey || (page.name ? `archive:${page.name}` : `index:${page.index}`);
}

function webtoonInitialPageIndex(position: WebtoonPosition, pages: Page[]) {
  const byKey = position.pageKey ? pages.find((page) => webtoonPageKey(page) === position.pageKey) : null;
  if (byKey) return byKey.index;
  if (position.pageIndex >= 0 && position.pageIndex < pages.length) return position.pageIndex;
  if (pages.length === 0) return 0;
  return Math.max(0, Math.min(Math.round(position.documentProgress * Math.max(0, pages.length - 1)), pages.length - 1));
}

function legacyWebtoonProgressPosition(documentProgress: number, pageCount: number): WebtoonPosition {
  return {
    schema: WEBTOON_POSITION_SCHEMA,
    pageIndex: -1,
    pageKey: "",
    pageYOffsetRatio: 0,
    viewportAnchorRatio: DEFAULT_WEBTOON_ANCHOR_RATIO,
    documentProgress,
    pageCount,
  };
}

function webtoonPositionForPage(pageIndex: number, pages: Page[]): WebtoonPosition {
  const clampedPageIndex = pages.length > 0 ? Math.max(0, Math.min(pageIndex, pages.length - 1)) : 0;
  return {
    schema: WEBTOON_POSITION_SCHEMA,
    pageIndex: clampedPageIndex,
    pageKey: webtoonPageKey(pages[clampedPageIndex]),
    pageYOffsetRatio: 0,
    viewportAnchorRatio: DEFAULT_WEBTOON_ANCHOR_RATIO,
    documentProgress: pages.length > 1 ? clampedPageIndex / (pages.length - 1) : 0,
    pageCount: pages.length,
  };
}

function collectWebtoonPageMetrics(node: HTMLElement, pages: Page[]): WebtoonPageMetric[] {
  return Array.from(node.querySelectorAll<HTMLElement>("[data-page-index]"))
    .map((marker) => {
      const index = Number(marker.dataset.pageIndex ?? 0);
      const page = pages[index];
      const image = marker.querySelector<HTMLImageElement>("img");
      const logicalHeight = image?.naturalWidth && image.naturalWidth > 0 ? image.naturalHeight / image.naturalWidth : undefined;
      return {
        index,
        pageKey: marker.dataset.pageKey || webtoonPageKey(page),
        displayedTop: marker.offsetTop,
        displayedHeight: marker.getBoundingClientRect().height || marker.offsetHeight || 1,
        logicalHeight,
      };
    })
    .filter((page) => Number.isFinite(page.index));
}

function isWebtoonRestoreTargetReady(node: HTMLElement, targetPageIndex: number) {
  const target = node.querySelector<HTMLElement>(`[data-page-index="${targetPageIndex}"]`);
  const image = target?.querySelector<HTMLImageElement>("img");
  return Boolean(image?.complete);
}

function encodeResourcePath(value: string) {
  return value
    .split("/")
    .map((part) => encodeURIComponent(part))
    .join("/");
}

function nextFrame() {
  return new Promise<void>((resolve) => {
    window.requestAnimationFrame(() => resolve());
  });
}

function authenticatedResourcePath(path: string | undefined) {
  if (!path || !path.startsWith("/api/")) return path || "";
  const token = getAuthToken();
  if (!token) return path;
  const [base, hash = ""] = path.split("#", 2);
  const separator = base.includes("?") ? "&" : "?";
  const signed = `${base}${separator}access_token=${encodeURIComponent(token)}`;
  return hash ? `${signed}#${hash}` : signed;
}

function withThumbnailRefreshParam(path: string, value: number) {
  const [base, hash = ""] = path.split("#", 2);
  const separator = base.includes("?") ? "&" : "?";
  const refreshed = `${base}${separator}thumbnail_refresh=${encodeURIComponent(String(value))}`;
  return hash ? `${refreshed}#${hash}` : refreshed;
}

function compareBooks(left: Book, right: Book, sort: BookSort) {
  if (sort === "recently_added") {
    return compareDatesDesc(left.addedAt, right.addedAt) || left.title.localeCompare(right.title);
  }
  if (sort === "last_read") {
    return compareDatesDesc(left.lastReadAt, right.lastReadAt) || left.title.localeCompare(right.title);
  }
  if (sort === "progress") {
    return right.progressFraction - left.progressFraction || left.title.localeCompare(right.title);
  }
  if (sort === "unread") {
    return readRank(left) - readRank(right) || left.title.localeCompare(right.title);
  }
  return left.title.localeCompare(right.title);
}

function compareCollections(left: Series, right: Series, sort: CollectionSort, direction: SortDirection) {
  const directionMultiplier = direction === "desc" ? -1 : 1;
  if (sort === "recently_added") {
    return (compareDatesAsc(left.addedAt, right.addedAt) || left.title.localeCompare(right.title)) * directionMultiplier;
  }
  if (sort === "count") {
    return ((left.bookCount - right.bookCount) || left.title.localeCompare(right.title)) * directionMultiplier;
  }
  if (sort === "type") {
    return (left.primaryType.localeCompare(right.primaryType) || left.title.localeCompare(right.title)) * directionMultiplier;
  }
  return left.title.localeCompare(right.title) * directionMultiplier;
}

function readRank(book: Book) {
  if (book.progressFraction <= 0 && book.currentPage <= 0) return 0;
  if (book.progressFraction >= 0.98) return 2;
  return 1;
}

function compareDatesDesc(left: string, right: string) {
  return dateValue(right) - dateValue(left);
}

function compareDatesAsc(left: string, right: string) {
  return dateValue(left) - dateValue(right);
}

function dateValue(value: string) {
  const parsed = Date.parse(value);
  return Number.isFinite(parsed) ? parsed : 0;
}

type Translation = typeof translations.en;

const translations = {
  zh: {
    language: "语言",
    profile: "用户档案",
    defaultProfile: "默认用户",
    defaultProfileBadge: "默认",
    newProfile: "新建用户",
    renameProfile: "重命名",
    createProfilePrompt: "新建用户档案\n请输入新用户名称",
    renameProfilePrompt: (name: string) => `重命名当前用户档案：${name}\n请输入新的用户名称`,
    profileSwitching: "正在切换用户",
    profileSwitched: (name: string) => `已切换到 ${name}`,
    profileCreated: (name: string) => `已创建用户 ${name}`,
    profileRenamed: (name: string) => `已重命名为 ${name}`,
    profileStyled: (name: string) => `已更新 ${name} 的角色`,
    profileStyle: "角色样式",
    profileSharedLibrary: "书库共用，进度和收藏独立保存。",
    library: "首页",
    reader: "阅读器",
    jobs: "任务",
    errors: "错误",
    about: "关于",
    aboutSubtitle: "个人数字资产库与客户端服务层。",
    version: "版本号",
    apiVersion: "API 版本",
    copyright: "版权信息",
    supportedFormats: "支持格式",
    capabilities: "服务能力",
    elapsed: "耗时",
    lock: "锁定",
    searchLibrary: "搜索书库",
    searchResults: "搜索结果",
    searching: "搜索中",
    matchingVolumes: (count: number) => `${count} 本匹配`,
    clear: "清除",
    noPrivateState: "未标记",
    searchHelp: "会搜索标题、作品集、格式、标签和备注。",
    continueReading: "继续阅读",
    favorites: "收藏",
    wantToRead: "想读",
    recentlyAddedTitle: "最近添加",
    continueSubtitle: "点击后直接回到上次阅读位置",
    favoriteSubtitle: "你的私人收藏",
    favoriteCollections: "收藏的作品集",
    likedCollections: "点赞的作品集",
    favoriteBooks: "收藏条目",
    noFavorites: "还没有收藏",
    wantSubtitle: "稍后再读",
    gameShelf: "游戏库",
    gameShelfSubtitle: "本地 ROM 与 ROM set",
    gameCatalogSubtitle: "按机种分组的完整游戏列表",
    gameFavorite: "收藏游戏",
    gameLike: "喜欢游戏",
    gameStateSaved: "游戏状态已保存",
    gameStateFailed: "游戏状态保存失败",
    videoShelf: "视频库",
    videoShelfSubtitle: "本地视频文件与空间媒体入口",
    videoCoverHint: "自定义封面可放在视频同目录：同名 .jpg/.png，或 poster.jpg / cover.jpg。",
    videoTranscodeHint: "该视频会按需转码为 HLS 播放，首次打开可能需要等待几秒。",
    videoTranscodeStatusFailed: "转码状态读取失败",
    videoTranscodeSegments: (count: number) => `${count} 个片段`,
    videoCurrentTranscode: (title: string) => `当前正在转码：${title}`,
    videoReloadPlayback: "重新加载播放",
    videoTranscodeStatusLabels: {
      idle: "等待转码",
      starting: "转码启动中",
      running: "转码中",
      queued: "等待当前转码完成",
      ready: "已缓存",
      failed: "转码失败",
    },
    more: "更多",
    loadingGames: "正在加载游戏",
    loadingVideos: "正在加载视频",
    loadMore: "加载更多",
    catalogLoadedCount: (loaded: number, total: number) => total > 0 ? `${loaded} / ${total} 个条目` : `${loaded} 个条目`,
    gameCount: (count: number) => `${count} 个游戏`,
    videoCount: (count: number) => `${count} 个视频`,
    recentSubtitle: "最近入库",
    libraryAssetType: "目录类型",
    assetTypeMixed: "自动",
    assetTypeBook: "书籍",
    assetTypeComic: "漫画",
    assetTypeGame: "游戏",
    assetTypeVideo: "视频",
    comicCollections: "漫画",
    bookCollections: "书籍",
    ebooks: "电子书",
    collectionTypeFilter: "类型",
    allCollectionTypes: "全部类型",
    collectionFormatFilter: "格式",
    allCollectionFormats: "全部格式",
    collectionLibraryFilter: "资源库",
    allCollectionLibraries: "全部资源库",
    noMatchingCollections: "没有符合筛选条件的作品集",

    gameCollections: "游戏",
    videoCollections: "视频",
    libraries: "资源目录",
    scanning: "扫描中",
    job: "任务",
    jobDetail: "任务详情",
    jobStatus: "状态",
    discovered: "发现",
    indexed: "已索引",
    skipped: "已跳过",
    metadata: "元数据",
    moved: "已移动",
    events: "事件",
    selectJob: "选择任务查看事件和错误。",
    missing: "缺失",
    settings: "设置", manageLibraries: "管理资源库", ready: "就绪",
    volumeCount: (n: number) => `${n} 本`,
    loadedVolumes: (n: number, total: number) => `已加载 ${n} / ${total} 本`,
    name: "名称",
    add: "添加",
    scan: "扫描",
    excludePatterns: "排除目录",
    excludePatternsPlaceholder: "media\nthumbnails\ncovers",
    excludePatternsInlinePlaceholder: "media, thumbnails, covers",
    excludePatternsHint: "每行或逗号分隔一个目录名或相对路径；扫描会跳过这些目录。",
    excludePatternsSaved: "排除目录已保存",
    saveExcludes: "保存排除",
    scanWorkers: "扫描 Worker",
    scanWorkersHint: "新扫描任务使用的并发数量，NAS 建议 2-4，高性能机器可调到 8。",
    scanWorkersSaved: (count: number) => `扫描 Worker 已保存为 ${count}`,
    thumbnailWorker: "封面缩略图 Worker",
    thumbnailWorkerHint: "低优先级生成列表封面，不影响资源库扫描速度。",
    thumbnailQueued: "排队",
    thumbnailRunning: "运行",
    thumbnailReady: "完成",
    thumbnailFailed: "失败",
    thumbnailCancelled: "取消",
    thumbnailActive: "当前",
    thumbnailCache: "缓存",
    thumbnailCacheHint: (version: string, small: number, medium: number) => `${version} · small ${small}px / medium ${medium}px`,
    thumbnailCacheFiles: "文件",
    thumbnailCacheSize: "体积",
    thumbnailCacheReady: "有效",
    thumbnailCacheMissing: "缺失",
    thumbnailCacheStale: "旧版",
    thumbnailCacheOrphans: "未引用",
    cleanupThumbnailOrphans: "清理未引用缓存",
    refreshThumbnailWorker: "刷新",
    quickScan: "快速扫描",
    quickScanHint: "只扫描一个容器内子目录或单个文件，例如 /library/韩漫/某作品/Chap.263.zip。",
    quickScanAction: "扫描指定路径",
    quickScanRunning: "正在扫描",
    quickScanStarting: (path: string) => `正在扫描 ${path}`,
    quickScanQueued: (jobId: number) => `快速扫描已加入队列：job #${jobId}`,
    quickScanAlreadyRunning: (jobId: number) => `已有任务 #${jobId}`,
    quickScanAlreadyRunningHint: (jobId: number) => `这个路径已有扫描任务进行中：job #${jobId}`,
    recentScan: "只扫最新添加",
    recentScanAction: "只扫最新添加",
    recentScanLimit: "最新扫描数量",
    recentScanLimitOption: (count: number) => `最新 ${count} 个`,
    recentScanStarting: (path: string, count: number) => `正在扫描 ${path} 下最新 ${count} 个新增或变更文件`,
    recentScanQueued: (jobId: number) => `最新添加扫描已加入队列：job #${jobId}`,
    recentScanAlreadyRunningHint: (jobId: number) => `最新添加扫描已在进行中：job #${jobId}`,
    pause: "暂停",
    resume: "恢复",
    cancel: "取消",
    delete: "删除",
    chooseDirectory: "选择目录",
    directoryPickerTitle: "选择资源目录",
    directoryPickerHint: "这里显示的是服务所在设备或容器能访问的路径。",
    parentDirectory: "上一级",
    selectThisDirectory: "使用当前目录",
    loadingDirectories: "正在读取目录",
    noDirectories: "没有可进入的子目录",
    close: "关闭",
    collections: "作品集",
    collectionFavorite: "收藏作品集",
    collectionLike: "点赞作品集",
    collectionStateSaved: "作品集状态已保存",
    collectionStateFailed: "作品集状态保存失败",
    addToManualCollection: "加入手动集合",
    manualCollectionPrompt: (title: string, names: string) => names ? `把「${title}」加入哪个集合？\n已有：${names}\n输入新名称会自动创建。` : `把「${title}」加入哪个集合？\n输入集合名称会自动创建。`,
    manualCollectionSaved: (name: string) => `已加入集合：${name}`,
    manualCollectionFailed: "加入集合失败",
    volumeWall: "封面墙",
    selectCollection: "选择一个作品集浏览单行本",
    sort: "排序",
    sortTitle: "标题",
    sortRecentlyAdded: "最近添加",
    sortLastRead: "最近阅读",
    sortProgress: "进度",
    sortUnread: "未读优先",
    sortCount: "数量",
    sortType: "类型",
    sortPlatform: "机种",
    platformFilter: "机种",
    allPlatforms: "全部机种",
    sortDirection: "排序方向",
    sortAscending: "升序",
    sortDescending: "降序",
    singleVolume: "单行本",
    pageCount: (count: number) => `${count} 页`,
    notAnalyzed: "未分析",
    loadingMoreVolumes: "正在加载更多",
    scrollToLoadMore: "滚动加载更多",
    volumesLoaded: (count: number) => `已加载 ${count} 本`,
    loadingVolumes: "正在加载",
    noMatchingVolumes: "没有匹配条目",
    noCollectionSelected: "未选择作品集",
    clearSearchHint: "清空搜索框显示全部条目。",
    chooseCollectionHint: "从上方列表选择一个作品集。",
    contents: "目录",
    comicOuterPages: "外层图片",
    single: "单页",
    double: "双页",
    comicDirection: "阅读方向",
    comicDirectionLTR: "从左往右",
    comicDirectionRTL: "从右往左",
    comicSpreadAlignment: "跨页对齐",
    comicSpreadAlignmentHint: "将双页配对错开一页，当前页保持不变",
    webtoon: "条漫",
    displayMode: "图片显示模式",
    fitContain: "适应屏幕",
    fitWidth: "填充宽度",
    fitHeight: "填充高度",
    controlLayout: "翻页按钮位置",
    controlBalanced: "双侧按钮",
    controlLeft: "左手模式",
    controlRight: "右手模式",
    light: "浅色",
    sepia: "米色",
    dark: "深色",
    text: "字号",
    backToShelf: "返回书架",
    comicPageNumber: "页码",
    comicPageGo: "跳转",
    comicPageRange: (total: number) => `请输入 1 至 ${total} 的整数页码。`,
    fullscreen: "全屏",
    exitFullscreen: "退出全屏",
    privateStatus: "状态",
    none: "无",
    want: "想读",
    reading: "在读",
    finished: "已读",
    dropped: "搁置",
    favorite: "收藏",
    rating: "评分",
    tags: "标签",
    tagsPlaceholder: "标签, 标签",
    note: "备注",
    privateNote: "私人备注",
    saving: "保存中",
    save: "保存",
    showBookDetails: "展开详情",
    hideBookDetails: "收起详情",
    loadingPage: (page: number) => `正在加载第 ${page} 页`,
    pageFailed: (page: number) => `第 ${page} 页加载失败`,
    retry: "重试",
    previous: "上一页",
    next: "下一页",
    epubChapterPageLabel: (current: number, total: number) => `本章第 ${current} / ${total} 页`,
    epubChapterSlider: "章节进度",
    epubReturnToText: "返回原文",
    savedReadingPosition: "已保存阅读位置",
    epubLinkUnavailable: "无法定位此书内链接",
    pageSlider: "页面进度",
    pageLabel: (current: number, total: number) => `第 ${current} / ${total} 页`,
    selectBook: "选择一本书开始阅读。",
    statusFavorite: "收藏",
    statusWant: "想读",
    statusReading: "在读",
    statusFinished: "已读",
    statusDropped: "搁置",
    lastRead: (value: string) => `上次阅读：${value}`,
    today: "今天",
    yesterday: "昨天",
    daysAgo: (days: number) => `${days} 天前`,
    recentlyAdded: "最近添加",
    epubChapter: (chapter: number) => `EPUB 内容段 ${chapter}`,
    comicPage: (page: number) => `漫画第 ${page} 页`,
    percentRead: (percent: number) => `${percent}%`,
  },
  zht: {
    language: "語言",
    profile: "使用者檔案",
    defaultProfile: "預設使用者",
    defaultProfileBadge: "預設",
    newProfile: "新增使用者",
    renameProfile: "重新命名",
    createProfilePrompt: "新增使用者檔案\n請輸入新使用者名稱",
    renameProfilePrompt: (name: string) => `重新命名目前使用者檔案：${name}\n請輸入新的使用者名稱`,
    profileSwitching: "正在切換使用者",
    profileSwitched: (name: string) => `已切換到 ${name}`,
    profileCreated: (name: string) => `已新增使用者 ${name}`,
    profileRenamed: (name: string) => `已重新命名為 ${name}`,
    profileStyled: (name: string) => `已更新 ${name} 的角色`,
    profileStyle: "角色樣式",
    profileSharedLibrary: "書庫共用，進度和收藏獨立保存。",
    library: "首頁",
    reader: "閱讀器",
    jobs: "任務",
    errors: "錯誤",
    about: "關於",
    aboutSubtitle: "個人數位資產庫與客戶端服務層。",
    version: "版本號",
    apiVersion: "API 版本",
    copyright: "版權資訊",
    supportedFormats: "支援格式",
    capabilities: "服務能力",
    elapsed: "耗時",
    lock: "鎖定",
    searchLibrary: "搜尋書庫",
    searchResults: "搜尋結果",
    searching: "搜尋中",
    matchingVolumes: (count: number) => `${count} 本符合`,
    clear: "清除",
    noPrivateState: "未標記",
    searchHelp: "會搜尋標題、作品集、格式、標籤和備註。",
    continueReading: "繼續閱讀",
    favorites: "收藏",
    wantToRead: "想讀",
    recentlyAddedTitle: "最近新增",
    continueSubtitle: "點擊後直接回到上次閱讀位置",
    favoriteSubtitle: "你的私人收藏",
    favoriteCollections: "收藏的作品集",
    likedCollections: "讚好的作品集",
    favoriteBooks: "收藏項目",
    noFavorites: "還沒有收藏",
    wantSubtitle: "稍後再讀",
    gameShelf: "遊戲庫",
    gameShelfSubtitle: "本地 ROM 與 ROM set",
    gameCatalogSubtitle: "依機種分組的完整遊戲列表",
    gameFavorite: "收藏遊戲",
    gameLike: "喜歡遊戲",
    gameStateSaved: "遊戲狀態已儲存",
    gameStateFailed: "遊戲狀態儲存失敗",
    videoShelf: "影片庫",
    videoShelfSubtitle: "本地影片檔與空間媒體入口",
    videoCoverHint: "自訂封面可放在影片同目錄：同名 .jpg/.png，或 poster.jpg / cover.jpg。",
    videoTranscodeHint: "此影片會按需轉碼為 HLS 播放，首次開啟可能需要等待幾秒。",
    videoTranscodeStatusFailed: "轉碼狀態讀取失敗",
    videoTranscodeSegments: (count: number) => `${count} 個片段`,
    videoCurrentTranscode: (title: string) => `目前正在轉碼：${title}`,
    videoReloadPlayback: "重新載入播放",
    videoTranscodeStatusLabels: {
      idle: "等待轉碼",
      starting: "轉碼啟動中",
      running: "轉碼中",
      queued: "等待目前轉碼完成",
      ready: "已快取",
      failed: "轉碼失敗",
    },
    more: "更多",
    loadingGames: "正在載入遊戲",
    loadingVideos: "正在載入影片",
    loadMore: "載入更多",
    catalogLoadedCount: (loaded: number, total: number) => total > 0 ? `${loaded} / ${total} 個項目` : `${loaded} 個項目`,
    gameCount: (count: number) => `${count} 個遊戲`,
    videoCount: (count: number) => `${count} 個影片`,
    recentSubtitle: "最近入庫",
    libraryAssetType: "目錄類型",
    assetTypeMixed: "自動",
    assetTypeBook: "書籍",
    assetTypeComic: "漫畫",
    assetTypeGame: "遊戲",
    assetTypeVideo: "影片",
    comicCollections: "漫畫",
    bookCollections: "書籍",
    ebooks: "電子書",
    collectionTypeFilter: "類型",
    allCollectionTypes: "全部類型",
    collectionFormatFilter: "格式",
    allCollectionFormats: "全部格式",
    collectionLibraryFilter: "資源庫",
    allCollectionLibraries: "全部資源庫",
    noMatchingCollections: "沒有符合篩選條件的作品集",

    gameCollections: "遊戲",
    videoCollections: "影片",
    libraries: "資源目錄",
    scanning: "掃描中",
    job: "任務",
    jobDetail: "任務詳情",
    jobStatus: "狀態",
    discovered: "發現",
    indexed: "已索引",
    skipped: "已跳過",
    metadata: "中繼資料",
    moved: "已移動",
    events: "事件",
    selectJob: "選擇任務查看事件和錯誤。",
    missing: "缺少",
    settings: "設定", manageLibraries: "管理資源庫", ready: "就緒",
    volumeCount: (n: number) => `${n} 本`,
    loadedVolumes: (n: number, total: number) => `已載入 ${n} / ${total} 本`,
    name: "名稱",
    add: "新增",
    scan: "掃描",
    excludePatterns: "排除目錄",
    excludePatternsPlaceholder: "media\nthumbnails\ncovers",
    excludePatternsInlinePlaceholder: "media, thumbnails, covers",
    excludePatternsHint: "每行或逗號分隔一個目錄名或相對路徑；掃描會跳過這些目錄。",
    excludePatternsSaved: "排除目錄已儲存",
    saveExcludes: "儲存排除",
    scanWorkers: "掃描 Worker",
    scanWorkersHint: "新掃描任務使用的並發數量，NAS 建議 2-4，高效能機器可調到 8。",
    scanWorkersSaved: (count: number) => `掃描 Worker 已儲存為 ${count}`,
    thumbnailWorker: "封面縮圖 Worker",
    thumbnailWorkerHint: "低優先級產生列表封面，不影響資源庫掃描速度。",
    thumbnailQueued: "排隊",
    thumbnailRunning: "執行",
    thumbnailReady: "完成",
    thumbnailFailed: "失敗",
    thumbnailCancelled: "取消",
    thumbnailActive: "目前",
    thumbnailCache: "快取",
    thumbnailCacheHint: (version: string, small: number, medium: number) => `${version} · small ${small}px / medium ${medium}px`,
    thumbnailCacheFiles: "檔案",
    thumbnailCacheSize: "體積",
    thumbnailCacheReady: "有效",
    thumbnailCacheMissing: "缺失",
    thumbnailCacheStale: "舊版",
    thumbnailCacheOrphans: "未引用",
    cleanupThumbnailOrphans: "清理未引用快取",
    refreshThumbnailWorker: "重新整理",
    quickScan: "快速掃描",
    quickScanHint: "只掃描一個容器內子目錄或單一檔案，例如 /library/韓漫/某作品/Chap.263.zip。",
    quickScanAction: "掃描指定路徑",
    quickScanRunning: "正在掃描",
    quickScanStarting: (path: string) => `正在掃描 ${path}`,
    quickScanQueued: (jobId: number) => `快速掃描已加入佇列：job #${jobId}`,
    quickScanAlreadyRunning: (jobId: number) => `已有任務 #${jobId}`,
    quickScanAlreadyRunningHint: (jobId: number) => `這個路徑已有掃描任務進行中：job #${jobId}`,
    recentScan: "只掃最新加入",
    recentScanAction: "只掃最新加入",
    recentScanLimit: "最新掃描數量",
    recentScanLimitOption: (count: number) => `最新 ${count} 個`,
    recentScanStarting: (path: string, count: number) => `正在掃描 ${path} 下最新 ${count} 個新增或變更檔案`,
    recentScanQueued: (jobId: number) => `最新加入掃描已加入佇列：job #${jobId}`,
    recentScanAlreadyRunningHint: (jobId: number) => `最新加入掃描已在進行中：job #${jobId}`,
    pause: "暫停",
    resume: "恢復",
    cancel: "取消",
    delete: "刪除",
    chooseDirectory: "選擇目錄",
    directoryPickerTitle: "選擇資源目錄",
    directoryPickerHint: "這裡顯示的是服務所在設備或容器能存取的路徑。",
    parentDirectory: "上一級",
    selectThisDirectory: "使用目前目錄",
    loadingDirectories: "正在讀取目錄",
    noDirectories: "沒有可進入的子目錄",
    close: "關閉",
    collections: "作品集",
    collectionFavorite: "收藏作品集",
    collectionLike: "讚好作品集",
    collectionStateSaved: "作品集狀態已儲存",
    collectionStateFailed: "作品集狀態儲存失敗",
    addToManualCollection: "加入手動集合",
    manualCollectionPrompt: (title: string, names: string) => names ? `把「${title}」加入哪個集合？\n已有：${names}\n輸入新名稱會自動建立。` : `把「${title}」加入哪個集合？\n輸入集合名稱會自動建立。`,
    manualCollectionSaved: (name: string) => `已加入集合：${name}`,
    manualCollectionFailed: "加入集合失敗",
    volumeWall: "封面牆",
    selectCollection: "選擇一個作品集瀏覽單行本",
    sort: "排序",
    sortTitle: "標題",
    sortRecentlyAdded: "最近新增",
    sortLastRead: "最近閱讀",
    sortProgress: "進度",
    sortUnread: "未讀優先",
    sortCount: "數量",
    sortType: "類型",
    sortPlatform: "機種",
    platformFilter: "機種",
    allPlatforms: "全部機種",
    sortDirection: "排序方向",
    sortAscending: "升序",
    sortDescending: "降序",
    singleVolume: "單行本",
    pageCount: (count: number) => `${count} 頁`,
    notAnalyzed: "未分析",
    loadingMoreVolumes: "正在載入更多",
    scrollToLoadMore: "捲動載入更多",
    volumesLoaded: (count: number) => `已載入 ${count} 本`,
    loadingVolumes: "正在載入",
    noMatchingVolumes: "沒有符合項目",
    noCollectionSelected: "未選擇作品集",
    clearSearchHint: "清空搜尋框顯示全部項目。",
    chooseCollectionHint: "從上方列表選擇一個作品集。",
    contents: "目錄",
    comicOuterPages: "外層圖片",
    single: "單頁",
    double: "雙頁",
    comicDirection: "閱讀方向",
    comicDirectionLTR: "從左往右",
    comicDirectionRTL: "從右往左",
    comicSpreadAlignment: "跨頁對齊",
    comicSpreadAlignmentHint: "將雙頁配對錯開一頁，保留目前頁面",
    webtoon: "條漫",
    displayMode: "圖片顯示模式",
    fitContain: "適應螢幕",
    fitWidth: "填滿寬度",
    fitHeight: "填滿高度",
    controlLayout: "翻頁按鈕位置",
    controlBalanced: "雙側按鈕",
    controlLeft: "左手模式",
    controlRight: "右手模式",
    light: "淺色",
    sepia: "米色",
    dark: "深色",
    text: "字號",
    backToShelf: "返回書架",
    comicPageNumber: "頁碼",
    comicPageGo: "跳轉",
    comicPageRange: (total: number) => `請輸入 1 至 ${total} 的整數頁碼。`,
    fullscreen: "全螢幕",
    exitFullscreen: "退出全螢幕",
    privateStatus: "狀態",
    none: "無",
    want: "想讀",
    reading: "在讀",
    finished: "已讀",
    dropped: "擱置",
    favorite: "收藏",
    rating: "評分",
    tags: "標籤",
    tagsPlaceholder: "標籤, 標籤",
    note: "備註",
    privateNote: "私人備註",
    saving: "儲存中",
    save: "儲存",
    showBookDetails: "展開詳情",
    hideBookDetails: "收起詳情",
    loadingPage: (page: number) => `正在載入第 ${page} 頁`,
    pageFailed: (page: number) => `第 ${page} 頁載入失敗`,
    retry: "重試",
    previous: "上一頁",
    next: "下一頁",
    epubChapterPageLabel: (current: number, total: number) => `本章第 ${current} / ${total} 頁`,
    epubChapterSlider: "章節進度",
    epubReturnToText: "返回原文",
    savedReadingPosition: "已儲存閱讀位置",
    epubLinkUnavailable: "無法定位此書內連結",
    pageSlider: "頁面進度",
    pageLabel: (current: number, total: number) => `第 ${current} / ${total} 頁`,
    selectBook: "選擇一本書開始閱讀。",
    statusFavorite: "收藏",
    statusWant: "想讀",
    statusReading: "在讀",
    statusFinished: "已讀",
    statusDropped: "擱置",
    lastRead: (value: string) => `上次閱讀：${value}`,
    today: "今天",
    yesterday: "昨天",
    daysAgo: (days: number) => `${days} 天前`,
    recentlyAdded: "最近新增",
    epubChapter: (chapter: number) => `EPUB 內容段 ${chapter}`,
    comicPage: (page: number) => `漫畫第 ${page} 頁`,
    percentRead: (percent: number) => `${percent}%`,
  },
  en: {
    language: "Language",
    profile: "Profile",
    defaultProfile: "Default Profile",
    defaultProfileBadge: "Default",
    newProfile: "New Profile",
    renameProfile: "Rename",
    createProfilePrompt: "Create a new profile\nEnter the new profile name",
    renameProfilePrompt: (name: string) => `Rename current profile: ${name}\nEnter the new profile name`,
    profileSwitching: "Switching profile",
    profileSwitched: (name: string) => `Switched to ${name}`,
    profileCreated: (name: string) => `Created profile ${name}`,
    profileRenamed: (name: string) => `Renamed to ${name}`,
    profileStyled: (name: string) => `Updated ${name}'s avatar`,
    profileStyle: "Avatar style",
    profileSharedLibrary: "Libraries are shared; progress and shelves stay separate.",
    library: "Home",
    reader: "Reader",
    jobs: "Jobs",
    errors: "Errors",
    about: "About",
    aboutSubtitle: "Personal digital asset library and client service layer.",
    version: "Version",
    apiVersion: "API Version",
    copyright: "Copyright",
    supportedFormats: "Supported Formats",
    capabilities: "Capabilities",
    elapsed: "Elapsed",
    lock: "Lock",
    searchLibrary: "Search library",
    searchResults: "Search Results",
    searching: "Searching",
    matchingVolumes: (count: number) => `${count} matching volumes`,
    clear: "Clear",
    noPrivateState: "No private state",
    searchHelp: "Search checks titles, collections, formats, tags, and notes.",
    continueReading: "Continue Reading",
    favorites: "Favorites",
    wantToRead: "Want to Read",
    recentlyAddedTitle: "Recently Added",
    continueSubtitle: "One click resumes at your saved page",
    favoriteSubtitle: "Private picks",
    favoriteCollections: "Favorite collections",
    likedCollections: "Liked collections",
    favoriteBooks: "Favorite items",
    noFavorites: "No favorites yet",
    wantSubtitle: "Queued for later",
    gameShelf: "Game Shelf",
    gameShelfSubtitle: "Local ROMs and ROM sets",
    gameCatalogSubtitle: "Full game catalog grouped by platform",
    gameFavorite: "Favorite game",
    gameLike: "Like game",
    gameStateSaved: "Game state saved",
    gameStateFailed: "Failed to save game state",
    videoShelf: "Video Shelf",
    videoShelfSubtitle: "Local video files and spatial media entry points",
    videoCoverHint: "Custom covers can sit next to the video as matching .jpg/.png, poster.jpg, or cover.jpg.",
    videoTranscodeHint: "This video will be transcoded to HLS on demand. First playback may take a few seconds.",
    videoTranscodeStatusFailed: "Failed to read transcode status",
    videoTranscodeSegments: (count: number) => `${count} segments`,
    videoCurrentTranscode: (title: string) => `Currently transcoding: ${title}`,
    videoReloadPlayback: "Reload playback",
    videoTranscodeStatusLabels: {
      idle: "Waiting to transcode",
      starting: "Starting transcode",
      running: "Transcoding",
      queued: "Waiting for current transcode",
      ready: "Cached",
      failed: "Transcode failed",
    },
    more: "More",
    loadingGames: "Loading games",
    loadingVideos: "Loading videos",
    loadMore: "Load more",
    catalogLoadedCount: (loaded: number, total: number) => total > 0 ? `${loaded} / ${total} items` : `${loaded} items`,
    gameCount: (count: number) => `${count} games`,
    videoCount: (count: number) => `${count} videos`,
    recentSubtitle: "Newest indexed volumes",
    libraryAssetType: "Library type",
    assetTypeMixed: "Auto",
    assetTypeBook: "Books",
    assetTypeComic: "Comics",
    assetTypeGame: "Games",
    assetTypeVideo: "Videos",
    comicCollections: "Comics",
    bookCollections: "Books",
    ebooks: "Ebooks",
    collectionTypeFilter: "Type",
    allCollectionTypes: "All types",
    collectionFormatFilter: "Format",
    allCollectionFormats: "All formats",
    collectionLibraryFilter: "Library",
    allCollectionLibraries: "All libraries",
    noMatchingCollections: "No collections match these filters",

    gameCollections: "Games",
    videoCollections: "Videos",
    libraries: "Resource Directories",
    scanning: "Scanning",
    job: "Job",
    jobDetail: "Job details",
    jobStatus: "Status",
    discovered: "Discovered",
    indexed: "Indexed",
    skipped: "Skipped",
    metadata: "Metadata",
    moved: "Moved",
    events: "Events",
    selectJob: "Select a job to inspect events and errors.",
    missing: "Missing",
    settings: "Settings", manageLibraries: "Manage libraries", ready: "Ready",
    volumeCount: (n: number) => `${n} volumes`,
    loadedVolumes: (n: number, total: number) => `Loaded ${n} / ${total} volumes`,
    name: "Name",
    add: "Add",
    scan: "Scan",
    excludePatterns: "Excluded directories",
    excludePatternsPlaceholder: "media\nthumbnails\ncovers",
    excludePatternsInlinePlaceholder: "media, thumbnails, covers",
    excludePatternsHint: "One directory name or relative path per line, or comma-separated. Scans skip matching directories.",
    excludePatternsSaved: "Excluded directories saved",
    saveExcludes: "Save excludes",
    scanWorkers: "Scan workers",
    scanWorkersHint: "Concurrent workers for new scan jobs. NAS defaults work well at 2-4; faster machines can use 8.",
    scanWorkersSaved: (count: number) => `Scan workers saved as ${count}`,
    thumbnailWorker: "Cover thumbnail worker",
    thumbnailWorkerHint: "Generates list covers at low priority without slowing library scans.",
    thumbnailQueued: "Queued",
    thumbnailRunning: "Running",
    thumbnailReady: "Ready",
    thumbnailFailed: "Failed",
    thumbnailCancelled: "Cancelled",
    thumbnailActive: "Active",
    thumbnailCache: "Cache",
    thumbnailCacheHint: (version: string, small: number, medium: number) => `${version} · small ${small}px / medium ${medium}px`,
    thumbnailCacheFiles: "Files",
    thumbnailCacheSize: "Size",
    thumbnailCacheReady: "Linked",
    thumbnailCacheMissing: "Missing",
    thumbnailCacheStale: "Stale",
    thumbnailCacheOrphans: "Unlinked",
    cleanupThumbnailOrphans: "Clean unlinked cache",
    refreshThumbnailWorker: "Refresh",
    quickScan: "Quick scan",
    quickScanHint: "Scan one container-visible subdirectory or file, for example /library/webtoon/Series/Chap.263.zip.",
    quickScanAction: "Scan path",
    quickScanRunning: "Scanning",
    quickScanStarting: (path: string) => `Scanning ${path}`,
    quickScanQueued: (jobId: number) => `Quick scan queued: job #${jobId}`,
    quickScanAlreadyRunning: (jobId: number) => `Job #${jobId} is running`,
    quickScanAlreadyRunningHint: (jobId: number) => `A scan for this path is already running as job #${jobId}.`,
    recentScan: "Scan latest additions",
    recentScanAction: "Scan latest additions",
    recentScanLimit: "Latest scan count",
    recentScanLimitOption: (count: number) => `Latest ${count}`,
    recentScanStarting: (path: string, count: number) => `Scanning latest ${count} new or changed files under ${path}`,
    recentScanQueued: (jobId: number) => `Latest-additions scan queued: job #${jobId}`,
    recentScanAlreadyRunningHint: (jobId: number) => `A latest-additions scan is already running as job #${jobId}.`,
    pause: "Pause",
    resume: "Resume",
    cancel: "Cancel",
    delete: "Delete",
    chooseDirectory: "Choose",
    directoryPickerTitle: "Choose Resource Directory",
    directoryPickerHint: "These are paths visible to the server device or container.",
    parentDirectory: "Parent",
    selectThisDirectory: "Use current directory",
    loadingDirectories: "Loading directories",
    noDirectories: "No child directories",
    close: "Close",
    collections: "Collections",
    collectionFavorite: "Favorite collection",
    collectionLike: "Like collection",
    collectionStateSaved: "Collection state saved",
    collectionStateFailed: "Failed to save collection state",
    addToManualCollection: "Add to manual collection",
    manualCollectionPrompt: (title: string, names: string) => names ? `Add "${title}" to which collection?\nExisting: ${names}\nEnter a new name to create one.` : `Add "${title}" to which collection?\nEnter a collection name to create one.`,
    manualCollectionSaved: (name: string) => `Added to collection: ${name}`,
    manualCollectionFailed: "Failed to add to collection",
    volumeWall: "Volume Wall",
    selectCollection: "Select a collection to browse its single volumes",
    sort: "Sort",
    sortTitle: "Title",
    sortRecentlyAdded: "Recently added",
    sortLastRead: "Last read",
    sortProgress: "Progress",
    sortUnread: "Unread first",
    sortCount: "Count",
    sortType: "Type",
    sortPlatform: "Platform",
    platformFilter: "Platform",
    allPlatforms: "All platforms",
    sortDirection: "Sort direction",
    sortAscending: "Ascending",
    sortDescending: "Descending",
    singleVolume: "Single volume",
    pageCount: (count: number) => `${count} pages`,
    notAnalyzed: "Not analyzed",
    loadingMoreVolumes: "Loading more volumes...",
    scrollToLoadMore: "Scroll to load more",
    volumesLoaded: (count: number) => `${count} volumes loaded`,
    loadingVolumes: "Loading volumes",
    noMatchingVolumes: "No matching volumes",
    noCollectionSelected: "No collection selected",
    clearSearchHint: "Clear the search field to show all volumes.",
    chooseCollectionHint: "Choose a collection from the list above.",
    contents: "Contents",
    comicOuterPages: "Outer images",
    single: "Single",
    double: "Double",
    comicDirection: "Reading direction",
    comicDirectionLTR: "Left to right",
    comicDirectionRTL: "Right to left",
    comicSpreadAlignment: "Align spreads",
    comicSpreadAlignmentHint: "Shift the spread pairing by one page while keeping the current page",
    webtoon: "Webtoon",
    displayMode: "Image display mode",
    fitContain: "Fit screen",
    fitWidth: "Fit width",
    fitHeight: "Fit height",
    controlLayout: "Page controls",
    controlBalanced: "Both sides",
    controlLeft: "Left hand",
    controlRight: "Right hand",
    light: "Light",
    sepia: "Sepia",
    dark: "Dark",
    text: "Text",
    backToShelf: "Back to Shelf",
    comicPageNumber: "Page number",
    comicPageGo: "Go",
    comicPageRange: (total: number) => `Enter a whole page number from 1 to ${total}.`,
    fullscreen: "Fullscreen",
    exitFullscreen: "Exit Fullscreen",
    privateStatus: "Status",
    none: "None",
    want: "Want",
    reading: "Reading",
    finished: "Finished",
    dropped: "Dropped",
    favorite: "Favorite",
    rating: "Rating",
    tags: "Tags",
    tagsPlaceholder: "tag, tag",
    note: "Note",
    privateNote: "Private note",
    saving: "Saving",
    save: "Save",
    showBookDetails: "Show details",
    hideBookDetails: "Hide details",
    loadingPage: (page: number) => `Loading page ${page}`,
    pageFailed: (page: number) => `Page ${page} failed to load`,
    retry: "Retry",
    previous: "Previous",
    next: "Next",
    epubChapterPageLabel: (current: number, total: number) => `Chapter page ${current} / ${total}`,
    epubChapterSlider: "Chapter progress",
    epubReturnToText: "Back to text",
    savedReadingPosition: "Saved reading position",
    epubLinkUnavailable: "This book link could not be located",
    pageSlider: "Page progress",
    pageLabel: (current: number, total: number) => `Page ${current} / ${total}`,
    selectBook: "Select a book to start reading.",
    statusFavorite: "Favorite",
    statusWant: "Want",
    statusReading: "Reading",
    statusFinished: "Finished",
    statusDropped: "Dropped",
    lastRead: (value: string) => `Last read ${value.toLowerCase()}`,
    today: "Today",
    yesterday: "Yesterday",
    daysAgo: (days: number) => `${days} days ago`,
    recentlyAdded: "Recently added",
    epubChapter: (chapter: number) => `EPUB section ${chapter}`,
    comicPage: (page: number) => `Comic page ${page}`,
    percentRead: (percent: number) => `${percent}%`,
  },
  ja: {
    language: "言語",
    profile: "プロフィール",
    defaultProfile: "デフォルト",
    defaultProfileBadge: "既定",
    newProfile: "新規プロフィール",
    renameProfile: "名前変更",
    createProfilePrompt: "新規プロフィールを作成\n新しいプロフィール名を入力",
    renameProfilePrompt: (name: string) => `現在のプロフィール名を変更：${name}\n新しいプロフィール名を入力`,
    profileSwitching: "プロフィールを切り替え中",
    profileSwitched: (name: string) => `${name} に切り替えました`,
    profileCreated: (name: string) => `${name} を作成しました`,
    profileRenamed: (name: string) => `${name} に変更しました`,
    profileStyled: (name: string) => `${name} のアバターを更新しました`,
    profileStyle: "アバター",
    profileSharedLibrary: "ライブラリは共有、進捗と棚は個別に保存されます。",
    library: "ホーム",
    reader: "リーダー",
    jobs: "ジョブ",
    errors: "エラー",
    about: "情報",
    aboutSubtitle: "個人向けデジタル資産ライブラリとクライアントサービス層。",
    version: "バージョン",
    apiVersion: "API バージョン",
    copyright: "著作権",
    supportedFormats: "対応形式",
    capabilities: "機能",
    elapsed: "経過",
    lock: "ロック",
    searchLibrary: "ライブラリを検索",
    searchResults: "検索結果",
    searching: "検索中",
    matchingVolumes: (count: number) => `${count} 件`,
    clear: "クリア",
    noPrivateState: "未設定",
    searchHelp: "タイトル、コレクション、形式、タグ、メモを検索します。",
    continueReading: "続きを読む",
    favorites: "お気に入り",
    wantToRead: "読みたい",
    recentlyAddedTitle: "最近追加",
    continueSubtitle: "保存した位置からすぐ再開",
    favoriteSubtitle: "お気に入り",
    favoriteCollections: "お気に入りのコレクション",
    likedCollections: "いいねしたコレクション",
    favoriteBooks: "お気に入りの項目",
    noFavorites: "お気に入りはまだありません",
    wantSubtitle: "あとで読む",
    gameShelf: "ゲーム棚",
    gameShelfSubtitle: "ローカル ROM と ROM set",
    gameCatalogSubtitle: "プラットフォーム別のゲーム一覧",
    gameFavorite: "ゲームをお気に入りに追加",
    gameLike: "ゲームにいいね",
    gameStateSaved: "ゲーム状態を保存しました",
    gameStateFailed: "ゲーム状態を保存できませんでした",
    videoShelf: "ビデオ棚",
    videoShelfSubtitle: "ローカル動画と空間メディアの入口",
    videoCoverHint: "カスタムカバーは動画と同じフォルダに同名 .jpg/.png、poster.jpg、cover.jpg として置けます。",
    videoTranscodeHint: "このビデオは必要に応じて HLS に変換されます。初回再生には数秒かかる場合があります。",
    videoTranscodeStatusFailed: "変換状態の取得に失敗しました",
    videoTranscodeSegments: (count: number) => `${count} セグメント`,
    videoCurrentTranscode: (title: string) => `現在変換中：${title}`,
    videoReloadPlayback: "再読み込み",
    videoTranscodeStatusLabels: {
      idle: "変換待ち",
      starting: "変換を開始中",
      running: "変換中",
      queued: "現在の変換を待機中",
      ready: "キャッシュ済み",
      failed: "変換失敗",
    },
    more: "もっと見る",
    loadingGames: "ゲームを読み込み中",
    loadingVideos: "ビデオを読み込み中",
    loadMore: "さらに読み込む",
    catalogLoadedCount: (loaded: number, total: number) => total > 0 ? `${loaded} / ${total} 件` : `${loaded} 件`,
    gameCount: (count: number) => `${count} 件のゲーム`,
    videoCount: (count: number) => `${count} 件のビデオ`,
    recentSubtitle: "最近追加",
    libraryAssetType: "ライブラリ種別",
    assetTypeMixed: "自動",
    assetTypeBook: "書籍",
    assetTypeComic: "漫画",
    assetTypeGame: "ゲーム",
    assetTypeVideo: "ビデオ",
    comicCollections: "漫画",
    bookCollections: "書籍",
    ebooks: "電子書籍",
    collectionTypeFilter: "種類",
    allCollectionTypes: "すべての種類",
    collectionFormatFilter: "形式",
    allCollectionFormats: "すべての形式",
    collectionLibraryFilter: "ライブラリ",
    allCollectionLibraries: "すべてのライブラリ",
    noMatchingCollections: "条件に一致するコレクションがありません",

    gameCollections: "ゲーム",
    videoCollections: "ビデオ",
    libraries: "リソース",
    scanning: "スキャン中",
    job: "ジョブ",
    jobDetail: "ジョブ詳細",
    jobStatus: "状態",
    discovered: "検出",
    indexed: "登録済み",
    skipped: "スキップ",
    metadata: "メタデータ",
    moved: "移動済み",
    events: "イベント",
    selectJob: "ジョブを選択してイベントとエラーを確認します。",
    missing: "不足",
    settings: "設定", manageLibraries: "ライブラリを管理", ready: "準備完了",
    volumeCount: (n: number) => `${n} 冊`,
    loadedVolumes: (n: number, total: number) => `読み込み済み ${n} / ${total} 冊`,
    name: "名前",
    add: "追加",
    scan: "スキャン",
    excludePatterns: "除外フォルダ",
    excludePatternsPlaceholder: "media\nthumbnails\ncovers",
    excludePatternsInlinePlaceholder: "media, thumbnails, covers",
    excludePatternsHint: "1 行またはカンマ区切りでフォルダ名か相対パスを指定します。",
    excludePatternsSaved: "除外フォルダを保存しました",
    saveExcludes: "除外を保存",
    scanWorkers: "スキャン Worker",
    scanWorkersHint: "新しいスキャンで使う並列数です。NAS は 2-4、高性能な環境では 8 まで使えます。",
    scanWorkersSaved: (count: number) => `スキャン Worker を ${count} に保存しました`,
    thumbnailWorker: "表紙サムネイル Worker",
    thumbnailWorkerHint: "ライブラリスキャンを遅くせず、低優先度で一覧用表紙を生成します。",
    thumbnailQueued: "待機",
    thumbnailRunning: "実行中",
    thumbnailReady: "完了",
    thumbnailFailed: "失敗",
    thumbnailCancelled: "取消",
    thumbnailActive: "処理中",
    thumbnailCache: "キャッシュ",
    thumbnailCacheHint: (version: string, small: number, medium: number) => `${version} · small ${small}px / medium ${medium}px`,
    thumbnailCacheFiles: "ファイル",
    thumbnailCacheSize: "サイズ",
    thumbnailCacheReady: "有効",
    thumbnailCacheMissing: "不足",
    thumbnailCacheStale: "旧版",
    thumbnailCacheOrphans: "未参照",
    cleanupThumbnailOrphans: "未参照キャッシュを削除",
    refreshThumbnailWorker: "更新",
    quickScan: "クイックスキャン",
    quickScanHint: "コンテナ内のサブディレクトリまたは単一ファイルだけをスキャンします。例: /library/webtoon/Series/Chap.263.zip",
    quickScanAction: "指定パスをスキャン",
    quickScanRunning: "スキャン中",
    quickScanStarting: (path: string) => `${path} をスキャン中`,
    quickScanQueued: (jobId: number) => `クイックスキャンをキューに追加しました: job #${jobId}`,
    quickScanAlreadyRunning: (jobId: number) => `job #${jobId} が実行中`,
    quickScanAlreadyRunningHint: (jobId: number) => `このパスのスキャンはすでに job #${jobId} として実行中です。`,
    recentScan: "最新追加のみスキャン",
    recentScanAction: "最新追加のみスキャン",
    recentScanLimit: "最新スキャン数",
    recentScanLimitOption: (count: number) => `最新 ${count} 件`,
    recentScanStarting: (path: string, count: number) => `${path} の最新 ${count} 件の新規または変更ファイルをスキャン中`,
    recentScanQueued: (jobId: number) => `最新追加スキャンをキューに追加しました: job #${jobId}`,
    recentScanAlreadyRunningHint: (jobId: number) => `最新追加スキャンはすでに job #${jobId} として実行中です。`,
    pause: "一時停止",
    resume: "再開",
    cancel: "キャンセル",
    delete: "削除",
    chooseDirectory: "選択",
    directoryPickerTitle: "リソースディレクトリを選択",
    directoryPickerHint: "ここにはサービス側のデバイスまたはコンテナから見えるパスが表示されます。",
    parentDirectory: "上へ",
    selectThisDirectory: "このディレクトリを使用",
    loadingDirectories: "ディレクトリを読み込み中",
    noDirectories: "子ディレクトリがありません",
    close: "閉じる",
    collections: "コレクション",
    collectionFavorite: "コレクションをお気に入りにする",
    collectionLike: "コレクションにいいね",
    collectionStateSaved: "コレクションの状態を保存しました",
    collectionStateFailed: "コレクションの状態を保存できませんでした",
    addToManualCollection: "手動コレクションに追加",
    manualCollectionPrompt: (title: string, names: string) => names ? `「${title}」をどのコレクションに追加しますか？\n既存：${names}\n新しい名前を入力すると作成します。` : `「${title}」をどのコレクションに追加しますか？\nコレクション名を入力すると作成します。`,
    manualCollectionSaved: (name: string) => `コレクションに追加しました：${name}`,
    manualCollectionFailed: "コレクションに追加できませんでした",
    volumeWall: "カバー一覧",
    selectCollection: "コレクションを選んで単巻を表示",
    sort: "並び替え",
    sortTitle: "タイトル",
    sortRecentlyAdded: "最近追加",
    sortLastRead: "最近読んだ",
    sortProgress: "進捗",
    sortUnread: "未読優先",
    sortCount: "件数",
    sortType: "種類",
    sortPlatform: "機種",
    platformFilter: "機種",
    allPlatforms: "すべての機種",
    sortDirection: "並び順",
    sortAscending: "昇順",
    sortDescending: "降順",
    singleVolume: "単巻",
    pageCount: (count: number) => `${count} ページ`,
    notAnalyzed: "未解析",
    loadingMoreVolumes: "さらに読み込み中",
    scrollToLoadMore: "スクロールで追加読み込み",
    volumesLoaded: (count: number) => `${count} 件読み込み済み`,
    loadingVolumes: "読み込み中",
    noMatchingVolumes: "一致する項目なし",
    noCollectionSelected: "コレクション未選択",
    clearSearchHint: "検索欄をクリアすると全件表示します。",
    chooseCollectionHint: "上のリストからコレクションを選んでください。",
    contents: "目次",
    comicOuterPages: "外側の画像",
    single: "単ページ",
    double: "見開き",
    comicDirection: "読む方向",
    comicDirectionLTR: "左から右",
    comicDirectionRTL: "右から左",
    comicSpreadAlignment: "見開き位置を調整",
    comicSpreadAlignmentHint: "見開きの組み合わせを1ページずらし、表示中のページはそのままにします",
    webtoon: "縦スクロール",
    displayMode: "画像表示モード",
    fitContain: "画面に合わせる",
    fitWidth: "幅に合わせる",
    fitHeight: "高さに合わせる",
    controlLayout: "ページ操作位置",
    controlBalanced: "両側",
    controlLeft: "左手モード",
    controlRight: "右手モード",
    light: "ライト",
    sepia: "セピア",
    dark: "ダーク",
    text: "文字",
    backToShelf: "棚へ戻る",
    comicPageNumber: "ページ番号",
    comicPageGo: "移動",
    comicPageRange: (total: number) => `1〜${total} の整数を入力してください。`,
    fullscreen: "全画面",
    exitFullscreen: "全画面終了",
    privateStatus: "状態",
    none: "なし",
    want: "読みたい",
    reading: "読書中",
    finished: "読了",
    dropped: "保留",
    favorite: "お気に入り",
    rating: "評価",
    tags: "タグ",
    tagsPlaceholder: "タグ, タグ",
    note: "メモ",
    privateNote: "個人メモ",
    saving: "保存中",
    save: "保存",
    showBookDetails: "詳細を表示",
    hideBookDetails: "詳細を隠す",
    loadingPage: (page: number) => `${page} ページを読み込み中`,
    pageFailed: (page: number) => `${page} ページの読み込み失敗`,
    retry: "再試行",
    previous: "前へ",
    next: "次へ",
    epubChapterPageLabel: (current: number, total: number) => `章内 ${current} / ${total} ページ`,
    epubChapterSlider: "章の進捗",
    epubReturnToText: "本文に戻る",
    savedReadingPosition: "保存した読書位置",
    epubLinkUnavailable: "本内リンクの場所が見つかりません",
    pageSlider: "ページ進捗",
    pageLabel: (current: number, total: number) => `${current} / ${total} ページ`,
    selectBook: "本を選んで読み始めます。",
    statusFavorite: "お気に入り",
    statusWant: "読みたい",
    statusReading: "読書中",
    statusFinished: "読了",
    statusDropped: "保留",
    lastRead: (value: string) => `前回：${value}`,
    today: "今日",
    yesterday: "昨日",
    daysAgo: (days: number) => `${days}日前`,
    recentlyAdded: "最近追加",
    epubChapter: (chapter: number) => `EPUB セクション ${chapter}`,
    comicPage: (page: number) => `漫画 ${page}ページ`,
    percentRead: (percent: number) => `${percent}%`,
  },
  ko: {
    language: "언어",
    profile: "프로필",
    defaultProfile: "기본 프로필",
    defaultProfileBadge: "기본",
    newProfile: "새 프로필",
    renameProfile: "이름 변경",
    createProfilePrompt: "새 프로필 만들기\n새 프로필 이름을 입력하세요",
    renameProfilePrompt: (name: string) => `현재 프로필 이름 변경: ${name}\n새 프로필 이름을 입력하세요`,
    profileSwitching: "프로필 전환 중",
    profileSwitched: (name: string) => `${name}(으)로 전환됨`,
    profileCreated: (name: string) => `${name} 프로필 생성됨`,
    profileRenamed: (name: string) => `${name}(으)로 이름 변경됨`,
    profileStyled: (name: string) => `${name} 아바타가 업데이트됨`,
    profileStyle: "아바타 스타일",
    profileSharedLibrary: "라이브러리는 공유되고 진행률과 서가는 별도로 저장됩니다.",
    library: "홈",
    reader: "리더",
    jobs: "작업",
    errors: "오류",
    about: "정보",
    aboutSubtitle: "개인 디지털 자산 라이브러리와 클라이언트 서비스 계층.",
    version: "버전",
    apiVersion: "API 버전",
    copyright: "저작권",
    supportedFormats: "지원 형식",
    capabilities: "기능",
    elapsed: "경과",
    lock: "잠금",
    searchLibrary: "라이브러리 검색",
    searchResults: "검색 결과",
    searching: "검색 중",
    matchingVolumes: (count: number) => `${count}권 일치`,
    clear: "지우기",
    noPrivateState: "표시 없음",
    searchHelp: "제목, 컬렉션, 형식, 태그, 메모를 검색합니다.",
    continueReading: "이어 읽기",
    favorites: "즐겨찾기",
    wantToRead: "읽고 싶음",
    recentlyAddedTitle: "최근 추가",
    continueSubtitle: "저장된 위치에서 바로 이어서 읽기",
    favoriteSubtitle: "개인 즐겨찾기",
    favoriteCollections: "즐겨찾기 컬렉션",
    likedCollections: "좋아요 컬렉션",
    favoriteBooks: "즐겨찾기 항목",
    noFavorites: "아직 즐겨찾기가 없습니다",
    wantSubtitle: "나중에 읽기",
    gameShelf: "게임 선반",
    gameShelfSubtitle: "로컬 ROM 및 ROM set",
    gameCatalogSubtitle: "플랫폼별 전체 게임 목록",
    gameFavorite: "게임 즐겨찾기",
    gameLike: "게임 좋아요",
    gameStateSaved: "게임 상태가 저장됨",
    gameStateFailed: "게임 상태 저장 실패",
    videoShelf: "비디오 선반",
    videoShelfSubtitle: "로컬 비디오 파일과 공간 미디어 진입점",
    videoCoverHint: "사용자 지정 표지는 비디오와 같은 폴더에 같은 이름의 .jpg/.png, poster.jpg, cover.jpg로 둘 수 있습니다.",
    videoTranscodeHint: "이 비디오는 필요할 때 HLS로 변환됩니다. 처음 재생할 때 몇 초 걸릴 수 있습니다.",
    videoTranscodeStatusFailed: "변환 상태를 읽지 못했습니다",
    videoTranscodeSegments: (count: number) => `${count}개 세그먼트`,
    videoCurrentTranscode: (title: string) => `현재 변환 중: ${title}`,
    videoReloadPlayback: "재생 다시 불러오기",
    videoTranscodeStatusLabels: {
      idle: "변환 대기",
      starting: "변환 시작 중",
      running: "변환 중",
      queued: "현재 변환 완료 대기",
      ready: "캐시됨",
      failed: "변환 실패",
    },
    more: "더 보기",
    loadingGames: "게임 불러오는 중",
    loadingVideos: "비디오 불러오는 중",
    loadMore: "더 불러오기",
    catalogLoadedCount: (loaded: number, total: number) => total > 0 ? `${loaded} / ${total}개 항목` : `${loaded}개 항목`,
    gameCount: (count: number) => `${count}개 게임`,
    videoCount: (count: number) => `${count}개 비디오`,
    recentSubtitle: "최근 인덱싱된 항목",
    libraryAssetType: "라이브러리 유형",
    assetTypeMixed: "자동",
    assetTypeBook: "도서",
    assetTypeComic: "만화",
    assetTypeGame: "게임",
    assetTypeVideo: "비디오",
    comicCollections: "만화",
    bookCollections: "도서",
    ebooks: "전자책",
    collectionTypeFilter: "유형",
    allCollectionTypes: "모든 유형",
    collectionFormatFilter: "형식",
    allCollectionFormats: "모든 형식",
    collectionLibraryFilter: "라이브러리",
    allCollectionLibraries: "모든 라이브러리",
    noMatchingCollections: "조건에 맞는 컬렉션이 없습니다",

    gameCollections: "게임",
    videoCollections: "비디오",
    libraries: "리소스",
    scanning: "스캔 중",
    job: "작업",
    jobDetail: "작업 상세",
    jobStatus: "상태",
    discovered: "발견",
    indexed: "색인 완료",
    skipped: "건너뜀",
    metadata: "메타데이터",
    moved: "이동",
    events: "이벤트",
    selectJob: "작업을 선택하여 이벤트와 오류를 확인하세요.",
    missing: "누락",
    settings: "설정", manageLibraries: "라이브러리 관리", ready: "준비됨",
    volumeCount: (n: number) => `${n} 권`,
    loadedVolumes: (n: number, total: number) => `불러옴 ${n} / ${total} 권`,
    name: "이름",
    add: "추가",
    scan: "스캔",
    excludePatterns: "제외 폴더",
    excludePatternsPlaceholder: "media\nthumbnails\ncovers",
    excludePatternsInlinePlaceholder: "media, thumbnails, covers",
    excludePatternsHint: "줄마다 또는 쉼표로 폴더 이름/상대 경로를 입력하면 스캔에서 제외됩니다.",
    excludePatternsSaved: "제외 폴더 저장됨",
    saveExcludes: "제외 저장",
    scanWorkers: "스캔 Worker",
    scanWorkersHint: "새 스캔 작업의 동시 실행 수입니다. NAS는 2-4, 고성능 장비는 8까지 사용할 수 있습니다.",
    scanWorkersSaved: (count: number) => `스캔 Worker가 ${count}(으)로 저장됨`,
    thumbnailWorker: "표지 썸네일 Worker",
    thumbnailWorkerHint: "라이브러리 스캔을 늦추지 않도록 낮은 우선순위로 목록 표지를 생성합니다.",
    thumbnailQueued: "대기",
    thumbnailRunning: "실행",
    thumbnailReady: "완료",
    thumbnailFailed: "실패",
    thumbnailCancelled: "취소",
    thumbnailActive: "현재",
    thumbnailCache: "캐시",
    thumbnailCacheHint: (version: string, small: number, medium: number) => `${version} · small ${small}px / medium ${medium}px`,
    thumbnailCacheFiles: "파일",
    thumbnailCacheSize: "크기",
    thumbnailCacheReady: "연결됨",
    thumbnailCacheMissing: "누락",
    thumbnailCacheStale: "이전",
    thumbnailCacheOrphans: "미참조",
    cleanupThumbnailOrphans: "미참조 캐시 정리",
    refreshThumbnailWorker: "새로고침",
    quickScan: "빠른 스캔",
    quickScanHint: "컨테이너 안의 하위 폴더나 단일 파일만 스캔합니다. 예: /library/webtoon/Series/Chap.263.zip",
    quickScanAction: "지정 경로 스캔",
    quickScanRunning: "스캔 중",
    quickScanStarting: (path: string) => `${path} 스캔 중`,
    quickScanQueued: (jobId: number) => `빠른 스캔 대기열 추가: job #${jobId}`,
    quickScanAlreadyRunning: (jobId: number) => `job #${jobId} 실행 중`,
    quickScanAlreadyRunningHint: (jobId: number) => `이 경로의 스캔이 이미 job #${jobId}로 실행 중입니다.`,
    recentScan: "최근 추가만 스캔",
    recentScanAction: "최근 추가만 스캔",
    recentScanLimit: "최근 스캔 수",
    recentScanLimitOption: (count: number) => `최근 ${count}개`,
    recentScanStarting: (path: string, count: number) => `${path} 아래 최근 ${count}개의 신규 또는 변경 파일 스캔 중`,
    recentScanQueued: (jobId: number) => `최근 추가 스캔 대기열 추가: job #${jobId}`,
    recentScanAlreadyRunningHint: (jobId: number) => `최근 추가 스캔이 이미 job #${jobId}로 실행 중입니다.`,
    pause: "일시정지",
    resume: "재개",
    cancel: "취소",
    delete: "삭제",
    chooseDirectory: "선택",
    directoryPickerTitle: "리소스 디렉터리 선택",
    directoryPickerHint: "서비스가 실행 중인 장치나 컨테이너에서 보이는 경로입니다.",
    parentDirectory: "상위",
    selectThisDirectory: "현재 디렉터리 사용",
    loadingDirectories: "디렉터리 읽는 중",
    noDirectories: "하위 디렉터리가 없습니다",
    close: "닫기",
    collections: "컬렉션",
    collectionFavorite: "컬렉션 즐겨찾기",
    collectionLike: "컬렉션 좋아요",
    collectionStateSaved: "컬렉션 상태가 저장됨",
    collectionStateFailed: "컬렉션 상태 저장 실패",
    addToManualCollection: "수동 컬렉션에 추가",
    manualCollectionPrompt: (title: string, names: string) => names ? `"${title}"을(를) 어느 컬렉션에 추가할까요?\n기존: ${names}\n새 이름을 입력하면 생성됩니다.` : `"${title}"을(를) 어느 컬렉션에 추가할까요?\n컬렉션 이름을 입력하면 생성됩니다.`,
    manualCollectionSaved: (name: string) => `컬렉션에 추가됨: ${name}`,
    manualCollectionFailed: "컬렉션에 추가 실패",
    volumeWall: "커버 월",
    selectCollection: "컬렉션을 선택해 단행본을 봅니다",
    sort: "정렬",
    sortTitle: "제목",
    sortRecentlyAdded: "최근 추가",
    sortLastRead: "최근 읽음",
    sortProgress: "진행률",
    sortUnread: "미독 우선",
    sortCount: "수량",
    sortType: "유형",
    sortPlatform: "플랫폼",
    platformFilter: "플랫폼",
    allPlatforms: "전체 플랫폼",
    sortDirection: "정렬 방향",
    sortAscending: "오름차순",
    sortDescending: "내림차순",
    singleVolume: "단행본",
    pageCount: (count: number) => `${count}페이지`,
    notAnalyzed: "분석 안 됨",
    loadingMoreVolumes: "더 불러오는 중",
    scrollToLoadMore: "스크롤해서 더 불러오기",
    volumesLoaded: (count: number) => `${count}권 불러옴`,
    loadingVolumes: "불러오는 중",
    noMatchingVolumes: "일치하는 항목 없음",
    noCollectionSelected: "컬렉션이 선택되지 않음",
    clearSearchHint: "검색어를 지우면 모든 항목을 표시합니다.",
    chooseCollectionHint: "위 목록에서 컬렉션을 선택하세요.",
    contents: "목차",
    comicOuterPages: "바깥쪽 이미지",
    single: "한 페이지",
    double: "두 페이지",
    comicDirection: "읽기 방향",
    comicDirectionLTR: "왼쪽에서 오른쪽",
    comicDirectionRTL: "오른쪽에서 왼쪽",
    comicSpreadAlignment: "펼침면 맞춤",
    comicSpreadAlignmentHint: "현재 페이지는 유지하고 두 페이지의 짝을 한 페이지씩 옮깁니다",
    webtoon: "웹툰",
    displayMode: "이미지 표시 모드",
    fitContain: "화면 맞춤",
    fitWidth: "너비 맞춤",
    fitHeight: "높이 맞춤",
    controlLayout: "페이지 버튼 위치",
    controlBalanced: "양쪽 버튼",
    controlLeft: "왼손 모드",
    controlRight: "오른손 모드",
    light: "라이트",
    sepia: "세피아",
    dark: "다크",
    text: "글자",
    backToShelf: "서가로 돌아가기",
    comicPageNumber: "페이지 번호",
    comicPageGo: "이동",
    comicPageRange: (total: number) => `1부터 ${total}까지의 정수를 입력하세요.`,
    fullscreen: "전체 화면",
    exitFullscreen: "전체 화면 종료",
    privateStatus: "상태",
    none: "없음",
    want: "읽고 싶음",
    reading: "읽는 중",
    finished: "완독",
    dropped: "보류",
    favorite: "즐겨찾기",
    rating: "평점",
    tags: "태그",
    tagsPlaceholder: "태그, 태그",
    note: "메모",
    privateNote: "개인 메모",
    saving: "저장 중",
    save: "저장",
    showBookDetails: "상세 보기",
    hideBookDetails: "상세 숨기기",
    loadingPage: (page: number) => `${page}페이지 불러오는 중`,
    pageFailed: (page: number) => `${page}페이지 불러오기 실패`,
    retry: "다시 시도",
    previous: "이전",
    next: "다음",
    epubChapterPageLabel: (current: number, total: number) => `현재 장 ${current} / ${total}페이지`,
    epubChapterSlider: "장 진행률",
    epubReturnToText: "본문으로 돌아가기",
    savedReadingPosition: "저장된 읽기 위치",
    epubLinkUnavailable: "책 내부 링크를 찾을 수 없습니다",
    pageSlider: "페이지 진행률",
    pageLabel: (current: number, total: number) => `${current} / ${total}페이지`,
    selectBook: "읽을 책을 선택하세요.",
    statusFavorite: "즐겨찾기",
    statusWant: "읽고 싶음",
    statusReading: "읽는 중",
    statusFinished: "완독",
    statusDropped: "보류",
    lastRead: (value: string) => `마지막 읽음: ${value}`,
    today: "오늘",
    yesterday: "어제",
    daysAgo: (days: number) => `${days}일 전`,
    recentlyAdded: "최근 추가",
    epubChapter: (chapter: number) => `EPUB 섹션 ${chapter}`,
    comicPage: (page: number) => `만화 ${page}페이지`,
    percentRead: (percent: number) => `${percent}%`,
  },
};

function readLocalPreferences(): ClientPreferences {
  const stored = readLocalStorage("foliospace_preferences");
  if (stored) {
    try {
      return normalizeClientPreferences(JSON.parse(stored));
    } catch {
      // Fall through to legacy locale migration.
    }
  }
  const legacyLocale = readLocalStorage("foliospace_locale");
  return normalizeClientPreferences({ ...defaultClientPreferences(), locale: isLocale(legacyLocale) ? legacyLocale : "zh" });
}

function writeLocalPreferences(preferences: ClientPreferences) {
  const normalized = normalizeClientPreferences(preferences);
  writeLocalStorage("foliospace_preferences", JSON.stringify(normalized));
  writeLocalStorage("foliospace_locale", normalized.locale);
}

function readReaderDevicePreferences(): ReaderDevicePreferences {
  const stored = readLocalStorage("foliospace_reader_device_preferences");
  if (stored) {
    try {
      return normalizeReaderDevicePreferences(JSON.parse(stored));
    } catch {
      // Fall through to device defaults.
    }
  }
  return normalizeReaderDevicePreferences({});
}

function writeReaderDevicePreferences(preferences: ReaderDevicePreferences) {
  writeLocalStorage(
    "foliospace_reader_device_preferences",
    JSON.stringify(normalizeReaderDevicePreferences(preferences)),
  );
}

function clampScanWorkers(value: number) {
  if (!Number.isFinite(value)) return 1;
  return Math.max(1, Math.min(8, Math.round(value)));
}

function formatCapabilityName(value: string) {
  return value
    .replace(/([a-z0-9])([A-Z])/g, "$1 $2")
    .replace(/[_-]+/g, " ")
    .replace(/\b\w/g, (char) => char.toUpperCase());
}

function readerTotalPages(book: Book, archivePages: number, pdfPages: number) {
  if (book.format === "pdf") return pdfPages;
  return archivePages;
}

function readLocalStorage(key: string) {
  try {
    return window.localStorage.getItem(key);
  } catch {
    return null;
  }
}

function writeLocalStorage(key: string, value: string) {
  try {
    window.localStorage.setItem(key, value);
  } catch {
    // Ignore storage failures in restricted browser contexts.
  }
}

function defaultClientPreferences(): ClientPreferences {
  return {
    locale: "zh",
    readerPageMode: "single",
    epubPageMode: "single",
    epubTheme: "light",
    epubFontSize: 18,
  };
}

function normalizeClientPreferences(value: Partial<ClientPreferences>): ClientPreferences {
  const defaults = defaultClientPreferences();
  const locale = value.locale;
  const readerPageMode = value.readerPageMode;
  const epubPageMode = value.epubPageMode;
  const epubTheme = value.epubTheme;
  const epubFontSize = Number(value.epubFontSize);
  return {
    locale: locale === "zh" || locale === "zht" || locale === "en" || locale === "ja" || locale === "ko" ? locale : defaults.locale,
    readerPageMode: readerPageMode === "double" || readerPageMode === "webtoon" ? readerPageMode : defaults.readerPageMode,
    epubPageMode: epubPageMode === "double" ? "double" : defaults.epubPageMode,
    epubTheme: epubTheme === "sepia" || epubTheme === "dark" || epubTheme === "light" ? epubTheme : defaults.epubTheme,
    epubFontSize: Number.isFinite(epubFontSize) ? Math.max(14, Math.min(26, Math.round(epubFontSize))) : defaults.epubFontSize,
  };
}

function isLocale(value: string | null | undefined): value is Locale {
  return value === "zh" || value === "zht" || value === "en" || value === "ja" || value === "ko";
}

function arrayOrEmpty<T>(value: T[] | null | undefined): T[] {
  return Array.isArray(value) ? value : [];
}

function resolveActiveProfile(profiles: Profile[], storedProfileID: string | number) {
  const parsedID = Number(storedProfileID);
  if (Number.isFinite(parsedID) && parsedID > 0) {
    const storedProfile = profiles.find((profile) => profile.id === Math.trunc(parsedID));
    if (storedProfile) return storedProfile;
  }
  return profiles.find((profile) => profile.isDefault) ?? profiles[0] ?? null;
}

function profileDisplayName(profile: Profile, t: Translation) {
  return profile.isDefault ? `${profile.name} · ${t.defaultProfileBadge}` : profile.name;
}

const profilePresets = [
  { avatar: "reader", color: "teal", label: "Reader" },
  { avatar: "comic", color: "amber", label: "Comic" },
  { avatar: "game", color: "violet", label: "Game" },
  { avatar: "movie", color: "rose", label: "Movie" },
  { avatar: "star", color: "blue", label: "Stargazer" },
  { avatar: "archive", color: "green", label: "Archive" },
  { avatar: "coffee", color: "slate", label: "Study" },
  { avatar: "rocket", color: "copper", label: "Explorer" },
] as const;

function profilePresetForIndex(index: number) {
  return profilePresets[Math.max(0, index) % profilePresets.length];
}

function fallbackProfile(name: string): Profile {
  return {
    id: 0,
    name,
    avatar: "reader",
    color: "teal",
    isDefault: true,
    createdAt: "",
    updatedAt: "",
  };
}

function ProfileAvatar({ profile }: { profile: Pick<Profile, "name" | "avatar" | "color"> }) {
  return (
    <span className={`profileAvatar profileColor-${profile.color || "teal"}`} aria-hidden="true">
      <svg viewBox="0 0 24 24" focusable="false">
        {profileAvatarPaths(profile.avatar)}
      </svg>
    </span>
  );
}

function profileAvatarPaths(avatar: string) {
  switch (avatar) {
    case "comic":
      return (
        <>
          <path d="M5 5.5h10.5a3.5 3.5 0 0 1 3.5 3.5v8.5H8.5A3.5 3.5 0 0 1 5 14Z" />
          <path d="M9 9h6" />
          <path d="M9 12h4" />
        </>
      );
    case "game":
      return (
        <>
          <path d="M7.5 10h9a4 4 0 0 1 3.9 3.1l.5 2.3a2 2 0 0 1-3.3 1.9l-1.5-1.4H7.9l-1.5 1.4a2 2 0 0 1-3.3-1.9l.5-2.3A4 4 0 0 1 7.5 10Z" />
          <path d="M8 13v3" />
          <path d="M6.5 14.5h3" />
          <path d="M15.5 14h.1" />
          <path d="M18 14.8h.1" />
        </>
      );
    case "movie":
      return (
        <>
          <path d="M5 6h14v12H5Z" />
          <path d="M8 6v12" />
          <path d="M16 6v12" />
          <path d="M5 10h14" />
          <path d="M5 14h14" />
        </>
      );
    case "star":
      return <path d="m12 4 2.2 4.7 5.1.7-3.7 3.6.9 5.1-4.5-2.4-4.5 2.4.9-5.1-3.7-3.6 5.1-.7Z" />;
    case "archive":
      return (
        <>
          <path d="M5 7h14v12H5Z" />
          <path d="M7 5h10v2H7Z" />
          <path d="M9 11h6" />
        </>
      );
    case "coffee":
      return (
        <>
          <path d="M6 9h10v5a4 4 0 0 1-4 4h-2a4 4 0 0 1-4-4Z" />
          <path d="M16 10h1a2 2 0 0 1 0 4h-1" />
          <path d="M8 5v2" />
          <path d="M12 5v2" />
        </>
      );
    case "rocket":
      return (
        <>
          <path d="M12 14 9 11c.9-3.8 3-6 7-7 .3 4-1.2 6.9-4 10Z" />
          <path d="M9 11 5.5 12.5 8 15" />
          <path d="M12 14 13 18l2-3.5" />
          <path d="M6 18l2-2" />
        </>
      );
    default:
      return (
        <>
          <path d="M5 5.5A3.5 3.5 0 0 1 8.5 2H19v16H8.5A3.5 3.5 0 0 0 5 21.5Z" />
          <path d="M5 5.5v16" />
          <path d="M9 6h6" />
        </>
      );
  }
}

function mergeByID<T extends { id: number }>(current: T[], incoming: T[]) {
  const seen = new Set<number>();
  return [...current, ...incoming].filter((item) => {
    if (seen.has(item.id)) return false;
    seen.add(item.id);
    return true;
  });
}

function mergeCurationByID(current: GameCurationItem[], incoming: GameCurationItem[]) {
  const items = new Map(current.map((item) => [item.game.id, item]));
  for (const item of incoming) {
    items.set(item.game.id, item);
  }
  return Array.from(items.values());
}

function emptyPrivateState(): BookPrivateState {
  return { status: "", favorite: false, rating: 0, tags: [], summary: "" };
}

function privateStateFromBook(book: Book): BookPrivateState {
  return {
    status: book.privateStatus ?? "",
    favorite: Boolean(book.favorite),
    rating: book.rating ?? 0,
    tags: book.tags ?? [],
    summary: book.summary ?? "",
  };
}

function normalizeDraftTags(tags: string[]) {
  const seen = new Set<string>();
  const out: string[] = [];
  for (const raw of tags) {
    const tag = raw.trim();
    if (!tag || seen.has(tag)) continue;
    seen.add(tag);
    out.push(tag);
  }
  return out;
}

function replaceBook(items: Book[], updatedBook: Book) {
  return items.map((book) => (book.id === updatedBook.id ? updatedBook : book));
}

function replaceSeries(items: Series[], updatedSeries: Series) {
  return items.map((series) => (series.id === updatedSeries.id ? updatedSeries : series));
}

function mergeCollections(items: Series[], additions: Series[]) {
  const merged = new Map(items.map((item) => [item.id, item]));
  additions.forEach((item) => merged.set(item.id, item));
  return Array.from(merged.values());
}

function replaceGame(items: GameAsset[], updatedGame: GameAsset) {
  return items.map((game) => (game.id === updatedGame.id ? updatedGame : game));
}

function mergeShelfBook(items: Book[], updatedBook: Book, include: (book: Book) => boolean) {
  const withoutBook = items.filter((book) => book.id !== updatedBook.id);
  if (!include(updatedBook)) return withoutBook;
  return [updatedBook, ...withoutBook].slice(0, 12);
}

function privateMeta(book: Book, t: Translation) {
  const parts: string[] = [];
  if (book.favorite) parts.push(t.statusFavorite);
  if (book.privateStatus) parts.push(statusLabel(book.privateStatus, t));
  if (book.rating > 0) parts.push(`${book.rating}/5`);
  if (book.tags?.length) parts.push(book.tags.slice(0, 2).join(", "));
  return parts.join(" · ");
}

function statusLabel(value: string, t: Translation) {
  if (value === "want") return t.statusWant;
  if (value === "reading") return t.statusReading;
  if (value === "finished") return t.statusFinished;
  if (value === "dropped") return t.statusDropped;
  return value;
}

function continueMeta(book: Book, t: Translation) {
  const location = book.format === "epub" ? t.savedReadingPosition : t.comicPage(book.currentPage + 1);
  const lastRead = t.lastRead(book.lastReadAt ? formatRelativeDate(book.lastReadAt, t) : t.recentlyAdded);
  return distinctMetadata([t.percentRead(readingProgress(book)), location, lastRead, bookCollectionTitle(book)], [book.title]);
}

function isActiveScanStatus(status: string) {
  return status === "running" || status === "pause_requested" || status === "cancel_requested";
}

function upsertScanJob(items: ScanJob[], updatedJob: ScanJob) {
  return [updatedJob, ...items.filter((job) => job.id !== updatedJob.id)].sort((left, right) => right.id - left.id);
}

function normalizeQuickScanTarget(library: Library, inputPath: string) {
  const rawPath = inputPath.trim();
  if (!rawPath) return "";
  const joined = rawPath.startsWith("/") ? rawPath : `${library.rootPath}/${rawPath}`;
  const parts: string[] = [];
  joined.split("/").forEach((part) => {
    if (!part || part === ".") return;
    if (part === "..") {
      parts.pop();
      return;
    }
    parts.push(part);
  });
  return `/${parts.join("/")}`;
}

function recentScanTargetLabel(path: string, limit: number) {
  return `${path} [recent:${Math.max(1, Math.min(200, Math.trunc(limit) || 20))}]`;
}

function canPauseJob(job: ScanJob) {
  return job.status === "running";
}

function canCancelJob(job: ScanJob) {
  return job.status === "running" || job.status === "pause_requested" || job.status === "paused";
}

function canResumeJob(job: ScanJob) {
  return job.status === "paused";
}



function privateShelfMeta(book: Book, t: Translation, includeCreator = true) {
  const creator = bookDisplayCreator(book);
  return distinctMetadata([privateMeta(book, t), includeCreator ? creator : "", bookCollectionTitle(book)], [book.title, ...(includeCreator ? [] : [creator])]);
}

function gameMeta(game: GameAsset, t: Translation, locale: Locale) {
  if (game.platform === "switch") {
    return distinctMetadata([gamePlatformLabel(game), game.format.toUpperCase(), gameStateLabel(game.catalogRole, locale)], [game.title]);
  }
  return distinctMetadata([game.platform || game.format, game.region, game.romSetName, game.compatibility?.toLowerCase() === "unknown" ? "" : gameStateLabel(game.compatibility, locale), game.discGroupInfo?.title]
    .filter(value => value && value.toLowerCase() !== "unknown"), [game.title]) || t.assetTypeGame;
}

function videoMeta(video: VideoAsset, t: Translation) {
  const parts = [video.format.toUpperCase()];
  if (video.width > 0 && video.height > 0) {
    parts.push(`${video.width}x${video.height}`);
  }
  if (video.durationSeconds > 0) {
    parts.push(formatDuration(video.durationSeconds));
  }
  return parts.join(" · ") || t.assetTypeVideo;
}

function videoTranscodeLabel(status: VideoTranscodeStatus | null, t: Translation) {
  const current = status?.status || "idle";
  const label = t.videoTranscodeStatusLabels[current];
  if (!status || status.segmentCount <= 0) {
    return label;
  }
  return `${label} · ${t.videoTranscodeSegments(status.segmentCount)}`;
}

function videoPlaybackSource(video: VideoAsset) {
  if (video.playbackMode === "hls") {
    return authenticatedResourcePath(video.hlsUrl || `/api/client/videos/${video.id}/hls/index.m3u8`);
  }
  return authenticatedResourcePath(video.fileUrl || `/api/client/videos/${video.id}/file`);
}

function formatDuration(seconds: number) {
  const total = Math.max(0, Math.round(seconds));
  const hours = Math.floor(total / 3600);
  const minutes = Math.floor((total % 3600) / 60);
  const rest = total % 60;
  if (hours > 0) return `${hours}:${String(minutes).padStart(2, "0")}:${String(rest).padStart(2, "0")}`;
  return `${minutes}:${String(rest).padStart(2, "0")}`;
}

function formatBytes(bytes: number) {
  const value = Math.max(0, bytes || 0);
  if (value < 1024) return `${value} B`;
  const units = ["KB", "MB", "GB", "TB"];
  let scaled = value / 1024;
  let unit = units[0];
  for (let i = 1; i < units.length && scaled >= 1024; i += 1) {
    scaled /= 1024;
    unit = units[i];
  }
  return `${scaled >= 10 ? scaled.toFixed(1) : scaled.toFixed(2)} ${unit}`;
}

function libraryAssetTypeLabel(value: string | undefined, t: Translation) {
  switch (value) {
    case "book":
      return t.assetTypeBook;
    case "comic":
      return t.assetTypeComic;
    case "game":
      return t.assetTypeGame;
    case "video":
      return t.assetTypeVideo;
    default:
      return t.assetTypeMixed;
  }
}

function defaultExcludePatternsText() {
  return ["media", "thumbnails", "covers"].join("\n");
}

function parseExcludePatterns(value: string) {
  const seen = new Set<string>();
  const out: string[] = [];
  for (const item of value.split(/[\n,]/)) {
    const normalized = item.trim().replace(/\\/g, "/").replace(/^\/+|\/+$/g, "");
    if (!normalized || normalized === "." || seen.has(normalized)) continue;
    seen.add(normalized);
    out.push(normalized);
  }
  return out;
}

function splitCommaList(value: string) {
  const seen = new Set<string>();
  const items: string[] = [];
  for (const part of value.split(",")) {
    const normalized = part.trim();
    if (!normalized || seen.has(normalized)) continue;
    seen.add(normalized);
    items.push(normalized);
  }
  return items;
}

function recentMeta(book: Book, t: Translation) {
  const added = formatRelativeDate(book.addedAt, t);
  return distinctMetadata([added, bookDisplayCreator(book), bookCollectionTitle(book)], [book.title]);
}

function formatRelativeDate(value: string, t: Translation) {
  const parsed = dateValue(value);
  if (!parsed) return t.recentlyAdded;
  const days = Math.floor((Date.now() - parsed) / 86_400_000);
  if (days <= 0) return t.today;
  if (days === 1) return t.yesterday;
  if (days < 30) return t.daysAgo(days);
  return new Date(parsed).toLocaleDateString();
}

function isUnauthorized(error: unknown) {
  return error instanceof Error && error.message === "Unauthorized";
}

function formatElapsed(job: ScanJob, now = Date.now()) {
  const started = new Date(job.startedAt).getTime();
  const finished = validFinishedAt(job.finishedAt) ?? now;
  if (!Number.isFinite(started) || !Number.isFinite(finished) || finished < started) return "-";

  const seconds = Math.max(0, Math.floor((finished - started) / 1000));
  if (seconds < 60) return `${seconds}s`;
  const minutes = Math.floor(seconds / 60);
  if (minutes < 60) return `${minutes}m ${seconds % 60}s`;
  const hours = Math.floor(minutes / 60);
  return `${hours}h ${minutes % 60}m`;
}

function validFinishedAt(value?: string) {
  if (!value || value.startsWith("0001-")) return null;
  const parsed = new Date(value).getTime();
  return Number.isFinite(parsed) ? parsed : null;
}

function jobStatusLabel(status: string, locale: Locale): string {
  const states: Record<string, Record<Locale, string>> = {
    idle: { zh: "空闲", zht: "閒置", en: "Idle", ja: "待機", ko: "유휴" },
    queued: { zh: "排队中", zht: "排隊中", en: "Queued", ja: "待機中", ko: "대기 중" },
    running: { zh: "运行中", zht: "執行中", en: "Running", ja: "実行中", ko: "실행 중" },
    paused: { zh: "已暂停", zht: "已暫停", en: "Paused", ja: "一時停止", ko: "일시 중지" },
    stopped: { zh: "已停止", zht: "已停止", en: "Stopped", ja: "停止", ko: "중지됨" },
    completed: { zh: "已完成", zht: "已完成", en: "Completed", ja: "完了", ko: "완료" },
    failed: { zh: "失败", zht: "失敗", en: "Failed", ja: "失敗", ko: "실패" },
    interrupted: { zh: "已中断", zht: "已中斷", en: "Interrupted", ja: "中断", ko: "중단됨" },
    pause_requested: { zh: "正在暂停", zht: "正在暫停", en: "Pausing", ja: "一時停止中", ko: "일시 중지 중" },
    cancel_requested: { zh: "正在取消", zht: "正在取消", en: "Cancelling", ja: "キャンセル中", ko: "취소 중" },
    cancelled: { zh: "已取消", zht: "已取消", en: "Cancelled", ja: "キャンセル済み", ko: "취소됨" },
  };
  return states[status]?.[locale] || status;
}
