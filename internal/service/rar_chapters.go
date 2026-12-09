package service

import (
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"

	"foliospace-reader/internal/archive"
	"foliospace-reader/internal/domain"
)

var ErrStaleRARPage = errors.New("RAR comic page index has changed. Reload the page list.")

func RARPageRevision(pageKey string) string {
	digest := sha256.Sum256([]byte(pageKey))
	return base64.RawURLEncoding.EncodeToString(digest[:16])
}

func (s *Service) inspectRARComicBook(book domain.Book) (archive.RARComicLayout, domain.Book, error) {
	layout, archiveErr := archive.InspectRARComic(book.FilePath)
	updated, err := s.recordBookFileValidation(book, archiveErr)
	if err == nil && archiveErr == nil {
		err = s.store.RecordRARChapterWarnings(book.ID, 0, book.FilePath, layout.Chapters)
	}
	return layout, updated, err
}

func (s *Service) analyzeRARComicBook(book domain.Book) ([]domain.Page, error) {
	layout, updated, err := s.inspectRARComicBook(book)
	if err != nil {
		return nil, err
	}
	if updated.FileErrorCode != "" {
		return nil, fmt.Errorf("%s", updated.FileErrorMessage)
	}
	if err := s.store.ReplaceRARComicPages(book.ID, layout.Pages, layout.Chapters); err != nil {
		return nil, err
	}
	return s.store.ListPages(book.ID)
}

func (s *Service) RARComicChapters(bookID int64) ([]domain.ComicChapter, error) {
	return s.store.RARComicChapters(bookID)
}

func (s *Service) openComicPage(book domain.Book, index int, revision *string) (io.ReadCloser, string, error) {
	if !archive.IsRARFormat(book.Format) {
		return archive.OpenPage(book.FilePath, index)
	}
	pages, err := s.Pages(book.ID)
	if err != nil {
		return nil, "", err
	}
	if index < 0 || index >= len(pages) {
		if revision != nil {
			return nil, "", ErrStaleRARPage
		}
		return nil, "", fmt.Errorf("page index %d out of range", index)
	}
	page := pages[index]
	if revision != nil && *revision != RARPageRevision(page.PageKey) {
		return nil, "", ErrStaleRARPage
	}
	return archive.OpenRARIndexedPage(book.FilePath, page)
}

func (s *Service) openArchiveBookCover(book domain.Book) (io.ReadCloser, string, error) {
	if archive.IsRARFormat(book.Format) {
		pages, err := s.store.ListPages(book.ID)
		if err != nil {
			return nil, "", err
		}
		if len(pages) > 0 {
			return archive.OpenRARIndexedCover(book.FilePath, pages[0])
		}
	}
	return archive.OpenCover(book.FilePath)
}

func (s *Service) archiveBookCoverInfo(book domain.Book) (archive.CoverMetadata, error) {
	if archive.IsRARFormat(book.Format) {
		pages, err := s.store.ListPages(book.ID)
		if err != nil {
			return archive.CoverMetadata{}, err
		}
		if len(pages) > 0 {
			return archive.RARIndexedCoverInfo(book.FilePath, pages[0])
		}
	}
	return archive.CoverInfo(book.FilePath)
}
