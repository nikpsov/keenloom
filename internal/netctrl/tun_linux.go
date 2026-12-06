//go:build linux

package netctrl

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"
)

const (
	tunSetIFF = 0x400454ca
	iffTun    = 0x0001
	iffNoPI   = 0x1000
)

type ifReq struct {
	Name  [16]byte
	Flags uint16
	_     [22]byte
}

// OpenTUN открывает существующий (или создаёт новый) TUN-интерфейс через /dev/net/tun.
func OpenTUN(ifaceName string) (*os.File, error) {
	if len(ifaceName) == 0 || len(ifaceName) >= 16 {
		return nil, fmt.Errorf("invalid tun iface name %q", ifaceName)
	}
	f, err := os.OpenFile("/dev/net/tun", os.O_RDWR, 0)
	if err != nil {
		return nil, fmt.Errorf("open /dev/net/tun: %w", err)
	}
	var req ifReq
	copy(req.Name[:], ifaceName)
	req.Flags = iffTun | iffNoPI

	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), uintptr(tunSetIFF), uintptr(unsafe.Pointer(&req)))
	if errno != 0 {
		_ = f.Close()
		return nil, fmt.Errorf("ioctl TUNSETIFF %s: %w", ifaceName, errno)
	}
	return f, nil
}

// IsTUNHeld проверяет через /proc/*/fdinfo/*, занят ли указанный TUN-интерфейс другим процессом.
func IsTUNHeld(ifaceName string) bool {
	if ifaceName == "" {
		return false
	}
	want := "iff:\t" + ifaceName
	pids, err := filepath.Glob("/proc/[0-9]*/fd/*")
	if err != nil {
		return false
	}
	myPID := fmt.Sprintf("/proc/%d/", os.Getpid())
	for _, fdPath := range pids {
		if strings.HasPrefix(fdPath, myPID) {
			continue
		}
		target, err := os.Readlink(fdPath)
		if err != nil || target != "/dev/net/tun" {
			continue
		}
		infoPath := strings.Replace(fdPath, "/fd/", "/fdinfo/", 1)
		raw, err := os.ReadFile(infoPath)
		if err != nil {
			continue
		}
		if strings.Contains(string(raw), want) {
			return true
		}
	}
	return false
}
