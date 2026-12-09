package store

import (
	"database/sql"
	"reflect"
	"strings"
	"testing"

	"foliospace-reader/internal/db"
	"foliospace-reader/internal/domain"
)

func TestReplaceRARComicPagesPreservesReadingAnchorsAndRows(t *testing.T) {
	s, conn, book := rarReplacementFixture(t)
	guest, err := s.CreateProfile("Guest", "", "")
	if err != nil {
		t.Fatal(err)
	}
	oldPages := rarTestPages("cover.jpg", "rarzip://chapter-2/page-1", "rarzip://chapter-3/page-1", "rarzip://chapter-3/page-2")
	newPages := rarTestPages("cover.jpg", "rarzip://chapter-1/page-1", "rarzip://chapter-2/page-1", "rarzip://chapter-3/page-1", "rarzip://chapter-3/page-2")
	if err := s.ReplaceRARComicPages(book.ID, oldPages, nil); err != nil {
		t.Fatal(err)
	}
	oldIDs := rarTestPageIDs(t, conn, book.ID)
	for _, saved := range []struct {
		profileID int64
		position  domain.ReadingPosition
	}{
		{defaultProfileID, domain.ReadingPosition{
			Schema: domain.WebtoonPositionSchema, PageIndex: 1, PageKey: stablePageKey(2, oldPages[2].Name),
			PageYOffsetRatio: .3, ViewportAnchorRatio: .4, DocumentProgress: .6, PageCount: len(oldPages),
			ContentSignature: "previous-layout", PayloadJSON: `{"value":3}`,
		}},
		{guest.ID, domain.ReadingPosition{
			Schema: domain.WebtoonPositionSchema, PageIndex: 3, PageKey: "index:3",
			PageYOffsetRatio: .2, ViewportAnchorRatio: .3, DocumentProgress: .8, PageCount: len(oldPages),
		}},
	} {
		if _, err := s.SaveReadingPositionForProfile(book.ID, saved.profileID, "webtoon", saved.position); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.SaveProgressDetailForProfile(book.ID, defaultProfileID, 2, "chapter-3/page-1", .7); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateBookMetadata(book.ID, "Manual creator", "Manual description", []string{"manual"}); err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateBookPrivateStateForProfile(book.ID, guest.ID, domain.BookPrivateState{Favorite: true, Rating: 4}); err != nil {
		t.Fatal(err)
	}
	chapter := domain.ComicChapter{Name: "Chapter 1", StartIndex: 1, PageCount: 1}
	profiles := []struct {
		id          int64
		index       int
		positionKey string
	}{
		{defaultProfileID, 3, stablePageKey(2, oldPages[2].Name)},
		{guest.ID, 4, "index:4"},
	}
	expectedProgress := make(map[int64]domain.ReadProgress)
	expectedPositions := make(map[int64]domain.ReadingPosition)
	for _, profile := range profiles {
		progress, err := s.ProgressForProfile(book.ID, profile.id)
		if err != nil {
			t.Fatal(err)
		}
		progress.PageIndex = profile.index
		expectedProgress[profile.id] = progress
		position, err := s.ReadingPositionForProfile(book.ID, profile.id, "webtoon")
		if err != nil {
			t.Fatal(err)
		}
		position.PageIndex = profile.index
		position.PageKey = profile.positionKey
		expectedPositions[profile.id] = position
	}
	// Run twice to prove a retry doesn't shift the positions again.
	for attempt := 0; attempt < 2; attempt++ {
		if err := s.ReplaceRARComicPages(book.ID, newPages, []domain.ComicChapter{chapter}); err != nil {
			t.Fatal(err)
		}
		for _, profile := range profiles {
			progress, err := s.ProgressForProfile(book.ID, profile.id)
			if err != nil || progress != expectedProgress[profile.id] {
				t.Errorf("profile %d progress = %+v, %v, want %+v", profile.id, progress, err, expectedProgress[profile.id])
			}
			position, err := s.ReadingPositionForProfile(book.ID, profile.id, "webtoon")
			if err != nil || position != expectedPositions[profile.id] {
				t.Errorf("profile %d position = %+v, %v, want %+v", profile.id, position, err, expectedPositions[profile.id])
			}
		}
	}
	var legacyIndex int
	if err := conn.QueryRow(`SELECT page_index FROM read_progress WHERE book_id = ?`, book.ID).Scan(&legacyIndex); err != nil || legacyIndex != 3 {
		t.Errorf("legacy index = %d, %v, want 3", legacyIndex, err)
	}
	if chapters, err := s.RARComicChapters(book.ID); err != nil || !reflect.DeepEqual(chapters, []domain.ComicChapter{chapter}) {
		t.Errorf("chapters = %v, %v, want %v", chapters, err, chapter)
	}
	currentIDs := rarTestPageIDs(t, conn, book.ID)
	for name, id := range oldIDs {
		if currentIDs[name] != id {
			t.Errorf("ID for %q = %d, want %d", name, currentIDs[name], id)
		}
	}
	actualBook, err := s.BookByIDForProfile(book.ID, guest.ID)
	if err != nil {
		t.Fatal(err)
	}
	if actualBook.PageCount != len(newPages) || actualBook.Creator != "Manual creator" || actualBook.Description != "Manual description" || !actualBook.Favorite || actualBook.Rating != 4 {
		t.Errorf("book identity or metadata changed after replacement: %+v", actualBook)
	}
}

func TestReplaceRARComicPagesRollsBackUnknownAnchor(t *testing.T) {
	s, conn, book := rarReplacementFixture(t)
	guest, err := s.CreateProfile("Guest", "", "")
	if err != nil {
		t.Fatal(err)
	}
	oldPages := rarTestPages("cover.jpg", "rarzip://chapter-2/page-1", "rarzip://chapter-3/page-1")
	oldChapters := []domain.ComicChapter{{Name: "Chapter 2", StartIndex: 1, PageCount: 1}}
	if err := s.ReplaceRARComicPages(book.ID, oldPages, oldChapters); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveProgressDetailForProfile(book.ID, defaultProfileID, 1, "", .25); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveProgressDetailForProfile(book.ID, guest.ID, 2, "", .75); err != nil {
		t.Fatal(err)
	}
	oldIDs := rarTestPageIDs(t, conn, book.ID)
	newPages := rarTestPages("cover.jpg", "rarzip://chapter-1/page-1", "rarzip://chapter-2/page-1")
	err = s.ReplaceRARComicPages(book.ID, newPages, nil)
	if err == nil || !strings.Contains(err.Error(), "cannot preserve saved RAR page 2") {
		t.Fatalf("error = %v, want refusal to lose saved page", err)
	}
	if ids := rarTestPageIDs(t, conn, book.ID); !reflect.DeepEqual(ids, oldIDs) {
		t.Errorf("page IDs after failed replacement = %v, want %v", ids, oldIDs)
	}
	if chapters, err := s.RARComicChapters(book.ID); err != nil || !reflect.DeepEqual(chapters, oldChapters) {
		t.Errorf("chapters after failed replacement = %v, %v, want %v", chapters, err, oldChapters)
	}
	progress, err := s.ProgressForProfile(book.ID, defaultProfileID)
	if err != nil || progress.PageIndex != 1 {
		t.Errorf("profile's prior anchor = %+v, %v, want index 1", progress, err)
	}
}

func rarReplacementFixture(t *testing.T) (*Store, *sql.DB, domain.Book) {
	t.Helper()
	conn, err := db.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	s := New(conn)
	lib, err := s.CreateLibrary("Comics", "/library")
	if err != nil {
		t.Fatal(err)
	}
	series, err := s.UpsertSeries(lib.ID, "Series", "Series")
	if err != nil {
		t.Fatal(err)
	}
	book, err := s.UpsertBook(series.ID, "Comic", "rar")
	if err != nil {
		t.Fatal(err)
	}
	return s, conn, book
}

func rarTestPages(names ...string) []domain.Page {
	pages := make([]domain.Page, len(names))
	for index, name := range names {
		pages[index] = domain.Page{Index: index, Name: name}
	}
	return pages
}

func rarTestPageIDs(t *testing.T, conn *sql.DB, bookID int64) map[string]int64 {
	t.Helper()
	rows, err := conn.Query(`SELECT id, entry_name FROM pages WHERE book_id = ?`, bookID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	ids := make(map[string]int64)
	for rows.Next() {
		var id int64
		var name string
		if err := rows.Scan(&id, &name); err != nil {
			t.Fatal(err)
		}
		ids[name] = id
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return ids
}
