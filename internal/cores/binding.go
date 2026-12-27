package cores

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// WANBinding описывает возможности установленного клиента независимо от каталога.
type WANBinding struct {
	Supported bool   `json:"supported"`
	Minimum   string `json:"minimum"`
}

var klVersion = regexp.MustCompile(`^v?([0-9]+)\.([0-9]+)\.([0-9]+)-kl([0-9]+)$`)

func bindingVersion(v string) ([4]int, bool) {
	var out [4]int
	parts := klVersion.FindStringSubmatch(strings.TrimSpace(v))
	if parts == nil {
		return out, false
	}
	for i, s := range parts[1:] {
		n, err := strconv.Atoi(s)
		if err != nil {
			return out, false
		}
		out[i] = n
	}
	return out, true
}

func wanBinding(engine string, meta InstalledMeta, installed bool) WANBinding {
	var b WANBinding
	switch engine {
	case "qwdtt":
		b.Minimum = "1.5.1-kl9"
	case "mrtt":
		b.Minimum = "1.8.0-kl7"
	default:
		return b
	}
	if !installed || (meta.Engine != "" && meta.Engine != engine) {
		return b
	}
	have, ok := bindingVersion(meta.Version)
	if !ok {
		return b
	}
	need, _ := bindingVersion(b.Minimum)
	for i, n := range need {
		if have[i] != n {
			b.Supported = have[i] > n
			return b
		}
	}
	b.Supported = true
	return b
}

// RequireWANBinding повторно проверяет файлы при запуске после возможной смены ядра.
func RequireWANBinding(engine, bin string) error {
	if !supported(engine) || bin == "" {
		return fmt.Errorf("не удалось определить клиентское ядро для выбора подключения")
	}
	meta, err := readMetaFile(filepath.Join(filepath.Dir(bin), "meta.json"))
	info, statErr := os.Stat(bin)
	installed := err == nil && statErr == nil && info.Mode().IsRegular() && info.Size() > 0
	b := wanBinding(engine, meta, installed)
	if b.Supported {
		return nil
	}
	return fmt.Errorf("для выбора подключения установите клиентское ядро %s %s или новее в «Настройки → Компоненты» или выберите «Авто (системный маршрут)»", strings.ToUpper(engine), b.Minimum)
}
