package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"foliospace-reader/internal/domain"
)

func rarChapterKey(bookID int64) string {
	return fmt.Sprintf("book-rar-chapters:%d", bookID)
}

type rarIndexedPage struct {
	id    int64
	index int
	name  string
}

func replaceRARPagesTx(tx *sql.Tx, bookID int64, pages []domain.Page) error {
	newByName := make(map[string][]int)
	for index, page := range pages {
		if page.Index != index {
			return fmt.Errorf("invalid RAR page order at index %d", index)
		}
		newByName[page.Name] = append(newByName[page.Name], index)
	}
	oldPages, err := readRARIndexedPages(tx, bookID)
	if err != nil {
		return err
	}
	oldNameCounts := make(map[string]int)
	for _, page := range oldPages {
		oldNameCounts[page.name]++
	}
	newIndexes := make(map[int]int, len(oldPages))
	retained := make([]bool, len(pages))
	changedCoordinates := false
	for _, page := range oldPages {
		candidates := newByName[page.name]
		// Repeated raw names keep their occurrence order. A change to their
		// multiplicity cannot identify which occurrence survived.
		if len(candidates) != oldNameCounts[page.name] {
			changedCoordinates = true
			continue
		}
		newIndex := candidates[0]
		newIndexes[page.index] = newIndex
		retained[newIndex] = true
		newByName[page.name] = candidates[1:]
		oldNameCounts[page.name]--
		changedCoordinates = changedCoordinates || newIndex != page.index
	}
	if changedCoordinates {
		if err := remapRARReadingAnchors(tx, bookID, oldPages, newIndexes); err != nil {
			return err
		}
	}
	for _, page := range oldPages {
		newIndex, found := newIndexes[page.index]
		switch {
		case !found:
			if _, err := tx.Exec(`DELETE FROM pages WHERE id = ?`, page.id); err != nil {
				return err
			}
		case newIndex != page.index:
			// Move through temporary negative indexes to avoid collisions
			// with other pages while preserving each retained row's ID.
			if _, err := tx.Exec(`UPDATE pages SET page_index = ? WHERE id = ?`, -1-newIndex, page.id); err != nil {
				return err
			}
		}
	}
	if changedCoordinates {
		if _, err := tx.Exec(`UPDATE pages SET page_index = -1 - page_index WHERE book_id = ? AND page_index < 0`, bookID); err != nil {
			return err
		}
	}
	for _, page := range pages {
		if !retained[page.Index] {
			if _, err := tx.Exec(`INSERT INTO pages(book_id, page_index, entry_name) VALUES(?, ?, ?)`, bookID, page.Index, page.Name); err != nil {
				return err
			}
		}
	}
	return nil
}

func readRARIndexedPages(tx *sql.Tx, bookID int64) ([]rarIndexedPage, error) {
	rows, err := tx.Query(`SELECT id, page_index, entry_name FROM pages WHERE book_id = ? ORDER BY page_index`, bookID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []rarIndexedPage
	for rows.Next() {
		var page rarIndexedPage
		if err := rows.Scan(&page.id, &page.index, &page.name); err != nil {
			return nil, err
		}
		if page.index < 0 {
			return nil, fmt.Errorf("invalid existing RAR page index %d", page.index)
		}
		out = append(out, page)
	}
	return out, rows.Err()
}

type rarReadingAnchor struct {
	profileID int64
	mode      string
	index     int
	key       string
}

func remapRARReadingAnchors(tx *sql.Tx, bookID int64, oldPages []rarIndexedPage, newIndexes map[int]int) error {
	anchors, err := readRARReadingAnchors(tx, bookID)
	if err != nil {
		return err
	}
	oldKeys := make(map[string][]int)
	for _, page := range oldPages {
		key := stablePageKey(page.index, page.name)
		oldKeys[key] = append(oldKeys[key], page.index)
	}
	for _, anchor := range anchors {
		oldIndex := anchor.index
		candidates := oldKeys[anchor.key]
		switch len(candidates) {
		case 0:
			// Old clients might have saved the numeric coordinate or a
			// page-key fallback generated from the display name.
		case 1:
			oldIndex = candidates[0]
		default:
			if !slices.Contains(candidates, oldIndex) {
				return fmt.Errorf("ambiguous saved RAR page for book %d, profile %d", bookID, anchor.profileID)
			}
		}
		newIndex, found := newIndexes[oldIndex]
		if !found {
			return fmt.Errorf("cannot preserve saved RAR page %d for book %d, profile %d", oldIndex, bookID, anchor.profileID)
		}
		if newIndex == anchor.index {
			continue
		}
		if err := updateRARReadingAnchor(tx, bookID, anchor, newIndex); err != nil {
			return err
		}
	}
	return nil
}

func readRARReadingAnchors(tx *sql.Tx, bookID int64) ([]rarReadingAnchor, error) {
	rows, err := tx.Query(`SELECT 0, '', page_index, '' FROM read_progress WHERE book_id = ?
		UNION ALL SELECT profile_id, '', page_index, '' FROM profile_read_progress WHERE book_id = ?
		UNION ALL SELECT profile_id, reader_mode, page_index, page_key FROM profile_read_positions WHERE book_id = ?`, bookID, bookID, bookID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []rarReadingAnchor
	for rows.Next() {
		var anchor rarReadingAnchor
		if err := rows.Scan(&anchor.profileID, &anchor.mode, &anchor.index, &anchor.key); err != nil {
			return nil, err
		}
		out = append(out, anchor)
	}
	return out, rows.Err()
}

func updateRARReadingAnchor(tx *sql.Tx, bookID int64, anchor rarReadingAnchor, newIndex int) error {
	var err error
	switch {
	case anchor.profileID == 0:
		_, err = tx.Exec(`UPDATE read_progress SET page_index = ? WHERE book_id = ?`, newIndex, bookID)
	case anchor.mode == "":
		_, err = tx.Exec(`UPDATE profile_read_progress SET page_index = ? WHERE book_id = ? AND profile_id = ?`, newIndex, bookID, anchor.profileID)
	default:
		key := anchor.key
		if key == stablePageKey(anchor.index, "") {
			key = stablePageKey(newIndex, "")
		}
		_, err = tx.Exec(`UPDATE profile_read_positions SET page_index = ?, page_key = ?
			WHERE book_id = ? AND profile_id = ? AND reader_mode = ?`, newIndex, key, bookID, anchor.profileID, anchor.mode)
	}
	return err
}

func (s *Store) RARComicChapters(bookID int64) ([]domain.ComicChapter, error) {
	setting, err := s.Setting(rarChapterKey(bookID))
	if errors.Is(err, sql.ErrNoRows) {
		return []domain.ComicChapter{}, nil
	}
	if err != nil {
		return nil, err
	}
	var chapters []domain.ComicChapter
	if err := json.Unmarshal([]byte(setting), &chapters); err != nil {
		return nil, err
	}
	return chapters, nil
}

func (s *Store) RecordRARChapterWarnings(bookID, jobID int64, path string, chapters []domain.ComicChapter) error {
	var warnings []string
	for _, chapter := range chapters {
		if chapter.Warning != "" {
			warnings = append(warnings, fmt.Sprintf("%q: %s", chapter.Name, chapter.Warning))
		}
	}
	if len(warnings) == 0 {
		return nil
	}
	index, err := s.FileIndexByPath(path)
	if err != nil {
		return err
	}
	return s.RecordFileError(domain.FileErrorInput{
		LibraryID: index.File.LibraryID, BookID: bookID, FileID: index.File.ID, JobID: jobID,
		Path: path, Code: "rar_chapter_warning", Message: strings.Join(warnings, "\n"),
	})
}
