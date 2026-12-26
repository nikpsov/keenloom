//go:build !linux

package updater

import (
	"errors"
	"os/exec"
)

func prepareInstaller(*exec.Cmd) error {
	return errors.New("установка доступна только на Linux")
}
