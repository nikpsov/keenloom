//go:build linux

package main

import (
	"bufio"
	"os"
	"runtime/debug"
	"strconv"
	"strings"
)

func configureRuntimeEnv() {
	// Приоритет бинарников Entware (/opt/bin, /opt/sbin) перед BusyBox прошивки.
	const entwarePrefix = "/opt/bin:/opt/sbin"
	curPath := os.Getenv("PATH")
	if !strings.HasPrefix(curPath, entwarePrefix) {
		if curPath == "" {
			_ = os.Setenv("PATH", entwarePrefix+":/bin:/sbin:/usr/bin:/usr/sbin")
		} else {
			_ = os.Setenv("PATH", entwarePrefix+":"+curPath)
		}
	}

	// CA-сертификаты Entware для HTTPS-запросов (VK/MAX API, GitHub Releases).
	if os.Getenv("SSL_CERT_FILE") == "" {
		const caPath = "/opt/etc/ssl/certs/ca-certificates.crt"
		if _, err := os.Stat(caPath); err == nil {
			_ = os.Setenv("SSL_CERT_FILE", caPath)
		}
	}

	// Адаптивный GC по общему объёму RAM роутера (не экспортируем в env, чтобы дочерние процессы управлялись отдельно).
	totalMB, _ := readSystemMemoryMB()
	switch {
	case totalMB > 0 && totalMB < 100:
		debug.SetGCPercent(50)
		debug.SetMemoryLimit(20 << 20)
	case totalMB >= 100 && totalMB < 200:
		debug.SetGCPercent(50)
		debug.SetMemoryLimit(32 << 20)
	case totalMB >= 200 && totalMB < 700:
		debug.SetGCPercent(100)
		debug.SetMemoryLimit(96 << 20)
	case totalMB >= 700:
		debug.SetGCPercent(100)
		debug.SetMemoryLimit(192 << 20)
	}
}

func readSystemMemoryMB() (totalMB, freeMB int) {
	f, err := os.Open("/proc/meminfo")
	if err != nil {
		return 0, 0
	}
	defer f.Close()

	var totalKB, availKB, freeKB int
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) < 2 {
			continue
		}
		val, err := strconv.Atoi(fields[1])
		if err != nil {
			continue
		}
		switch fields[0] {
		case "MemTotal:":
			totalKB = val
		case "MemAvailable:":
			availKB = val
		case "MemFree:":
			freeKB = val
		}
	}
	if availKB == 0 {
		availKB = freeKB
	}
	return totalKB / 1024, availKB / 1024
}
