package updater

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"

	"github.com/nikpsov/keenloom/internal/config"
)

// Дескриптор наследуется установщиком Go и держит блокировку даже при перезапуске панели.
func installerCommand(ipk string) (*exec.Cmd, error) {
	return installerAt(config.DefaultPaths(), ipk)
}

func installerAt(p config.Paths, ipk string) (*exec.Cmd, error) {
	cmd := exec.Command("/proc/self/exe", "-install-update", ipk)
	f, err := os.OpenFile(filepath.Join(p.RunDir, "upgrade.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, ErrBusy
		}
		return nil, err
	}
	cmd.ExtraFiles = []*os.File{f}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	return cmd, nil
}

// RunInstaller работает независимо от демона, который opkg остановит при замене пакета.
func RunInstaller(ipk string) error {
	p := config.DefaultPaths()
	match, _ := filepath.Match("/tmp/keenloom-update-*.ipk", ipk)
	if !match {
		return errors.New("неверный путь пакета")
	}
	// Проверяем дескриптор, переданный через ExtraFiles.
	lock := os.NewFile(3, "upgrade.lock")
	if lock == nil {
		return errors.New("нет дескриптора блокировки")
	}
	defer lock.Close()
	actual, err := lock.Stat()
	if err != nil {
		return err
	}
	expected, err := os.Stat(filepath.Join(p.RunDir, "upgrade.lock"))
	if err != nil || !os.SameFile(actual, expected) {
		return errors.New("неверный дескриптор блокировки")
	}
	if err := syscall.Flock(3, syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return err
	}
	syscall.CloseOnExec(3) // opkg и новый демон не должны удерживать блокировку.
	defer os.Remove(ipk)
	return installPackage(p, ipk, opkgCommand(ipk), time.Second)
}
