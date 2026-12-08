package components

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/nikpsov/keenloom/internal/cores"
)

var (
	ErrNotFound     = errors.New("компонент не найден")
	ErrNotInstalled = errors.New("компонент не установлен")
)

type managedModule struct {
	mod         Module
	initialized bool
	running     bool
	lastError   string
}

// Manager управляет реестром и жизненным циклом подключаемых модулей KeenLoom.
type Manager struct {
	store *Store
	pctx  PlatformContext

	mu    sync.RWMutex
	order []string
	mods  map[string]*managedModule
}

func NewManager(store *Store, pctx PlatformContext) *Manager {
	return &Manager{
		store: store,
		pctx:  pctx,
		mods:  make(map[string]*managedModule),
	}
}

// Register регистрирует модуль в платформе (без инициализации до установки/включения).
func (m *Manager) Register(mod Module) {
	desc := mod.Descriptor()
	m.mu.Lock()
	if _, exists := m.mods[desc.ID]; !exists {
		m.order = append(m.order, desc.ID)
	}
	m.mods[desc.ID] = &managedModule{mod: mod}
	m.mu.Unlock()

	if m.pctx.Cores != nil && len(desc.ArtifactIDs) > 0 {
		m.pctx.Cores.RegisterKnown(desc.ArtifactIDs...)
	}
}

// Bootstrap инициализирует и запускает все установленные и включённые компоненты при старте демона.
func (m *Manager) Bootstrap(ctx context.Context) {
	m.mu.RLock()
	ids := append([]string(nil), m.order...)
	m.mu.RUnlock()

	for _, id := range ids {
		rec := m.store.Get(id)
		if !rec.Installed || !rec.Enabled {
			continue
		}
		if err := m.activateModule(ctx, id); err != nil {
			log.Printf("[components] bootstrap %s: %v", id, err)
		}
	}
}

// Shutdown корректно останавливает все активные модули при завершении демона.
func (m *Manager) Shutdown(ctx context.Context) {
	m.mu.RLock()
	ids := append([]string(nil), m.order...)
	m.mu.RUnlock()

	for i := len(ids) - 1; i >= 0; i-- {
		id := ids[i]
		m.mu.Lock()
		mm := m.mods[id]
		running := mm != nil && mm.running
		m.mu.Unlock()
		if !running {
			continue
		}
		if err := mm.mod.Stop(ctx); err != nil {
			log.Printf("[components] shutdown %s: %v", id, err)
		}
		m.mu.Lock()
		mm.running = false
		m.mu.Unlock()
	}
}

// IsActive возвращает true, если компонент установлен, включён и инициализирован.
func (m *Manager) IsActive(id string) bool {
	rec := m.store.Get(id)
	if !rec.Installed || !rec.Enabled {
		return false
	}
	m.mu.RLock()
	mm, ok := m.mods[id]
	active := ok && mm.initialized
	m.mu.RUnlock()
	return active
}

// List возвращает актуальное состояние всех зарегистрированных компонентов.
func (m *Manager) List() []ComponentView {
	m.mu.RLock()
	ids := append([]string(nil), m.order...)
	m.mu.RUnlock()

	out := make([]ComponentView, 0, len(ids))
	for _, id := range ids {
		if view, ok := m.GetView(id); ok {
			out = append(out, view)
		}
	}
	return out
}

func (m *Manager) GetView(id string) (ComponentView, bool) {
	m.mu.RLock()
	mm, ok := m.mods[id]
	if !ok {
		m.mu.RUnlock()
		return ComponentView{}, false
	}
	mod := mm.mod
	initialized := mm.initialized
	running := mm.running
	lastErr := mm.lastError
	m.mu.RUnlock()

	desc := mod.Descriptor()
	rec := m.store.Get(id)

	state := StateNotInstalled
	if rec.Installed {
		if !rec.Enabled {
			state = StateDisabled
		} else if lastErr != "" && !running {
			state = StateError
		} else {
			state = StateActive
		}
	}

	view := ComponentView{
		Descriptor: desc,
		State:      state,
		Installed:  rec.Installed,
		Enabled:    rec.Enabled,
		LastError:  lastErr,
	}
	if !rec.InstalledAt.IsZero() {
		ts := rec.InstalledAt
		view.InstalledAt = &ts
	}
	if m.pctx.Cores != nil && len(desc.ArtifactIDs) > 0 {
		view.Cores = m.pctx.Cores.ListStatusFor(desc.ArtifactIDs)
	}
	if rec.Installed && rec.Enabled && initialized {
		sum := mod.Summary()
		view.Summary = &sum
	}
	return view, true
}

// Install устанавливает и активирует компонент (без перезапуска keenloom).
func (m *Manager) Install(ctx context.Context, id string) (ComponentView, error) {
	return m.InstallWithArtifacts(ctx, id, nil)
}

// InstallWithArtifacts устанавливает компонент и (опционально) выбранные ядра/артефакты за один шаг.
func (m *Manager) InstallWithArtifacts(ctx context.Context, id string, artifacts []string) (ComponentView, error) {
	m.mu.RLock()
	mm, ok := m.mods[id]
	m.mu.RUnlock()
	if !ok {
		return ComponentView{}, ErrNotFound
	}

	desc := mm.mod.Descriptor()
	for _, depID := range desc.Dependencies {
		depRec := m.store.Get(depID)
		if !depRec.Installed || !depRec.Enabled {
			return ComponentView{}, fmt.Errorf("для установки «%s» требуется активный компонент %q", desc.Name, depID)
		}
	}

	if len(artifacts) > 0 && m.pctx.Cores != nil {
		if err := m.ensureManifestLoaded(ctx); err != nil {
			return ComponentView{}, err
		}
		for _, eng := range artifacts {
			if !hasArtifact(desc, eng) {
				return ComponentView{}, fmt.Errorf("артефакт %q не относится к компоненту %q", eng, id)
			}
			if _, err := m.pctx.Cores.InstallFromManifest(ctx, eng, func(pct int) {
				if m.pctx.PublishEvent != nil {
					m.pctx.PublishEvent("core.progress", map[string]any{"componentId": id, "engine": eng, "percent": pct})
				}
			}); err != nil {
				return ComponentView{}, fmt.Errorf("установка ядра %s: %w", eng, err)
			}
		}
	}

	rec := m.store.Get(id)
	if !rec.Installed {
		rec.Installed = true
		rec.InstalledAt = time.Now().UTC()
	}
	rec.Enabled = true
	if err := m.store.Set(id, rec); err != nil {
		return ComponentView{}, err
	}

	if err := m.activateModule(ctx, id); err != nil {
		return ComponentView{}, err
	}

	m.emitChanged()
	view, _ := m.GetView(id)
	return view, nil
}

// InstallArtifact скачивает и устанавливает (или обновляет) конкретное ядро компонента.
func (m *Manager) InstallArtifact(ctx context.Context, compID, engine string) (cores.InstalledMeta, error) {
	desc, err := m.validateArtifactOwner(compID, engine)
	if err != nil {
		return cores.InstalledMeta{}, err
	}
	if m.pctx.Cores == nil {
		return cores.InstalledMeta{}, errors.New("менеджер ядер не инициализирован")
	}
	if err := m.ensureManifestLoaded(ctx); err != nil {
		return cores.InstalledMeta{}, err
	}
	meta, err := m.pctx.Cores.InstallFromManifest(ctx, engine, func(pct int) {
		if m.pctx.PublishEvent != nil {
			m.pctx.PublishEvent("core.progress", map[string]any{"componentId": desc.ID, "engine": engine, "percent": pct})
		}
	})
	if err != nil {
		return cores.InstalledMeta{}, err
	}
	m.emitChanged()
	return meta, nil
}

// UploadArtifact устанавливает ядро компонента из вручную загруженного .tar.gz архива.
func (m *Manager) UploadArtifact(_ context.Context, compID, engine string, r io.Reader) (cores.InstalledMeta, error) {
	if _, err := m.validateArtifactOwner(compID, engine); err != nil {
		return cores.InstalledMeta{}, err
	}
	if m.pctx.Cores == nil {
		return cores.InstalledMeta{}, errors.New("менеджер ядер не инициализирован")
	}
	meta, err := m.pctx.Cores.InstallFromTarGz(engine, "manual-upload", "", "", r)
	if err != nil {
		return cores.InstalledMeta{}, err
	}
	m.emitChanged()
	return meta, nil
}

// DeleteArtifact удаляет бинарники конкретного ядра компонента.
func (m *Manager) DeleteArtifact(_ context.Context, compID, engine string) error {
	if _, err := m.validateArtifactOwner(compID, engine); err != nil {
		return err
	}
	if m.pctx.Cores == nil {
		return errors.New("менеджер ядер не инициализирован")
	}
	if err := m.pctx.Cores.Delete(engine); err != nil {
		return err
	}
	m.emitChanged()
	return nil
}

func (m *Manager) validateArtifactOwner(compID, engine string) (Descriptor, error) {
	m.mu.RLock()
	mm, ok := m.mods[compID]
	m.mu.RUnlock()
	if !ok {
		return Descriptor{}, ErrNotFound
	}
	desc := mm.mod.Descriptor()
	if !hasArtifact(desc, engine) {
		return Descriptor{}, fmt.Errorf("ядро %q не принадлежит компоненту %q", engine, compID)
	}
	return desc, nil
}

func (m *Manager) ensureManifestLoaded(ctx context.Context) error {
	if m.pctx.Cores == nil || m.pctx.Cores.HasManifest() {
		return nil
	}
	if m.pctx.Settings == nil {
		return errors.New("настройки манифеста ядер недоступны")
	}
	_, err := m.pctx.Cores.RefreshManifest(ctx, m.pctx.Settings.Get().CoresManifestURL)
	return err
}

func hasArtifact(desc Descriptor, engine string) bool {
	for _, a := range desc.ArtifactIDs {
		if a == engine {
			return true
		}
	}
	return false
}

// SetEnabled включает или временно отключает установленный компонент.
func (m *Manager) SetEnabled(ctx context.Context, id string, enabled bool) (ComponentView, error) {
	m.mu.RLock()
	mm, ok := m.mods[id]
	m.mu.RUnlock()
	if !ok {
		return ComponentView{}, ErrNotFound
	}
	rec := m.store.Get(id)
	if !rec.Installed {
		return ComponentView{}, ErrNotInstalled
	}

	if !enabled {
		if depNames := m.activeDependents(id); len(depNames) > 0 {
			return ComponentView{}, fmt.Errorf("нельзя отключить компонент, пока активны зависимые: %s", strings.Join(depNames, ", "))
		}
	}

	rec.Enabled = enabled
	if err := m.store.Set(id, rec); err != nil {
		return ComponentView{}, err
	}

	if enabled {
		if err := m.activateModule(ctx, id); err != nil {
			return ComponentView{}, err
		}
	} else {
		if err := m.deactivateModule(ctx, mm, id); err != nil {
			return ComponentView{}, err
		}
	}

	m.emitChanged()
	view, _ := m.GetView(id)
	return view, nil
}

// Uninstall удаляет компонент: останавливает его процессы, удаляет бинарники ядер и (при purgeData) очищает данные.
func (m *Manager) Uninstall(ctx context.Context, id string, purgeData bool) (ComponentView, error) {
	m.mu.RLock()
	mm, ok := m.mods[id]
	m.mu.RUnlock()
	if !ok {
		return ComponentView{}, ErrNotFound
	}

	if depNames := m.installedDependents(id); len(depNames) > 0 {
		return ComponentView{}, fmt.Errorf("нельзя удалить компонент, пока установлены зависимые: %s", strings.Join(depNames, ", "))
	}

	_ = m.deactivateModule(ctx, mm, id)

	desc := mm.mod.Descriptor()
	if m.pctx.Cores != nil {
		for _, art := range desc.ArtifactIDs {
			_ = m.pctx.Cores.Delete(art)
		}
	}

	if purgeData {
		if mm.initialized {
			if err := mm.mod.PurgeData(ctx); err != nil {
				log.Printf("[components] purge %s: %v", id, err)
			}
		}
		_ = os.RemoveAll(m.pctx.Paths.ModuleDir(id))
		m.mu.Lock()
		mm.initialized = false
		m.mu.Unlock()
	}

	if err := m.store.Set(id, ComponentRecord{Installed: false, Enabled: false}); err != nil {
		return ComponentView{}, err
	}

	m.emitChanged()
	view, _ := m.GetView(id)
	return view, nil
}

// RefreshManifest обновляет манифест ядер/артефактов и рассылает обновление списка компонентов.
func (m *Manager) RefreshManifest(ctx context.Context) ([]ComponentView, error) {
	if m.pctx.Cores != nil && m.pctx.Settings != nil {
		url := m.pctx.Settings.Get().CoresManifestURL
		if _, err := m.pctx.Cores.RefreshManifest(ctx, url); err != nil {
			return nil, err
		}
	}
	m.emitChanged()
	return m.List(), nil
}

// MountAPIs монтирует HTTP-маршруты всех зарегистрированных модулей под /api/modules/<id>/
// с обязательной обёрткой проверки активности компонента.
func (m *Manager) MountAPIs(protected *http.ServeMux, wrap func(modID string, next http.Handler) http.Handler) {
	m.mu.RLock()
	ids := append([]string(nil), m.order...)
	mods := make([]*managedModule, 0, len(ids))
	for _, id := range ids {
		mods = append(mods, m.mods[id])
	}
	m.mu.RUnlock()

	for i, id := range ids {
		modMux := http.NewServeMux()
		mods[i].mod.MountAPI(modMux)
		prefix := "/api/modules/" + id
		var h http.Handler = http.StripPrefix(prefix, modMux)
		if wrap != nil {
			h = wrap(id, h)
		}
		protected.Handle(prefix+"/", h)
	}
}

func (m *Manager) activateModule(ctx context.Context, id string) error {
	m.mu.RLock()
	mm := m.mods[id]
	m.mu.RUnlock()
	if mm == nil {
		return ErrNotFound
	}

	if err := os.MkdirAll(m.pctx.Paths.ModuleDir(id), 0o700); err != nil {
		return fmt.Errorf("mkdir module %s: %w", id, err)
	}

	m.mu.Lock()
	needInit := !mm.initialized
	m.mu.Unlock()

	if needInit {
		if err := mm.mod.Init(ctx, m.pctx); err != nil {
			m.mu.Lock()
			mm.lastError = err.Error()
			m.mu.Unlock()
			return fmt.Errorf("init %s: %w", id, err)
		}
		m.mu.Lock()
		mm.initialized = true
		m.mu.Unlock()
	}

	if err := mm.mod.Start(ctx); err != nil {
		m.mu.Lock()
		mm.lastError = err.Error()
		m.mu.Unlock()
		return fmt.Errorf("start %s: %w", id, err)
	}

	m.mu.Lock()
	mm.running = true
	mm.lastError = ""
	m.mu.Unlock()
	return nil
}

func (m *Manager) deactivateModule(ctx context.Context, mm *managedModule, id string) error {
	m.mu.Lock()
	wasRunning := mm.running
	m.mu.Unlock()

	var stopErr error
	if wasRunning {
		stopErr = mm.mod.Stop(ctx)
	}
	if m.pctx.Firewall != nil {
		_ = m.pctx.Firewall.ClearOwner(id)
	}

	m.mu.Lock()
	mm.running = false
	mm.lastError = ""
	m.mu.Unlock()
	return stopErr
}

func (m *Manager) activeDependents(targetID string) []string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var out []string
	for _, id := range m.order {
		if id == targetID {
			continue
		}
		rec := m.store.Get(id)
		if !rec.Installed || !rec.Enabled {
			continue
		}
		desc := m.mods[id].mod.Descriptor()
		for _, dep := range desc.Dependencies {
			if dep == targetID {
				out = append(out, desc.Name)
				break
			}
		}
	}
	return out
}

func (m *Manager) installedDependents(targetID string) []string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var out []string
	for _, id := range m.order {
		if id == targetID {
			continue
		}
		rec := m.store.Get(id)
		if !rec.Installed {
			continue
		}
		desc := m.mods[id].mod.Descriptor()
		for _, dep := range desc.Dependencies {
			if dep == targetID {
				out = append(out, desc.Name)
				break
			}
		}
	}
	return out
}

func (m *Manager) emitChanged() {
	if m.pctx.PublishEvent != nil {
		m.pctx.PublishEvent("components.changed", m.List())
	}
}
