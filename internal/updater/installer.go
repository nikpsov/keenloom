package updater

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/nikpsov/keenloom/internal/config"
)

// InstallStatus хранится в tmpfs, чтобы пережить замену работающей службы.
type InstallStatus struct {
	ID       string `json:"id"`
	State    string `json:"state"`
	ExitCode int    `json:"exitCode"`
}

func (s InstallStatus) save(p config.Paths) error {
	data, err := json.Marshal(s)
	if err != nil {
		return err
	}
	return config.WriteFileAtomic(filepath.Join(p.RunDir, "upgrade.status"), data, 0600)
}

func LastInstall(p config.Paths) InstallStatus {
	var status InstallStatus
	if b, err := os.ReadFile(filepath.Join(p.RunDir, "upgrade.status")); err == nil {
		if json.Unmarshal(b, &status) != nil {
			return InstallStatus{}
		}
	}
	return status
}

// На Keenetic системный /bin/sh -c может терять позиционные аргументы.
func opkgCommand(ipk string) *exec.Cmd {
	return exec.Command("/opt/bin/opkg", "install", "--force-reinstall", "--force-downgrade", ipk)
}

func installPackage(p config.Paths, ipk string, cmd *exec.Cmd, delay time.Duration) error {
	status := InstallStatus{ID: filepath.Base(ipk), State: "installing", ExitCode: -1}
	f, err := os.OpenFile(filepath.Join(p.LogsDir(), "upgrade.log"), os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0600)
	if err != nil {
		status.State = "log-error"
		if e := status.save(p); e != nil {
			return e
		}
		return err
	}
	defer f.Close()
	fmt.Fprintf(f, "%s installing %s\n", time.Now().UTC().Format(time.RFC3339), status.ID)
	if err := status.save(p); err != nil {
		fmt.Fprintln(f, err)
		return err
	}
	// Даём HTTP-обработчику отправить ответ до остановки старой службы.
	time.Sleep(delay)
	cmd.Stdout, cmd.Stderr = f, f
	err = cmd.Run()
	if cmd.ProcessState != nil {
		status.ExitCode = cmd.ProcessState.ExitCode()
	}
	status.State = "installed"
	if err != nil {
		status.State = "failed"
		fmt.Fprintln(f, err)
	}
	fmt.Fprintf(f, "%s opkg exit=%d\n", time.Now().UTC().Format(time.RFC3339), status.ExitCode)
	if e := status.save(p); e != nil {
		return e
	}
	return err
}
