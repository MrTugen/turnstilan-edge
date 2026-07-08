// Package syncsvc periodically pulls a participant snapshot from the central
// API and applies it to the local SQLite cache. It also kicks the device-sync
// pipeline (Phase 5) so connected turnstiles get the new participant payloads.
//
// This is a port of src/sync-service.js. The mutex behaviour matches the JS
// `this.running` flag — a second concurrent RunOnce returns immediately
// instead of stacking another fetch on top of the first.
package syncsvc

import (
	"context"
	"errors"
	"log/slog"
	"sync"

	"github.com/MrTugen/turnstile-edge/internal/apiclient"
	"github.com/MrTugen/turnstile-edge/internal/db"
)

// SnapshotFetcher is the subset of *apiclient.Client RunOnce uses. The
// interface lets tests inject a fake without standing up an httptest server.
type SnapshotFetcher interface {
	FetchFullSnapshot(ctx context.Context) (*apiclient.SnapshotResponse, error)
}

// Store is the subset of *db.EdgeDB that the sync service writes to.
type Store interface {
	ApplySnapshot(rows []db.SnapshotParticipant, version string) error
}

// DeviceSyncer pushes the freshly applied snapshot out to connected devices.
// In Phase 4 this is satisfied by NoopDeviceSyncer; the real implementation
// lives in internal/devicesync (Phase 5).
type DeviceSyncer interface {
	SyncAll(ctx context.Context) error
}

// NoopDeviceSyncer is the Phase 4 placeholder used until devicesync lands.
type NoopDeviceSyncer struct{}

// SyncAll is a no-op.
func (NoopDeviceSyncer) SyncAll(_ context.Context) error { return nil }

// Service runs participant snapshot syncs on demand or via a ticker loop.
type Service struct {
	api    SnapshotFetcher
	store  Store
	device DeviceSyncer
	logger *slog.Logger

	mu      sync.Mutex
	running bool
}

// New constructs a Service. device may be NoopDeviceSyncer{} during Phase 4.
func New(api SnapshotFetcher, store Store, device DeviceSyncer, logger *slog.Logger) *Service {
	return &Service{
		api:    api,
		store:  store,
		device: device,
		logger: logger,
	}
}

// RunOnce performs a single fetch+apply cycle. Concurrent callers serialise
// through a mutex; if a sync is already running, the second call returns
// immediately (matching JS `if (this.running) return`).
func (s *Service) RunOnce(ctx context.Context) {
	s.mu.Lock()
	if s.running {
		s.mu.Unlock()
		return
	}
	s.running = true
	s.mu.Unlock()

	defer func() {
		s.mu.Lock()
		s.running = false
		s.mu.Unlock()
	}()

	snap, err := s.api.FetchFullSnapshot(ctx)
	if err != nil {
		if errors.Is(err, apiclient.ErrTimeout) {
			s.logger.Warn("Snapshot sync aborted; keeping local state", "error", err.Error())
		} else {
			s.logger.Warn("Snapshot sync failed; keeping local state", "error", err.Error())
		}
		return
	}

	version := string(snap.Version)
	if err := s.store.ApplySnapshot(snap.Participants, version); err != nil {
		s.logger.Warn("Snapshot apply failed; keeping local state", "error", err.Error())
		return
	}
	s.logger.Info("Snapshot applied",
		"count", len(snap.Participants),
		"version", version,
	)

	if err := s.device.SyncAll(ctx); err != nil {
		s.logger.Warn("Device sync after snapshot failed", "error", err.Error())
	}
}
