package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"os"
	"strings"
	"sync"

	"github.com/nikpsov/keenloom/internal/updateproxy"
)

const (
	DefaultListenPort       = 7780
	DefaultFeedURL          = "https://nikpsov.github.io/keenloom"
	DefaultCoresManifestURL = "https://github.com/nikpsov/keenloom/releases/download/cores-latest/cores-manifest.json"
	DefaultGitHubRepo       = "nikpsov/keenloom"
	DefaultUpdateDNS        = "1.1.1.1"
)

// DefaultCoresPublicKey — base64-кодированный публичный ключ Ed25519 для проверки cores-manifest.json.
// Пустое значение оставляет проверку подписи опциональной (обратная совместимость с неподписанными релизами);
// может быть задан в коде или через -ldflags "-X github.com/nikpsov/keenloom/internal/config.DefaultCoresPublicKey=...".
var DefaultCoresPublicKey = ""

// Settings — персистентные настройки keenloom (settings.json).
type Settings struct {
	ListenPort                  int    `json:"listenPort"`
	FeedURL                     string `json:"feedUrl"`
	CoresManifestURL            string `json:"coresManifestUrl"`
	UpdateBranch                string `json:"updateBranch,omitempty"`     // "" или "main" = стабильный feed, иначе ветка GitHub
	GitHubRepo                  string `json:"githubRepo,omitempty"`       // "owner/repo" для списка веток и сборок
	UpdateMode                  string `json:"updateMode,omitempty"`       // "off", "auto", "always"
	UpdateConnection            string `json:"updateConnection,omitempty"` // exit:, iface:, proxy: or provider:
	UpdateDNS                   string `json:"updateDns,omitempty"`
	UpdateFallbackOnly          bool   `json:"updateFallbackOnly,omitempty"`
	KeenDNSCloudEnabled         bool   `json:"keenDnsCloudEnabled"`
	KeenDNSCloudMode            string `json:"keenDnsCloudMode,omitempty"`   // "off", "auto", "always"
	KeenDNSCloudTarget          string `json:"keenDnsCloudTarget,omitempty"` // exit:<id> or iface:<name>
	AutoSnapshotOnUpdate        bool   `json:"autoSnapshotOnUpdate"`
	AutoSnapshotIncludeBinaries bool   `json:"autoSnapshotIncludeBinaries"`
}

// AutoSnapshotEnabled возвращает true, если авто-снапшоты перед обновлением включены (по умолчанию true).
func (s Settings) AutoSnapshotEnabled() bool {
	return s.AutoSnapshotOnUpdate
}

// AutoSnapshotBinariesEnabled возвращает true, если в авто-снапшот нужно включать программу и ядра (по умолчанию false).
func (s Settings) AutoSnapshotBinariesEnabled() bool {
	return s.AutoSnapshotIncludeBinaries
}

// EffectiveUpdateMode возвращает нормализованный режим подключения для обновлений: "off", "auto" или "always".
func (s Settings) EffectiveUpdateMode() string {
	m := strings.ToLower(strings.TrimSpace(s.UpdateMode))
	if m != "" {
		return m
	}
	if strings.TrimSpace(s.UpdateConnection) == "" {
		return "off"
	}
	if s.UpdateFallbackOnly {
		return "auto"
	}
	return "always"
}

// EffectiveKeenDNSCloudMode возвращает нормализованный режим облака KeenDNS: "off", "auto" или "always".
func (s Settings) EffectiveKeenDNSCloudMode() string {
	m := strings.ToLower(strings.TrimSpace(s.KeenDNSCloudMode))
	if m != "" {
		return m
	}
	if s.KeenDNSCloudEnabled {
		return "auto"
	}
	return "off"
}

func DefaultSettings() Settings {
	return Settings{
		ListenPort:                  DefaultListenPort,
		FeedURL:                     DefaultFeedURL,
		CoresManifestURL:            DefaultCoresManifestURL,
		UpdateBranch:                "",
		GitHubRepo:                  DefaultGitHubRepo,
		AutoSnapshotOnUpdate:        true,
		AutoSnapshotIncludeBinaries: false,
	}
}

func (s Settings) Validate() error {
	updateMode := s.EffectiveUpdateMode()
	if updateMode != "off" && updateMode != "auto" && updateMode != "always" {
		return fmt.Errorf("некорректный режим подключения для обновлений")
	}
	if updateMode != "off" && strings.TrimSpace(s.UpdateConnection) == "" {
		return fmt.Errorf("выберите подключение для обновлений")
	}
	if s.UpdateConnection != "" {
		kind, name, ok := strings.Cut(s.UpdateConnection, ":")
		if kind == "proxy" {
			if _, err := updateproxy.ParseEndpoint(name); err != nil {
				return err
			}
		} else if kind == "provider" {
			source, id, _ := strings.Cut(name, ":")
			if source == "" || id == "" || len(name) > 256 || strings.ContainsAny(name, "/\x00\r\n\t") {
				return fmt.Errorf("некорректный идентификатор прокси")
			}
		} else if !ok || (kind != "exit" && kind != "iface") || name == "" || len(name) > 128 ||
			strings.ContainsAny(name, "/\x00\r\n\t") {
			return fmt.Errorf("некорректное подключение для обновлений")
		}
	}
	if s.UpdateDNS != "" {
		addr, err := netip.ParseAddr(s.UpdateDNS)
		if err != nil || addr.IsUnspecified() || addr.IsLoopback() || addr.IsMulticast() || addr.Zone() != "" {
			return fmt.Errorf("укажите IP-адрес DNS-сервера, доступного через подключение для обновлений")
		}
	}
	mode := s.EffectiveKeenDNSCloudMode()
	if mode != "off" && mode != "auto" && mode != "always" {
		return fmt.Errorf("некорректный режим облака KeenDNS")
	}
	if mode != "off" && strings.TrimSpace(s.KeenDNSCloudTarget) == "" {
		return fmt.Errorf("выберите туннель для облака KeenDNS")
	}
	if target := strings.TrimSpace(s.KeenDNSCloudTarget); target != "" {
		kind, name, ok := strings.Cut(target, ":")
		if !ok || (kind != "exit" && kind != "iface") || name == "" || len(name) > 128 ||
			strings.ContainsAny(name, "/\x00\r\n\t") {
			return fmt.Errorf("некорректный туннель для облака KeenDNS")
		}
		if kind == "iface" && !isValidKernelIfaceName(name) {
			return fmt.Errorf("некорректное имя интерфейса для облака KeenDNS")
		}
	}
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

func isValidKernelIfaceName(name string) bool {
	if len(name) == 0 || len(name) > 15 {
		return false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '.' || c == '_' || c == '-' {
			continue
		}
		return false
	}
	return true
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

// BranchSlug преобразует имя ветки GitHub в безопасный суффикс тега (совпадает с branch-build.yml).
func BranchSlug(branch string) string {
	s := strings.ToLower(strings.TrimSpace(branch))
	if s == "" {
		return ""
	}
	var b strings.Builder
	prevDash := false
	for _, r := range s {
		ok := (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '.' || r == '_' || r == '-'
		if ok {
			if r == '-' {
				if prevDash {
					continue
				}
				prevDash = true
			} else {
				prevDash = false
			}
			b.WriteRune(r)
		} else {
			if !prevDash {
				b.WriteByte('-')
				prevDash = true
			}
		}
	}
	slug := strings.Trim(b.String(), "-.")
	if len(slug) > 40 {
		slug = strings.TrimRight(slug[:40], "-.")
	}
	return slug
}

// inferPreReleaseBranchSlug извлекает slug ветки из версии формата X.Y.Z~<slug>.<N> и старого X.Y.Z-<slug>.<N>
// (например, "0.0.19-dev.6" -> "dev"). Локальная "0.1.0-dev" без ".<N>" не считается CI-веткой.
func inferPreReleaseBranchSlug(ver string) string {
	ver = strings.TrimSpace(strings.TrimPrefix(ver, "v"))
	i := strings.IndexAny(ver, "~-")
	if i <= 0 {
		return ""
	}
	rest := ver[i+1:]
	dot := strings.LastIndexByte(rest, '.')
	if dot <= 0 || dot == len(rest)-1 {
		return ""
	}
	numPart := rest[dot+1:]
	for _, r := range numPart {
		if r < '0' || r > '9' {
			return ""
		}
	}
	slug := BranchSlug(rest[:dot])
	if slug == "" || slug == "main" {
		return ""
	}
	return slug
}

// EffectiveCoresManifestURL определяет итоговый URL манифеста ядер для текущей сборки:
//   - Если пользователь указал нестандартный CoresManifestURL, он используется напрямую.
//   - Если текущая сборка собрана из не-main ветки (buildBranch или pre-release X.Y.Z-<slug>.<N>),
//     автоматически подставляется branch-<slug>/cores-manifest.json с fallback на DefaultCoresManifestURL.
//   - Для стабильных сборок main используется DefaultCoresManifestURL.
func (s Settings) EffectiveCoresManifestURL(buildBranch, buildVersion string) (primary, fallback, branchTag string) {
	configured := strings.TrimSpace(s.CoresManifestURL)
	if configured == "" {
		configured = DefaultCoresManifestURL
	}
	if configured != DefaultCoresManifestURL {
		return configured, "", ""
	}

	slug := ""
	if b := strings.TrimSpace(buildBranch); b != "" && b != "main" {
		slug = BranchSlug(b)
	}
	if slug == "" && strings.TrimSpace(buildBranch) == "" {
		slug = inferPreReleaseBranchSlug(buildVersion)
	}
	if slug == "" || slug == "main" {
		return DefaultCoresManifestURL, "", ""
	}

	repo := strings.TrimSpace(s.GitHubRepo)
	if repo == "" {
		repo = DefaultGitHubRepo
	}
	tag := "branch-" + slug
	branchURL := fmt.Sprintf("https://github.com/%s/releases/download/%s/cores-manifest.json", repo, tag)
	return branchURL, DefaultCoresManifestURL, tag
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
	next.UpdateBranch = strings.TrimSpace(next.UpdateBranch)
	next.UpdateDNS = strings.TrimSpace(next.UpdateDNS)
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
	if err := WriteFileAtomicIfChanged(s.path, encoded, 0o600); err != nil {
		return s.data, err
	}
	s.data = next
	return next, nil
}
