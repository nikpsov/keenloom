package backup

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nikpsov/keenloom/internal/config"
)

type stubEnv struct {
	meta       AppMeta
	cores      []CoreRef
	listenPort int
}

func (s stubEnv) AppMeta() AppMeta          { return s.meta }
func (s stubEnv) InstalledCores() []CoreRef { return s.cores }
func (s stubEnv) CurrentListenPort() int    { return s.listenPort }

func setupTestEnv(t *testing.T) (config.Paths, string, string, *Manager, *time.Time) {
	t.Helper()
	root := t.TempDir()
	paths := config.Paths{
		DataDir: filepath.Join(root, "etc"),
		RunDir:  filepath.Join(root, "run"),
	}
	coresDir := filepath.Join(root, "cores")
	binPath := filepath.Join(root, "bin", "keenloom")
	if err := paths.EnsureDirs(); err != nil {
		t.Fatalf("EnsureDirs: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(coresDir, "mrtt"), 0o700); err != nil {
		t.Fatalf("mkdir cores: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(binPath), 0o700); err != nil {
		t.Fatalf("mkdir bin: %v", err)
	}
	if err := os.WriteFile(filepath.Join(coresDir, "mrtt", "mrtt-client"), []byte("MRTT-BIN-V1"), 0o755); err != nil {
		t.Fatalf("write mrtt-client: %v", err)
	}
	if err := os.WriteFile(filepath.Join(coresDir, "mrtt", "meta.json"), []byte(`{"version":"1.5.0"}`), 0o600); err != nil {
		t.Fatalf("write mrtt meta: %v", err)
	}
	if err := os.WriteFile(binPath, []byte("KEENLOOM-BIN-V015"), 0o755); err != nil {
		t.Fatalf("write bin: %v", err)
	}

	writeFile := func(rel, content string) {
		p := filepath.Join(paths.DataDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatalf("mkdir %s: %v", p, err)
		}
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatalf("write %s: %v", p, err)
		}
	}

	writeFile("settings.json", `{"listenPort":7780,"feedUrl":"https://example.com","coresManifestUrl":"https://example.com/m.json"}`)
	writeFile("components.json", `{"vk-turn":{"installed":true,"enabled":true},"hub":{"installed":true,"enabled":true}}`)
	writeFile("modules/vk-turn/instances.json", `[{"id":"cli-1","role":"client"},{"id":"srv-1","role":"server"}]`)
	writeFile("modules/vk-turn/state/srv-1/cert.pem", "CERT-DATA")
	writeFile("modules/vk-turn/vault.key", "dGVzdC12YXVsdC1rZXktMzItYnl0ZXM=")
	writeFile("modules/vk-turn/accounts/index.json", `[{"id":"acc-1","name":"VK Main"}]`)
	writeFile("modules/vk-turn/accounts/acc-1.enc", "ENCRYPTED-BLOB-1")
	writeFile("modules/hub/config.json", `{"role":"hub","hub":{"nodes":[{"id":"n1"}]}}`)
	writeFile("modules/hub/state/ctrl.crt", "HUB-CERT")
	writeFile("modules/hub/state/ctrl.key", "HUB-KEY")
	writeFile("modules/routing/config.json", `{"enabled":true,"rules":[{"id":"r1","name":"YouTube"}]}`)

	now := time.Date(2026, 12, 14, 18, 0, 0, 0, time.UTC)
	mgr := NewManager(Options{
		Paths:      paths,
		CoresDir:   coresDir,
		BinaryPath: binPath,
		StagingDir: filepath.Join(root, "stage"),
		Env: stubEnv{
			meta: AppMeta{
				Version:     "0.1.5",
				Commit:      "abc1234",
				Branch:      "main",
				Arch:        "aarch64-3.10",
				RouterModel: "Keenetic Ultra",
			},
			cores:      []CoreRef{{Engine: "mrtt", Version: "1.5.0"}},
			listenPort: 7780,
		},
		DiskFreeFn: func(string) (uint64, bool) { return 100 << 20, true },
		Now:        func() time.Time { return now },
	})
	return paths, coresDir, binPath, mgr, &now
}

func TestDescribeExportInspectSelectiveRestore(t *testing.T) {
	paths, coresDir, binPath, mgr, _ := setupTestEnv(t)

	sections := mgr.DescribeSections()
	if len(sections) != 7 {
		t.Fatalf("expected 7 sections, got %d", len(sections))
	}
	for _, s := range sections {
		if !s.HasData || s.FileCount == 0 {
			t.Errorf("section %s expected data, got %+v", s.ID, s)
		}
	}

	// Экспортируем полный бэкап (конфиги + ядра + бинарник).
	var buf bytes.Buffer
	manifest, err := mgr.ExportToWriter(&buf, nil, KindManual, nil)
	if err != nil {
		t.Fatalf("ExportToWriter: %v", err)
	}
	if len(manifest.Sections) != 7 {
		t.Fatalf("expected 7 sections in manifest, got %d", len(manifest.Sections))
	}

	// Мутируем данные на диске: меняем порт, удаляем acc-1.enc, добавляем stale acc-old.enc, меняем hub, обновляем бинарник и ядро.
	_ = os.WriteFile(paths.SettingsFile(), []byte(`{"listenPort":8899}`), 0o600)
	_ = os.Remove(filepath.Join(paths.DataDir, "modules/vk-turn/accounts/acc-1.enc"))
	_ = os.WriteFile(filepath.Join(paths.DataDir, "modules/vk-turn/accounts/acc-old.enc"), []byte("STALE"), 0o600)
	_ = os.WriteFile(filepath.Join(paths.DataDir, "modules/hub/config.json"), []byte(`{"role":"spoke"}`), 0o600)
	_ = os.WriteFile(filepath.Join(coresDir, "mrtt", "mrtt-client"), []byte("MRTT-BIN-V2"), 0o755)
	_ = os.WriteFile(binPath, []byte("KEENLOOM-BIN-V020"), 0o755)

	// Фаза 1: Inspect.
	insp, err := mgr.StageAndInspect(bytes.NewReader(buf.Bytes()))
	if err != nil {
		t.Fatalf("StageAndInspect: %v", err)
	}
	if insp.StagingToken == "" {
		t.Fatal("expected non-empty stagingToken")
	}

	// Фаза 2: Выборочное восстановление vkturn.accounts + cores + binary (hub и core НЕ трогаем).
	res, err := mgr.RestoreFromStaging(context.Background(), insp.StagingToken, []string{SectionVKTurnAccounts, SectionCores, SectionBinary})
	if err != nil {
		t.Fatalf("RestoreFromStaging: %v", err)
	}
	if !res.Restored || len(res.RestoredSections) != 3 {
		t.Fatalf("unexpected RestoreResult: %+v", res)
	}

	// Проверяем: acc-1.enc, mrtt-client и бинарник keenloom откатились, acc-old.enc удалён, а settings.json и hub не тронуты!
	if raw, err := os.ReadFile(filepath.Join(paths.DataDir, "modules/vk-turn/accounts/acc-1.enc")); err != nil || string(raw) != "ENCRYPTED-BLOB-1" {
		t.Fatalf("acc-1.enc not restored: %v %q", err, string(raw))
	}
	if raw, err := os.ReadFile(filepath.Join(coresDir, "mrtt", "mrtt-client")); err != nil || string(raw) != "MRTT-BIN-V1" {
		t.Fatalf("mrtt-client not restored: %v %q", err, string(raw))
	}
	if raw, err := os.ReadFile(binPath); err != nil || string(raw) != "KEENLOOM-BIN-V015" {
		t.Fatalf("keenloom binary not restored: %v %q", err, string(raw))
	}
	if _, err := os.Stat(filepath.Join(paths.DataDir, "modules/vk-turn/accounts/acc-old.enc")); !os.IsNotExist(err) {
		t.Fatalf("stale acc-old.enc should be removed")
	}
	if raw, _ := os.ReadFile(filepath.Join(paths.DataDir, "modules/hub/config.json")); string(raw) != `{"role":"spoke"}` {
		t.Fatalf("hub should not be touched, got %q", string(raw))
	}
	if raw, _ := os.ReadFile(paths.SettingsFile()); !strings.Contains(string(raw), "8899") {
		t.Fatalf("settings should not be touched, got %q", string(raw))
	}
}

func TestArchMismatchBlocksBinarySectionsAndLowDiskFallback(t *testing.T) {
	paths, coresDir, binPath, mgr, _ := setupTestEnv(t)

	// 1. Экспортируем полный бэкап с aarch64-3.10.
	var buf bytes.Buffer
	if _, err := mgr.ExportToWriter(&buf, nil, KindManual, nil); err != nil {
		t.Fatalf("export: %v", err)
	}

	// 2. Проверяем его на роутере другой архитектуры (mipsel-3.4).
	otherMgr := NewManager(Options{
		Paths:      paths,
		CoresDir:   coresDir,
		BinaryPath: binPath,
		StagingDir: filepath.Join(t.TempDir(), "stage"),
		Env: stubEnv{
			meta: AppMeta{Version: "0.1.5", Arch: "mipsel-3.4"},
		},
	})
	insp, err := otherMgr.StageAndInspect(bytes.NewReader(buf.Bytes()))
	if err != nil {
		t.Fatalf("StageAndInspect other arch: %v", err)
	}
	for _, s := range insp.Sections {
		if s.ArchDependent && s.IncompatibleReason == "" {
			t.Errorf("expected IncompatibleReason for arch-dependent section %s", s.ID)
		}
		if !s.ArchDependent && s.IncompatibleReason != "" {
			t.Errorf("did not expect IncompatibleReason for config section %s", s.ID)
		}
	}
	if _, err := otherMgr.RestoreFromStaging(context.Background(), insp.StagingToken, []string{SectionBinary}); err == nil {
		t.Fatal("expected restoring binary on mismatched arch to fail")
	}

	// 3. При нехватке свободного места (< 40 МБ) авто-снапшот создаётся только с конфигами.
	lowDiskMgr := NewManager(Options{
		Paths:      paths,
		CoresDir:   coresDir,
		BinaryPath: binPath,
		DiskFreeFn: func(string) (uint64, bool) { return 10 << 20, true },
	})
	snap, err := lowDiskMgr.CreateAutoSnapshot(KindPreUpdate, &UpdateMeta{TargetVersion: "0.2.0"}, true)
	if err != nil {
		t.Fatalf("low-disk CreateAutoSnapshot: %v", err)
	}
	if snap.IncludesBinaries {
		t.Fatal("expected IncludesBinaries=false on low disk")
	}
	if snap.Note == "" {
		t.Fatal("expected explanatory Note on low disk")
	}

	// 4. При includeBinaries=false создаётся снимок только с настройками без предупреждения о месте.
	snapCfgOnly, err := mgr.CreateAutoSnapshot(KindPreUpdate, &UpdateMeta{TargetVersion: "0.2.1"}, false)
	if err != nil {
		t.Fatalf("config-only CreateAutoSnapshot: %v", err)
	}
	if snapCfgOnly.IncludesBinaries || snapCfgOnly.Note != "" {
		t.Fatalf("expected config-only snapshot without note, got %+v", snapCfgOnly)
	}
}

func TestAutoSnapshotRetentionTwoAndDedupe(t *testing.T) {
	paths, _, _, mgr, now := setupTestEnv(t)

	// Создаём 3 снапшота с интервалом в 5 минут.
	s1, err := mgr.CreateAutoSnapshot(KindPreUpdate, &UpdateMeta{TargetVersion: "0.1.6", TargetBranch: "main"}, true)
	if err != nil {
		t.Fatalf("snap 1: %v", err)
	}

	// CLI-вызов через 30 секунд должен дедуплицироваться и вернуть s1.
	*now = now.Add(30 * time.Second)
	sDup, err := mgr.CreateAutoSnapshot(KindPreUpdateCLI, nil, true)
	if err != nil {
		t.Fatalf("snap cli dedupe: %v", err)
	}
	if sDup.ID != s1.ID {
		t.Fatalf("expected dedupe to return %s, got %s", s1.ID, sDup.ID)
	}

	*now = now.Add(5 * time.Minute)
	s2, err := mgr.CreateAutoSnapshot(KindPreUpdate, &UpdateMeta{TargetVersion: "0.1.7", TargetBranch: "main"}, true)
	if err != nil {
		t.Fatalf("snap 2: %v", err)
	}

	*now = now.Add(5 * time.Minute)
	s3, err := mgr.CreateAutoSnapshot(KindPreUpdate, &UpdateMeta{TargetVersion: "0.1.8", TargetBranch: "dev"}, true)
	if err != nil {
		t.Fatalf("snap 3: %v", err)
	}

	list := mgr.ListSnapshots()
	if len(list) != SnapshotRetention {
		t.Fatalf("expected %d snapshots, got %d", SnapshotRetention, len(list))
	}
	if list[0].ID != s3.ID || list[1].ID != s2.ID {
		t.Fatalf("expected [%s, %s], got [%s, %s]", s3.ID, s2.ID, list[0].ID, list[1].ID)
	}
	// Самый старый файл должен быть удалён с диска.
	if _, err := os.Stat(filepath.Join(paths.SnapshotsDir(), s1.Filename)); !os.IsNotExist(err) {
		t.Fatalf("expected oldest snapshot file %s to be pruned", s1.Filename)
	}

	// Проверяем восстановление индекса при удалении index.json.
	_ = os.Remove(filepath.Join(paths.SnapshotsDir(), snapshotIndexFile))
	recovered := mgr.ListSnapshots()
	if len(recovered) != SnapshotRetention || recovered[0].ID != s3.ID {
		t.Fatalf("expected index recovery to keep %d snapshots, got %+v", SnapshotRetention, recovered)
	}

	// Проверяем восстановление из снапшота.
	_ = os.WriteFile(filepath.Join(paths.DataDir, "modules/hub/config.json"), []byte(`{"role":"broken"}`), 0o600)
	if _, err := mgr.RestoreFromSnapshot(context.Background(), s3.ID, []string{SectionHub}); err != nil {
		t.Fatalf("RestoreFromSnapshot: %v", err)
	}
	if raw, _ := os.ReadFile(filepath.Join(paths.DataDir, "modules/hub/config.json")); !strings.Contains(string(raw), `"role":"hub"`) {
		t.Fatalf("expected hub config restored from snapshot, got %q", string(raw))
	}
}

func TestInspectRejectsZipSlipAndTamperedHash(t *testing.T) {
	_, _, _, mgr, _ := setupTestEnv(t)

	// 1. Zip Slip archive.
	var badBuf bytes.Buffer
	gz := gzip.NewWriter(&badBuf)
	tw := tar.NewWriter(gz)
	_ = writeTarBytes(tw, "../evil.txt", []byte("pwn"), 0o600, time.Now())
	_ = tw.Close()
	_ = gz.Close()

	if _, err := mgr.StageAndInspect(bytes.NewReader(badBuf.Bytes())); err == nil {
		t.Fatal("expected Zip Slip archive to be rejected")
	}

	// 2. Подменённое содержимое файла (нарушен SHA-256).
	var goodBuf bytes.Buffer
	manifest, err := mgr.ExportToWriter(&goodBuf, []string{SectionCore}, KindManual, nil)
	if err != nil {
		t.Fatalf("export: %v", err)
	}
	// Пересобираем архив с тем же manifest.json, но изменённым settings.json.
	var tampered bytes.Buffer
	gz2 := gzip.NewWriter(&tampered)
	tw2 := tar.NewWriter(gz2)
	// Читаем manifest из goodBuf и пишем обратно с изменённым файлом.
	gr, _ := gzip.NewReader(bytes.NewReader(goodBuf.Bytes()))
	tr := tar.NewReader(gr)
	for {
		hdr, err := tr.Next()
		if err != nil {
			break
		}
		data, _ := os.ReadFile("") // unused
		_ = data
		buf := new(bytes.Buffer)
		_, _ = buf.ReadFrom(tr)
		payload := buf.Bytes()
		if hdr.Name == "files/settings.json" {
			payload = []byte(`{"listenPort":9999}`)
		}
		_ = writeTarBytes(tw2, hdr.Name, payload, 0o600, manifest.CreatedAt)
	}
	_ = gr.Close()
	_ = tw2.Close()
	_ = gz2.Close()

	if _, err := mgr.StageAndInspect(bytes.NewReader(tampered.Bytes())); err == nil {
		t.Fatal("expected tampered SHA-256 archive to be rejected")
	}
}
