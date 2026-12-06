package updater

import (
	"bufio"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/nikpsov/keenloom/internal/cores"
	"github.com/nikpsov/keenloom/internal/version"
)

type UpdateInfo struct {
	CurrentVersion  string `json:"currentVersion"`
	LatestVersion   string `json:"latestVersion"`
	Arch            string `json:"arch"`
	UpdateAvailable bool   `json:"updateAvailable"`
	Filename        string `json:"filename,omitempty"`
	Size            int64  `json:"size,omitempty"`
	SHA256          string `json:"sha256,omitempty"`
	DownloadURL     string `json:"downloadUrl,omitempty"`
}

type Updater struct {
	arch       string
	httpClient *http.Client
}

func NewUpdater(arch string, httpClient *http.Client) *Updater {
	if arch == "" {
		arch = cores.DetectEntwareArch()
	}
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 2 * time.Minute}
	}
	return &Updater{arch: arch, httpClient: httpClient}
}

// Check читает <feedURL>/<arch>/Packages.gz и определяет, есть ли новая версия keenloom.
func (u *Updater) Check(ctx context.Context, feedURL string) (UpdateInfo, error) {
	base := strings.TrimRight(strings.TrimSpace(feedURL), "/")
	idxURL := fmt.Sprintf("%s/%s/Packages.gz", base, u.arch)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, idxURL, nil)
	if err != nil {
		return UpdateInfo{}, err
	}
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
		LatestVersion:   pkg.Version,
		Arch:            u.arch,
		UpdateAvailable: pkg.Version != "" && pkg.Version != version.Version,
		Filename:        pkg.Filename,
		Size:            pkg.Size,
		SHA256:          pkg.SHA256,
		DownloadURL:     fmt.Sprintf("%s/%s/%s", base, u.arch, pkg.Filename),
	}
	return info, nil
}

// DownloadAndApply скачивает .ipk в /tmp, сверяет SHA-256 и запускает detached opkg install.
func (u *Updater) DownloadAndApply(ctx context.Context, info UpdateInfo) error {
	if info.DownloadURL == "" || info.SHA256 == "" {
		return errors.New("недостаточно данных для обновления (сначала выполните проверку)")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, info.DownloadURL, nil)
	if err != nil {
		return err
	}
	resp, err := u.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("download ipk: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download ipk HTTP %d", resp.StatusCode)
	}

	const dstIPK = "/tmp/keenloom-update.ipk"
	f, err := os.OpenFile(dstIPK, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	h := sha256.New()
	if _, err := io.Copy(io.MultiWriter(f, h), io.LimitReader(resp.Body, 64<<20)); err != nil {
		_ = f.Close()
		_ = os.Remove(dstIPK)
		return err
	}
	_ = f.Close()

	gotSHA := hex.EncodeToString(h.Sum(nil))
	if !strings.EqualFold(gotSHA, strings.TrimSpace(info.SHA256)) {
		_ = os.Remove(dstIPK)
		return fmt.Errorf("SHA-256 mismatch: got %s want %s", gotSHA, info.SHA256)
	}

	// Запускаем detached скрипт, т.к. opkg install остановит текущий процесс keenloom.
	script := `sleep 1; /opt/bin/opkg install --force-reinstall /tmp/keenloom-update.ipk >/tmp/keenloom-upgrade.log 2>&1; rm -f /tmp/keenloom-update.ipk`
	cmd := exec.Command("/bin/sh", "-c", script+" </dev/null >/dev/null 2>&1 &")
	return cmd.Start()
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
