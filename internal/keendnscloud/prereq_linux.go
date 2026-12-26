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
	// Встроенная или уже загруженная поддержка `-m set` видна в /proc/net/ip_tables_matches.
	if raw, err := os.ReadFile("/proc/net/ip_tables_matches"); err == nil {
		if hasLine(string(raw), "set") {
			return true
		}
	}
	if _, err := os.Stat("/sys/module/xt_set"); err == nil {
		return true
	}
	if raw, err := os.ReadFile("/proc/modules"); err == nil {
		if strings.Contains(string(raw), "xt_set ") {
			return true
		}
	}
	kver := kernelRelease()
	if kver == "" {
		return false
	}
	// На KeeneticOS/Netcraze 5.x ip_set / ip_set_hash_net могут быть встроены в ядро (=y),
	// а xt_set.ko лежать в /lib/modules/<kver>/ или подкаталогах. Наличие xt_set.ko гарантирует поддержку.
	return findModuleKO(kver, "xt_set") != ""
}

func hasLine(content, want string) bool {
	for _, line := range strings.Split(content, "\n") {
		if strings.TrimSpace(line) == want {
			return true
		}
	}
	return false
}

func findModuleKO(kver, mod string) string {
	base := filepath.Join("/lib/modules", kver)
	direct := filepath.Join(base, mod+".ko")
	if _, err := os.Stat(direct); err == nil {
		return direct
	}
	target := mod + ".ko"
	found := ""
	_ = filepath.WalkDir(base, func(path string, d os.DirEntry, err error) error {
		if err != nil || found != "" {
			return nil
		}
		if !d.IsDir() && d.Name() == target {
			found = path
			return filepath.SkipAll
		}
		return nil
	})
	return found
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
		ko := findModuleKO(kver, mod)
		if ko == "" {
			continue
		}
		cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		_ = exec.CommandContext(cctx, "insmod", ko).Run()
		cancel()
	}
}
