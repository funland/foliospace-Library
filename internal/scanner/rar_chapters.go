package scanner

import (
	"database/sql"
	"errors"
	"io/fs"

	"foliospace-reader/internal/archive"
	"foliospace-reader/internal/bookmeta"
	"foliospace-reader/internal/domain"
)

func archiveScanErrorCode(ext string, err error) domain.ErrorCode {
	if archive.IsRARFormat(ext) {
		return bookHealthErrorCode(err)
	}
	return domain.ErrorArchiveOpenFailed
}

func (s *Scanner) indexRARComic(library domain.Library, jobID int64, path string, info fs.FileInfo, ext string, resolver *bookmeta.Resolver) (indexedBookResult, error) {
	layout, err := archive.InspectRARComic(path)
	if err != nil {
		var issue *archive.BookFileIssue
		if errors.As(err, &issue) {
			index, lookup := s.store.FileIndexByPath(path)
			switch {
			case lookup == nil:
				if saveErr := s.store.SetBookFileHealth(index.Book.ID, issue.Code, issue.Message); saveErr != nil {
					return indexedBookResult{}, saveErr
				}
			case !errors.Is(lookup, sql.ErrNoRows):
				return indexedBookResult{}, lookup
			}
		}
		return indexedBookResult{}, err
	}
	result, err := s.indexFileMetadata(library, path, info, ext, resolver)
	if err != nil {
		return result, err
	}
	if err := s.store.ReplaceRARComicPages(result.Book.ID, layout.Pages, layout.Chapters); err != nil {
		return result, err
	}
	if err := s.store.SetBookFileHealth(result.Book.ID, "", ""); err != nil {
		return result, err
	}
	return result, s.store.RecordRARChapterWarnings(result.Book.ID, jobID, path, layout.Chapters)
}
