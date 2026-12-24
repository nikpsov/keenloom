//go:build !linux

package keendnscloud

import "context"

func checkPrereqs() Prereqs {
	return Prereqs{IpsetBin: false, NetfilterReady: false}
}

func ensureKernelModules(context.Context) {}
