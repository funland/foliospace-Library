package store

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"

	"foliospace-reader/internal/db"
)

const cloudCatalogTestID = "12345678-1234-4234-a234-123456789abc"

func TestCloudCatalogCollectionMigrationAndPersistence(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	// Simulate an existing installation with settings but no collection table.
	legacy, err := sql.Open("sqlite", filepath.Join(dir, "foliospace-reader.db"))
	if err != nil {
		t.Fatal(err)
	}
	_, err = legacy.Exec(`CREATE TABLE app_settings (
		key TEXT PRIMARY KEY, value TEXT NOT NULL, updated_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP
	)`)
	if err == nil {
		_, err = legacy.Exec(`INSERT INTO app_settings(key, value) VALUES ('existing-setting', 'preserved')`)
	}
	closeErr := legacy.Close()
	if err != nil {
		t.Fatal(err)
	}
	if closeErr != nil {
		t.Fatal(closeErr)
	}

	conn, err := db.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	s := New(conn)
	if value, err := s.Setting("existing-setting"); value != "preserved" || err != nil {
		t.Fatalf("existing setting = %q, %v", value, err)
	}

	rawKey := []byte("synthetic-binding-secret-for-test")
	digest := sha256.Sum256(rawKey)
	body := []byte(`{"version":1,"recursive":false,"entries":[],"artwork":{}}`)
	etag, err := s.CreateCloudCatalogCollection(ctx, cloudCatalogTestID, digest, body)
	if err != nil {
		t.Fatal(err)
	}

	reopened, err := db.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	var storedDigest []byte
	if err := reopened.QueryRow(`SELECT key_digest FROM cloud_catalog_collections WHERE collection_id = ?`, cloudCatalogTestID).Scan(&storedDigest); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(storedDigest, digest[:]) || bytes.Equal(storedDigest, rawKey) {
		t.Fatal("collection did not persist the binding digest")
	}
	got, gotETag, err := New(reopened).CloudCatalogCollection(ctx, cloudCatalogTestID, digest)
	if !bytes.Equal(got, body) || gotETag != etag || err != nil {
		t.Fatalf("reopened collection = %q, %q, %v", got, gotETag, err)
	}
}

func TestCloudCatalogCollectionKeyAndPreconditions(t *testing.T) {
	ctx := context.Background()
	conn, err := db.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	s := New(conn)
	digest := sha256.Sum256([]byte("synthetic-owner"))
	wrong := sha256.Sum256([]byte("synthetic-other"))
	body := []byte(`{"version":1,"recursive":false,"entries":[],"artwork":{}}`)
	if err := s.CheckCloudCatalogPrecondition(ctx, cloudCatalogTestID, digest, ""); err != nil {
		t.Fatalf("vacant create preflight = %v", err)
	}
	if _, _, err := s.CloudCatalogCollection(ctx, cloudCatalogTestID, digest); !errors.Is(err, ErrCloudCatalogNotFound) {
		t.Fatalf("missing collection = %v", err)
	}
	if err := s.CheckCloudCatalogPrecondition(ctx, cloudCatalogTestID, digest, `"missing"`); !errors.Is(err, ErrCloudCatalogNotFound) {
		t.Fatalf("missing update preflight = %v", err)
	}
	etag, err := s.CreateCloudCatalogCollection(ctx, cloudCatalogTestID, digest, body)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.CloudCatalogCollection(ctx, cloudCatalogTestID, wrong); !errors.Is(err, ErrCloudCatalogNotFound) {
		t.Fatalf("wrong-key read = %v", err)
	}
	if _, err := s.CreateCloudCatalogCollection(ctx, cloudCatalogTestID, wrong, body); !errors.Is(err, ErrCloudCatalogNotFound) {
		t.Fatalf("wrong-key create = %v", err)
	}
	if _, err := s.UpdateCloudCatalogCollection(ctx, cloudCatalogTestID, wrong, etag, body); !errors.Is(err, ErrCloudCatalogNotFound) {
		t.Fatalf("wrong-key update = %v", err)
	}
	if _, err := s.CreateCloudCatalogCollection(ctx, cloudCatalogTestID, digest, body); !errors.Is(err, ErrCloudCatalogPreconditionFailed) {
		t.Fatalf("owner duplicate create = %v", err)
	}
	freshETag, err := s.UpdateCloudCatalogCollection(ctx, cloudCatalogTestID, digest, etag, body)
	if err != nil || freshETag == etag {
		t.Fatalf("same-payload update = %q, %v, original %q", freshETag, err, etag)
	}
	if _, err := s.UpdateCloudCatalogCollection(ctx, cloudCatalogTestID, digest, etag, []byte("{}")); !errors.Is(err, ErrCloudCatalogPreconditionFailed) {
		t.Fatalf("stale update = %v", err)
	}
	got, gotETag, err := s.CloudCatalogCollection(ctx, cloudCatalogTestID, digest)
	if !bytes.Equal(got, body) || gotETag != freshETag || err != nil {
		t.Fatalf("collection after rejected writes = %q, %q, %v", got, gotETag, err)
	}
}

func TestCloudCatalogCollectionConcurrentCompareAndSwap(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	stores := make([]*Store, 2)
	for i := range stores {
		// Two DB pools simulate independent servers sharing the SQLite file.
		conn, err := db.Open(dir)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		stores[i] = New(conn)
	}
	digest := sha256.Sum256([]byte("synthetic-owner"))
	start := make(chan struct{})
	results := make(chan error, len(stores))
	for _, s := range stores {
		go func() {
			<-start
			_, err := s.CreateCloudCatalogCollection(ctx, cloudCatalogTestID, digest, []byte(`{"version":1,"recursive":false,"entries":[],"artwork":{}}`))
			results <- err
		}()
	}
	close(start)
	assertCloudCatalogSingleWinner(t, results)

	_, originalETag, err := stores[0].CloudCatalogCollection(ctx, cloudCatalogTestID, digest)
	if err != nil {
		t.Fatal(err)
	}
	start = make(chan struct{})
	for _, s := range stores {
		go func() {
			<-start
			_, err := s.UpdateCloudCatalogCollection(ctx, cloudCatalogTestID, digest, originalETag, []byte(`{"version":1,"recursive":true,"entries":[],"artwork":{}}`))
			results <- err
		}()
	}
	close(start)
	assertCloudCatalogSingleWinner(t, results)
}

func assertCloudCatalogSingleWinner(t *testing.T, results <-chan error) {
	t.Helper()
	var successes, conflicts int
	for range 2 {
		switch err := <-results; {
		case err == nil:
			successes++
		case errors.Is(err, ErrCloudCatalogPreconditionFailed):
			conflicts++
		default:
			t.Errorf("unexpected concurrent write error: %v", err)
		}
	}
	if successes != 1 || conflicts != 1 {
		t.Fatalf("concurrent writes: %d successes, %d conflicts, want one each", successes, conflicts)
	}
}
