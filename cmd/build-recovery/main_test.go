package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/nikpsov/keenloom/internal/backup"
	"github.com/nikpsov/keenloom/internal/config"
)

func TestRecoveryThroughBackup(t *testing.T) {
	for _, arch := range []string{"aarch64-3.10", "mipsel-3.4", "mips-3.4"} {
		t.Run(arch, func(t *testing.T) {
			dir := t.TempDir()
			bin := filepath.Join(dir, "keenloom")
			write := func(path, value string) {
				t.Helper()
				if err := os.WriteFile(path, []byte(value), 0755); err != nil {
					t.Fatal(err)
				}
			}
			write(bin, "new")
			var buf bytes.Buffer
			meta := backup.AppMeta{Version: "0.2.8~dev.20", Branch: "dev", Arch: arch}
			if err := export(&buf, bin, meta); err != nil {
				t.Fatal(err)
			}
			write(bin, "old")
			cfg := config.Paths{DataDir: dir, RunDir: t.TempDir()}
			write(cfg.SettingsFile(), "private")
			manager := func(a string) *backup.Manager {
				return backup.NewManager(backup.Options{Paths: cfg, StagingDir: t.TempDir(), BinaryPath: bin, Env: environment{backup.AppMeta{Arch: a, Version: "0.2.8-dev.18"}}})
			}
			for _, a := range []string{"unsupported", arch} {
				m := manager(a)
				report, err := m.StageAndInspect(bytes.NewReader(buf.Bytes()))
				if err != nil {
					t.Fatal(err)
				}
				if len(report.Manifest.Files) != 1 || report.Manifest.Files[0].SectionID != backup.SectionBinary || report.Manifest.App != meta {
					t.Fatal(report)
				}
				_, err = m.RestoreFromStaging(t.Context(), report.StagingToken, []string{backup.SectionBinary})
				if (err == nil) != (a == arch) {
					t.Fatalf("restore arch=%s err=%v", a, err)
				}
			}
			for path, want := range map[string]string{bin: "new", cfg.SettingsFile(): "private"} {
				if got, err := os.ReadFile(path); err != nil || string(got) != want {
					t.Fatal(path, string(got), err)
				}
			}
		})
	}
}
