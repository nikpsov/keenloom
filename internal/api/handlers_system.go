package api

import (
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"runtime/metrics"
	"sync"
	"time"

	"github.com/nikpsov/keenloom/internal/backup"
	"github.com/nikpsov/keenloom/internal/components"
	"github.com/nikpsov/keenloom/internal/config"
	"github.com/nikpsov/keenloom/internal/exitreg"
	"github.com/nikpsov/keenloom/internal/keendnscloud"
	"github.com/nikpsov/keenloom/internal/ndms"
	"github.com/nikpsov/keenloom/internal/netctrl"
	"github.com/nikpsov/keenloom/internal/statuscache"
	"github.com/nikpsov/keenloom/internal/sysmon"
	"github.com/nikpsov/keenloom/internal/updateproxy"
	"github.com/nikpsov/keenloom/internal/updater"
	"github.com/nikpsov/keenloom/internal/version"
)

type cachedUpdateCheck struct {
	info      updater.UpdateInfo
	fetchedAt time.Time
}

type cachedChangelog struct {
	markdown  string
	fetchedAt time.Time
}

type SystemHandlers struct {
	proxies            updateproxy.Registry
	settings           *config.SettingsStore
	sse                *SSEHub
	ndmsClient         *ndms.Client
	opkgTun            *ndms.OpkgTunManager
	exits              *exitreg.Registry
	updater            *updater.Updater
	backups            *backup.Manager
	keenDNSCloud       *keendnscloud.Manager
	updateRouteTracker *netctrl.UpdateRouteTracker
	components         *components.Manager
	logsDir            string
	entwareArch        string
	hooksInstalled     bool
	startedAt          time.Time
	memInfoFn          func() (totalMB, freeMB int)
	sampler            *sysmon.Sampler
	recorder           sysmon.Recorder
	checks             statuscache.Cache[updater.UpdateInfo]
	cacheMu            sync.Mutex
	updateCache        map[string]cachedUpdateCheck
	changelogCache     map[string]cachedChangelog
}

func (h *SystemHandlers) SetBackups(mgr *backup.Manager) {
	h.backups = mgr
}

func (h *SystemHandlers) SetKeenDNSCloud(mgr *keendnscloud.Manager) {
	h.keenDNSCloud = mgr
}

func (h *SystemHandlers) SetUpdateRouteTracker(tr *netctrl.UpdateRouteTracker) {
	h.updateRouteTracker = tr
}

func (h *SystemHandlers) GetUpdateRouteStatus(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, h.updateRouteTracker.Status(h.settings.Get()))
}

func (h *SystemHandlers) SetDiagnostics(compMgr *components.Manager, logsDir, entwareArch string) {
	h.components = compMgr
	h.logsDir = logsDir
	h.entwareArch = entwareArch
	h.sampler = sysmon.NewSampler(func() []sysmon.ProcessRef {
		if h.components == nil {
			return nil
		}
		compRefs := h.components.RunningProcesses()
		out := make([]sysmon.ProcessRef, 0, len(compRefs))
		for _, r := range compRefs {
			out = append(out, sysmon.ProcessRef{
				PID:       r.PID,
				Component: r.Component,
				Role:      r.Role,
				Name:      r.Name,
			})
		}
		return out
	})
}

func (h *SystemHandlers) Resources(w http.ResponseWriter, r *http.Request) {
	snap := h.sampler.Sample(r.Context())
	writeJSON(w, http.StatusOK, snap)
}

func NewSystemHandlers(
	settings *config.SettingsStore,
	sse *SSEHub,
	ndmsClient *ndms.Client,
	opkgTun *ndms.OpkgTunManager,
	exits *exitreg.Registry,
	upd *updater.Updater,
	hooksInstalled bool,
	memInfoFn func() (int, int),
) *SystemHandlers {
	return &SystemHandlers{
		settings:       settings,
		sse:            sse,
		ndmsClient:     ndmsClient,
		opkgTun:        opkgTun,
		exits:          exits,
		updater:        upd,
		hooksInstalled: hooksInstalled,
		startedAt:      time.Now(),
		memInfoFn:      memInfoFn,
		sampler:        sysmon.NewSampler(nil),
	}
}

func (h *SystemHandlers) Info(w http.ResponseWriter, r *http.Request) {
	if r.URL.RawQuery != "" && r.URL.Query().Get("update") == "1" {
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, http.StatusOK, map[string]any{
			"version": version.Version,
			"commit":  version.Commit,
			"started": h.startedAt.UTC().Format(time.RFC3339Nano),
			"install": updater.LastInstall(config.DefaultPaths()),
		})
		return
	}
	hostname, _ := os.Hostname()
	var totalMB, freeMB int
	if h.memInfoFn != nil {
		totalMB, freeMB = h.memInfoFn()
	}
	memory := []metrics.Sample{{Name: "/memory/classes/total:bytes"}}
	metrics.Read(memory)

	var routerInfo ndms.RouterInfo
	ndmsReady := false
	if h.ndmsClient != nil {
		if cached, ok := h.ndmsClient.CachedInfo(); ok {
			routerInfo = cached
		} else {
			routerInfo = h.ndmsClient.DetectRouter(r.Context())
		}
		ndmsReady = routerInfo.TransportMode != "" && routerInfo.TransportMode != "unavailable"
	}

	arch := routerInfo.Arch
	if arch == "" {
		arch = runtime.GOARCH
	}

	var exits []exitreg.ExitDescriptor
	if h.exits != nil {
		exits = h.exits.List()
	}

	cfg := h.settings.Get()
	effectiveCoresURL, _, coresBranchTag := cfg.EffectiveCoresManifestURL(version.Branch, version.Version)

	writeJSON(w, http.StatusOK, map[string]any{
		"version":                   version.Version,
		"commit":                    version.Commit,
		"buildDate":                 version.BuildDate,
		"buildBranch":               version.Branch,
		"hostname":                  hostname,
		"goArch":                    runtime.GOARCH,
		"goOS":                      runtime.GOOS,
		"entwareArch":               h.entwareArch,
		"kernelRelease":             readKernelRelease(),
		"uptimeSec":                 int64(time.Since(h.startedAt).Seconds()),
		"memTotalMB":                totalMB,
		"memFreeMB":                 freeMB,
		"appAllocMB":                int(memory[0].Value.Uint64() / (1024 * 1024)),
		"ndmsReady":                 ndmsReady,
		"osSupported":               !ndmsReady || routerInfo.SupportsOpkgTun,
		"router":                    routerInfo,
		"opkgTunMax":                ndms.MaxOpkgTunIndex(arch) + 1,
		"hooksInstalled":            h.hooksInstalled,
		"exits":                     exits,
		"listenPort":                cfg.ListenPort,
		"updateBranch":              cfg.UpdateBranch,
		"effectiveCoresManifestUrl": effectiveCoresURL,
		"coresManifestBranchTag":    coresBranchTag,
	})
}

func (h *SystemHandlers) RestartService(w http.ResponseWriter, _ *http.Request) {
	const initScript = "/opt/etc/init.d/S99keenloom"
	if _, err := os.Stat(initScript); err != nil {
		writeError(w, http.StatusNotImplemented, "init-скрипт S99keenloom не найден (режим разработки)", "NOT_AVAILABLE")
		return
	}
	cmd := exec.Command("/bin/sh", "-c", "sleep 1; "+initScript+" restart </dev/null >/dev/null 2>&1 &")
	if err := cmd.Start(); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error(), "RESTART_FAILED")
		return
	}
	go func() { _ = cmd.Wait() }()
	writeJSON(w, http.StatusOK, map[string]any{
		"restarting": true,
		"message":    "перезапуск службы keenloom запущен",
	})
}
