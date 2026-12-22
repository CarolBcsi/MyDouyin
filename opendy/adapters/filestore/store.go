// Package filestore keeps the anonymous device profile in a private JSON file.
package filestore

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sync"

	"github.com/margbug01/opendy/sdk"
	"github.com/margbug01/opendy/sdk/model"
)

// Store is an sdk.ProfileStore backed by one file. It is safe for concurrent use.
type Store struct {
	path string
	mu   sync.Mutex
}

// New returns a Store at path. The file and its directory are created on first save.
func New(path string) *Store { return &Store{path: path} }

// Load returns sdk.ErrProfileNotFound when nothing was saved yet.
func (s *Store) Load(context.Context) (*model.Profile, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	data, err := os.ReadFile(s.path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, sdk.ErrProfileNotFound
	}
	if err != nil {
		return nil, err
	}
	var p model.Profile
	if err := json.Unmarshal(data, &p); err != nil {
		return nil, err
	}
	return &p, nil
}

// Save replaces the file atomically, with mode 0600.
func (s *Store) Save(_ context.Context, p *model.Profile) error {
	data, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".opendy-*") // mode 0600
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(data)
	if err = errors.Join(err, tmp.Close()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), s.path)
}

// Reset deletes the file.
func (s *Store) Reset(context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := os.Remove(s.path); !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}
