//go:build linux

package keendnscloud

import (
	"context"
	"errors"
	"syscall"
)

func resetCloudAgent(ctx context.Context) (int, error) {
	return resetCloudAgentWith(ctx, "/proc", func(pid int) error {
		if err := syscall.Kill(pid, syscall.SIGTERM); err != nil && !errors.Is(err, syscall.ESRCH) {
			return err
		}
		return nil
	})
}
