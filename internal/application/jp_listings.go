package application

import (
	"context"
	"time"
)

// jpListingMaxAge: the exchange publishes the listing file monthly; a daily
// check picks up new listings and name changes soon after publication.
const jpListingMaxAge = 24 * time.Hour

// RefreshJPListings applies the exchange listing file (Japanese names, market
// segment and sector) when the stored copy is missing or older than a day.
func (s *Service) RefreshJPListings(ctx context.Context) (int, error) {
	if s.JPListings == nil {
		return 0, nil
	}
	if last, err := s.Store.JPListingsUpdatedAt(ctx); err == nil && !last.IsZero() && s.now().Sub(last) < jpListingMaxAge {
		return 0, nil
	}
	rows, err := s.JPListings(ctx)
	if err != nil {
		return 0, err
	}
	return s.Store.ApplyJPListings(ctx, rows)
}
