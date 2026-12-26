package updater

import (
	"errors"
	"github.com/nikpsov/keenloom/internal/config"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
)

// Дескриптор наследуется оболочкой и держит блокировку даже при перезапуске панели.
func prepareInstaller(cmd *exec.Cmd) error {
	p := config.DefaultPaths()
	f, err := os.OpenFile(filepath.Join(p.RunDir, "upgrade.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	if err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return ErrBusy
		}
		return err
	}
	cmd.ExtraFiles = []*os.File{f}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	return nil
}
