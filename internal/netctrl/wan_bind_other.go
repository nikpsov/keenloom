//go:build !linux

package netctrl

import "context"

func isLinuxOS() bool { return false }

func defaultIPRun(context.Context, string, ...string) error { return nil }

func defaultIPOutput(context.Context, string, ...string) (string, error) { return "", nil }

func defaultEnsureRPFilter(string) {}
