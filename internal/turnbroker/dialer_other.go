//go:build !linux

package turnbroker

import "syscall"

func bindSocketToDevice(string) func(string, string, syscall.RawConn) error {
	return nil
}
