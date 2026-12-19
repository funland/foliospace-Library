package httpapi

import (
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"io"
	"mime"
	"net/http"
	"os"
	"path"
	"strings"
	"time"

	"foliospace-reader/internal/cloudcatalog"
	"foliospace-reader/internal/store"

	"github.com/google/uuid"
)

const cloudCatalogRoot = "/api/client/cloud-catalog"
const cloudCatalogCollectionPath = cloudCatalogRoot + "/v1/collections/"
const cloudCatalogKeyHeader = "X-FolioSpace-Catalog-Key"
const cloudCatalogIOTimeout = 2 * time.Minute

func isCloudCatalogRequest(urlPath string) bool {
	if !strings.Contains(urlPath, "/cloud-catalog") {
		return false
	}
	cleaned := path.Clean(urlPath)
	return urlPath == cloudCatalogRoot || strings.HasPrefix(urlPath, cloudCatalogRoot+"/") ||
		cleaned == cloudCatalogRoot || strings.HasPrefix(cleaned, cloudCatalogRoot+"/")
}

func (s *Server) cloudCatalogEnabled() bool {
	return s.options.EnableCloudCatalogSync && s.authEnabled()
}

func (s *Server) handleCloudCatalogCollection(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !s.cloudCatalogEnabled() {
		writeCloudCatalogError(w, http.StatusNotFound, "catalog_unavailable", "cloud catalog sync is unavailable")
		return
	}
	if cloudCatalogIsInviteRoute(r.URL.Path) {
		s.handleCloudCatalogInvite(w, r)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodPut {
		w.Header().Set("Allow", "GET, PUT")
		writeCloudCatalogError(w, http.StatusMethodNotAllowed, "catalog_method", "use GET or PUT")
		return
	}

	rawID, canonicalRoute := strings.CutPrefix(r.URL.Path, cloudCatalogCollectionPath)
	collectionID, parseErr := uuid.Parse(rawID)
	key, validKey := cloudCatalogKeyDigest(r.Header)
	if !canonicalRoute || parseErr != nil || collectionID == uuid.Nil || !strings.EqualFold(collectionID.String(), rawID) || !validKey {
		writeCloudCatalogStoreError(w, store.ErrCloudCatalogNotFound)
		return
	}
	if r.URL.RawQuery != "" {
		writeCloudCatalogError(w, http.StatusBadRequest, "catalog_query", "query parameters are not supported")
		return
	}

	if r.Method == http.MethodPut {
		s.putCloudCatalogCollection(w, r, collectionID.String(), key)
		return
	}

	if !s.acquireCloudCatalogIO(r) {
		return
	}
	defer func() { <-s.cloudCatalogIO }()
	payload, etag, err := s.service.CloudCatalogCollection(r.Context(), collectionID.String(), key)
	if err != nil {
		writeCloudCatalogStoreError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("ETag", etag)
	controller := http.NewResponseController(w)
	_ = controller.SetWriteDeadline(time.Now().Add(cloudCatalogIOTimeout))
	defer func() { _ = controller.SetWriteDeadline(time.Time{}) }()
	_, _ = w.Write(payload)
}

func (s *Server) putCloudCatalogCollection(w http.ResponseWriter, r *http.Request, id string, key [sha256.Size]byte) {
	ifMatch, status := cloudCatalogWriteCondition(r.Header)
	switch status {
	case http.StatusPreconditionRequired:
		writeCloudCatalogError(w, status, "catalog_precondition_required", "use If-None-Match: * for creation or one strong If-Match ETag for an update")
		return
	case http.StatusBadRequest:
		writeCloudCatalogError(w, status, "catalog_precondition_invalid", "expected one valid write precondition")
		return
	}
	if err := s.service.CheckCloudCatalogPrecondition(r.Context(), id, key, ifMatch); err != nil {
		writeCloudCatalogStoreError(w, err)
		return
	}
	if r.ContentLength > cloudcatalog.MaxPackageBytes {
		writeCloudCatalogPackageError(w, cloudcatalog.ErrPackageTooLarge)
		return
	}
	contentType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	encoding := r.Header.Get("Content-Encoding")
	if err != nil || contentType != "application/json" || (encoding != "" && !strings.EqualFold(encoding, "identity")) {
		writeCloudCatalogError(w, http.StatusUnsupportedMediaType, "catalog_media_type", "expected an uncompressed application/json body")
		return
	}
	if !s.acquireCloudCatalogIO(r) {
		return
	}
	defer func() { <-s.cloudCatalogIO }()

	controller := http.NewResponseController(w)
	_ = controller.SetReadDeadline(time.Now().Add(cloudCatalogIOTimeout))
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, cloudcatalog.MaxPackageBytes))
	_ = controller.SetReadDeadline(time.Time{})
	if err != nil {
		var tooLarge *http.MaxBytesError
		switch {
		case errors.As(err, &tooLarge):
			writeCloudCatalogPackageError(w, cloudcatalog.ErrPackageTooLarge)
		case errors.Is(err, os.ErrDeadlineExceeded):
			writeCloudCatalogError(w, http.StatusRequestTimeout, "catalog_timeout", "catalog upload timed out")
		default:
			writeCloudCatalogError(w, http.StatusBadRequest, "catalog_read_failed", "could not read catalog package")
		}
		return
	}
	if err := cloudcatalog.Validate(body); err != nil {
		writeCloudCatalogPackageError(w, err)
		return
	}
	etag, err := s.service.PutCloudCatalogCollection(r.Context(), id, key, ifMatch, body)
	if err != nil {
		writeCloudCatalogStoreError(w, err)
		return
	}
	w.Header().Set("ETag", etag)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) acquireCloudCatalogIO(r *http.Request) bool {
	// A catalog can be large. Share one bounded buffer slot per process
	// across uploads and downloads, while waiting requests remain cancellable.
	select {
	case s.cloudCatalogIO <- struct{}{}:
		return true
	case <-r.Context().Done():
		return false
	}
}

func cloudCatalogKeyDigest(header http.Header) ([sha256.Size]byte, bool) {
	values := header.Values(cloudCatalogKeyHeader)
	encoding := base64.RawURLEncoding.Strict()
	if len(values) != 1 || len(values[0]) != encoding.EncodedLen(sha256.Size) {
		return [sha256.Size]byte{}, false
	}
	var key [sha256.Size]byte
	n, err := encoding.Decode(key[:], []byte(values[0]))
	if err != nil || n != len(key) {
		return [sha256.Size]byte{}, false
	}
	return sha256.Sum256(key[:]), true
}

func cloudCatalogWriteCondition(header http.Header) (ifMatch string, status int) {
	match, create := header.Values("If-Match"), header.Values("If-None-Match")
	switch {
	case len(match) == 0 && len(create) == 0:
		return "", http.StatusPreconditionRequired
	case len(match) == 0 && len(create) == 1 && strings.TrimSpace(create[0]) == "*":
		return "", 0
	case len(match) == 1 && len(create) == 0:
		etag := strings.TrimSpace(match[0])
		if isStrongCloudCatalogETag(etag) {
			return etag, 0
		}
	}
	return "", http.StatusBadRequest
}

func isStrongCloudCatalogETag(etag string) bool {
	if len(etag) < 2 || etag[0] != '"' || etag[len(etag)-1] != '"' {
		return false
	}
	for i := 1; i < len(etag)-1; i++ {
		if b := etag[i]; b <= ' ' || b == '"' || b == 0x7f {
			return false
		}
	}
	return true
}

func writeCloudCatalogStoreError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, store.ErrCloudCatalogNotFound):
		writeCloudCatalogError(w, http.StatusNotFound, "catalog_not_found", "collection not found")
	case errors.Is(err, store.ErrCloudCatalogPreconditionFailed):
		writeCloudCatalogError(w, http.StatusPreconditionFailed, "catalog_conflict", "collection revision changed")
	default:
		writeCloudCatalogError(w, http.StatusInternalServerError, "catalog_storage_failed", "catalog storage is unavailable")
	}
}

func writeCloudCatalogPackageError(w http.ResponseWriter, err error) {
	// Return only fixed messages. Parse and storage errors can contain private data.
	for _, limit := range [...]error{cloudcatalog.ErrPackageTooLarge, cloudcatalog.ErrArtworkLimit, cloudcatalog.ErrEntryLimit} {
		if errors.Is(err, limit) {
			writeCloudCatalogError(w, http.StatusRequestEntityTooLarge, "catalog_limit", limit.Error())
			return
		}
	}
	switch {
	case errors.Is(err, cloudcatalog.ErrInvalidPath):
		writeCloudCatalogError(w, http.StatusBadRequest, "catalog_invalid_path", cloudcatalog.ErrInvalidPath.Error())
	case errors.Is(err, cloudcatalog.ErrInvalidArtwork):
		writeCloudCatalogError(w, http.StatusBadRequest, "catalog_invalid_artwork", cloudcatalog.ErrInvalidArtwork.Error())
	default:
		writeCloudCatalogError(w, http.StatusBadRequest, "catalog_invalid_package", cloudcatalog.ErrInvalidPackage.Error())
	}
}

func writeCloudCatalogError(w http.ResponseWriter, status int, code, message string) {
	writeJSONStatus(w, status, map[string]string{"code": code, "error": message})
}
