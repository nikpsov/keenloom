package cores

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nikpsov/keenloom/internal/config"
	"github.com/nikpsov/keenloom/internal/diskspace"
	"github.com/nikpsov/keenloom/internal/version"
)

const DefaultCoresDir = "/opt/lib/keenloom/cores"

// ErrManifestNotFound возвращается при HTTP 404 на URL манифеста (например, для ветки без своих ядер).
var ErrManifestNotFound = errors.New("cores manifest not found")

type InstalledMeta struct {
	Engine      string    `json:"engine"`
	Version     string    `json:"version"`
	UpstreamSHA string    `json:"upstreamSha,omitempty"`
	SHA256      string    `json:"sha256,omitempty"`
	InstalledAt time.Time `json:"installedAt"`
	Binaries    []string  `json:"binaries"`
}

type CoreStatus struct {
	WANBinding             WANBinding   `json:"wanBinding"`
	Engine                 string       `json:"engine"`
	Arch                   string       `json:"arch"`
	Installed              bool         `json:"installed"`
	Version                string       `json:"version,omitempty"`
	LatestVersion          string       `json:"latestVersion,omitempty"`
	UpdateAvailable        bool         `json:"updateAvailable"`
	MinKeenloomVersion     string       `json:"minKeenloomVersion,omitempty"`
	RequiresKeenloomUpdate bool         `json:"requiresKeenloomUpdate,omitempty"`
	Notes                  string       `json:"notes,omitempty"`
	Binaries               []string     `json:"binaries"`
	FreeBytes              *uint64      `json:"freeBytes,omitempty"`
	Roles                  []RoleStatus `json:"roles,omitempty"`
	SizeBytes              int64        `json:"sizeBytes,omitempty"`
}

type Manager struct {
	operations  sync.Mutex
	guards      map[string]func(engine, role string) error
	mu          sync.RWMutex
	baseDir     string
	arch        string
	pubKeyB64   string
	httpClient  *http.Client
	manifest    *Manifest
	manifestURL string
	known       []string
}

func NewManager(baseDir, arch, pubKeyB64 string, httpClient *http.Client) *Manager {
	if baseDir == "" {
		baseDir = DefaultCoresDir
	}
	if arch == "" {
		arch = DetectEntwareArch()
	}
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 5 * time.Minute}
	}
	return &Manager{
		baseDir:    baseDir,
		arch:       arch,
		pubKeyB64:  pubKeyB64,
		httpClient: httpClient,
		known:      []string{},
	}
}

func (m *Manager) SetRemovalGuard(engine string, guard func(string, string) error) {
	m.operations.Lock()
	defer m.operations.Unlock()
	if m.guards == nil {
		m.guards = make(map[string]func(string, string) error)
	}
	m.guards[engine] = guard
}

// RegisterKnown добавляет имена движков (артефактов), которыми управляют зарегистрированные модули.
func (m *Manager) RegisterKnown(engines ...string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	seen := make(map[string]bool, len(m.known))
	for _, k := range m.known {
		seen[k] = true
	}
	for _, eng := range engines {
		eng = strings.TrimSpace(eng)
		if eng == "" || seen[eng] {
			continue
		}
		seen[eng] = true
		m.known = append(m.known, eng)
	}
}

func (m *Manager) Arch() string { return m.arch }

func (m *Manager) HasManifest() bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.manifest != nil
}

func (m *Manager) ManifestURL() string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.manifestURL
}

func (m *Manager) BinaryPath(engine, binName string) string {
	return filepath.Join(m.baseDir, engine, binName)
}

func (m *Manager) HasBinary(engine, binName string) bool {
	info, err := os.Stat(m.BinaryPath(engine, binName))
	return err == nil && !info.IsDir() && info.Size() > 0
}

func (m *Manager) RefreshManifest(ctx context.Context, manifestURL string) (Manifest, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, manifestURL, nil)
	if err != nil {
		return Manifest{}, err
	}
	resp, err := m.httpClient.Do(req)
	if err != nil {
		return Manifest{}, fmt.Errorf("fetch cores manifest: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return Manifest{}, fmt.Errorf("%w (HTTP 404)", ErrManifestNotFound)
	}
	if resp.StatusCode != http.StatusOK {
		return Manifest{}, fmt.Errorf("cores manifest HTTP %d", resp.StatusCode)
	}
	var parsed Manifest
	if err := json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&parsed); err != nil {
		return Manifest{}, fmt.Errorf("decode cores manifest: %w", err)
	}
	if err := VerifySignature(m.pubKeyB64, parsed); err != nil {
		return Manifest{}, err
	}
	m.mu.Lock()
	m.manifest = &parsed
	m.manifestURL = manifestURL
	m.mu.Unlock()
	return parsed, nil
}

// RefreshManifestWithFallback загружает манифест с primaryURL, а при HTTP 404
// (например, если в тестовой ветке ядра не пересобирались) откатывается на fallbackURL.
// Ошибки сети, парсинга и проверки подписи Ed25519 не маскируются.
func (m *Manager) RefreshManifestWithFallback(ctx context.Context, primaryURL, fallbackURL string) (Manifest, string, error) {
	parsed, err := m.RefreshManifest(ctx, primaryURL)
	if err == nil {
		return parsed, primaryURL, nil
	}
	if fallbackURL != "" && fallbackURL != primaryURL && errors.Is(err, ErrManifestNotFound) {
		parsed, fbErr := m.RefreshManifest(ctx, fallbackURL)
		if fbErr != nil {
			return Manifest{}, "", fbErr
		}
		return parsed, fallbackURL, nil
	}
	return Manifest{}, "", err
}

func (m *Manager) ListStatus() []CoreStatus {
	m.mu.RLock()
	known := append([]string(nil), m.known...)
	m.mu.RUnlock()
	return m.ListStatusFor(known)
}

func (m *Manager) ListStatusFor(engines []string) []CoreStatus {
	m.mu.RLock()
	manifest := m.manifest
	m.mu.RUnlock()

	free, hasFree := diskspace.Available(m.baseDir)
	if !hasFree {
		free, hasFree = diskspace.Available(filepath.Dir(m.baseDir))
	}
	out := make([]CoreStatus, 0, len(engines))
	for _, eng := range engines {
		st := CoreStatus{Engine: eng, Arch: m.arch}
		meta, err := m.readInstalledMeta(eng)
		if err == nil {
			st.Installed = true
			st.Version = meta.Version
			st.Binaries = meta.Binaries
		}
		if manifest != nil {
			if entry, ok := manifest.Engines[eng]; ok {
				st.LatestVersion = entry.Version
				st.Notes = entry.Notes
				if len(st.Binaries) == 0 {
					st.Binaries = entry.Binaries
				}
				if art, ok := entry.Artifacts[m.arch]; ok {
					st.SizeBytes = art.Size
				}
				if entry.MinKeenloomVersion != "" {
					st.MinKeenloomVersion = entry.MinKeenloomVersion
					st.RequiresKeenloomUpdate = isVersionLess(version.Version, entry.MinKeenloomVersion)
				}
				if st.Installed && entry.Version != "" && entry.Version != st.Version && !st.RequiresKeenloomUpdate {
					st.UpdateAvailable = true
				}
			}
		}
		st.Roles = m.roleStatus(eng, manifest)
		for _, role := range st.Roles {
			if role.Role == "client" {
				st.WANBinding = wanBinding(eng, meta, role.Installed)
			}
		}
		if hasFree {
			st.FreeBytes = &free
		}
		out = append(out, st)
	}
	return out
}

func (m *Manager) InstallFromManifest(ctx context.Context, engine string, onProgress func(pct int)) (InstalledMeta, error) {
	return m.InstallRoles(ctx, engine, "", onProgress)
}

func (m *Manager) InstallRoles(ctx context.Context, engine, role string, onProgress func(int)) (InstalledMeta, error) {
	m.operations.Lock()
	defer m.operations.Unlock()
	if !isSafeName(engine) || !validRole(engine, role) {
		return InstalledMeta{}, errors.New("неизвестное ядро или роль")
	}
	m.mu.RLock()
	manifest := m.manifest
	m.mu.RUnlock()
	if manifest == nil {
		return InstalledMeta{}, errors.New("манифест ядер не загружен; сначала нажмите «Проверить манифест»")
	}
	entry, ok := manifest.Engines[engine]
	if !ok {
		return InstalledMeta{}, fmt.Errorf("движок %q отсутствует в манифесте", engine)
	}
	if entry.MinKeenloomVersion != "" && isVersionLess(version.Version, entry.MinKeenloomVersion) {
		return InstalledMeta{}, fmt.Errorf("для ядра %s %s требуется Keenloom версии не ниже %s (установлена %s) — сначала обновите Keenloom", engine, entry.Version, entry.MinKeenloomVersion, version.Version)
	}
	want := m.selection(engine, role)
	reuse := ""
	if role != "" && want == "" {
		if prev, err := m.readInstalledMeta(engine); err == nil && prev.Version == entry.Version && prev.UpstreamSHA == entry.UpstreamSHA && prev.Version != "" && !m.HasBinary(engine, engine+"-"+role) {
			if _, ok := entry.Artifacts[m.arch+"/"+role]; ok {
				reuse = opposite(role)
			}
		}
	}
	art, ok := entry.Artifacts[m.arch]
	if want != "" || reuse != "" {
		key := want
		if reuse != "" {
			key = role
		}
		if split, found := entry.Artifacts[m.arch+"/"+key]; found {
			art, ok = split, true
		}
	}
	if !ok || art.URL == "" {
		return InstalledMeta{}, fmt.Errorf("артефакт для архитектуры %q не найден", m.arch)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, art.URL, nil)
	if err != nil {
		return InstalledMeta{}, err
	}
	resp, err := m.httpClient.Do(req)
	if err != nil {
		return InstalledMeta{}, fmt.Errorf("download core %s: %w", engine, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return InstalledMeta{}, fmt.Errorf("download core %s HTTP %d", engine, resp.StatusCode)
	}

	tmpFile, err := os.CreateTemp("", "keenloom-core-*.tar.gz")
	if err != nil {
		return InstalledMeta{}, err
	}
	tmpPath := tmpFile.Name()
	defer os.Remove(tmpPath)

	if free, ok := diskspace.Available(filepath.Dir(tmpPath)); ok && art.Size > 0 && uint64(art.Size) > free {
		_ = tmpFile.Close()
		return InstalledMeta{}, errors.New("недостаточно места для временного архива ядра")
	}
	const maxCoreDownloadBytes = 64 << 20
	limitedBody := io.LimitReader(resp.Body, maxCoreDownloadBytes+1)

	h := sha256.New()
	var written int64
	lastPct := -1
	buf := make([]byte, 32*1024)
	for {
		n, rerr := limitedBody.Read(buf)
		if n > 0 {
			written += int64(n)
			if written > maxCoreDownloadBytes {
				_ = tmpFile.Close()
				return InstalledMeta{}, fmt.Errorf("download core %s exceeds limit (%d MiB)", engine, maxCoreDownloadBytes>>20)
			}
			if _, werr := tmpFile.Write(buf[:n]); werr != nil {
				_ = tmpFile.Close()
				return InstalledMeta{}, werr
			}
			_, _ = h.Write(buf[:n])
			if onProgress != nil && art.Size > 0 {
				pct := int((written * 100) / art.Size)
				if pct > 99 {
					pct = 99
				}
				if pct != lastPct {
					lastPct = pct
					onProgress(pct)
				}
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			_ = tmpFile.Close()
			return InstalledMeta{}, rerr
		}
	}
	_ = tmpFile.Close()

	gotSHA := hex.EncodeToString(h.Sum(nil))
	if art.SHA256 != "" && !strings.EqualFold(gotSHA, strings.TrimSpace(art.SHA256)) {
		return InstalledMeta{}, fmt.Errorf("SHA-256 mismatch: got %s want %s", gotSHA, art.SHA256)
	}

	f, err := os.Open(tmpPath)
	if err != nil {
		return InstalledMeta{}, err
	}
	defer f.Close()

	meta, err := m.unpack(engine, entry.Version, entry.UpstreamSHA, gotSHA, f, want, reuse, entry.Binaries)
	if err == nil && onProgress != nil {
		onProgress(100)
	}
	return meta, err
}

// InstallFromTarGz атомарно распаковывает .tar.gz с бинарниками ядра (с защитой от path traversal).
func (m *Manager) InstallFromTarGz(engine, ver, upstreamSHA, archiveSHA string, r io.Reader) (InstalledMeta, error) {
	m.operations.Lock()
	defer m.operations.Unlock()
	if !isSafeName(engine) {
		return InstalledMeta{}, errors.New("некорректное имя ядра")
	}
	want := m.selection(engine, "")
	if supported(engine) && want == "" && !m.HasBinary(engine, engine+"-server") {
		want = "auto"
	}
	return m.unpack(engine, ver, upstreamSHA, archiveSHA, r, want, "", nil)
}

func (m *Manager) unpack(engine, ver, upstreamSHA, archiveSHA string, r io.Reader, want, reuse string, expected []string) (InstalledMeta, error) {
	if !isSafeName(engine) {
		return InstalledMeta{}, fmt.Errorf("некорректное имя движка: %q", engine)
	}
	if err := os.MkdirAll(m.baseDir, 0o755); err != nil {
		return InstalledMeta{}, err
	}

	stageDir, err := os.MkdirTemp(m.baseDir, ".stage-"+engine+"-*")
	if err != nil {
		return InstalledMeta{}, err
	}

	defer os.RemoveAll(stageDir)

	gz, err := gzip.NewReader(r)
	if err != nil {
		return InstalledMeta{}, fmt.Errorf("gzip reader: %w", err)
	}
	defer gz.Close()

	tr := tar.NewReader(gz)
	var extracted []string
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return InstalledMeta{}, fmt.Errorf("tar next: %w", err)
		}
		if hdr.Typeflag != tar.TypeReg {
			continue
		}
		base := filepath.Base(hdr.Name)
		if !isSafeName(base) || strings.HasPrefix(base, ".") {
			return InstalledMeta{}, fmt.Errorf("недопустимое имя файла в архиве: %q", hdr.Name)
		}
		if supported(engine) {
			role := binaryRole(engine, base)
			if role == "" || (want != "" && want != "auto" && role != want) || role == reuse {
				continue
			}
		}
		if hdr.Size <= 0 || hdr.Size > 64<<20 {
			return InstalledMeta{}, fmt.Errorf("неверный размер %s", base)
		}
		if free, ok := diskspace.Available(stageDir); ok && uint64(hdr.Size) > free {
			return InstalledMeta{}, fmt.Errorf("недостаточно места для %s: нужно %.1f МиБ, свободно %.1f МиБ", base, float64(hdr.Size)/(1<<20), float64(free)/(1<<20))
		}
		dstPath := filepath.Join(stageDir, base)
		out, err := os.OpenFile(dstPath, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o755)
		if err != nil {
			return InstalledMeta{}, err
		}
		if _, err := io.Copy(out, io.LimitReader(tr, 64<<20)); err != nil {
			_ = out.Close()
			return InstalledMeta{}, err
		}
		if err := out.Close(); err != nil {
			return InstalledMeta{}, err
		}
		extracted = append(extracted, base)
	}
	if len(extracted) == 0 {
		return InstalledMeta{}, errors.New("архив не содержит бинарных файлов")
	}

	if reuse != "" {
		kept, err := m.keepRole(stageDir, engine, reuse)
		if err != nil {
			return InstalledMeta{}, err
		}
		extracted = append(extracted, kept...)
		archiveSHA = ""
	}
	if want == "auto" {
		want = ""
		if !slices.Contains(extracted, engine+"-server") {
			want = "client"
		} else if !slices.Contains(extracted, engine+"-client") && !slices.Contains(extracted, "mdtt-client") {
			want = "server"
		}
	}
	if supported(engine) {
		for _, role := range []string{"server", "client"} {
			if want != "" && role != want {
				continue
			}
			name := engine + "-" + role
			if !slices.Contains(extracted, name) {
				return InstalledMeta{}, fmt.Errorf("в архиве отсутствует %s", name)
			}
			if role == "client" && engine == "mrtt" && (expected == nil || slices.Contains(expected, "mdtt-client")) && !slices.Contains(extracted, "mdtt-client") {
				return InstalledMeta{}, errors.New("в архиве отсутствует mdtt-client")
			}
		}
	}
	if ver == "" {
		ver = "manual"
	}
	meta := InstalledMeta{
		Engine:      engine,
		Version:     ver,
		UpstreamSHA: upstreamSHA,
		SHA256:      archiveSHA,
		InstalledAt: time.Now(),
		Binaries:    extracted,
	}
	if err := m.activate(stageDir, meta); err != nil {
		return InstalledMeta{}, err
	}
	return meta, nil
}

func (m *Manager) activate(stageDir string, meta InstalledMeta) error {
	engine := meta.Engine
	metaBytes, _ := json.MarshalIndent(meta, "", "  ")
	if err := config.WriteFileAtomic(filepath.Join(stageDir, "meta.json"), append(metaBytes, '\n'), 0o644); err != nil {
		return err
	}

	targetDir := filepath.Join(m.baseDir, engine)
	backupDir := filepath.Join(m.baseDir, "."+engine+".bak")
	_ = os.RemoveAll(backupDir)
	hadOld := false
	if _, err := os.Stat(targetDir); err == nil {
		if err := os.Rename(targetDir, backupDir); err != nil {
			return fmt.Errorf("backup old core: %w", err)
		}
		hadOld = true
	}
	if err := os.Rename(stageDir, targetDir); err != nil {
		if hadOld {
			_ = os.Rename(backupDir, targetDir)
		}
		return fmt.Errorf("activate new core: %w", err)
	}

	_ = os.RemoveAll(backupDir)
	return nil
}

func (m *Manager) Purge(engine string) error {
	m.operations.Lock()
	defer m.operations.Unlock()
	if !isSafeName(engine) {
		return fmt.Errorf("некорректное имя движка: %q", engine)
	}
	return os.RemoveAll(filepath.Join(m.baseDir, engine))
}

func (m *Manager) readInstalledMeta(engine string) (InstalledMeta, error) {
	return readMetaFile(filepath.Join(m.baseDir, engine, "meta.json"))
}

func readMetaFile(path string) (InstalledMeta, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return InstalledMeta{}, err
	}
	var meta InstalledMeta
	if err := json.Unmarshal(raw, &meta); err != nil {
		return InstalledMeta{}, err
	}
	return meta, nil
}

func isSafeName(s string) bool {
	if s == "" || s == "." || s == ".." || strings.ContainsAny(s, `/\`) {
		return false
	}
	for _, r := range s {
		if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.') {
			return false
		}
	}
	return true
}

// isVersionLess возвращает true, если версия current строго меньше minReq (по major.minor.patch).
func isVersionLess(current, minReq string) bool {
	c, cok := parseSemverTriplet(current)
	m, mok := parseSemverTriplet(minReq)
	if !cok || !mok {
		return false
	}
	for i := 0; i < 3; i++ {
		if c[i] != m[i] {
			return c[i] < m[i]
		}
	}
	return false
}

func parseSemverTriplet(v string) ([3]int, bool) {
	v = strings.TrimSpace(strings.TrimPrefix(v, "v"))
	if i := strings.IndexAny(v, "~-+"); i >= 0 {
		v = v[:i]
	}
	parts := strings.Split(v, ".")
	if len(parts) == 0 || len(parts) > 3 {
		return [3]int{}, false
	}
	var out [3]int
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return [3]int{}, false
		}
		out[i] = n
	}
	return out, true
}
