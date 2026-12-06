package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
	"sync"
)

const (
	DefaultListenPort       = 7780
	DefaultFeedURL          = "https://nikpsov.github.io/keenloom"
	DefaultCoresManifestURL = "https://github.com/nikpsov/keenloom/releases/download/cores-latest/cores-manifest.json"
	DefaultGitHubRepo       = "nikpsov/keenloom"
)

// Settings — персистентные настройки keenloom (settings.json).
type Settings struct {
	ListenPort       int    `json:"listenPort"`
	FeedURL          string `json:"feedUrl"`
	CoresManifestURL string `json:"coresManifestUrl"`
	UpdateViaExit    string `json:"updateViaExit"`          // "" = прямой WAN, иначе ID клиента
	UpdateBranch     string `json:"updateBranch,omitempty"` // "" или "main" = стабильный feed, иначе ветка GitHub
	GitHubRepo       string `json:"githubRepo,omitempty"`   // "owner/repo" для списка веток и сборок
}

func DefaultSettings() Settings {
	return Settings{
		ListenPort:       DefaultListenPort,
		FeedURL:          DefaultFeedURL,
		CoresManifestURL: DefaultCoresManifestURL,
		UpdateViaExit:    "",
		UpdateBranch:     "",
		GitHubRepo:       DefaultGitHubRepo,
	}
}

func (s Settings) Validate() error {
	if s.ListenPort < 1024 || s.ListenPort > 65535 {
		return fmt.Errorf("порт Web UI должен быть в диапазоне 1024..65535")
	}
	if err := validateHTTPURL("feedUrl", s.FeedURL); err != nil {
		return err
	}
	if err := validateHTTPURL("coresManifestUrl", s.CoresManifestURL); err != nil {
		return err
	}
	if b := strings.TrimSpace(s.UpdateBranch); b != "" {
		if len(b) > 120 || strings.ContainsAny(b, " \t\r\n\\") || strings.Contains(b, "..") || strings.HasPrefix(b, "/") || strings.HasSuffix(b, "/") {
			return fmt.Errorf("некорректное имя ветки updateBranch")
		}
	}
	if repo := strings.TrimSpace(s.GitHubRepo); repo != "" {
		parts := strings.Split(repo, "/")
		if len(parts) != 2 || parts[0] == "" || parts[1] == "" || strings.ContainsAny(repo, " \t\r\n") {
			return fmt.Errorf("поле githubRepo должно иметь формат owner/repo")
		}
	}
	return nil
}

func validateHTTPURL(field, raw string) error {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return fmt.Errorf("поле %s не может быть пустым", field)
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("поле %s должно содержать корректный http/https URL", field)
	}
	return nil
}

type SettingsStore struct {
	mu   sync.RWMutex
	path string
	data Settings
}

func NewSettingsStore(path string) (*SettingsStore, error) {
	st := &SettingsStore{
		path: path,
		data: DefaultSettings(),
	}
	if err := st.load(); err != nil {
		return nil, err
	}
	return st, nil
}

func (s *SettingsStore) load() error {
	raw, err := os.ReadFile(s.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("read settings: %w", err)
	}
	loaded := DefaultSettings()
	if err := json.Unmarshal(raw, &loaded); err != nil {
		return fmt.Errorf("parse settings: %w", err)
	}
	if strings.TrimSpace(loaded.GitHubRepo) == "" {
		loaded.GitHubRepo = DefaultGitHubRepo
	}
	if err := loaded.Validate(); err != nil {
		return fmt.Errorf("invalid settings on disk: %w", err)
	}
	s.data = loaded
	return nil
}

func (s *SettingsStore) Get() Settings {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.data
}

func (s *SettingsStore) Update(fn func(*Settings)) (Settings, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	next := s.data
	fn(&next)
	next.FeedURL = strings.TrimRight(strings.TrimSpace(next.FeedURL), "/")
	next.CoresManifestURL = strings.TrimSpace(next.CoresManifestURL)
	next.UpdateViaExit = strings.TrimSpace(next.UpdateViaExit)
	next.UpdateBranch = strings.TrimSpace(next.UpdateBranch)
	next.GitHubRepo = strings.TrimSpace(next.GitHubRepo)
	if next.GitHubRepo == "" {
		next.GitHubRepo = DefaultGitHubRepo
	}

	if err := next.Validate(); err != nil {
		return s.data, err
	}
	encoded, err := json.MarshalIndent(next, "", "  ")
	if err != nil {
		return s.data, fmt.Errorf("marshal settings: %w", err)
	}
	encoded = append(encoded, '\n')
	if err := WriteFileAtomic(s.path, encoded, 0o600); err != nil {
		return s.data, err
	}
	s.data = next
	return next, nil
}
