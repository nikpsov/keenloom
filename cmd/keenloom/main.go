package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/nikpsov/keenloom/internal/api"
	"github.com/nikpsov/keenloom/internal/auth"
	"github.com/nikpsov/keenloom/internal/components"
	"github.com/nikpsov/keenloom/internal/config"
	"github.com/nikpsov/keenloom/internal/cores"
	"github.com/nikpsov/keenloom/internal/exitreg"
	"github.com/nikpsov/keenloom/internal/modules/vkturn"
	"github.com/nikpsov/keenloom/internal/ndms"
	"github.com/nikpsov/keenloom/internal/netctrl"
	klruntime "github.com/nikpsov/keenloom/internal/runtime"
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
	showVersion := flag.Bool("version", false, "показать версию и выйти")
	flag.Parse()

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
	if routerInfo.Release != "" {
		log.Printf("[keenloom] router=%s (%s) os=%s transport=%s opkgtun=%v",
			routerInfo.Model, routerInfo.NormalizedModel, routerInfo.Release, routerInfo.TransportMode, routerInfo.SupportsOpkgTun)
		if !routerInfo.SupportsOpkgTun {
			log.Printf("[keenloom] WARNING: обнаружена KeeneticOS %s; для OpkgTun-модулей требуется KeeneticOS 5.x", routerInfo.Release)
		}
	}

	opkgMgr := ndms.NewOpkgTunManager(rci, netctrl.IsTUNHeld)

	hooksInstalled := false
	spoolPath := filepath.Join(paths.HooksDir(), "ndm-hooks")
	if runtime.GOOS == "linux" {
		if err := os.MkdirAll(paths.HooksDir(), 0o755); err == nil {
			if err := ndms.InstallHooks(spoolPath); err == nil {
				hooksInstalled = true
				spool := ndms.NewSpoolReader(spoolPath)
				go spool.Watch(rootCtx, func(ev ndms.Event) {
					log.Printf("[ndm-hook] type=%s id=%s layer=%s level=%s", ev.Type, ev.ID, ev.Layer, ev.Level)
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
	coreMgr := cores.NewManager(coreDir, "", "", nil)
	ipkUpdater := updater.NewUpdater(coreMgr.Arch(), nil)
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
		Exits:        exits,
		Firewall:     fwMgr,
		Cores:        coreMgr,
		PublishEvent: sseHub.Publish,
	})
	compMgr.Register(vkturn.NewModule())
	compMgr.Bootstrap(rootCtx)

	listenAddr := *listenOverride
	if listenAddr == "" {
		listenAddr = fmt.Sprintf("0.0.0.0:%d", settings.Get().ListenPort)
	}

	apiSrv := api.NewServer(api.ServerConfig{
		Settings:          settings,
		Authenticator:     auth.NewKeeneticClient(opkgMgr.GetHTTPPort),
		RouterLimiterFile: paths.RouterLimiterFile(),
		DevNoAuth:         *devNoAuth,
		MemInfoFn:         readSystemMemoryMB,
		NDMS:              rci,
		OpkgTun:           opkgMgr,
		Exits:             exits,
		HooksInstalled:    hooksInstalled,
		Components:        compMgr,
		Updater:           ipkUpdater,
		SSE:               sseHub,
		LogsDir:           paths.LogsDir(),
		EntwareArch:       coreMgr.Arch(),
	})

	httpSrv := &http.Server{
		Addr:              listenAddr,
		Handler:           apiSrv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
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
	compMgr.Shutdown(ctx)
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
	if ifaces, err := opkgMgr.ListInterfaces(ctx); err == nil {
		for name, item := range ifaces {
			if !strings.HasPrefix(name, "OpkgTun") {
				continue
			}
			desc, _ := item["description"].(string)
			if strings.HasPrefix(desc, "kl // ") {
				log.Printf("[keenloom] cleanup: deleting %s (%s)", name, desc)
				_ = opkgMgr.SafeDelete(ctx, name)
			}
		}
	}

	_ = ndms.RevokeRCIToken(ctx, paths.RCITokenFile())
	ndms.RemoveHooks()
	_ = os.Remove(netctrl.DefaultNetfilterHook)
	_ = os.RemoveAll(paths.RunDir)
}
