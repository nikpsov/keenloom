package instances

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"sync"

	"github.com/nikpsov/keenloom/internal/config"
	"github.com/nikpsov/keenloom/internal/engines"
)

var ErrNotFound = errors.New("инстанс не найден")

type Store struct {
	mu    sync.RWMutex
	path  string
	items map[string]*engines.Instance
}

func NewStore(path string) (*Store, error) {
	s := &Store{
		path:  path,
		items: make(map[string]*engines.Instance),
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
		return err
	}
	var list []*engines.Instance
	if err := json.Unmarshal(raw, &list); err != nil {
		return fmt.Errorf("parse instances.json: %w", err)
	}
	for _, it := range list {
		s.items[it.ID] = it
	}
	return nil
}

func (s *Store) saveLocked() error {
	list := make([]*engines.Instance, 0, len(s.items))
	for _, it := range s.items {
		list = append(list, it)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].ID < list[j].ID })
	raw, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return err
	}
	return config.WriteFileAtomic(s.path, append(raw, '\n'), 0o600)
}

func (s *Store) List() []engines.Instance {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]engines.Instance, 0, len(s.items))
	for _, it := range s.items {
		out = append(out, cloneInstance(*it))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func (s *Store) Get(id string) (engines.Instance, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	it, ok := s.items[id]
	if !ok {
		return engines.Instance{}, false
	}
	return cloneInstance(*it), true
}

func (s *Store) Save(inst engines.Instance) (engines.Instance, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if strings.TrimSpace(inst.ID) == "" {
		inst.ID = nextID(inst.Engine, inst.Role, s.items)
	}
	if inst.IfaceMode == "" {
		inst.IfaceMode = "rawtun"
	}
	cp := cloneInstance(inst)
	s.items[cp.ID] = &cp
	if err := s.saveLocked(); err != nil {
		return engines.Instance{}, err
	}
	return cloneInstance(cp), nil
}

func (s *Store) Delete(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.items[id]; !ok {
		return ErrNotFound
	}
	delete(s.items, id)
	return s.saveLocked()
}

func (s *Store) ReservedIfaces() map[string]bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make(map[string]bool)
	for _, it := range s.items {
		if it.NDMSIface != "" {
			out[it.NDMSIface] = true
		}
	}
	return out
}

func NewRandomPassword(nBytes int) string {
	b := make([]byte, nBytes)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func nextID(engine, role string, existing map[string]*engines.Instance) string {
	prefix := engine + "-c"
	if role == engines.RoleServer {
		prefix = engine + "-s"
	}
	for i := 1; i < 1000; i++ {
		cand := fmt.Sprintf("%s%d", prefix, i)
		if _, ok := existing[cand]; !ok {
			return cand
		}
	}
	return prefix + NewRandomPassword(3)
}

func cloneInstance(in engines.Instance) engines.Instance {
	cp := in
	if in.Policies != nil {
		cp.Policies = append([]string(nil), in.Policies...)
	}
	if in.AccountIDs != nil {
		cp.AccountIDs = append([]string(nil), in.AccountIDs...)
	}
	if in.Config != nil {
		cp.Config = append(json.RawMessage(nil), in.Config...)
	}
	if in.Users != nil {
		cp.Users = append([]engines.ServerUser(nil), in.Users...)
	}
	return cp
}
