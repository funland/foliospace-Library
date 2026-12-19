package httpapi

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"mime"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

const cloudCatalogRedeemPath = cloudCatalogRoot + "/v1/invites/redeem"
const cloudCatalogInviteTTL = 5 * time.Minute
const cloudCatalogMaxActiveInvites = 4
const cloudCatalogMaxRecentInvites = 32
const cloudCatalogRedeemBudget = 8

type catalogInvite struct {
	ID      string `json:"id"`
	Key     string `json:"key"`
	expires time.Time
}

type catalogInvites struct {
	mu       sync.Mutex
	codes    map[string]catalogInvite
	failures []time.Time
}

func (b *catalogInvites) issue(id, key string, now time.Time) (string, int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.codes == nil {
		b.codes = make(map[string]catalogInvite)
	}
	active := 0
	for code, invite := range b.codes {
		if !now.Before(invite.expires) {
			delete(b.codes, code)
		} else if invite.Key != "" && invite.ID != id {
			active++
		}
	}
	if active >= cloudCatalogMaxActiveInvites || len(b.codes) >= cloudCatalogMaxRecentInvites {
		return "", http.StatusTooManyRequests
	}
	for range 32 {
		n, err := rand.Int(rand.Reader, big.NewInt(1_000_000))
		if err != nil {
			return "", http.StatusInternalServerError
		}
		code := fmt.Sprintf("%06d", n.Int64())
		if _, taken := b.codes[code]; taken {
			continue
		}
		for oldCode, invite := range b.codes {
			if invite.ID == id && invite.Key != "" {
				b.codes[oldCode] = catalogInvite{expires: invite.expires}
			}
		}
		expires := now.Add(cloudCatalogInviteTTL)
		b.codes[code] = catalogInvite{ID: id, Key: key, expires: expires}
		time.AfterFunc(cloudCatalogInviteTTL, func() {
			b.mu.Lock()
			defer b.mu.Unlock()
			if b.codes[code].expires.Equal(expires) {
				delete(b.codes, code)
			}
		})
		return code, http.StatusOK
	}
	return "", http.StatusInternalServerError
}

func (b *catalogInvites) redeem(code string, now time.Time) (catalogInvite, int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	first := 0
	for first < len(b.failures) && !now.Before(b.failures[first].Add(cloudCatalogInviteTTL)) {
		first++
	}
	b.failures = b.failures[first:]
	if len(b.failures) >= cloudCatalogRedeemBudget {
		return catalogInvite{}, http.StatusTooManyRequests
	}
	invite, found := b.codes[code]
	if !found || invite.Key == "" || !now.Before(invite.expires) {
		b.failures = append(b.failures, now)
		if found && !now.Before(invite.expires) {
			delete(b.codes, code)
		}
		return catalogInvite{}, http.StatusNotFound
	}
	b.codes[code] = catalogInvite{expires: invite.expires}
	return invite, http.StatusOK
}

func cloudCatalogIsInviteRoute(urlPath string) bool {
	return urlPath == cloudCatalogRedeemPath ||
		(strings.HasPrefix(urlPath, cloudCatalogCollectionPath) && strings.HasSuffix(urlPath, "/invite"))
}

func (s *Server) handleCloudCatalogInvite(w http.ResponseWriter, r *http.Request) {
	// Invite issuance and redemption require an explicit instance bearer, not
	// browser cookies or URL credentials. This instance has one shared bearer.
	if !s.validToken(bearerToken(r.Header.Get("Authorization"))) {
		w.Header().Set("WWW-Authenticate", `Bearer realm="FolioSpace Library"`)
		writeCloudCatalogError(w, http.StatusUnauthorized, "catalog_auth_required", "valid bearer authorization required")
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		writeCloudCatalogError(w, http.StatusMethodNotAllowed, "catalog_method", "use POST")
		return
	}
	if r.URL.RawQuery != "" || r.URL.ForceQuery {
		writeCloudCatalogError(w, http.StatusBadRequest, "catalog_query", "query parameters are not supported")
		return
	}
	if r.URL.Path == cloudCatalogRedeemPath {
		kind, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err != nil || kind != "application/json" || r.Header.Get("Content-Encoding") != "" {
			writeCloudCatalogError(w, http.StatusUnsupportedMediaType, "catalog_media_type", "expected an uncompressed application/json body")
			return
		}
		var req struct {
			Code string `json:"code"`
		}
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 128))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&req); err != nil || dec.Decode(new(any)) != io.EOF || !validCatalogShortCode(req.Code) {
			writeCloudCatalogError(w, http.StatusBadRequest, "catalog_invite_invalid", "expected a six-digit code")
			return
		}
		invite, status := s.cloudCatalogInvites.redeem(req.Code, time.Now())
		if status == http.StatusOK {
			writeJSONStatus(w, status, invite)
		} else {
			writeCloudCatalogInviteStatus(w, status)
		}
		return
	}
	rawID := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, cloudCatalogCollectionPath), "/invite")
	id, err := uuid.Parse(rawID)
	digest, valid := cloudCatalogKeyDigest(r.Header)
	if err != nil || id == uuid.Nil || !strings.EqualFold(id.String(), rawID) || !valid {
		writeCloudCatalogInviteStatus(w, http.StatusNotFound)
		return
	}
	if r.ContentLength != 0 || len(r.TransferEncoding) != 0 {
		writeCloudCatalogError(w, http.StatusBadRequest, "catalog_invite_invalid", "an empty request body is required")
		return
	}
	if err := s.service.AuthorizeCloudCatalogCollection(r.Context(), id.String(), digest); err != nil {
		writeCloudCatalogStoreError(w, err)
		return
	}
	code, status := s.cloudCatalogInvites.issue(id.String(), r.Header.Get(cloudCatalogKeyHeader), time.Now())
	if status == http.StatusOK {
		writeJSONStatus(w, status, struct {
			Code string `json:"code"`
		}{code})
	} else {
		writeCloudCatalogInviteStatus(w, status)
	}
}

func validCatalogShortCode(code string) bool {
	if len(code) != 6 {
		return false
	}
	for i := range len(code) {
		if code[i] < '0' || code[i] > '9' {
			return false
		}
	}
	return true
}

func writeCloudCatalogInviteStatus(w http.ResponseWriter, status int) {
	switch status {
	case http.StatusTooManyRequests:
		w.Header().Set("Retry-After", "300")
		writeCloudCatalogError(w, status, "catalog_invite_limit", "too many pairing requests; try again later")
	case http.StatusNotFound:
		writeCloudCatalogError(w, status, "catalog_invite_unavailable", "pairing is unavailable")
	default:
		writeCloudCatalogError(w, status, "catalog_invite_failed", "pairing could not be started")
	}
}
