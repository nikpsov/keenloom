//go:build linux

package keendnscloud

import "syscall"

func probeSocketControl(iface string, mark uint32) func(string, string, syscall.RawConn) error {
	return func(_, _ string, conn syscall.RawConn) error {
		var sockErr error
		if err := conn.Control(func(fd uintptr) {
			if mark != 0 {
				if err := syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_MARK, int(mark)); err != nil {
					sockErr = err
					return
				}
			}
			if iface != "" {
				if err := syscall.SetsockoptString(int(fd), syscall.SOL_SOCKET, syscall.SO_BINDTODEVICE, iface); err != nil {
					sockErr = err
					return
				}
			}
		}); err != nil {
			return err
		}
		return sockErr
	}
}
