package components

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sync"

	"github.com/nikpsov/keenloom/internal/config"
)

type Store struct {
	mu      sync.RWMutex
	path    string
	records map[string]ComponentRecord
}

func NewStore(path string) (*Store, error) {
	s := &Store{
		path:    path,
		records: make(map[string]ComponentRecord),
	}
	if err := s.load(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Store) load() error {
	raw, err := os.ReadFile(s.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("read components.json: %w", err)
	}
	var parsed map[string]ComponentRecord
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return fmt.Errorf("parse components.json: %w", err)
	}
	if parsed != nil {
		s.records = parsed
	}
	return nil
}

func (s *Store) saveLocked() error {
	raw, err := json.MarshalIndent(s.records, "", "  ")
	if err != nil {
		return err
	}
	return config.WriteFileAtomic(s.path, append(raw, '\n'), 0o600)
}

func (s *Store) Get(id string) ComponentRecord {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.records[id]
}

func (s *Store) Set(id string, rec ComponentRecord) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !rec.Installed {
		delete(s.records, id)
	} else {
		s.records[id] = rec
	}
	return s.saveLocked()
}
