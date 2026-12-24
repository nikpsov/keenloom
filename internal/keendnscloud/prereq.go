package keendnscloud

import (
	"context"
	"os/exec"
)

// Prereqs описывает наличие системных требований для KeenDNS через туннель.
type Prereqs struct {
	IpsetBin       bool `json:"ipsetBin"`       // установлен ли пакет Entware ipset (/opt/sbin/ipset)
	NetfilterReady bool `json:"netfilterReady"` // доступен ли компонент KeeneticOS «Модули ядра подсистемы Netfilter»
}

// CheckPrereqs проверяет наличие утилиты ipset и ядерных модулей ip_set/xt_set.
func CheckPrereqs() Prereqs {
	return checkPrereqs()
}

// EnsureKernelModules подгружает модули ядра ip_set / ip_set_hash_net / xt_set на Linux, если они ещё не загружены.
func EnsureKernelModules(ctx context.Context) {
	ensureKernelModules(ctx)
}

func hasIpsetBinary() bool {
	bin := resolveBin("ipset")
	if bin != "ipset" {
		return true
	}
	_, err := exec.LookPath("ipset")
	return err == nil
}
