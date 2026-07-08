// Command turnstile-edge is the edge daemon for RFID-based turnstile access
// control at LAN parties. It serves a WebSocket endpoint for ACCR turnstile
// devices, an HTTP admin API, and keeps a local SQLite cache of participants
// in sync with a central API.
package main

import (
	"context"
	"errors"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/MrTugen/turnstile-edge/internal/apiclient"
	"github.com/MrTugen/turnstile-edge/internal/config"
	"github.com/MrTugen/turnstile-edge/internal/db"
	"github.com/MrTugen/turnstile-edge/internal/decision"
	"github.com/MrTugen/turnstile-edge/internal/devicesync"
	"github.com/MrTugen/turnstile-edge/internal/httpapi"
	"github.com/MrTugen/turnstile-edge/internal/logger"
	"github.com/MrTugen/turnstile-edge/internal/outbox"
	"github.com/MrTugen/turnstile-edge/internal/registry"
	"github.com/MrTugen/turnstile-edge/internal/rfid"
	"github.com/MrTugen/turnstile-edge/internal/syncsvc"
	"github.com/MrTugen/turnstile-edge/internal/wsserver"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		os.Stderr.WriteString("turnstile-edge: " + err.Error() + "\n")
		os.Exit(1)
	}

	log := logger.New(cfg.LogLevel)
	log.Info("turnstile-edge starting",
		"edgeId", cfg.EdgeID,
		"httpPort", cfg.HTTP.Port,
		"wsPort", cfg.WS.Port,
		"dbPath", cfg.DBPath,
	)

	// --- database ---
	store, err := db.Open(cfg.DBPath)
	if err != nil {
		log.Error("Failed to open database", "error", err.Error())
		os.Exit(1)
	}

	// --- core services ---
	reg := registry.New(log)
	engine := decision.New(store, log)
	api := apiclient.New(cfg)
	deviceSyncer := devicesync.New(store, reg, log, rfid.Format(cfg.RFIDFormat))
	syncSvc := syncsvc.New(api, store, deviceSyncer, log)
	outboxSvc := outbox.New(store, api, log)

	// --- servers ---
	wsSrv := wsserver.New(cfg, store, reg, engine, log)
	httpSrv := httpapi.New(cfg, store, reg, engine, syncSvc, outboxSvc, log)

	// --- graceful shutdown context ---
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	// Start WS server in background.
	go func() {
		if err := wsSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Error("WebSocket server error", "error", err.Error())
		}
	}()

	// Start HTTP API in background.
	go func() {
		if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Error("HTTP API error", "error", err.Error())
		}
	}()

	// Initial sync + outbox drain (matching JS main() which does both eagerly).
	syncSvc.RunOnce(ctx)
	outboxSvc.RunOnce(ctx)

	// --- ticker loops ---
	syncTicker := time.NewTicker(time.Duration(cfg.SyncIntervalMs) * time.Millisecond)
	outboxTicker := time.NewTicker(time.Duration(cfg.OutboxIntervalMs) * time.Millisecond)
	defer syncTicker.Stop()
	defer outboxTicker.Stop()

	for {
		select {
		case <-ctx.Done():
			log.Warn("Shutting down")
			shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = httpSrv.Shutdown(shutCtx)
			_ = wsSrv.Shutdown(shutCtx)
			log.Info("turnstile-edge stopped")
			return

		case <-syncTicker.C:
			go syncSvc.RunOnce(ctx)

		case <-outboxTicker.C:
			go outboxSvc.RunOnce(ctx)
		}
	}
}
