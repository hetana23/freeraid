// Command freeraidd is the freeRaid system daemon: it serves the REST API and
// the web UI, and (later) orchestrates storage, shares, apps and VMs.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/freeraid/freeraid/internal/api"
	"github.com/freeraid/freeraid/internal/config"
	"github.com/freeraid/freeraid/internal/inventory"
	"github.com/freeraid/freeraid/internal/storage"
	"github.com/freeraid/freeraid/internal/storage/host"
	"github.com/freeraid/freeraid/internal/storage/mock"
	"github.com/freeraid/freeraid/internal/sysinfo"
	"github.com/freeraid/freeraid/internal/version"
)

func main() {
	if err := run(); err != nil {
		slog.Error("fatal", "err", err)
		os.Exit(1)
	}
}

func run() error {
	cfgPath := flag.String("config", config.DefaultPath, "path to freeraid.yaml")
	listen := flag.String("listen", "", "override server.listen (e.g. :8080)")
	webDir := flag.String("web", "", "override server.web_dir")
	debug := flag.Bool("debug", false, "enable debug logging")
	showVersion := flag.Bool("version", false, "print version and exit")
	flag.Parse()

	if *showVersion {
		fmt.Printf("%s %s (%s)\n", version.Name, version.Version, version.Commit)
		return nil
	}

	level := slog.LevelInfo
	if *debug {
		level = slog.LevelDebug
	}
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level})))

	// A missing config is fine only when the user did not ask for a specific file.
	explicit := false
	flag.Visit(func(f *flag.Flag) { explicit = explicit || f.Name == "config" })
	cfg, err := config.Load(*cfgPath, !explicit)
	if err != nil {
		return err
	}
	if *listen != "" {
		cfg.Server.Listen = *listen
	}
	if *webDir != "" {
		cfg.Server.WebDir = *webDir
	}

	store, err := newBackend(cfg.Storage.Backend)
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	var sys sysinfo.Provider = sysinfo.Mock{}
	if cfg.System.Metrics == "host" {
		sampler := sysinfo.NewSampler()
		go sampler.Run(ctx, 2*time.Second)
		sys = sampler
	}

	srv := &http.Server{
		Addr: cfg.Server.Listen,
		Handler: api.New(api.Deps{
			Storage:   store,
			Inventory: inventory.NewMock(), // TODO: real Samba/Docker/libvirt providers
			Sys:       sys,
			WebDir:    cfg.Server.WebDir,
		}),
		ReadHeaderTimeout: 10 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		slog.Info("freeraidd listening", "addr", cfg.Server.Listen, "backend", store.Name(),
			"web", cfg.Server.WebDir, "version", version.Version)
		errCh <- srv.ListenAndServe()
	}()

	select {
	case err := <-errCh:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
	case <-ctx.Done():
		slog.Info("shutting down")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return srv.Shutdown(shutdownCtx)
	}
	return nil
}

func newBackend(name string) (storage.Backend, error) {
	switch name {
	case "mock":
		return mock.New(), nil
	case "host":
		// Real disks, read-only, no array. SMART is cached for 30 s.
		return host.New(30 * time.Second), nil
	case "snapraid", "nonraid":
		return nil, fmt.Errorf("storage backend %q is not implemented yet; use \"mock\"", name)
	default:
		return nil, fmt.Errorf("unknown storage backend %q", name)
	}
}
