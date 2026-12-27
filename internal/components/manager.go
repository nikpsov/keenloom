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
	"github.com/nikpsov/keenloom/internal/statuscache"
	"github.com/nikpsov/keenloom/internal/version"
)

var (
	ErrNotFound     = errors.New("компонент не найден")
	ErrNotInstalled = errors.New("компонент не установлен")
)

type managedModule struct {
	lifecycleMu sync.Mutex // сериализует Init/Start/Stop/PurgeData конкретного модуля
	mod         Module
	initialized bool
	running     bool
	lastError   string
}

// Manager управляет реестром и жизненным циклом подключаемых модулей KeenLoom.
type Manager struct {
	changes       sync.Mutex // одна смена состава или состояния за раз
	store         *Store
	manifestReads statuscache.Cache[struct{}]
	pctx          PlatformContext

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
		if guard, ok := mod.(interface {
			CheckCoreRemoval(PlatformContext, string, string) error
		}); ok {
			for _, engine := range desc.ArtifactIDs {
				m.pctx.Cores.SetRemovalGuard(engine, func(engine, role string) error { return guard.CheckCoreRemoval(m.pctx, engine, role) })
			}
		}
	}
}

// Bootstrap инициализирует и запускает все установленные и включённые компоненты при старте демона.
func (m *Manager) Bootstrap(ctx context.Context) {
	m.changes.Lock()
	defer m.changes.Unlock()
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
	m.changes.Lock()
	defer m.changes.Unlock()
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

func (m *Manager) NetworkDiagnostics() []string {
	var lines []string
	if m.pctx.Firewall != nil {
		lines = append(lines, m.pctx.Firewall.Diagnostics())
	}
	if m.pctx.OpkgTun != nil {
		lines = append(lines, m.pctx.OpkgTun.RouteFailures()...)
	}
	return lines
}

// Diagnostics запрашивает обезличенные данные только при экспорте отчёта.
func (m *Manager) Diagnostics(id string) []string {
	m.mu.RLock()
	mm := m.mods[id]
	m.mu.RUnlock()
	if mm == nil {
		return nil
	}
	if d, ok := mm.mod.(interface{ Diagnostics() []string }); ok {
		return d.Diagnostics()
	}
	return nil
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
		var sum RuntimeSummary
		if reporter, ok := mod.(CoreSummaryReporter); ok {
			sum = reporter.SummaryWithCores(view.Cores)
		} else {
			sum = mod.Summary()
		}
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
	m.changes.Lock()
	defer m.changes.Unlock()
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
		for _, item := range artifacts {
			eng, role, _ := strings.Cut(item, ":")
			if !hasArtifact(desc, eng) {
				return ComponentView{}, fmt.Errorf("артефакт %q не относится к компоненту %q", eng, id)
			}
			if _, err := m.pctx.Cores.InstallRoles(ctx, eng, role, func(pct int) {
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
func (m *Manager) InstallArtifact(ctx context.Context, compID, engine, role string) (cores.InstalledMeta, error) {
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
	meta, err := m.pctx.Cores.InstallRoles(ctx, engine, role, func(pct int) {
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
func (m *Manager) DeleteArtifact(_ context.Context, compID, engine, role string) error {
	if _, err := m.validateArtifactOwner(compID, engine); err != nil {
		return err
	}
	if m.pctx.Cores == nil {
		return errors.New("менеджер ядер не инициализирован")
	}
	if err := m.pctx.Cores.DeleteRole(engine, role); err != nil {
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
	primary, fallback, _ := m.pctx.Settings.Get().EffectiveCoresManifestURL(version.Branch, version.Version)
	_, _, err := m.pctx.Cores.RefreshManifestWithFallback(ctx, primary, fallback)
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
	m.changes.Lock()
	defer m.changes.Unlock()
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
	m.changes.Lock()
	defer m.changes.Unlock()
	m.mu.RLock()
	mm, ok := m.mods[id]
	m.mu.RUnlock()
	if !ok {
		return ComponentView{}, ErrNotFound
	}

	if depNames := m.installedDependents(id); len(depNames) > 0 {
		return ComponentView{}, fmt.Errorf("нельзя удалить компонент, пока установлены зависимые: %s", strings.Join(depNames, ", "))
	}

	if err := m.deactivateModule(ctx, mm, id); err != nil {
		return ComponentView{}, err
	}

	desc := mm.mod.Descriptor()
	if m.pctx.Cores != nil {
		for _, art := range desc.ArtifactIDs {
			if err := m.pctx.Cores.Purge(art); err != nil {
				return ComponentView{}, err
			}
		}
	}

	if purgeData {
		mm.lifecycleMu.Lock()
		m.mu.RLock()
		wasInit := mm.initialized
		m.mu.RUnlock()
		defer mm.lifecycleMu.Unlock()
		// Bootstrap пропускает выключенные компоненты. Читаем состояние без Start.
		if !wasInit {
			if err := mm.mod.Init(ctx, m.pctx); err != nil {
				return ComponentView{}, err
			}
		}
		if err := mm.mod.PurgeData(ctx); err != nil {
			return ComponentView{}, err
		}
		m.mu.Lock()
		mm.initialized = false
		m.mu.Unlock()
		if err := os.RemoveAll(m.pctx.Paths.ModuleDir(id)); err != nil {
			return ComponentView{}, err
		}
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
		cfg := m.pctx.Settings.Get()
		primary, fallback, _ := cfg.EffectiveCoresManifestURL(version.Branch, version.Version)
		key := strings.Join([]string{primary, fallback, cfg.EffectiveUpdateMode(), cfg.UpdateConnection, cfg.UpdateDNS}, "\x00")
		_, err := m.manifestReads.Get(ctx, key, 0, func(ctx context.Context) (struct{}, error) {
			_, _, err := m.pctx.Cores.RefreshManifestWithFallback(ctx, primary, fallback)
			return struct{}{}, err
		})
		if err != nil {
			return nil, err
		}
	}
	views := m.List()
	if m.pctx.PublishEvent != nil {
		m.pctx.PublishEvent("components.changed", views)
	}
	return views, nil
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

// MountPublicAPIs монтирует ограниченные read-only маршруты модулей (например, /api/portal/hub)
// вне стандартного middleware сессий, передавая проверку администратора внутрь модуля.
func (m *Manager) MountPublicAPIs(root *http.ServeMux, isAdmin func(*http.Request) bool, wrap func(modID string, next http.Handler) http.Handler) {
	m.mu.RLock()
	ids := append([]string(nil), m.order...)
	mods := make([]*managedModule, 0, len(ids))
	for _, id := range ids {
		mods = append(mods, m.mods[id])
	}
	m.mu.RUnlock()

	for i, id := range ids {
		pm, ok := mods[i].mod.(PublicAPIMounter)
		if !ok {
			continue
		}
		modMux := http.NewServeMux()
		pm.MountPublicAPI(modMux, isAdmin)
		prefix := "/api/portal/" + id
		norm := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "" {
				r2 := r.Clone(r.Context())
				r2.URL.Path = "/"
				modMux.ServeHTTP(w, r2)
				return
			}
			modMux.ServeHTTP(w, r)
		})
		var h http.Handler = http.StripPrefix(prefix, norm)
		if wrap != nil {
			h = wrap(id, h)
		}
		root.Handle(prefix, h)
		root.Handle(prefix+"/", h)
	}
}

func (m *Manager) activateModule(ctx context.Context, id string) error {
	m.mu.RLock()
	mm := m.mods[id]
	m.mu.RUnlock()
	if mm == nil {
		return ErrNotFound
	}

	mm.lifecycleMu.Lock()
	defer mm.lifecycleMu.Unlock()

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
	mm.lifecycleMu.Lock()
	defer mm.lifecycleMu.Unlock()

	m.mu.Lock()
	wasRunning := mm.running
	m.mu.Unlock()

	var stopErr error
	if wasRunning {
		stopErr = mm.mod.Stop(ctx)
	}
	if m.pctx.Firewall != nil {
		stopErr = errors.Join(stopErr, m.pctx.Firewall.ClearOwner(id))
	}

	m.mu.Lock()
	mm.running = wasRunning && stopErr != nil
	mm.lastError = ""
	if stopErr != nil {
		mm.lastError = stopErr.Error()
	}
	m.mu.Unlock()
	return stopErr
}

func (m *Manager) activeDependents(targetID string) []string {
	return m.dependents(targetID, true)
}

func (m *Manager) installedDependents(targetID string) []string {
	return m.dependents(targetID, false)
}

func (m *Manager) dependents(targetID string, activeOnly bool) []string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var out []string
	for _, id := range m.order {
		if id == targetID {
			continue
		}
		rec := m.store.Get(id)
		if !rec.Installed || (activeOnly && !rec.Enabled) {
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

// RunningProcesses собирает список живых процессов всех активных модулей,
// реализующих ProcessReporter (используется sysmon в «Настройки → Система»).
func (m *Manager) RunningProcesses() []ProcessRef {
	m.mu.RLock()
	mods := make([]Module, 0, len(m.order))
	for _, id := range m.order {
		if mm, ok := m.mods[id]; ok && mm.initialized {
			mods = append(mods, mm.mod)
		}
	}
	m.mu.RUnlock()

	var out []ProcessRef
	for _, mod := range mods {
		if rep, ok := mod.(ProcessReporter); ok {
			out = append(out, rep.RunningProcesses()...)
		}
	}
	return out
}
