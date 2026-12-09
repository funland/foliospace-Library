package httpapi

import (
	"fmt"

	"foliospace-reader/internal/archive"
	"foliospace-reader/internal/domain"
	"foliospace-reader/internal/service"
)

const (
	rarPageRevisionParam = "pageRevision"
	rarPageCacheControl  = "private, no-cache"
)

func clientPageRefs(bookID int64, pages []domain.Page, isRAR bool) []clientPageRef {
	refs := make([]clientPageRef, 0, len(pages))
	for _, page := range pages {
		pagePath := fmt.Sprintf("/api/books/%d/pages/%d", bookID, page.Index)
		ref := clientPageRef{
			Index:      page.Index,
			Name:       page.Name,
			PageKey:    page.PageKey,
			URL:        pagePath,
			DisplayURL: pagePath + "?maxWidth=1200&preview=2",
		}
		if isRAR {
			revision := rarPageRevisionParam + "=" + service.RARPageRevision(page.PageKey)
			ref.Name = archive.RARPageDisplayName(page.Name)
			ref.URL += "?" + revision
			ref.DisplayURL += "&" + revision
		}
		refs = append(refs, ref)
	}
	return refs
}
