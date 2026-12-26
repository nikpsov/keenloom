//go:build linux

package netctrl

import (
	"bytes"
	"context"
	"fmt"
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
