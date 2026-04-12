package outbox

import (
	"context"
	"errors"
	"testing"

	"github.com/MrTugen/turnstile-edge/internal/apiclient"
	"github.com/MrTugen/turnstile-edge/internal/db"
	"github.com/MrTugen/turnstile-edge/internal/logger"
)

type fakeStore struct {
	pending      []*db.AccessEvent
	listCalls    int
	uploadedIDs  []string
	retryIDs     []string
	listErr      error
	markUpErr    error
	markRetryErr error
}

func (s *fakeStore) ListPendingEvents(limit int) ([]*db.AccessEvent, error) {
	s.listCalls++
	if s.listErr != nil {
		return nil, s.listErr
	}
	return s.pending, nil
}

func (s *fakeStore) MarkEventsUploaded(ids []string) error {
	if s.markUpErr != nil {
		return s.markUpErr
	}
	s.uploadedIDs = append(s.uploadedIDs, ids...)
	// remove uploaded ids from pending
	s.pending = filterOut(s.pending, ids)
	return nil
}

func (s *fakeStore) MarkEventsRetry(ids []string) error {
	if s.markRetryErr != nil {
		return s.markRetryErr
	}
	s.retryIDs = append(s.retryIDs, ids...)
	return nil
}

func filterOut(events []*db.AccessEvent, ids []string) []*db.AccessEvent {
	drop := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		drop[id] = struct{}{}
	}
	out := events[:0]
	for _, ev := range events {
		if _, ok := drop[ev.EventID]; !ok {
			out = append(out, ev)
		}
	}
	return out
}

type fakeUploader struct {
	resp *apiclient.EventBatchResponse
	err  error
	last []*db.AccessEvent
}

func (u *fakeUploader) UploadEvents(_ context.Context, events []*db.AccessEvent) (*apiclient.EventBatchResponse, error) {
	u.last = events
	if u.err != nil {
		return nil, u.err
	}
	return u.resp, nil
}

func mkEvent(id string) *db.AccessEvent {
	return &db.AccessEvent{
		EventID:    id,
		DeviceSN:   "ZX01",
		Direction:  "entry",
		Decision:   "allow",
		Reason:     "OK",
		HappenedAt: "2024-06-15T12:00:00.000Z",
	}
}

func TestRunOnceEmptyPendingNoOp(t *testing.T) {
	store := &fakeStore{}
	uploader := &fakeUploader{}
	svc := New(store, uploader, logger.Discard())

	svc.RunOnce(context.Background())

	if uploader.last != nil {
		t.Error("uploader should not be called for empty pending list")
	}
	if len(store.uploadedIDs) != 0 || len(store.retryIDs) != 0 {
		t.Errorf("store calls = %+v / %+v", store.uploadedIDs, store.retryIDs)
	}
}

func TestRunOnceHappyPathMarksServerAcceptedIDs(t *testing.T) {
	store := &fakeStore{
		pending: []*db.AccessEvent{mkEvent("a"), mkEvent("b"), mkEvent("c")},
	}
	uploader := &fakeUploader{
		resp: &apiclient.EventBatchResponse{
			OK:               true,
			AcceptedEventIDs: []string{"a", "b"}, // server accepted only 2 of 3
		},
	}
	svc := New(store, uploader, logger.Discard())

	svc.RunOnce(context.Background())

	if len(store.uploadedIDs) != 2 || store.uploadedIDs[0] != "a" || store.uploadedIDs[1] != "b" {
		t.Errorf("uploadedIDs = %v", store.uploadedIDs)
	}
	if len(store.retryIDs) != 0 {
		t.Errorf("retryIDs = %v, want empty", store.retryIDs)
	}
}

func TestRunOnceFallbackWhenAcceptedIDsMissing(t *testing.T) {
	store := &fakeStore{
		pending: []*db.AccessEvent{mkEvent("a"), mkEvent("b")},
	}
	uploader := &fakeUploader{
		resp: &apiclient.EventBatchResponse{OK: true}, // no AcceptedEventIDs
	}
	svc := New(store, uploader, logger.Discard())

	svc.RunOnce(context.Background())

	if len(store.uploadedIDs) != 2 || store.uploadedIDs[0] != "a" || store.uploadedIDs[1] != "b" {
		t.Errorf("uploadedIDs = %v, want both events as fallback", store.uploadedIDs)
	}
}

func TestRunOnceUploadFailureMarksRetry(t *testing.T) {
	store := &fakeStore{
		pending: []*db.AccessEvent{mkEvent("a"), mkEvent("b")},
	}
	uploader := &fakeUploader{err: errors.New("503")}
	svc := New(store, uploader, logger.Discard())

	svc.RunOnce(context.Background())

	if len(store.retryIDs) != 2 {
		t.Errorf("retryIDs = %v, want 2", store.retryIDs)
	}
	if len(store.uploadedIDs) != 0 {
		t.Errorf("uploadedIDs = %v, want empty", store.uploadedIDs)
	}
	// list should be called twice: once for the upload, once for retry collection
	if store.listCalls != 2 {
		t.Errorf("listCalls = %d, want 2", store.listCalls)
	}
}

func TestRunOnceUploadFailureWithEmptyRetryList(t *testing.T) {
	// Emulate the "uploaded by another writer between attempts" race: upload
	// fails but the re-list returns empty, so MarkEventsRetry is never called.
	store := &raceStore{
		first: []*db.AccessEvent{mkEvent("a")},
	}
	uploader := &fakeUploader{err: errors.New("network")}
	svc := New(store, uploader, logger.Discard())

	svc.RunOnce(context.Background())

	if store.retryCalled {
		t.Error("MarkEventsRetry should not be called when re-list is empty")
	}
}

// raceStore returns `first` on the first List call and an empty slice after.
type raceStore struct {
	first       []*db.AccessEvent
	calls       int
	retryCalled bool
}

func (s *raceStore) ListPendingEvents(limit int) ([]*db.AccessEvent, error) {
	s.calls++
	if s.calls == 1 {
		return s.first, nil
	}
	return nil, nil
}

func (s *raceStore) MarkEventsUploaded(ids []string) error { return nil }

func (s *raceStore) MarkEventsRetry(ids []string) error {
	s.retryCalled = true
	return nil
}
