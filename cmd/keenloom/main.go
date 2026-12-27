package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/nikpsov/keenloom/internal/api"
	"github.com/nikpsov/keenloom/internal/auth"
	"github.com/nikpsov/keenloom/internal/backup"
	"github.com/nikpsov/keenloom/internal/components"
	"github.com/nikpsov/keenloom/internal/config"
	"github.com/nikpsov/keenloom/internal/cores"
	"github.com/nikpsov/keenloom/internal/exitreg"
	"github.com/nikpsov/keenloom/internal/integrations/awgmanager"
	"github.com/nikpsov/keenloom/internal/keendnscloud"
	"github.com/nikpsov/keenloom/internal/modules/hub"
	"github.com/nikpsov/keenloom/internal/modules/vkturn"
	"github.com/nikpsov/keenloom/internal/ndms"
	"github.com/nikpsov/keenloom/internal/netctrl"
	klruntime "github.com/nikpsov/keenloom/internal/runtime"
	"github.com/nikpsov/keenloom/internal/updateproxy"
	"github.com/nikpsov/keenloom/internal/updater"
	"github.com/nikpsov/keenloom/internal/version"
)

func main() {
	configureRuntimeEnv()

	defaults := config.DefaultPaths()
	dataDir := flag.String("data-dir", defaults.DataDir, "каталог персистентных данных (/opt/etc/keenloom)")
	runDir := flag.String("run-dir", defaults.RunDir, "каталог tmpfs рантайма (/var/run/keenloom)")
	listenOverride := flag.String("listen", "", "переопределить адрес прослушивания (по умолчанию 0.0.0.0:<port>)")
	devNoAuth := flag.Bool("dev-no-auth", false, "отключить проверку /auth роутера (только для локальной разработки)")
	doCleanup := flag.Bool("cleanup", false, "очистить системные ресурсы при удалении пакета (prerm remove)")
	doSnapshotPreUpdate := flag.Bool("snapshot-pre-update", false, "создать авто-снапшот конфигов перед обновлением пакета (prerm upgrade)")
	installUpdate := flag.String("install-update", "", "внутренний запуск установщика пакета")
	showVersion := flag.Bool("version", false, "показать версию и выйти")
	flag.Parse()

	if *installUpdate != "" {
		if err := updater.RunInstaller(*installUpdate); err != nil {
			log.Fatal(err)
		}
		return
	}
	if *showVersion {
		fmt.Printf("keenloom %s (commit %s, built %s)\n", version.Version, version.Commit, version.BuildDate)
		return
	}

	paths := config.Paths{
		DataDir: *dataDir,
		RunDir:  *runDir,
	}

	if *doCleanup {
		runCleanup(paths)
		return
	}

	if *doSnapshotPreUpdate {
		runPreUpdateSnapshot(paths)
		return
	}

	if err := paths.EnsureDirs(); err != nil {
		log.Fatalf("[keenloom] init dirs: %v", err)
	}

	// Пишем лог самого демона в tmpfs (/var/run/keenloom/logs/keenloom.log, <= 512 КБ)
	// без износа флеш-памяти роутера, дублируя в stderr для интерактивного запуска.
	daemonLog := klruntime.NewRingLog(filepath.Join(paths.LogsDir(), "keenloom.log"), klruntime.DefaultRingLogCap, nil)
	defer daemonLog.Close()
	log.SetOutput(io.MultiWriter(os.Stderr, daemonLog))

	settings, err := config.NewSettingsStore(paths.SettingsFile())
	if err != nil {
		log.Fatalf("[keenloom] load settings: %v", err)
	}

	rootCtx, cancelRoot := context.WithCancel(context.Background())
	defer cancelRoot()

	rci := ndms.NewClient(ndms.ClientOptions{
		TokenFile: paths.RCITokenFile(),
	})
	routerInfo := rci.DetectRouter(rootCtx)
	if runtime.GOOS == "linux" {
		go func() {
			ctx, cancel := context.WithTimeout(rootCtx, 2*time.Second)
			defer cancel()
			rci.SupportsKeenDNS(ctx)
		}()
	}
	if routerInfo.Release != "" {
		log.Printf("[keenloom] router=%s (%s) os=%s transport=%s opkgtun=%v",
			routerInfo.Model, routerInfo.NormalizedModel, routerInfo.Release, routerInfo.TransportMode, routerInfo.SupportsOpkgTun)
		if !routerInfo.SupportsOpkgTun {
			log.Printf("[keenloom] WARNING: обнаружена KeeneticOS %s; для OpkgTun-модулей требуется KeeneticOS 5.x", routerInfo.Release)
		}
	}

	opkgMgr := ndms.NewOpkgTunManager(rci, netctrl.IsTUNHeld)
	wanBindMgr := netctrl.NewWANBindManager(netctrl.WANBindDeps{})

	var ipv4Gate *ndms.IPv4Gate
	hooksInstalled := false
	spoolPath := filepath.Join(paths.HooksDir(), "ndm-hooks")
	if runtime.GOOS == "linux" {
		if err := os.MkdirAll(paths.HooksDir(), 0o755); err == nil {
			if err := ndms.InstallHooks(spoolPath); err == nil {
				hooksInstalled = true
				spool := ndms.NewLiveSpoolReader(spoolPath)
				ipv4Gate = &ndms.IPv4Gate{}
				go spool.Watch(rootCtx, func(events []ndms.Event) {
					ipv4Gate.Observe(events)
					for _, ev := range events {
						log.Printf("[ndm-hook] type=%s id=%s layer=%s level=%s uptime=%s", ev.Type, ev.ID, ev.Layer, ev.Level, ev.Uptime)
					}
					wanBindMgr.RefreshEvents(rootCtx, events, opkgMgr.GetWAN)
				})
			}
		}
	}

	sseHub := api.NewSSEHub()
	exits := exitreg.NewRegistry(func(desc exitreg.ExitDescriptor, removed bool) {
		sseHub.Publish("exit.state", map[string]any{"exit": desc, "removed": removed})
	})

	coreDir := cores.DefaultCoresDir
	if runtime.GOOS != "linux" {
		coreDir = filepath.Join(paths.DataDir, "cores")
	}
	proxies := updateproxy.Registry{awgmanager.Provider{}}
	updateRouteTracker := &netctrl.UpdateRouteTracker{}
	updateTransport := netctrl.UpdateTransport{Proxies: proxies, Settings: settings, Exits: exits, Tracker: updateRouteTracker}
	coreMgr := cores.NewManager(coreDir, "", config.DefaultCoresPublicKey, &http.Client{
		Transport: updateTransport, Timeout: 5 * time.Minute,
	})
	ipkUpdater := updater.NewUpdater(coreMgr.Arch(), &http.Client{
		Transport: updateTransport, Timeout: 2 * time.Minute,
	})
	fwMgr := netctrl.NewFirewallManager(netctrl.DefaultNetfilterHook, filepath.Join(paths.RunDir, "netfilter.lock"))

	compStore, err := components.NewStore(paths.ComponentsFile())
	if err != nil {
		log.Fatalf("[keenloom] init components store: %v", err)
	}
	compMgr := components.NewManager(compStore, components.PlatformContext{
		Paths:        paths,
		Settings:     settings,
		NDMS:         rci,
		OpkgTun:      opkgMgr,
		IPv4Gate:     ipv4Gate,
		Exits:        exits,
		Firewall:     fwMgr,
		WANBind:      wanBindMgr,
		Cores:        coreMgr,
		PublishEvent: sseHub.Publish,
	})
	compMgr.Register(vkturn.NewModule())
	compMgr.Register(hub.NewModule())
	compMgr.Bootstrap(rootCtx)

	kdnsMgr := setupKeenDNSCloud(rootCtx, settings, rci, exits)

	backupMgr := backup.NewManager(backup.Options{
		Paths:      paths,
		CoresDir:   coreDir,
		BinaryPath: resolveSelfBinaryPath(),
		Env: &daemonBackupEnv{
			settings: settings,
			rci:      rci,
			cores:    coreMgr,
		},
		BeforeRestore: func(ctx context.Context) {
			kdnsMgr.Shutdown(ctx)
			compMgr.Shutdown(ctx)
			wanBindMgr.Shutdown(ctx)
		},
	})

	listenAddr := *listenOverride
	if listenAddr == "" {
		listenAddr = fmt.Sprintf("0.0.0.0:%d", settings.Get().ListenPort)
	}

	apiSrv := api.NewServer(api.ServerConfig{
		UpdateProxies:      proxies,
		Settings:           settings,
		Authenticator:      auth.NewKeeneticClient(opkgMgr.GetHTTPPort),
		RouterLimiterFile:  paths.RouterLimiterFile(),
		DevNoAuth:          *devNoAuth,
		MemInfoFn:          readSystemMemoryMB,
		NDMS:               rci,
		OpkgTun:            opkgMgr,
		Exits:              exits,
		HooksInstalled:     hooksInstalled,
		Components:         compMgr,
		Updater:            ipkUpdater,
		Backups:            backupMgr,
		KeenDNSCloud:       kdnsMgr,
		UpdateRouteTracker: updateRouteTracker,
		SSE:                sseHub,
		LogsDir:            paths.LogsDir(),
		EntwareArch:        coreMgr.Arch(),
	})

	// WriteTimeout намеренно не задан: SSE-поток (/api/events) держит соединение открытым долго.
	httpSrv := &http.Server{
		Addr:              listenAddr,
		Handler:           apiSrv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		log.Printf("[keenloom] %s listening on http://%s (devNoAuth=%v)", version.Version, listenAddr, *devNoAuth)
		if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()

	sigCh := make(chan os.Signal, 2)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)

	select {
	case sig := <-sigCh:
		log.Printf("[keenloom] received signal %s, shutting down...", sig)
	case err := <-errCh:
		if err != nil {
			log.Fatalf("[keenloom] server error: %v", err)
		}
	}

	cancelRoot()
	_ = os.RemoveAll(paths.HooksDir())

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	kdnsMgr.Shutdown(ctx)
	compMgr.Shutdown(ctx)
	wanBindMgr.Shutdown(ctx)
	apiSrv.Close()
	if err := httpSrv.Shutdown(ctx); err != nil {
		log.Printf("[keenloom] shutdown warning: %v", err)
	}
	log.Printf("[keenloom] stopped cleanly")
}

func runCleanup(paths config.Paths) {
	log.Printf("[keenloom] cleanup: removing keenloom OpkgTun interfaces, RCI token, hooks, and runtime dir")
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	// Удаляем все OpkgTun-интерфейсы, созданные keenloom (описание начинается с "kl // ").
	rci := ndms.NewClient(ndms.ClientOptions{
		TokenFile: paths.RCITokenFile(),
	})
	opkgMgr := ndms.NewOpkgTunManager(rci, netctrl.IsTUNHeld)
	// Снимаем маршруты и интерфейсы Хаба/Узла через сам модуль hub (не залезая в его схему конфига).
	hub.Cleanup(ctx, paths.ModuleDir(hub.ModuleID), opkgMgr)

	if ifaces, err := opkgMgr.ListInterfaces(ctx); err == nil {
		for name, item := range ifaces {
			desc, _ := item["description"].(string)
			isKL := ndms.IsOwnedDescription(desc)
			if !isKL {
				continue
			}
			if strings.HasPrefix(name, "OpkgTun") {
				log.Printf("[keenloom] cleanup: deleting %s (%s)", name, desc)
				_ = opkgMgr.SafeDelete(ctx, name)
			} else if strings.HasPrefix(name, "Wireguard") {
				log.Printf("[keenloom] cleanup: deleting %s (%s)", name, desc)
				_ = opkgMgr.SafeDeleteWireGuard(ctx, name)
			}
		}
	}

	keendnscloud.Cleanup(ctx)
	netctrl.CleanupWANBinds(ctx)
	netctrl.FlushAllKeenloomRules()
	_ = ndms.RevokeRCIToken(ctx, paths.RCITokenFile())
	ndms.RemoveHooks()
	_ = os.Remove(netctrl.DefaultNetfilterHook)
	_ = os.RemoveAll(paths.RunDir)
}

type daemonBackupEnv struct {
	settings *config.SettingsStore
	rci      *ndms.Client
	cores    *cores.Manager
}

func (e *daemonBackupEnv) AppMeta() backup.AppMeta {
	branch := strings.TrimSpace(version.Branch)
	if branch == "" && e.settings != nil {
		branch = strings.TrimSpace(e.settings.Get().UpdateBranch)
	}
	if branch == "" {
		branch = "main"
	}
	meta := backup.AppMeta{
		Version: version.Version,
		Commit:  version.Commit,
		Branch:  branch,
	}
	if e.cores != nil {
		meta.Arch = e.cores.Arch()
	}
	if e.rci != nil {
		if info, ok := e.rci.CachedInfo(); ok {
			meta.RouterModel = info.Model
			meta.KeeneticOS = info.Release
		}
	}
	return meta
}

func (e *daemonBackupEnv) InstalledCores() []backup.CoreRef {
	if e.cores == nil {
		return nil
	}
	var out []backup.CoreRef
	for _, st := range e.cores.ListStatus() {
		if !st.Installed {
			continue
		}
		out = append(out, backup.CoreRef{
			Engine:  st.Engine,
			Version: st.Version,
		})
	}
	return out
}

func (e *daemonBackupEnv) CurrentListenPort() int {
	if e.settings == nil {
		return config.DefaultListenPort
	}
	return e.settings.Get().ListenPort
}

func resolveSelfBinaryPath() string {
	const entwareBin = "/opt/bin/keenloom"
	if runtime.GOOS == "linux" {
		if info, err := os.Stat(entwareBin); err == nil && info.Mode().IsRegular() {
			return entwareBin
		}
	}
	if exe, err := os.Executable(); err == nil {
		if resolved, rerr := filepath.EvalSymlinks(exe); rerr == nil {
			return resolved
		}
		return exe
	}
	return ""
}

func runPreUpdateSnapshot(paths config.Paths) {
	settings, _ := config.NewSettingsStore(paths.SettingsFile())
	if settings != nil && !settings.Get().AutoSnapshotEnabled() {
		log.Printf("[keenloom] pre-update snapshot disabled in settings")
		return
	}
	coreDir := cores.DefaultCoresDir
	if runtime.GOOS != "linux" {
		coreDir = filepath.Join(paths.DataDir, "cores")
	}
	coreMgr := cores.NewManager(coreDir, "", config.DefaultCoresPublicKey, nil)
	mgr := backup.NewManager(backup.Options{
		Paths:      paths,
		CoresDir:   coreDir,
		BinaryPath: resolveSelfBinaryPath(),
		Env: &daemonBackupEnv{
			settings: settings,
			cores:    coreMgr,
		},
	})
	includeBinaries := false
	if settings != nil {
		includeBinaries = settings.Get().AutoSnapshotBinariesEnabled()
	}
	if snap, err := mgr.CreateAutoSnapshot(backup.KindPreUpdateCLI, nil, includeBinaries); err != nil {
		log.Printf("[keenloom] pre-update snapshot skipped: %v", err)
	} else {
		log.Printf("[keenloom] pre-update snapshot ready: %s (binaries=%v)", snap.ID, snap.IncludesBinaries)
	}
}

func setupKeenDNSCloud(
	ctx context.Context,
	settings *config.SettingsStore,
	rci *ndms.Client,
	exits *exitreg.Registry,
) *keendnscloud.Manager {
	hookPath := ""
	if runtime.GOOS == "linux" {
		if st, err := os.Stat("/opt/etc/ndm/netfilter.d"); err == nil && st.IsDir() {
			hookPath = keendnscloud.DefaultHookPath
		}
	}
	mgr := keendnscloud.New(keendnscloud.Deps{
		Run:    keendnscloud.DefaultRun,
		Output: keendnscloud.DefaultOutput,
		ResolveTarget: func(target string) (string, bool) {
			kind, name, ok := strings.Cut(strings.TrimSpace(target), ":")
			if !ok || name == "" {
				return "", false
			}
			switch kind {
			case "iface":
				if !keendnscloud.ValidInterface(name) {
					return "", false
				}
				return name, keendnscloud.InterfaceUsable(name)
			case "exit":
				if exits == nil {
					return "", false
				}
				desc, found := exits.Get(name)
				if !found || desc.KernelIface == "" {
					return "", false
				}
				return desc.KernelIface, desc.State == "up" && keendnscloud.InterfaceUsable(desc.KernelIface)
			default:
				return "", false
			}
		},
		Relays: func(rctx context.Context) ([]netip.Addr, []string, error) {
			return rci.GetKeenDNSRelays(rctx)
		},
		ProbeDirect: keendnscloud.DefaultProbeDirect,
		ProbeTunnel: keendnscloud.DefaultProbeTunnel,
		Lookup: func(lctx context.Context, host string) ([]netip.Addr, error) {
			return net.DefaultResolver.LookupNetIP(lctx, "ip4", host)
		},
		ResetAgent: func(rctx context.Context) {
			_, _ = keendnscloud.ResetCloudAgent(rctx)
		},
		EnsureModules: keendnscloud.EnsureKernelModules,
		HookPath:      hookPath,
		Warn: func(msg string) {
			log.Printf("[keendns-cloud] warning: %s", msg)
		},
	})

	if runtime.GOOS == "linux" {
		go func() {
			st := settings.Get()
			if err := mgr.Apply(ctx, keendnscloud.Config{
				Mode:    st.EffectiveKeenDNSCloudMode(),
				Enabled: st.KeenDNSCloudEnabled,
				Target:  st.KeenDNSCloudTarget,
			}); err != nil {
				log.Printf("[keendns-cloud] initial apply failed: %v", err)
			}
			mgr.Run(ctx)
		}()
	}
	return mgr
}
