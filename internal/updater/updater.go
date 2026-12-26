package updater

import (
	"bufio"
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
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/nikpsov/keenloom/internal/config"
	"github.com/nikpsov/keenloom/internal/cores"
	"github.com/nikpsov/keenloom/internal/version"
)

type UpdateInfo struct {
	CurrentVersion  string `json:"currentVersion"`
	CurrentCommit   string `json:"currentCommit,omitempty"`
	LatestVersion   string `json:"latestVersion"`
	LatestCommit    string `json:"latestCommit,omitempty"`
	BuiltAt         string `json:"builtAt,omitempty"`
	Branch          string `json:"branch"`
	Source          string `json:"source"` // "feed" | "branch"
	Arch            string `json:"arch"`
	UpdateAvailable bool   `json:"updateAvailable"`
	Filename        string `json:"filename,omitempty"`
	Size            int64  `json:"size,omitempty"`
	SHA256          string `json:"sha256,omitempty"`
	DownloadURL     string `json:"downloadUrl,omitempty"`
}

type BranchInfo struct {
	Name        string `json:"name"`
	Slug        string `json:"slug"`
	Tag         string `json:"tag,omitempty"`
	Commit      string `json:"commit,omitempty"`
	Source      string `json:"source"` // "feed" | "branch"
	HasBuild    bool   `json:"hasBuild"`
	IsDefault   bool   `json:"isDefault,omitempty"`
	Version     string `json:"version,omitempty"`
	PublishedAt string `json:"publishedAt,omitempty"`
}

type BranchPackage struct {
	Filename string `json:"filename"`
	Size     int64  `json:"size"`
	SHA256   string `json:"sha256"`
}

type BranchManifest struct {
	Branch   string                   `json:"branch"`
	Slug     string                   `json:"slug"`
	Tag      string                   `json:"tag"`
	Version  string                   `json:"version"`
	Commit   string                   `json:"commit"`
	BuiltAt  string                   `json:"builtAt"`
	Packages map[string]BranchPackage `json:"packages"`
}

type Updater struct {
	applyMu       sync.Mutex
	install       func(string) *exec.Cmd
	tmpDir        string
	arch          string
	httpClient    *http.Client
	githubAPIBase string
	githubBase    string
	githubRawBase string
}

func NewUpdater(arch string, httpClient *http.Client) *Updater {
	if arch == "" {
		arch = cores.DetectEntwareArch()
	}
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 2 * time.Minute}
	}
	return &Updater{
		arch:          arch,
		httpClient:    httpClient,
		githubAPIBase: "https://api.github.com",
		githubBase:    "https://github.com",
		githubRawBase: "https://raw.githubusercontent.com",
	}
}

// WithGitHubBases позволяет переопределить URL GitHub в тестах.
func (u *Updater) WithGitHubBases(apiBase, webBase string) *Updater {
	if apiBase != "" {
		u.githubAPIBase = strings.TrimRight(apiBase, "/")
	}
	if webBase != "" {
		u.githubBase = strings.TrimRight(webBase, "/")
	}
	return u
}

// FetchChangelog загружает CHANGELOG.md из указанной ветки GitHub-репозитория (с откатом на main при 404).
func (u *Updater) FetchChangelog(ctx context.Context, repo, branch string) (string, error) {
	repo = strings.TrimSpace(repo)
	if repo == "" {
		repo = "nikpsov/keenloom"
	}
	branch = strings.TrimSpace(branch)
	if branch == "" {
		branch = "main"
	}
	rawBase := u.githubRawBase
	if rawBase == "" {
		rawBase = "https://raw.githubusercontent.com"
	}

	tryFetch := func(br string) (string, int, error) {
		url := fmt.Sprintf("%s/%s/%s/CHANGELOG.md", strings.TrimRight(rawBase, "/"), repo, br)
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			return "", 0, err
		}
		req.Header.Set("User-Agent", "keenloom/"+version.Version)
		resp, err := u.httpClient.Do(req)
		if err != nil {
			return "", 0, err
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return "", resp.StatusCode, fmt.Errorf("CHANGELOG.md HTTP %d", resp.StatusCode)
		}
		data, err := io.ReadAll(io.LimitReader(resp.Body, 256*1024))
		if err != nil {
			return "", resp.StatusCode, err
		}
		return string(data), resp.StatusCode, nil
	}

	content, status, err := tryFetch(branch)
	if err != nil && status == http.StatusNotFound && branch != "main" {
		content, _, err = tryFetch("main")
	}
	if err != nil {
		return "", err
	}
	return content, nil
}

// BranchSlug преобразует имя ветки GitHub в безопасный суффикс тега (совпадает с branch-build.yml).
func BranchSlug(branch string) string {
	return config.BranchSlug(branch)
}

func shortCommit(c string) string {
	c = strings.TrimSpace(c)
	if len(c) > 7 {
		return c[:7]
	}
	return c
}

// Check читает <feedURL>/<arch>/Packages.gz и определяет, есть ли новая версия keenloom (стабильная ветка main).
func (u *Updater) Check(ctx context.Context, feedURL string) (UpdateInfo, error) {
	base := strings.TrimRight(strings.TrimSpace(feedURL), "/")
	idxURL := fmt.Sprintf("%s/%s/Packages.gz", base, u.arch)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, idxURL, nil)
	if err != nil {
		return UpdateInfo{}, err
	}
	req.Header.Set("User-Agent", "keenloom/"+version.Version)
	resp, err := u.httpClient.Do(req)
	if err != nil {
		return UpdateInfo{}, fmt.Errorf("fetch %s: %w", idxURL, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return UpdateInfo{}, fmt.Errorf("Packages.gz HTTP %d", resp.StatusCode)
	}

	gz, err := gzip.NewReader(resp.Body)
	if err != nil {
		return UpdateInfo{}, fmt.Errorf("gunzip Packages.gz: %w", err)
	}
	defer gz.Close()

	pkg, err := parsePackagesFor(gz, "keenloom")
	if err != nil {
		return UpdateInfo{}, err
	}

	info := UpdateInfo{
		CurrentVersion:  version.Version,
		CurrentCommit:   shortCommit(version.Commit),
		LatestVersion:   pkg.Version,
		Branch:          "main",
		Source:          "feed",
		Arch:            u.arch,
		UpdateAvailable: pkg.Version != "" && pkg.Version != version.Version,
		Filename:        pkg.Filename,
		Size:            pkg.Size,
		SHA256:          pkg.SHA256,
		DownloadURL:     fmt.Sprintf("%s/%s/%s", base, u.arch, pkg.Filename),
	}
	return info, nil
}

// CheckBranch проверяет обновление либо со стабильного OPKG-фида ("" / "main"),
// либо с pre-release сборки конкретной ветки GitHub (branch-<slug>/branch-manifest.json).
func (u *Updater) CheckBranch(ctx context.Context, feedURL, repo, branch string) (UpdateInfo, error) {
	branch = strings.TrimSpace(branch)
	if branch == "" || branch == "main" {
		return u.Check(ctx, feedURL)
	}
	repo = strings.TrimSpace(repo)
	if repo == "" {
		repo = "nikpsov/keenloom"
	}
	slug := BranchSlug(branch)
	if slug == "" {
		return UpdateInfo{}, fmt.Errorf("некорректное имя ветки %q", branch)
	}
	tag := "branch-" + slug
	manifestURL := fmt.Sprintf("%s/%s/releases/download/%s/branch-manifest.json", u.githubBase, repo, tag)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, manifestURL, nil)
	if err != nil {
		return UpdateInfo{}, err
	}
	req.Header.Set("User-Agent", "keenloom/"+version.Version)
	resp, err := u.httpClient.Do(req)
	if err != nil {
		return UpdateInfo{}, fmt.Errorf("fetch %s: %w", manifestURL, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		return UpdateInfo{}, fmt.Errorf("для ветки %q ещё нет собранного пакета (тег %s). Дождитесь завершения GitHub Actions Branch Build или запустите его вручную", branch, tag)
	}
	if resp.StatusCode != http.StatusOK {
		return UpdateInfo{}, fmt.Errorf("branch-manifest.json HTTP %d", resp.StatusCode)
	}

	var manifest BranchManifest
	if err := json.NewDecoder(io.LimitReader(resp.Body, 256*1024)).Decode(&manifest); err != nil {
		return UpdateInfo{}, fmt.Errorf("parse branch-manifest.json: %w", err)
	}
	pkg, ok := manifest.Packages[u.arch]
	if !ok || pkg.Filename == "" || pkg.SHA256 == "" {
		return UpdateInfo{}, fmt.Errorf("в сборке ветки %q отсутствует пакет для архитектуры %s", branch, u.arch)
	}

	curCommit := shortCommit(version.Commit)
	latCommit := shortCommit(manifest.Commit)
	commitDiffers := curCommit != "" && curCommit != "none" && latCommit != "" && curCommit != latCommit
	updateAvail := (manifest.Version != "" && manifest.Version != version.Version) || commitDiffers

	return UpdateInfo{
		CurrentVersion:  version.Version,
		CurrentCommit:   curCommit,
		LatestVersion:   manifest.Version,
		LatestCommit:    latCommit,
		BuiltAt:         manifest.BuiltAt,
		Branch:          branch,
		Source:          "branch",
		Arch:            u.arch,
		UpdateAvailable: updateAvail,
		Filename:        pkg.Filename,
		Size:            pkg.Size,
		SHA256:          pkg.SHA256,
		DownloadURL:     fmt.Sprintf("%s/%s/releases/download/%s/%s", u.githubBase, repo, tag, pkg.Filename),
	}, nil
}

// ListBranches возвращает список существующих веток GitHub-репозитория и отмечает те, для которых уже есть готовая сборка branch-<slug>.
func (u *Updater) ListBranches(ctx context.Context, repo string) ([]BranchInfo, error) {
	repo = strings.TrimSpace(repo)
	if repo == "" {
		repo = "nikpsov/keenloom"
	}

	type ghBranch struct {
		Name   string `json:"name"`
		Commit struct {
			SHA string `json:"sha"`
		} `json:"commit"`
	}
	var rawBranches []ghBranch
	if err := u.fetchGitHubJSON(ctx, fmt.Sprintf("%s/repos/%s/branches?per_page=100", u.githubAPIBase, repo), &rawBranches); err != nil {
		return nil, err
	}

	type ghRelease struct {
		TagName     string `json:"tag_name"`
		Name        string `json:"name"`
		PublishedAt string `json:"published_at"`
	}
	var rawReleases []ghRelease
	// Best-effort: если список релизов не доступен (например rate limit), ветки всё равно вернём.
	_ = u.fetchGitHubJSON(ctx, fmt.Sprintf("%s/repos/%s/releases?per_page=50", u.githubAPIBase, repo), &rawReleases)

	relByTag := make(map[string]ghRelease, len(rawReleases))
	for _, r := range rawReleases {
		relByTag[r.TagName] = r
	}

	out := make([]BranchInfo, 0, len(rawBranches))
	for _, b := range rawBranches {
		name := strings.TrimSpace(b.Name)
		if name == "" || name == "gh-pages" {
			continue
		}
		slug := BranchSlug(name)
		if name == "main" {
			out = append(out, BranchInfo{
				Name:      "main",
				Slug:      "main",
				Commit:    shortCommit(b.Commit.SHA),
				Source:    "feed",
				HasBuild:  true,
				IsDefault: true,
			})
			continue
		}
		tag := "branch-" + slug
		bi := BranchInfo{
			Name:   name,
			Slug:   slug,
			Tag:    tag,
			Commit: shortCommit(b.Commit.SHA),
			Source: "branch",
		}
		if rel, ok := relByTag[tag]; ok {
			bi.HasBuild = true
			bi.Version = rel.Name
			bi.PublishedAt = rel.PublishedAt
		}
		out = append(out, bi)
	}

	sort.Slice(out, func(i, j int) bool {
		rank := func(b BranchInfo) int {
			if b.Name == "main" {
				return 0
			}
			if b.Name == "dev" {
				return 1
			}
			if b.HasBuild {
				return 2
			}
			return 3
		}
		ri, rj := rank(out[i]), rank(out[j])
		if ri != rj {
			return ri < rj
		}
		return out[i].Name < out[j].Name
	})

	return out, nil
}

func (u *Updater) fetchGitHubJSON(ctx context.Context, rawURL string, dst any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "keenloom/"+version.Version)
	resp, err := u.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("github api %s: %w", rawURL, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("GitHub API HTTP %d", resp.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(dst)
}

var ErrBusy = errors.New("Обновление уже выполняется. Дождитесь окончания установки.")

// DownloadAndApply скачивает .ipk в /tmp, сверяет SHA-256 и запускает detached opkg install.
func (u *Updater) DownloadAndApply(ctx context.Context, info UpdateInfo) error {
	if !u.applyMu.TryLock() {
		return ErrBusy
	}
	handedOff := false
	defer func() {
		if !handedOff {
			u.applyMu.Unlock()
		}
	}()
	if info.DownloadURL == "" || info.SHA256 == "" {
		return errors.New("недостаточно данных для обновления (сначала выполните проверку)")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, info.DownloadURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "keenloom/"+version.Version)
	resp, err := u.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("download ipk: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download ipk HTTP %d", resp.StatusCode)
	}

	dir := u.tmpDir
	if dir == "" {
		dir = "/tmp"
	}
	f, err := os.CreateTemp(dir, "keenloom-update-*.ipk")
	if err != nil {
		return err
	}
	dstIPK := f.Name()
	defer func() {
		if !handedOff {
			_ = os.Remove(dstIPK)
		}
	}()
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, h), io.LimitReader(resp.Body, (64<<20)+1))
	if err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if n > 64<<20 {
		return errors.New("пакет больше 64 МиБ")
	}

	gotSHA := hex.EncodeToString(h.Sum(nil))
	if !strings.EqualFold(gotSHA, strings.TrimSpace(info.SHA256)) {
		return fmt.Errorf("SHA-256 mismatch: got %s want %s", gotSHA, info.SHA256)
	}

	// Запускаем detached скрипт с --force-downgrade, чтобы можно было свободно откатываться между ветками (dev <-> main).
	var cmd *exec.Cmd
	if u.install != nil {
		cmd = u.install(dstIPK)
	} else {
		script := `sleep 1; /opt/bin/opkg install --force-reinstall --force-downgrade "$1" >"$2" 2>&1; result=$?; rm -f "$1"; exit "$result"`
		cmd = exec.Command("/bin/sh", "-c", script, "keenloom-install", dstIPK, filepath.Join(config.DefaultPaths().LogsDir(), "upgrade.log"))
		if err := prepareInstaller(cmd); err != nil {
			return err
		}
		defer func() {
			for _, f := range cmd.ExtraFiles {
				_ = f.Close()
			}
		}()
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	handedOff = true
	go func() {
		defer u.applyMu.Unlock()
		_ = cmd.Wait()
		_ = os.Remove(dstIPK)
	}()
	return nil
}

type opkgStanza struct {
	Package  string
	Version  string
	Filename string
	Size     int64
	SHA256   string
}

func parsePackagesFor(r io.Reader, wantPkg string) (opkgStanza, error) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 16*1024), 256*1024)
	var cur opkgStanza
	flush := func() (opkgStanza, bool) {
		if cur.Package == wantPkg && cur.Version != "" && cur.Filename != "" {
			return cur, true
		}
		cur = opkgStanza{}
		return opkgStanza{}, false
	}

	for sc.Scan() {
		line := strings.TrimRight(sc.Text(), "\r\n")
		if line == "" {
			if found, ok := flush(); ok {
				return found, nil
			}
			continue
		}
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		v = strings.TrimSpace(v)
		switch strings.ToLower(strings.TrimSpace(k)) {
		case "package":
			cur.Package = v
		case "version":
			cur.Version = v
		case "filename":
			cur.Filename = v
		case "size":
			_, _ = fmt.Sscanf(v, "%d", &cur.Size)
		case "sha256sum":
			cur.SHA256 = v
		}
	}
	if found, ok := flush(); ok {
		return found, nil
	}
	return opkgStanza{}, fmt.Errorf("пакет %s не найден в Packages.gz", wantPkg)
}
