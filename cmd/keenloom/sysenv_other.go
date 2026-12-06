//go:build !linux

package main

func configureRuntimeEnv() {}

func readSystemMemoryMB() (totalMB, freeMB int) {
	return 0, 0
}
