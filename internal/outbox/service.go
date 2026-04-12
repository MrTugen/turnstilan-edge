// Package outbox drains the access_events outbox by uploading pending rows to
// the central API. It is a port of src/outbox-service.js — same batch size
// (100), same fallback behaviour when the API omits acceptedEventIds, same
// retry semantics on failure (every still-pending row gets retry_count++).
package outbox

import (
	"context"
	"log/slog"
	"sync"

	"github.com/MrTugen/turnstile-edge/internal/apiclient"
	"github.com/MrTugen/turnstile-edge/internal/db"
)

// batchSize matches the JS `listPendingEvents(100)` constant.
const batchSize = 100

// Uploader is the apiclient surface the outbox needs.
type Uploader interface {
	UploadEvents(ctx context.Context, events []*db.AccessEvent) (*apiclient.EventBatchResponse, error)
}

// Store is the *db.EdgeDB surface the outbox needs.
type Store interface {
	ListPendingEvents(limit int) ([]*db.AccessEvent, error)
	MarkEventsUploaded(ids []string) error
	MarkEventsRetry(ids []string) error
}

// Service uploads pending access events.
type Service struct {
	store    Store
	uploader Uploader
	logger   *slog.Logger

	mu      sync.Mutex
	running bool
}

// New constructs a Service.
func New(store Store, uploader Uploader, logger *slog.Logger) *Service {
	return &Service{
		store:    store,
		uploader: uploader,
		logger:   logger,
	}
}

// RunOnce performs a single drain pass. Concurrent callers serialise through
// a mutex; the second call returns immediately if a drain is already running.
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

	events, err := s.store.ListPendingEvents(batchSize)
	if err != nil {
		s.logger.Warn("Outbox list failed", "error", err.Error())
		return
	}
	if len(events) == 0 {
		return
	}

	resp, err := s.uploader.UploadEvents(ctx, events)
	if err != nil {
		s.handleFailure(err)
		return
	}

	accepted := resp.AcceptedEventIDs
	if len(accepted) == 0 {
		// Match JS: if the API omits acceptedEventIds, treat the whole batch
		// as accepted. This is the path the central API takes today.
		accepted = make([]string, 0, len(events))
		for _, ev := range events {
			accepted = append(accepted, ev.EventID)
		}
	}

	if err := s.store.MarkEventsUploaded(accepted); err != nil {
		s.logger.Warn("MarkEventsUploaded failed", "error", err.Error())
		return
	}
	s.logger.Info("Uploaded access events", "count", len(accepted))
}

// handleFailure mirrors JS: re-list pending events, mark each one as retry so
// retry_count gets incremented, and log the failure.
func (s *Service) handleFailure(uploadErr error) {
	pending, listErr := s.store.ListPendingEvents(batchSize)
	if listErr != nil {
		s.logger.Warn("Outbox re-list after failure failed",
			"uploadError", uploadErr.Error(),
			"listError", listErr.Error(),
		)
		return
	}
	if len(pending) > 0 {
		ids := make([]string, 0, len(pending))
		for _, ev := range pending {
			ids = append(ids, ev.EventID)
		}
		if err := s.store.MarkEventsRetry(ids); err != nil {
			s.logger.Warn("MarkEventsRetry failed", "error", err.Error())
		}
	}
	s.logger.Warn("Event upload failed; retained in outbox", "error", uploadErr.Error())
}
