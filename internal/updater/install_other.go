//go:build !linux

package updater

import (
	"errors"
	"os/exec"
)

func installerCommand(string) (*exec.Cmd, error) {
	return nil, errors.New("установка доступна только на Linux")
}

func RunInstaller(string) error {
	return errors.New("установка доступна только на Linux")
}
