package hub

import (
	"maps"
	"os"
	"slices"
	"strconv"
	"sync"

	"github.com/nikpsov/keenloom/internal/config"
)

// Store хранит персистентный конфиг компонента «Хаб» с атомарной записью на flash.
type Store struct {
	mu   sync.RWMutex
	path string
	cfg  Config
}

func NewStore(path string) (*Store, error) {
	s := &Store{path: path}
	if _, err := config.ReadJSONFile(path, &s.cfg); err != nil {
		return nil, err
	}
	// Give legacy links deterministic IDs in memory until the next normal save.
	if s.cfg.Hub != nil {
		for _, n := range s.cfg.Hub.Nodes {
			for i := range n.Services {
				if n.Services[i].ID == "" {
					n.Services[i].ID = "legacy-" + strconv.Itoa(i)
				}
			}
		}
	}
	return s, nil
}

// Avoid cloning keys, routes and every service just to read one history.
func (s *Store) hasNode(id string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.cfg.Role == RoleHub && s.cfg.Hub != nil && findNodeIdx(s.cfg.Hub.Nodes, id) >= 0
}

func (s *Store) Get() Config {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return cloneConfig(s.cfg)
}

func (s *Store) Save(cfg Config) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := config.WriteJSONAtomicIfChanged(s.path, cfg, 0o600); err != nil {
		return err
	}
	s.cfg = cloneConfig(cfg)
	return nil
}

// Update атомарно выполняет read-modify-write над Config под эксклюзивной блокировкой Store.
// Запись на flash выполняется только если fn вернула dirty == true и err == nil.
func (s *Store) Update(fn func(cfg *Config) (dirty bool, err error)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	draft := cloneConfig(s.cfg)
	dirty, err := fn(&draft)
	if err != nil {
		return err
	}
	if !dirty {
		return nil
	}
	if err := config.WriteJSONAtomicIfChanged(s.path, draft, 0o600); err != nil {
		return err
	}
	s.cfg = draft
	return nil
}

func (s *Store) Reset() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cfg = Config{}
	_ = os.Remove(s.path)
	return nil
}

func cloneConfig(in Config) Config {
	out := Config{Role: in.Role, Hub: cloneValue(in.Hub), Spoke: cloneValue(in.Spoke)}
	if h := out.Hub; h != nil {
		h.LocalSubnets = slices.Clone(h.LocalSubnets)
		h.WG = cloneValue(h.WG)
		if w := h.WG; w != nil {
			w.ASCEnabled = cloneValue(w.ASCEnabled)
			w.ASC = cloneValue(w.ASC)
			w.Pending = clonePending(w.Pending)
		}
		h.AppliedRoutes = maps.Clone(h.AppliedRoutes)
		for k, v := range h.AppliedRoutes {
			h.AppliedRoutes[k] = slices.Clone(v)
		}
		h.Nodes = slices.Clone(h.Nodes)
		for i := range h.Nodes {
			n := &h.Nodes[i]
			n.Services = slices.Clone(n.Services)
			n.ApprovedSubnets = slices.Clone(n.ApprovedSubnets)
			n.PendingSubnets = slices.Clone(n.PendingSubnets)
			n.SubnetNames = maps.Clone(n.SubnetNames)
			n.Meta = cloneValue(n.Meta)
		}
	}
	if s := out.Spoke; s != nil {
		s.Enabled = cloneValue(s.Enabled)
		s.ASC = cloneValue(s.ASC)
		s.PrevASC = cloneValue(s.PrevASC)
		s.PendingTransport = clonePending(s.PendingTransport)
		s.LocalSubnets = slices.Clone(s.LocalSubnets)
		s.HubSubnets = slices.Clone(s.HubSubnets)
		s.HubSubnetNames = maps.Clone(s.HubSubnetNames)
		s.RemoteNodeSubnets = slices.Clone(s.RemoteNodeSubnets)
		s.AppliedRoutes = slices.Clone(s.AppliedRoutes)
		s.RemotePeers = slices.Clone(s.RemotePeers)
		for i := range s.RemotePeers {
			p := &s.RemotePeers[i]
			p.Subnets = slices.Clone(p.Subnets)
			p.SubnetNames = maps.Clone(p.SubnetNames)
		}
	}
	return out
}

func cloneValue[T any](p *T) *T {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func clonePending(p *PendingTransport) *PendingTransport {
	out := cloneValue(p)
	if out != nil {
		out.ASC = cloneValue(out.ASC)
	}
	return out
}
