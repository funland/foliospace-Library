package store

import (
	"fmt"
	"strings"
)

// Distinguish regenerated strip artwork from old generic covers without
// rewriting book metadata, progress, or all clients' artwork caches.
// The thumbnail_jobs unique index starts with (book_id, size, cache_key).
const StripThumbnailPrefix = "strip1-"
const artworkSuffixSQL = `COALESCE((SELECT '&art=' || tj.cache_key
    FROM thumbnail_jobs tj WHERE tj.book_id=b.id AND tj.size='small'
    AND tj.cache_key GLOB '` + StripThumbnailPrefix + `*' AND tj.status='ready'
    AND tj.cache_path <> '' ORDER BY tj.id DESC LIMIT 1), '')`

// Resolve a page's cover versions in one bounded query, without touching media.
func (s *Store) BookArtworkRevisions(ids []int64) map[int64]string {
	result := map[int64]string{}
	for start := 0; start < len(ids); start += 200 {
		end := start + 200
		if end > len(ids) {
			end = len(ids)
		}
		args := make([]any, 0, end-start)
		for _, id := range ids[start:end] {
			args = append(args, id)
		}
		rows, err := s.db.Query(`SELECT b.id,b.updated_at,`+artworkSuffixSQL+` FROM books b WHERE b.id IN (`+strings.TrimRight(strings.Repeat("?,", len(args)), ",")+`)`, args...)
		if err != nil {
			return result
		}
		for rows.Next() {
			var id int64
			var updated, suffix string
			if rows.Scan(&id, &updated, &suffix) == nil {
				result[id] = fmt.Sprintf("&r=%d", parseTime(updated).UnixNano()) + suffix
			}
		}
		rows.Close()
	}
	return result
}

func (s *Store) BookLibraryRoot(bookID int64) (string, error) {
	var root string
	err := s.db.QueryRow(`SELECT l.root_path FROM books b JOIN series s ON s.id=b.series_id JOIN libraries l ON l.id=s.library_id WHERE b.id=?`, bookID).Scan(&root)
	return root, err
}
