//go:build linux

package keendnscloud

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

var requiredKernelModules = []string{"ip_set", "ip_set_hash_net", "xt_set"}

func kernelRelease() string {
	var u syscall.Utsname
	if err := syscall.Uname(&u); err != nil {
		return ""
	}
	b := make([]byte, 0, len(u.Release))
	for _, c := range u.Release {
		if c == 0 {
			break
		}
		b = append(b, byte(c))
	}
	return strings.TrimSpace(string(b))
}

func checkPrereqs() Prereqs {
	return Prereqs{
		IpsetBin:       hasIpsetBinary(),
		NetfilterReady: hasNetfilterSetSupport(),
	}
}

func hasNetfilterSetSupport() bool {
	if _, err := os.Stat("/sys/module/xt_set"); err == nil {
		return true
	}
	if raw, err := os.ReadFile("/proc/modules"); err == nil {
		s := string(raw)
		if strings.Contains(s, "xt_set ") && strings.Contains(s, "ip_set ") {
			return true
		}
	}
	kver := kernelRelease()
	if kver == "" {
		return false
	}
	for _, mod := range requiredKernelModules {
		if _, err := os.Stat(filepath.Join("/lib/modules", kver, mod+".ko")); err != nil {
			return false
		}
	}
	return true
}

func ensureKernelModules(ctx context.Context) {
	kver := kernelRelease()
	if kver == "" {
		return
	}
	loaded := ""
	if raw, err := os.ReadFile("/proc/modules"); err == nil {
		loaded = string(raw)
	}
	for _, mod := range requiredKernelModules {
		if strings.Contains(loaded, mod+" ") {
			continue
		}
		ko := filepath.Join("/lib/modules", kver, mod+".ko")
		if _, err := os.Stat(ko); err != nil {
			continue
		}
		cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		_ = exec.CommandContext(cctx, "insmod", ko).Run()
		cancel()
	}
}
