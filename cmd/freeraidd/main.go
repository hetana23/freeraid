// Command freeraidd is the freeRaid system daemon: it serves the REST API and
// the web UI, and (later) orchestrates storage, shares, apps and VMs.
package main

import (
	"context"
	"crypto/tls"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/freeraid/freeraid/internal/api"
	"github.com/freeraid/freeraid/internal/auth"
	"github.com/freeraid/freeraid/internal/config"
	"github.com/freeraid/freeraid/internal/firewall"
	"github.com/freeraid/freeraid/internal/inventory"
	"github.com/freeraid/freeraid/internal/jobs"
	"github.com/freeraid/freeraid/internal/schedule"
	"github.com/freeraid/freeraid/internal/shares"
	"github.com/freeraid/freeraid/internal/sshsvc"
	"github.com/freeraid/freeraid/internal/storage"
	"github.com/freeraid/freeraid/internal/storage/arrayconf"
	"github.com/freeraid/freeraid/internal/storage/host"
	"github.com/freeraid/freeraid/internal/storage/mock"
	"github.com/freeraid/freeraid/internal/storage/snapraid"
	"github.com/freeraid/freeraid/internal/sysconf"
	"github.com/freeraid/freeraid/internal/sysexec"
	"github.com/freeraid/freeraid/internal/sysinfo"
	"github.com/freeraid/freeraid/internal/tlscert"
	"github.com/freeraid/freeraid/internal/version"
)

// errRestart asks systemd to start the daemon again (Restart=on-failure).
var errRestart = errors.New("restart requested")

// exitRestart is the exit status used for a requested restart (EX_TEMPFAIL).
const exitRestart = 75

func main() {
	err := run()
	if errors.Is(err, errRestart) {
		os.Exit(exitRestart)
	}
	if err != nil {
		slog.Error("fatal", "err", err)
		os.Exit(1)
	}
}

func run() error {
	cfgPath := flag.String("config", config.DefaultPath, "path to freeraid.yaml")
	fallbackPath := flag.String("fallback-config", "", "config to use when -config (and its .bak) is missing or invalid, e.g. the one built into the OS image")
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
	cfg, source, err := loadConfig(*cfgPath, *fallbackPath)
	if err != nil {
		return err
	}
	if *listen != "" {
		cfg.Server.Listen = *listen
	}
	if *webDir != "" {
		cfg.Server.WebDir = *webDir
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	store, err := newBackend(ctx, cfg.Storage)
	if err != nil {
		return err
	}
	// The import plan saves a new storage section and restarts the daemon
	// (systemd brings it back up on the new backend).
	restart := make(chan struct{}, 1)
	layout := arrayconf.Options{
		ConfigPath: *cfgPath,
		Writable:   source == config.SourceFile || source == config.SourceBackup || source == config.SourceDefaults,
		Base:       cfg,
		Restart: func() {
			select {
			case restart <- struct{}{}:
			default:
			}
		},
	}
	// Host name, time zone, NTP — before schedules (they follow the zone)
	// and the certificate (it names the host). Installed OS only.
	var sysMgr *sysconf.Manager
	if *fallbackPath != "" {
		sysMgr = sysconf.New(cfg, *cfgPath, layout.Writable)
		sysMgr.Restart = layout.Restart
		if err := sysMgr.Apply(ctx); err != nil {
			slog.Error("system settings", "err", err)
		}
	}

	switch b := store.(type) {
	case *host.Backend:
		b.EnableSetup(layout) // import / create
	case *snapraid.Backend:
		b.EnableChanges(layout) // add disk
	}

	// Long operations run as jobs; history goes to the array once it is up.
	jobManager := jobs.NewManager("", nil)
	var sharesMgr *shares.Manager // SMB shares, with a real array only
	scrubDefaults := storage.ScrubOptions{Percent: 8, OlderThanDays: 10}
	if b, ok := store.(*snapraid.Backend); ok {
		jobManager = jobs.NewManager(filepath.Join(b.SystemDir(), "jobs.json"), nil)
		var syncSpec, scrubSpec string
		syncSpec, scrubSpec, scrubDefaults = b.Schedule()
		if !b.Protected() {
			// Nothing to sync without a parity disk.
			syncSpec, scrubSpec = schedule.Off, schedule.Off
		}
		if err := startSchedules(ctx, jobManager, b, syncSpec, scrubSpec, scrubDefaults); err != nil {
			return err
		}
		shareCfg := cfg
		if cfg.SharesProblem != nil {
			// The array still starts; shares stay off until the section is fixed.
			slog.Error("shares section of the config is invalid; SMB shares are off", "err", cfg.SharesProblem)
			shareCfg.Shares, shareCfg.ShareUsers = nil, nil
		}
		sharesMgr = shares.New(shareCfg, *cfgPath, layout.Writable, b.PoolMount())
		b.AfterStart = func(ctx context.Context) {
			if err := sharesMgr.Apply(context.WithoutCancel(ctx)); err != nil {
				slog.Error("SMB shares", "err", err)
			}
		}
		b.BeforeStop = sharesMgr.Stop
		if err := sharesMgr.Apply(ctx); err != nil { // services stay off until the pool is up
			slog.Warn("SMB shares", "err", err)
		}
		if cfg.Storage.SnapRAID.AutostartEnabled() {
			// Mounting can take a while (device timeouts for missing disks);
			// the API serves meanwhile and reports the array as stopped.
			go func() {
				if err := b.Start(ctx); err != nil {
					slog.Error("array did not start", "err", err)
					return
				}
				resumeRebuild(jobManager, b)
			}()
		}
	}

	// Web UI login: admin password hash and session key next to the config
	// on the boot USB (docs/ko/design-auth.md).
	cfgDir := filepath.Dir(*cfgPath)
	authStore, err := auth.New(filepath.Join(cfgDir, "admin.hash"), filepath.Join(cfgDir, "session.key"))
	if err != nil {
		return err
	}
	if !authStore.HasPassword() {
		slog.Warn("no admin password yet: open the web UI from this network to set one")
	}

	// SSH: off unless enabled in the web UI, key-only. Only on the installed
	// OS (it runs with -fallback-config): in development this would stop the
	// developer's own SSH server.
	var sshMgr *sshsvc.Manager
	if *fallbackPath != "" {
		sshMgr = sshsvc.New(cfg, *cfgPath, layout.Writable)
		if err := sshMgr.Apply(ctx); err != nil {
			slog.Warn("SSH", "err", err)
		}
	}

	var sys sysinfo.Provider = sysinfo.Mock{}
	if cfg.System.Metrics == "host" {
		sampler := sysinfo.NewSampler()
		go sampler.Run(ctx, 2*time.Second)
		sys = sampler
	}

	// HTTPS: self-signed certificate on the USB, re-checked every 10 minutes
	// (the address may arrive by DHCP after the daemon starts).
	var certs *tlscert.Store
	if cfg.Server.TLSListen != "" {
		certs = &tlscert.Store{Dir: filepath.Join(cfgDir, "tls")}
		host, _ := os.Hostname()
		if made, err := certs.Ensure(host, tlscert.LocalIPs()); err != nil {
			return fmt.Errorf("TLS certificate: %w", err)
		} else if made {
			slog.Info("created a self-signed TLS certificate", "fingerprint", certs.Info().Fingerprint)
		}
		if sysMgr != nil {
			sysMgr.OnHostname = func(ctx context.Context, name string) {
				if _, err := certs.Ensure(name, tlscert.LocalIPs()); err != nil {
					slog.Warn("TLS certificate after rename", "err", err)
				}
				// Bonjour and WS-Discovery announce the new name.
				_, _ = sysexec.Run(ctx, "systemctl", "try-restart", "avahi-daemon.service", "wsdd2.service")
			}
		}
		go func() {
			t := time.NewTicker(10 * time.Minute)
			defer t.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-t.C:
					host, _ := os.Hostname()
					if made, err := certs.Ensure(host, tlscert.LocalIPs()); err != nil {
						slog.Warn("TLS certificate", "err", err)
					} else if made {
						slog.Info("renewed the TLS certificate (name, address or expiry)", "fingerprint", certs.Info().Fingerprint)
					}
				}
			}
		}()
	}

	// Firewall: LAN only, on the installed OS (in development it would
	// change the developer's machine).
	if *fallbackPath != "" {
		on := cfg.Server.Firewall != "off"
		if err := firewall.Apply(ctx, sysexec.RunInput, on, cfg.Server.FirewallAllow); err != nil {
			slog.Error("firewall", "err", err)
		}
	}

	handler := api.New(api.Deps{
		Storage:       store,
		Inventory:     inventory.NewMock(), // TODO: real Samba/Docker/libvirt providers
		Sys:           sys,
		WebDir:        cfg.Server.WebDir,
		ConfigSource:  source,
		Jobs:          jobManager,
		ScrubDefaults: scrubDefaults,
		RemoteChanges: cfg.Server.AllowRemoteChanges,
		Shares:        sharesMgr,
		Auth:          authStore,
		ConfigWarnings: func() []string {
			if cfg.SharesProblem != nil {
				return []string{"공유 폴더 설정에 오류가 있어 공유가 꺼져 있습니다: " + cfg.SharesProblem.Error()}
			}
			return nil
		}(),
		SSH: sshMgr,
		OnAdminPassword: func(ctx context.Context, user, password string) error {
			if sshMgr == nil {
				return nil
			}
			return sshMgr.SetAdminPassword(ctx, user, password)
		},
		TLS:    certs,
		System: sysMgr,
	})
	srv := &http.Server{Addr: cfg.Server.Listen, Handler: handler, ReadHeaderTimeout: 10 * time.Second}
	var srvTLS *http.Server
	if certs != nil {
		srv.Handler = api.RedirectToHTTPS(handler, cfg.Server.TLSListen)
		srvTLS = &http.Server{Addr: cfg.Server.TLSListen, Handler: handler, ReadHeaderTimeout: 10 * time.Second,
			TLSConfig: &tls.Config{GetCertificate: certs.GetCertificate, MinVersion: tls.VersionTLS12}}
	}

	errCh := make(chan error, 1)
	go func() {
		slog.Info("freeraidd listening", "addr", cfg.Server.Listen, "backend", store.Name(),
			"web", cfg.Server.WebDir, "version", version.Version)
		errCh <- srv.ListenAndServe()
	}()
	if srvTLS != nil {
		go func() {
			slog.Info("freeraidd listening (HTTPS)", "addr", cfg.Server.TLSListen)
			errCh <- srvTLS.ListenAndServeTLS("", "")
		}()
	}
	shutdown := func(ctx context.Context) error {
		if srvTLS != nil {
			_ = srvTLS.Shutdown(ctx)
		}
		return srv.Shutdown(ctx)
	}

	select {
	case err := <-errCh:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
	case <-restart:
		slog.Info("restarting to switch the storage backend")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = shutdown(shutdownCtx)
		return errRestart
	case <-ctx.Done():
		slog.Info("shutting down")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return shutdown(shutdownCtx)
	}
	return nil
}

// startSchedules runs automatic sync/scrub as jobs. A scheduled sync goes
// through the same guard as a manual one and is recorded as "refused" when
// the guard stops it — it never forces.
func startSchedules(ctx context.Context, jm *jobs.Manager, m storage.Maintainer, syncSpec, scrubSpec string, scrubOpts storage.ScrubOptions) error {
	run := func(kind string, op func(context.Context, func(storage.Progress)) error) func() {
		return func() {
			_, err := jm.Start(kind, "schedule", func(ctx context.Context, report func(storage.Progress), log func(string)) error {
				return op(ctx, func(p storage.Progress) {
					if p.LogLine != "" {
						log(p.LogLine)
					}
					report(p)
				})
			})
			if err != nil {
				slog.Warn("scheduled task skipped", "task", kind, "err", err)
			}
		}
	}
	return schedule.Start(ctx, []schedule.Entry{
		{Name: "sync", Spec: syncSpec, Run: run("sync", func(ctx context.Context, r func(storage.Progress)) error {
			return m.Sync(ctx, storage.SyncOptions{}, r)
		})},
		{Name: "scrub", Spec: scrubSpec, Run: run("scrub", func(ctx context.Context, r func(storage.Progress)) error {
			return m.Scrub(ctx, scrubOpts, r)
		})},
	})
}

// resumeRebuild continues a disk replacement: after the replace plan
// restarted the daemon (or after any reboot during a rebuild) the slots
// still marked for rebuild are restored from parity as a job.
func resumeRebuild(jm *jobs.Manager, b *snapraid.Backend) {
	pending := b.RebuildPending()
	if len(pending) == 0 {
		return
	}
	if err := b.RebuildReady(); err != nil {
		slog.Warn("disk rebuild pending but not possible now", "slots", pending, "err", err)
		return
	}
	slog.Info("resuming disk rebuild", "slots", pending)
	_, err := jm.Start(snapraid.OpRebuild, "auto", func(ctx context.Context, report func(storage.Progress), log func(string)) error {
		return b.Rebuild(ctx, func(p storage.Progress) {
			if p.LogLine != "" {
				log(p.LogLine)
			}
			report(p)
		})
	})
	if err != nil {
		slog.Warn("rebuild not started", "err", err)
	}
}

// loadConfig picks the config file. With a fallback (installed systems) a
// broken or missing boot-USB config never stops the daemon: it runs on the
// backup or built-in config and reports why through the API.
func loadConfig(path, fallback string) (config.Config, config.Source, error) {
	if fallback != "" {
		cfg, src, err := config.LoadWithFallback(path, fallback)
		if src == "" {
			return cfg, src, err
		}
		if err != nil {
			slog.Warn("not using primary config", "path", path, "using", src, "reason", err)
		}
		return cfg, src, nil
	}
	// Development: a missing file is fine unless -config was given explicitly.
	explicit := false
	flag.Visit(func(f *flag.Flag) { explicit = explicit || f.Name == "config" })
	cfg, err := config.Load(path, !explicit)
	if err != nil {
		return cfg, "", err
	}
	if _, statErr := os.Stat(path); statErr != nil {
		return cfg, config.SourceDefaults, nil
	}
	return cfg, config.SourceFile, nil
}

func newBackend(ctx context.Context, sc config.StorageConfig) (storage.Backend, error) {
	switch sc.Backend {
	case "mock":
		return mock.New(), nil
	case "host":
		// Real disks, read-only, no array. SMART is cached for 30 s.
		return host.New(30 * time.Second), nil
	case "snapraid":
		b := snapraid.New(*sc.SnapRAID) // started in run(), after the job manager exists
		go b.RefreshLoop(ctx)
		return b, nil
	case "nonraid":
		return nil, fmt.Errorf("storage backend %q is not implemented yet", sc.Backend)
	default:
		return nil, fmt.Errorf("unknown storage backend %q", sc.Backend)
	}
}
