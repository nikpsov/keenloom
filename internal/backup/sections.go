package backup

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

const (
	coresTarPrefix  = "_cores/"
	binaryTarRel    = "_binary/keenloom"
)

type sectionSpec struct {
	ID            string
	Label         string
	Description   string
	HasSecrets    bool
	ArchDependent bool
	ModuleID      string
	Files         []string // относительные пути внутри DataDir
	Dirs          []string // относительные директории внутри DataDir (рекурсивно)
}

var allSections = []sectionSpec{
	{
		ID:          SectionCore,
		Label:       "Основные настройки",
		Description: "Порт веб-панели, канал обновлений и список включённых компонентов.",
		HasSecrets:  false,
		Files:       []string{"settings.json", "components.json"},
	},
	{
		ID:          SectionVKTurnInstances,
		Label:       "VK TURN: подключения и серверы",
		Description: "Все настроенные клиенты, серверы, пользователи, сертификаты и ключи подключений.",
		HasSecrets:  true,
		ModuleID:    "vk-turn",
		Files:       []string{"modules/vk-turn/instances.json"},
		Dirs:        []string{"modules/vk-turn/state"},
	},
	{
		ID:          SectionVKTurnAccounts,
		Label:       "VK TURN: аккаунты (VK / MAX)",
		Description: "Сохранённые учётные записи VK и MAX вместе с ключом их расшифровки.",
		HasSecrets:  true,
		ModuleID:    "vk-turn",
		Files:       []string{"modules/vk-turn/vault.key"},
		Dirs:        []string{"modules/vk-turn/accounts"},
	},
	{
		ID:          SectionHub,
		Label:       "Хаб (объединение роутеров)",
		Description: "Режим Хаба или Узла, список подключённых роутеров, подсети, ключи WireGuard и сертификат безопасности.",
		HasSecrets:  true,
		ModuleID:    "hub",
		Files:       []string{"modules/hub/config.json"},
		Dirs:        []string{"modules/hub/state"},
	},
	{
		ID:          SectionRouting,
		Label:       "Маршрутизация",
		Description: "Правила маршрутизации, VPN-подписки, подключения, группы и настройки DNS (без кэша списков и бинарников).",
		HasSecrets:  true,
		ModuleID:    "routing",
		Files:       []string{"modules/routing/config.json"},
	},
	{
		ID:            SectionCores,
		Label:         "Ядра протоколов (MRTT / qWDTT / sing-box)",
		Description:   "Установленные файлы ядер протоколов — позволит восстановить их без повторной загрузки из интернета.",
		HasSecrets:    false,
		ArchDependent: true,
	},
	{
		ID:            SectionBinary,
		Label:         "Сама программа keenloom",
		Description:   "Текущая версия программы keenloom — позволит вернуть прежнюю версию панели при откате.",
		HasSecrets:    false,
		ArchDependent: true,
	},
}

func configOnlySectionIDs() []string {
	var out []string
	for _, s := range allSections {
		if !s.ArchDependent {
			out = append(out, s.ID)
		}
	}
	return out
}

func findSectionSpec(id string) (sectionSpec, bool) {
	for _, s := range allSections {
		if s.ID == id {
			return s, true
		}
	}
	return sectionSpec{}, false
}

// DescribeSections сканирует DataDir, CoresDir и BinaryPath и возвращает список всех секций со статистикой.
func (m *Manager) DescribeSections() []SectionInfo {
	out := make([]SectionInfo, 0, len(allSections))
	for _, spec := range allSections {
		files := m.collectSectionFiles(spec)
		var totalSize int64
		for _, f := range files {
			totalSize += f.size
		}
		info := SectionInfo{
			ID:            spec.ID,
			Label:         spec.Label,
			Description:   spec.Description,
			Summary:       m.summarizeSection(spec.ID),
			HasSecrets:    spec.HasSecrets,
			ArchDependent: spec.ArchDependent,
			HasData:       len(files) > 0,
			FileCount:     len(files),
			SizeBytes:     totalSize,
			ModuleID:      spec.ModuleID,
		}
		out = append(out, info)
	}
	return out
}

type diskFile struct {
	relPath   string // slash-separated path inside files/ (DataDir-relative, _cores/..., or _binary/keenloom)
	absPath   string
	sectionID string
	size      int64
	mode      uint32
}

func (m *Manager) collectSectionFiles(spec sectionSpec) []diskFile {
	seen := make(map[string]struct{})
	var out []diskFile

	addRegular := func(rel, abs string, info os.FileInfo) {
		rel = filepath.ToSlash(filepath.Clean(rel))
		if rel == "." || strings.HasPrefix(rel, "..") || strings.HasPrefix(rel, "/") {
			return
		}
		if _, dup := seen[rel]; dup {
			return
		}
		seen[rel] = struct{}{}
		out = append(out, diskFile{
			relPath:   rel,
			absPath:   abs,
			sectionID: spec.ID,
			size:      info.Size(),
			mode:      uint32(info.Mode().Perm()),
		})
	}

	switch spec.ID {
	case SectionBinary:
		if m.binaryPath != "" {
			if info, err := os.Stat(m.binaryPath); err == nil && info.Mode().IsRegular() && info.Size() > 0 {
				addRegular(binaryTarRel, m.binaryPath, info)
			}
		}
		return out

	case SectionCores:
		if m.coresDir != "" {
			_ = filepath.WalkDir(m.coresDir, func(path string, d fs.DirEntry, err error) error {
				if err != nil {
					return nil
				}
				if d.IsDir() {
					// Пропускаем временные staging-каталоги установки ядер.
					if strings.HasPrefix(d.Name(), ".") {
						return filepath.SkipDir
					}
					return nil
				}
				if strings.HasPrefix(d.Name(), ".") || d.Type()&os.ModeSymlink != 0 {
					return nil
				}
				info, serr := d.Info()
				if serr != nil || !info.Mode().IsRegular() {
					return nil
				}
				rel, rerr := filepath.Rel(m.coresDir, path)
				if rerr != nil {
					return nil
				}
				addRegular(coresTarPrefix+filepath.ToSlash(rel), path, info)
				return nil
			})
		}
		sort.Slice(out, func(i, j int) bool { return out[i].relPath < out[j].relPath })
		return out
	}

	for _, rel := range spec.Files {
		abs := filepath.Join(m.paths.DataDir, filepath.FromSlash(rel))
		info, err := os.Lstat(abs)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		addRegular(rel, abs, info)
	}

	for _, relDir := range spec.Dirs {
		absDir := filepath.Join(m.paths.DataDir, filepath.FromSlash(relDir))
		_ = filepath.WalkDir(absDir, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if d.IsDir() {
				return nil
			}
			if d.Type()&os.ModeSymlink != 0 {
				return nil
			}
			info, serr := d.Info()
			if serr != nil || !info.Mode().IsRegular() {
				return nil
			}
			rel, rerr := filepath.Rel(m.paths.DataDir, path)
			if rerr != nil {
				return nil
			}
			addRegular(rel, path, info)
			return nil
		})
	}

	sort.Slice(out, func(i, j int) bool { return out[i].relPath < out[j].relPath })
	return out
}

func (m *Manager) resolveTargetPath(relPath string) (string, error) {
	clean := filepath.ToSlash(filepath.Clean(relPath))
	if clean == "." || strings.HasPrefix(clean, "..") || strings.HasPrefix(clean, "/") {
		return "", fmt.Errorf("некорректный целевой путь: %q", relPath)
	}
	if clean == binaryTarRel {
		if m.binaryPath == "" {
			return "", fmt.Errorf("путь к бинарнику keenloom не настроен на этой системе")
		}
		return m.binaryPath, nil
	}
	if strings.HasPrefix(clean, coresTarPrefix) {
		if m.coresDir == "" {
			return "", fmt.Errorf("каталог протокольных ядер не настроен на этой системе")
		}
		sub := strings.TrimPrefix(clean, coresTarPrefix)
		if sub == "" || strings.HasPrefix(sub, "..") || strings.HasPrefix(sub, "/") {
			return "", fmt.Errorf("некорректный путь ядра: %q", relPath)
		}
		return filepath.Join(m.coresDir, filepath.FromSlash(sub)), nil
	}
	return filepath.Join(m.paths.DataDir, filepath.FromSlash(clean)), nil
}

func (m *Manager) summarizeSection(sectionID string) string {
	switch sectionID {
	case SectionCore:
		var parts []string
		if raw, err := os.ReadFile(m.paths.SettingsFile()); err == nil {
			var s struct {
				ListenPort int `json:"listenPort"`
			}
			if json.Unmarshal(raw, &s) == nil && s.ListenPort > 0 {
				parts = append(parts, fmt.Sprintf("порт %d", s.ListenPort))
			}
		}
		if raw, err := os.ReadFile(m.paths.ComponentsFile()); err == nil {
			var comps map[string]struct {
				Installed bool `json:"installed"`
				Enabled   bool `json:"enabled"`
			}
			if json.Unmarshal(raw, &comps) == nil {
				active := 0
				for _, c := range comps {
					if c.Installed && c.Enabled {
						active++
					}
				}
				if active > 0 {
					parts = append(parts, fmt.Sprintf("активных компонентов: %d", active))
				}
			}
		}
		return strings.Join(parts, " · ")

	case SectionVKTurnInstances:
		raw, err := os.ReadFile(filepath.Join(m.paths.ModuleDir("vk-turn"), "instances.json"))
		if err != nil {
			return ""
		}
		var list []struct {
			Role string `json:"role"`
		}
		if json.Unmarshal(raw, &list) != nil || len(list) == 0 {
			return ""
		}
		clients, servers := 0, 0
		for _, it := range list {
			if it.Role == "server" {
				servers++
			} else {
				clients++
			}
		}
		var parts []string
		if clients > 0 {
			parts = append(parts, fmt.Sprintf("клиентов: %d", clients))
		}
		if servers > 0 {
			parts = append(parts, fmt.Sprintf("серверов: %d", servers))
		}
		return strings.Join(parts, " · ")

	case SectionVKTurnAccounts:
		raw, err := os.ReadFile(filepath.Join(m.paths.ModuleDir("vk-turn"), "accounts", "index.json"))
		if err != nil {
			return ""
		}
		var list []json.RawMessage
		if json.Unmarshal(raw, &list) != nil || len(list) == 0 {
			return ""
		}
		return fmt.Sprintf("аккаунтов: %d", len(list))

	case SectionHub:
		raw, err := os.ReadFile(filepath.Join(m.paths.ModuleDir("hub"), "config.json"))
		if err != nil {
			return ""
		}
		var cfg struct {
			Role string `json:"role"`
			Hub  *struct {
				Nodes []json.RawMessage `json:"nodes"`
			} `json:"hub"`
		}
		if json.Unmarshal(raw, &cfg) != nil || cfg.Role == "" {
			return ""
		}
		switch cfg.Role {
		case "hub":
			nodes := 0
			if cfg.Hub != nil {
				nodes = len(cfg.Hub.Nodes)
			}
			return fmt.Sprintf("роль: Хаб · узлов: %d", nodes)
		case "spoke":
			return "роль: Узел (Spoke)"
		default:
			return fmt.Sprintf("роль: %s", cfg.Role)
		}

	case SectionRouting:
		raw, err := os.ReadFile(filepath.Join(m.paths.ModuleDir("routing"), "config.json"))
		if err != nil {
			return ""
		}
		var cfg struct {
			Rules         []json.RawMessage `json:"rules"`
			Subscriptions []json.RawMessage `json:"subscriptions"`
			Connections   []json.RawMessage `json:"connections"`
			Groups        []json.RawMessage `json:"groups"`
		}
		if json.Unmarshal(raw, &cfg) != nil {
			return ""
		}
		var parts []string
		if len(cfg.Rules) > 0 {
			parts = append(parts, fmt.Sprintf("правил: %d", len(cfg.Rules)))
		}
		if len(cfg.Subscriptions) > 0 {
			parts = append(parts, fmt.Sprintf("подписок: %d", len(cfg.Subscriptions)))
		}
		if len(cfg.Connections) > 0 {
			parts = append(parts, fmt.Sprintf("подключений: %d", len(cfg.Connections)))
		}
		if len(cfg.Groups) > 0 {
			parts = append(parts, fmt.Sprintf("групп: %d", len(cfg.Groups)))
		}
		return strings.Join(parts, " · ")

	case SectionCores:
		if m.env != nil {
			cores := m.env.InstalledCores()
			if len(cores) > 0 {
				var parts []string
				for _, c := range cores {
					v := c.Version
					if v == "" {
						v = "local"
					}
					parts = append(parts, fmt.Sprintf("%s %s", strings.ToUpper(c.Engine), v))
				}
				return strings.Join(parts, " · ")
			}
		}
		if m.coresDir != "" {
			if entries, err := os.ReadDir(m.coresDir); err == nil {
				var engines []string
				for _, e := range entries {
					if e.IsDir() && !strings.HasPrefix(e.Name(), ".") {
						engines = append(engines, strings.ToUpper(e.Name()))
					}
				}
				if len(engines) > 0 {
					sort.Strings(engines)
					return strings.Join(engines, " · ")
				}
			}
		}
		return ""

	case SectionBinary:
		if m.env != nil {
			meta := m.env.AppMeta()
			if meta.Version != "" {
				if meta.Arch != "" {
					return fmt.Sprintf("версия %s (%s)", meta.Version, meta.Arch)
				}
				return fmt.Sprintf("версия %s", meta.Version)
			}
		}
		return ""
	}
	return ""
}

// fileBelongsToSection проверяет, что относительный путь (slash-separated) допустим для указанной секции.
func fileBelongsToSection(relPath string, spec sectionSpec) bool {
	relPath = filepath.ToSlash(filepath.Clean(relPath))
	if relPath == "." || strings.HasPrefix(relPath, "..") || strings.HasPrefix(relPath, "/") {
		return false
	}
	switch spec.ID {
	case SectionBinary:
		return relPath == binaryTarRel
	case SectionCores:
		return strings.HasPrefix(relPath, coresTarPrefix) && len(relPath) > len(coresTarPrefix)
	}
	for _, f := range spec.Files {
		if relPath == f {
			return true
		}
	}
	for _, d := range spec.Dirs {
		prefix := strings.TrimSuffix(d, "/") + "/"
		if strings.HasPrefix(relPath, prefix) {
			return true
		}
	}
	return false
}
