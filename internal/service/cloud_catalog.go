package service

import (
	"context"
	"crypto/sha256"
)

func (s *Service) CloudCatalogCollection(ctx context.Context, id string, digest [sha256.Size]byte) ([]byte, string, error) {
	return s.store.CloudCatalogCollection(ctx, id, digest)
}

func (s *Service) AuthorizeCloudCatalogCollection(ctx context.Context, id string, digest [sha256.Size]byte) error {
	return s.store.AuthorizeCloudCatalogCollection(ctx, id, digest)
}

func (s *Service) CheckCloudCatalogPrecondition(ctx context.Context, id string, digest [sha256.Size]byte, ifMatch string) error {
	return s.store.CheckCloudCatalogPrecondition(ctx, id, digest, ifMatch)
}

func (s *Service) PutCloudCatalogCollection(ctx context.Context, id string, digest [sha256.Size]byte, ifMatch string, body []byte) (string, error) {
	if ifMatch == "" {
		return s.store.CreateCloudCatalogCollection(ctx, id, digest, body)
	}
	return s.store.UpdateCloudCatalogCollection(ctx, id, digest, ifMatch, body)
}
