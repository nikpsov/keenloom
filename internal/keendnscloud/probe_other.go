//go:build !linux

package keendnscloud

import "syscall"

func probeSocketControl(string, uint32) func(string, string, syscall.RawConn) error {
	return nil
}
