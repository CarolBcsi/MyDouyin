// Package memstore keeps the anonymous device profile in memory only.
package memstore

import (
	"context"
	"sync"

	"github.com/margbug01/opendy/sdk"
	"github.com/margbug01/opendy/sdk/model"
)

// Store is an in-memory sdk.ProfileStore. The zero value is empty and ready to use.
type Store struct {
	mu      sync.Mutex
	profile *model.Profile
}

// New returns an empty Store.
func New() *Store { return &Store{} }

func (s *Store) Load(context.Context) (*model.Profile, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.profile == nil {
		return nil, sdk.ErrProfileNotFound
	}
	return s.profile.Clone(), nil
}

func (s *Store) Save(_ context.Context, p *model.Profile) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.profile = p.Clone()
	return nil
}

func (s *Store) Reset(context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.profile = nil
	return nil
}
