// Package backup реализует выборочное резервное копирование, двухфазное восстановление
// и автоматические pre-update снапшоты (retention = 2) для keenloom.
package backup

import (
	"context"
	"sync"
	"time"

	"github.com/nikpsov/keenloom/internal/config"
	"github.com/nikpsov/keenloom/internal/diskspace"
)

const (
	FormatVersion           = 1
	MaxArchiveBytes         = 48 << 20  // 48 МиБ для сжатого .tar.gz (включая бинарник и ядра)
	MaxExtractedBytes       = 128 << 20 // 128 МиБ суммарно после распаковки (защита от zip/tar-бомб)
	MaxFiles                = 1024
	SnapshotRetention       = 2
	StagingTTL              = 10 * time.Minute
	CLIDedupeWindow         = 2 * time.Minute
	MinFreeBytesForBinaries = 40 << 20 // 40 МиБ свободного места для включения бинарников в авто-снапшот
)

const (
	SectionCore            = "core"
	SectionVKTurnInstances = "vkturn.instances"
	SectionVKTurnAccounts  = "vkturn.accounts"
	SectionHub             = "hub"
	SectionRouting         = "routing"
	SectionCores           = "cores"
	SectionBinary          = "binary"
)

const (
	KindManual       = "manual"
	KindPreUpdate    = "pre-update"
	KindPreUpdateCLI = "pre-update-cli"
)

// SectionInfo описывает логическую секцию бэкапа для UI и manifest.json.
type SectionInfo struct {
	ID                 string `json:"id"`
	Label              string `json:"label"`
	Description        string `json:"description"`
	Summary            string `json:"summary,omitempty"`
	HasSecrets         bool   `json:"hasSecrets"`
	ArchDependent      bool   `json:"archDependent,omitempty"`
	IncompatibleReason string `json:"incompatibleReason,omitempty"`
	HasData            bool   `json:"hasData"`
	FileCount          int    `json:"fileCount"`
	SizeBytes          int64  `json:"sizeBytes"`
	ModuleID           string `json:"moduleId,omitempty"`
}

// AppMeta фиксирует метаданные окружения на момент создания бэкапа.
type AppMeta struct {
	Version     string `json:"version"`
	Commit      string `json:"commit,omitempty"`
	Branch      string `json:"branch,omitempty"`
	Arch        string `json:"arch,omitempty"`
	RouterModel string `json:"routerModel,omitempty"`
	KeeneticOS  string `json:"keeneticOs,omitempty"`
}

// UpdateMeta хранит контекст обновления для авто-снапшотов.
type UpdateMeta struct {
	TargetVersion string `json:"targetVersion,omitempty"`
	TargetBranch  string `json:"targetBranch,omitempty"`
	Source        string `json:"source,omitempty"`
}

// CoreRef — справочная запись об установленном протокольном ядре.
type CoreRef struct {
	Engine  string `json:"engine"`
	Version string `json:"version,omitempty"`
}

// FileEntry описывает один файл внутри секции архива с его SHA-256.
type FileEntry struct {
	Path      string `json:"path"`
	SectionID string `json:"sectionId"`
	Size      int64  `json:"size"`
	Mode      uint32 `json:"mode"`
	SHA256    string `json:"sha256"`
}

// Manifest — корневой manifest.json внутри каждого архива бэкапа/снапшота.
type Manifest struct {
	FormatVersion int           `json:"formatVersion"`
	CreatedAt     time.Time     `json:"createdAt"`
	Kind          string        `json:"kind"`
	App           AppMeta       `json:"app"`
	UpdateMeta    *UpdateMeta   `json:"updateMeta,omitempty"`
	Cores         []CoreRef     `json:"cores,omitempty"`
	Sections      []SectionInfo `json:"sections"`
	Files         []FileEntry   `json:"files"`
}

// SnapshotMeta — краткая запись об автоматическом снапшоте в snapshots/index.json.
type SnapshotMeta struct {
	ID               string        `json:"id"`
	Filename         string        `json:"filename"`
	CreatedAt        time.Time     `json:"createdAt"`
	Kind             string        `json:"kind"`
	FromVersion      string        `json:"fromVersion"`
	FromCommit       string        `json:"fromCommit,omitempty"`
	FromBranch       string        `json:"fromBranch,omitempty"`
	TargetVersion    string        `json:"targetVersion,omitempty"`
	TargetBranch     string        `json:"targetBranch,omitempty"`
	SizeBytes        int64         `json:"sizeBytes"`
	SHA256           string        `json:"sha256"`
	IncludesBinaries bool          `json:"includesBinaries"`
	Note             string        `json:"note,omitempty"`
	Sections         []SectionInfo `json:"sections"`
}

// InspectResult возвращается на этапе проверки загруженного бэкапа (фаза 1).
type InspectResult struct {
	StagingToken string        `json:"stagingToken"`
	Manifest     Manifest      `json:"manifest"`
	Sections     []SectionInfo `json:"sections"`
	Warnings     []string      `json:"warnings,omitempty"`
}

// RestoreResult возвращается после применения бэкапа или снапшота (фаза 2).
type RestoreResult struct {
	Restored         bool     `json:"restored"`
	RestoredSections []string `json:"restoredSections"`
	RestartRequired  bool     `json:"restartRequired"`
	AutoRestarted    bool     `json:"autoRestarted"`
	NewListenPort    int      `json:"newListenPort,omitempty"`
	Warnings         []string `json:"warnings,omitempty"`
	Message          string   `json:"message"`
}

// EnvironmentProvider возвращает актуальные метаданные роутера, ядер и текущей настройки порта.
type EnvironmentProvider interface {
	AppMeta() AppMeta
	InstalledCores() []CoreRef
	CurrentListenPort() int
}

// Options задаёт зависимости Manager.
type Options struct {
	Paths         config.Paths
	CoresDir      string                          // каталог протокольных ядер (/opt/lib/keenloom/cores)
	BinaryPath    string                          // путь к бинарнику keenloom (/opt/bin/keenloom)
	Env           EnvironmentProvider             // метаданные окружения
	BeforeRestore func(ctx context.Context)       // вызывается перед подменой файлов (остановка модулей)
	StagingDir    string                          // опционально; по умолчанию os.TempDir()/keenloom-backup-stage
	DiskFreeFn    func(dir string) (uint64, bool) // опционально для тестов; по умолчанию diskspace.Available
	Now           func() time.Time                // опционально для тестов
}

type stagedArchive struct {
	path      string
	manifest  Manifest
	expiresAt time.Time
}

// Manager координирует экспорт, двухфазное восстановление и ротацию авто-снапшотов.
type Manager struct {
	paths         config.Paths
	coresDir      string
	binaryPath    string
	env           EnvironmentProvider
	beforeRestore func(ctx context.Context)
	stagingDir    string
	diskFreeFn    func(dir string) (uint64, bool)
	nowFn         func() time.Time

	opMu    sync.Mutex // сериализует операции записи/восстановления/снапшотов
	stageMu sync.Mutex
	staged  map[string]stagedArchive
}

func NewManager(opts Options) *Manager {
	nowFn := opts.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	diskFreeFn := opts.DiskFreeFn
	if diskFreeFn == nil {
		diskFreeFn = diskspace.Available
	}
	return &Manager{
		paths:         opts.Paths,
		coresDir:      opts.CoresDir,
		binaryPath:    opts.BinaryPath,
		env:           opts.Env,
		beforeRestore: opts.BeforeRestore,
		stagingDir:    opts.StagingDir,
		diskFreeFn:    diskFreeFn,
		nowFn:         nowFn,
		staged:        make(map[string]stagedArchive),
	}
}

func (m *Manager) now() time.Time {
	return m.nowFn().UTC()
}
