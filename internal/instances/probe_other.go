//go:build !linux

package instances

import "syscall"

func probeSocketControl(string) func(string, string, syscall.RawConn) error {
	return nil
}
