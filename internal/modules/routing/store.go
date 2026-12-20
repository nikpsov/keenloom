package routing

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"

	"github.com/nikpsov/keenloom/internal/config"
)

type Store struct {
	mu   sync.RWMutex
	path string
	cfg  Config
}

func NewStore(path string) (*Store, error) {
	s := &Store{
		path: path,
		cfg:  DefaultConfig(),
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return s, nil
		}
		return nil, fmt.Errorf("read routing config: %w", err)
	}
	if len(strings.TrimSpace(string(data))) == 0 {
		return s, nil
	}
	var cfg Config
	if err := json.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("parse routing config: %w", err)
	}
	normalizeConfig(&cfg)
	s.cfg = cfg
	return s, nil
}

func (s *Store) Get() Config {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return cloneConfig(s.cfg)
}

func (s *Store) Replace(next Config) (Config, error) {
	normalizeConfig(&next)
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.saveLocked(next); err != nil {
		return Config{}, err
	}
	s.cfg = cloneConfig(next)
	return cloneConfig(s.cfg), nil
}

func (s *Store) Update(fn func(*Config) error) (Config, Config, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	prev := cloneConfig(s.cfg)
	next := cloneConfig(s.cfg)
	if err := fn(&next); err != nil {
		return prev, Config{}, err
	}
	normalizeConfig(&next)
	if err := s.saveLocked(next); err != nil {
		return prev, Config{}, err
	}
	s.cfg = cloneConfig(next)
	return prev, cloneConfig(s.cfg), nil
}

func (s *Store) saveLocked(cfg Config) error {
	raw, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	return config.WriteFileAtomicIfChanged(s.path, raw, 0o600)
}

func normalizeConfig(cfg *Config) {
	if cfg.CorePreference != CoreFull && cfg.CorePreference != CoreLite {
		cfg.CorePreference = "auto"
	}
	if cfg.Settings.DNSMode != "custom" {
		cfg.Settings.DNSMode = "router"
	}
	if strings.TrimSpace(cfg.Settings.FakeIPRange) == "" {
		cfg.Settings.FakeIPRange = DefaultFakeIPRange
	}
	if len(cfg.Settings.Segments) == 0 {
		cfg.Settings.Segments = []string{"Bridge0"}
	} else {
		seen := make(map[string]bool, len(cfg.Settings.Segments))
		clean := make([]string, 0, len(cfg.Settings.Segments))
		for _, seg := range cfg.Settings.Segments {
			seg = strings.TrimSpace(seg)
			if seg == "" || seen[seg] {
				continue
			}
			seen[seg] = true
			clean = append(clean, seg)
		}
		if len(clean) == 0 {
			clean = []string{"Bridge0"}
		}
		cfg.Settings.Segments = clean
	}
	if cfg.Settings.ExcludeNTP == nil {
		cfg.Settings.ExcludeNTP = boolPtr(true)
	}
	if cfg.Settings.DropAAAA == nil {
		cfg.Settings.DropAAAA = boolPtr(true)
	}
	if cfg.Settings.AutoRefreshHours < 0 {
		cfg.Settings.AutoRefreshHours = 0
	}
	if cfg.Settings.MemoryLimitMiB < 0 {
		cfg.Settings.MemoryLimitMiB = 0
	}
	if cfg.Connections == nil {
		cfg.Connections = []Connection{}
	}
	if cfg.Subscriptions == nil {
		cfg.Subscriptions = []Subscription{}
	}
	for i := range cfg.Subscriptions {
		sub := &cfg.Subscriptions[i]
		if sub.Mode != "urltest" && sub.Mode != "failover" {
			sub.Mode = "manual"
		}
		if sub.Servers == nil {
			sub.Servers = []SubServer{}
		}
	}
	if cfg.Groups == nil {
		cfg.Groups = []OutboundGroup{}
	}
	for i := range cfg.Groups {
		g := &cfg.Groups[i]
		if g.Mode != "urltest" && g.Mode != "failover" && g.Mode != "chain" {
			g.Mode = "selector"
		}
		if g.Members == nil {
			g.Members = []string{}
		}
	}
	if cfg.Rules == nil {
		cfg.Rules = []Rule{}
	}
	for i := range cfg.Rules {
		r := &cfg.Rules[i]
		if r.Scope.Kind != "devices" && r.Scope.Kind != "policies" && r.Scope.Kind != "segments" {
			r.Scope.Kind = "all"
		}
		for j, mac := range r.Scope.DeviceMACs {
			r.Scope.DeviceMACs[j] = normalizeMAC(mac)
		}
		if r.Match.Kind != "all" {
			r.Match.Kind = "list"
		}
		if r.Target == "" {
			r.Target = TargetDirect
		}
	}
}

func cloneConfig(src Config) Config {
	out := src
	out.Settings.Segments = slices.Clone(src.Settings.Segments)
	if src.Settings.ExcludeNTP != nil {
		out.Settings.ExcludeNTP = boolPtr(*src.Settings.ExcludeNTP)
	}
	if src.Settings.DropAAAA != nil {
		out.Settings.DropAAAA = boolPtr(*src.Settings.DropAAAA)
	}
	out.Connections = make([]Connection, len(src.Connections))
	for i, c := range src.Connections {
		cp := c
		cp.Outbound = cloneMap(c.Outbound)
		out.Connections[i] = cp
	}
	out.Subscriptions = make([]Subscription, len(src.Subscriptions))
	for i, sub := range src.Subscriptions {
		cp := sub
		if sub.UserInfo != nil {
			ui := *sub.UserInfo
			cp.UserInfo = &ui
		}
		if sub.LastUpdated != nil {
			t := *sub.LastUpdated
			cp.LastUpdated = &t
		}
		cp.Servers = make([]SubServer, len(sub.Servers))
		for j, srv := range sub.Servers {
			scp := srv
			scp.Outbound = cloneMap(srv.Outbound)
			cp.Servers[j] = scp
		}
		out.Subscriptions[i] = cp
	}
	out.Groups = make([]OutboundGroup, len(src.Groups))
	for i, g := range src.Groups {
		cp := g
		cp.Members = slices.Clone(g.Members)
		out.Groups[i] = cp
	}
	out.Rules = make([]Rule, len(src.Rules))
	for i, r := range src.Rules {
		cp := r
		cp.Scope.DeviceMACs = slices.Clone(r.Scope.DeviceMACs)
		cp.Scope.PolicyIDs = slices.Clone(r.Scope.PolicyIDs)
		cp.Scope.Segments = slices.Clone(r.Scope.Segments)
		cp.Match.Presets = slices.Clone(r.Match.Presets)
		cp.Match.Entries = slices.Clone(r.Match.Entries)
		cp.Match.GeoTags = slices.Clone(r.Match.GeoTags)
		cp.Match.RemoteLists = slices.Clone(r.Match.RemoteLists)
		out.Rules[i] = cp
	}
	return out
}

func cloneMap(m map[string]any) map[string]any {
	if m == nil {
		return nil
	}
	raw, err := json.Marshal(m)
	if err != nil {
		return nil
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil
	}
	return out
}
