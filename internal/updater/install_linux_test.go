package updater

import (
	"errors"
	"io"
	"os"
	"slices"
	"testing"

	"github.com/nikpsov/keenloom/internal/config"
)

// Эмулируем выход родителя после запуска установщика. Блокировку должен
// удерживать дочерний процесс до конца установки.
func TestInheritedInstallerLock(t *testing.T) {
	if os.Getenv("KL_TEST_LOCK") == "1" {
		if _, err := io.Copy(io.Discard, os.Stdin); err != nil {
			t.Fatal(err)
		}
		return
	}
	p := config.Paths{RunDir: t.TempDir()}
	ipk := "/tmp/keenloom-update-42.ipk"
	cmd, err := installerAt(p, ipk)
	if err != nil {
		t.Fatal(err)
	}
	defer cmd.ExtraFiles[0].Close()
	if !slices.Equal(cmd.Args, []string{"/proc/self/exe", "-install-update", ipk}) || !cmd.SysProcAttr.Setsid {
		t.Fatal(cmd.Args)
	}
	cmd.Args = []string{cmd.Path, "-test.run=^TestInheritedInstallerLock$"}
	cmd.Env = append(os.Environ(), "KL_TEST_LOCK=1")
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	cmd.ExtraFiles[0].Close()
	if other, err := installerAt(p, ipk); !errors.Is(err, ErrBusy) {
		if other != nil {
			other.ExtraFiles[0].Close()
		}
		t.Errorf("overlapping install: %v", err)
	}
	in.Close()
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
	next, err := installerAt(p, ipk)
	if err != nil {
		t.Fatal(err)
	}
	next.ExtraFiles[0].Close()
}
