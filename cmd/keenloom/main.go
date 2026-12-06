package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/nikpsov/keenloom/internal/api"
	"github.com/nikpsov/keenloom/internal/auth"
	"github.com/nikpsov/keenloom/internal/config"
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

	settings, err := config.NewSettingsStore(paths.SettingsFile())
	if err != nil {
		log.Fatalf("[keenloom] load settings: %v", err)
	}

	listenAddr := *listenOverride
	if listenAddr == "" {
		listenAddr = fmt.Sprintf("0.0.0.0:%d", settings.Get().ListenPort)
	}

	apiSrv := api.NewServer(api.ServerConfig{
		Settings:          settings,
		Authenticator:     auth.NewKeeneticClient(nil),
		RouterLimiterFile: paths.RouterLimiterFile(),
		DevNoAuth:         *devNoAuth,
		MemInfoFn:         readSystemMemoryMB,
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

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	apiSrv.Close()
	if err := httpSrv.Shutdown(ctx); err != nil {
		log.Printf("[keenloom] shutdown warning: %v", err)
	}
	log.Printf("[keenloom] stopped cleanly")
}

func runCleanup(paths config.Paths) {
	log.Printf("[keenloom] cleanup: removing volatile runtime dir %s", paths.RunDir)
	_ = os.RemoveAll(paths.RunDir)
	// На Этапе 1 сюда добавится удаление OpkgTun, RCI-токена и netfilter-правил.
}
