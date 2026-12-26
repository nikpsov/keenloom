//go:build linux

package netctrl

import (
	"bytes"
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

func isLinuxOS() bool { return true }

func resolveIPBin(name string) string {
	for _, dir := range []string{"/opt/sbin", "/opt/bin", "/usr/sbin", "/sbin"} {
		cand := filepath.Join(dir, name)
		if st, err := os.Stat(cand); err == nil && !st.IsDir() {
			return cand
		}
	}
	return name
}

func defaultIPRun(ctx context.Context, name string, args ...string) error {
	cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, resolveIPBin(name), args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return fmt.Errorf("%s: %s (%w)", name, msg, err)
		}
		return err
	}
	return nil
}

func defaultIPOutput(ctx context.Context, name string, args ...string) (string, error) {
	cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(cctx, resolveIPBin(name), args...).Output()
	return string(out), err
}

// defaultResolveLinuxIface проверяет существование netdev по имени, а если NDMS вернул
// логическое имя (например UsbQmi0), находит реальный Linux-интерфейс (wwan0/rmnet0/qmi_br0) по IPv4.
func defaultResolveLinuxIface(sysName, ipAddr string) string {
	sysName = strings.TrimSpace(sysName)
	if sysName != "" {
		if _, err := net.InterfaceByName(sysName); err == nil {
			return sysName
		}
	}
	targetIP := net.ParseIP(strings.TrimSpace(ipAddr)).To4()
	if targetIP == nil {
		return sysName
	}
	ifaces, err := net.Interfaces()
	if err != nil {
		return sysName
	}
	for _, iface := range ifaces {
		if iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			ipNet, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			if v4 := ipNet.IP.To4(); v4 != nil && v4.Equal(targetIP) {
				return iface.Name
			}
		}
	}
	return sysName
}

// defaultEnsureRPFilter переводит rp_filter с strict (1) на loose (2), чтобы входящие
// ответы на модеме не отбрасывались, когда default в таблице main указывает на OpkgTunN.
func defaultEnsureRPFilter(iface string) {
	if !ValidLinuxIface(iface) {
		return
	}
	p := filepath.Join("/proc/sys/net/ipv4/conf", iface, "rp_filter")
	raw, err := os.ReadFile(p)
	if err != nil {
		return
	}
	if strings.TrimSpace(string(raw)) == "1" {
		_ = os.WriteFile(p, []byte("2\n"), 0o644)
	}
}
