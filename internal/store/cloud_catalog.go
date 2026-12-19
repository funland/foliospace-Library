package store

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"errors"
)

var (
	ErrCloudCatalogNotFound           = errors.New("cloud catalog collection not found")
	ErrCloudCatalogPreconditionFailed = errors.New("cloud catalog collection changed")
)

func (s *Store) CloudCatalogCollection(ctx context.Context, id string, keyDigest [sha256.Size]byte) (payload []byte, etag string, err error) {
	_, _, authorized, err := s.cloudCatalogBinding(ctx, id, keyDigest)
	if err != nil {
		return nil, "", err
	}
	if !authorized {
		return nil, "", ErrCloudCatalogNotFound
	}
	// A collection's binding is immutable. Read the payload and ETag together
	// so a concurrent update cannot pair a new payload with an old ETag.
	err = s.db.QueryRowContext(ctx, `SELECT payload, etag FROM cloud_catalog_collections WHERE collection_id = ?`, id).Scan(&payload, &etag)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, "", ErrCloudCatalogNotFound
	}
	return payload, etag, err
}

// AuthorizeCloudCatalogCollection verifies the binding without loading the artwork.
func (s *Store) AuthorizeCloudCatalogCollection(ctx context.Context, id string, keyDigest [sha256.Size]byte) error {
	_, _, authorized, err := s.cloudCatalogBinding(ctx, id, keyDigest)
	if err != nil {
		return err
	}
	if !authorized {
		return ErrCloudCatalogNotFound
	}
	return nil
}

// CheckCloudCatalogPrecondition rejects writes before reading their payload.
// An empty ifMatch indicates a create. The write methods recheck atomically.
func (s *Store) CheckCloudCatalogPrecondition(ctx context.Context, id string, keyDigest [sha256.Size]byte, ifMatch string) error {
	etag, exists, authorized, err := s.cloudCatalogBinding(ctx, id, keyDigest)
	if err != nil {
		return err
	}
	if !exists && ifMatch == "" {
		return nil
	}
	if !authorized {
		return ErrCloudCatalogNotFound
	}
	if ifMatch != etag {
		return ErrCloudCatalogPreconditionFailed
	}
	return nil
}

func (s *Store) CreateCloudCatalogCollection(ctx context.Context, id string, keyDigest [sha256.Size]byte, payload []byte) (string, error) {
	etag, err := newCloudCatalogETag()
	if err != nil {
		return "", err
	}
	result, err := s.db.ExecContext(ctx, `INSERT INTO cloud_catalog_collections(collection_id, key_digest, etag, payload)
		VALUES (?, ?, ?, ?) ON CONFLICT(collection_id) DO NOTHING`, id, keyDigest[:], etag, payload)
	if err != nil {
		return "", err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return "", err
	}
	if affected == 0 {
		_, _, authorized, err := s.cloudCatalogBinding(ctx, id, keyDigest)
		if err != nil {
			return "", err
		}
		if !authorized {
			return "", ErrCloudCatalogNotFound
		}
		return "", ErrCloudCatalogPreconditionFailed
	}
	return etag, nil
}

func (s *Store) UpdateCloudCatalogCollection(ctx context.Context, id string, keyDigest [sha256.Size]byte, ifMatch string, payload []byte) (string, error) {
	if err := s.CheckCloudCatalogPrecondition(ctx, id, keyDigest, ifMatch); err != nil {
		return "", err
	}
	if ifMatch == "" {
		return "", ErrCloudCatalogNotFound
	}
	etag, err := newCloudCatalogETag()
	if err != nil {
		return "", err
	}
	// The binding cannot change. The ETag predicate makes the update a
	// compare-and-swap across concurrent connections and server processes.
	result, err := s.db.ExecContext(ctx, `UPDATE cloud_catalog_collections SET etag = ?, payload = ?
		WHERE collection_id = ? AND etag = ?`, etag, payload, id, ifMatch)
	if err != nil {
		return "", err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return "", err
	}
	if affected == 0 {
		return "", ErrCloudCatalogPreconditionFailed
	}
	return etag, nil
}

func (s *Store) cloudCatalogBinding(ctx context.Context, id string, keyDigest [sha256.Size]byte) (etag string, exists, authorized bool, err error) {
	var digest []byte
	err = s.db.QueryRowContext(ctx, `SELECT key_digest, etag FROM cloud_catalog_collections WHERE collection_id = ?`, id).Scan(&digest, &etag)
	exists = err == nil
	if errors.Is(err, sql.ErrNoRows) {
		digest = make([]byte, sha256.Size)
		err = nil
	}
	if err != nil {
		return "", false, false, err
	}
	matches := subtle.ConstantTimeCompare(digest, keyDigest[:]) == 1
	return etag, exists, matches && exists, nil
}

func newCloudCatalogETag() (string, error) {
	var token [16]byte
	if _, err := rand.Read(token[:]); err != nil {
		return "", err
	}
	// Each successful write invalidates the previous revision, even when a
	// caller uploads identical bytes or restores an older revision's bytes.
	return `"` + hex.EncodeToString(token[:]) + `"`, nil
}
