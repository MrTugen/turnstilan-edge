package syncsvc

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MrTugen/turnstile-edge/internal/apiclient"
	"github.com/MrTugen/turnstile-edge/internal/db"
	"github.com/MrTugen/turnstile-edge/internal/logger"
)

type fakeFetcher struct {
	resp     *apiclient.SnapshotResponse
	err      error
	gate     chan struct{} // if non-nil, blocks Fetch until closed
	calls    atomic.Int32
}

func (f *fakeFetcher) FetchFullSnapshot(ctx context.Context) (*apiclient.SnapshotResponse, error) {
	f.calls.Add(1)
	if f.gate != nil {
		select {
		case <-f.gate:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if f.err != nil {
		return nil, f.err
	}
	return f.resp, nil
}

type fakeStore struct {
	mu       sync.Mutex
	rows     []db.SnapshotParticipant
	version  string
	calls    int
	errOnRun error
}

func (s *fakeStore) ApplySnapshot(rows []db.SnapshotParticipant, version string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls++
	if s.errOnRun != nil {
		return s.errOnRun
	}
	s.rows = rows
	s.version = version
	return nil
}

type fakeDeviceSync struct{ calls atomic.Int32 }

func (f *fakeDeviceSync) SyncAll(_ context.Context) error {
	f.calls.Add(1)
	return nil
}

func TestRunOnceAppliesSnapshotAndKicksDeviceSync(t *testing.T) {
	fetcher := &fakeFetcher{
		resp: &apiclient.SnapshotResponse{
			Version: "v7",
			Participants: []db.SnapshotParticipant{
				{ID: 1, FirstName: "A", LastName: "B"},
			},
		},
	}
	store := &fakeStore{}
	dev := &fakeDeviceSync{}

	svc := New(fetcher, store, dev, logger.Discard())
	svc.RunOnce(context.Background())

	if store.calls != 1 || store.version != "v7" || len(store.rows) != 1 {
		t.Errorf("store = %+v", store)
	}
	if dev.calls.Load() != 1 {
		t.Errorf("device sync calls = %d", dev.calls.Load())
	}
}

func TestRunOnceFetchErrorDoesNotApply(t *testing.T) {
	fetcher := &fakeFetcher{err: errors.New("network down")}
	store := &fakeStore{}
	dev := &fakeDeviceSync{}

	svc := New(fetcher, store, dev, logger.Discard())
	svc.RunOnce(context.Background())

	if store.calls != 0 {
		t.Errorf("store should not be called on fetch error, got %d", store.calls)
	}
	if dev.calls.Load() != 0 {
		t.Errorf("device sync should not run on fetch error, got %d", dev.calls.Load())
	}
}

func TestRunOnceTimeoutLogsAbortedBranch(t *testing.T) {
	// Just verify the timeout-specific branch doesn't panic and skips work.
	fetcher := &fakeFetcher{err: apiclient.ErrTimeout}
	store := &fakeStore{}
	dev := &fakeDeviceSync{}

	svc := New(fetcher, store, dev, logger.Discard())
	svc.RunOnce(context.Background())

	if store.calls != 0 || dev.calls.Load() != 0 {
		t.Error("timeout branch should skip apply and device sync")
	}
}

func TestRunOnceSkipsWhenAlreadyRunning(t *testing.T) {
	gate := make(chan struct{})
	fetcher := &fakeFetcher{
		resp: &apiclient.SnapshotResponse{Version: "v1"},
		gate: gate,
	}
	store := &fakeStore{}
	dev := &fakeDeviceSync{}

	svc := New(fetcher, store, dev, logger.Discard())

	done := make(chan struct{})
	go func() {
		svc.RunOnce(context.Background())
		close(done)
	}()

	// Wait until the first call is parked inside Fetch.
	deadline := time.Now().Add(time.Second)
	for fetcher.calls.Load() == 0 {
		if time.Now().After(deadline) {
			t.Fatal("first RunOnce never started")
		}
		time.Sleep(time.Millisecond)
	}

	// Second concurrent call must return immediately and not increment fetch.
	svc.RunOnce(context.Background())
	if fetcher.calls.Load() != 1 {
		t.Errorf("second RunOnce should not have called Fetch; calls = %d", fetcher.calls.Load())
	}

	close(gate)
	<-done

	if store.calls != 1 {
		t.Errorf("store apply calls = %d, want 1", store.calls)
	}
}

func TestRunOnceApplyErrorSkipsDeviceSync(t *testing.T) {
	fetcher := &fakeFetcher{
		resp: &apiclient.SnapshotResponse{Version: "v1"},
	}
	store := &fakeStore{errOnRun: errors.New("disk full")}
	dev := &fakeDeviceSync{}

	svc := New(fetcher, store, dev, logger.Discard())
	svc.RunOnce(context.Background())

	if dev.calls.Load() != 0 {
		t.Error("device sync should not run when ApplySnapshot fails")
	}
}

func TestNoopDeviceSyncer(t *testing.T) {
	if err := (NoopDeviceSyncer{}).SyncAll(context.Background()); err != nil {
		t.Errorf("noop returned error: %v", err)
	}
}
