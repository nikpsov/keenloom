package updater

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/nikpsov/keenloom/internal/config"
)

func TestInstallerResult(t *testing.T) {
	if code := os.Getenv("KL_OPKG_TEST"); code != "" {
		fmt.Fprintln(os.Stdout, "opkg output")
		fmt.Fprintln(os.Stderr, "opkg stderr")
		if code == "fail" {
			os.Exit(42)
		}
		os.Exit(0)
	}
	p := config.Paths{RunDir: t.TempDir()}
	ipk := "/tmp/keenloom-update-123.ipk"
	cmd := opkgCommand(ipk)
	if !slices.Equal(cmd.Args, []string{"/opt/bin/opkg", "install", "--force-reinstall", "--force-downgrade", ipk}) {
		t.Fatal(cmd.Args)
	}
	if err := installPackage(p, ipk, cmd, 0); err == nil || LastInstall(p).State != "log-error" {
		t.Fatal("missing log must abort", err)
	}
	if err := os.MkdirAll(p.LogsDir(), 0700); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		mode, state string
		code        int
	}{{"fail", "failed", 42}, {"ok", "installed", 0}, {"missing", "failed", -1}} {
		helper := exec.Command(os.Args[0], "-test.run=^TestInstallerResult$")
		helper.Env = append(os.Environ(), "KL_OPKG_TEST="+tt.mode)
		if tt.mode == "missing" {
			helper = exec.Command(filepath.Join(p.RunDir, "missing"))
		}
		err := installPackage(p, ipk, helper, 0)
		if (err == nil) != (tt.code == 0) {
			t.Fatal(tt, err)
		}
		status := LastInstall(p)
		if status.State != tt.state || status.ExitCode != tt.code || status.ID != filepath.Base(ipk) {
			t.Fatal(tt, status)
		}
		b, err := os.ReadFile(filepath.Join(p.LogsDir(), "upgrade.log"))
		if err != nil || !strings.Contains(string(b), fmt.Sprintf("opkg exit=%d", tt.code)) {
			t.Fatal(string(b), err)
		}
		if tt.mode != "missing" && (!strings.Contains(string(b), "opkg output") || !strings.Contains(string(b), "opkg stderr")) {
			t.Fatal(string(b))
		}
	}
}
