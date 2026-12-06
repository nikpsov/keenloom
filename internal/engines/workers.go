package engines

import (
	"runtime"
	"strings"
)

const (
	WorkersGroupSize = 9
	MinWorkers       = 9
	MaxWorkers       = 72
)

// DefaultWorkers возвращает оптимальное число потоков (-n) клиента по архитектуре
// роутера на основе замеров на реальном железе Keenetic:
//   - mips / mipsel: 9 (софтовое шифрование упирается в CPU раньше канала; 27 потоков
//     роняют скорость с ~18 Мбит/с до ~10-15 Мбит/с при загрузке CPU до 90%).
//   - arm64 / aarch64 (и x86_64): 27 (аппаратное шифрование AES/NEON позволяет
//     реально раскрыть полосу до 30+ Мбит/с).
//
// Все значения кратны 9 (workersPerGroup = 9 в клиентах MRTT/WDTT).
func DefaultWorkers(arch string) int {
	a := strings.ToLower(strings.TrimSpace(arch))
	if a == "" {
		a = runtime.GOARCH
	}
	switch {
	case strings.HasPrefix(a, "mips"):
		return 9
	default:
		return 27
	}
}

// NormalizeWorkers приводит число потоков к допустимому кратному 9 значению [9..72].
// При n <= 0 возвращает дефолт для указанной архитектуры.
func NormalizeWorkers(n int, arch string) int {
	if n <= 0 {
		return DefaultWorkers(arch)
	}
	if n < MinWorkers {
		return MinWorkers
	}
	if n > MaxWorkers {
		return MaxWorkers
	}
	return (n / WorkersGroupSize) * WorkersGroupSize
}
