package registry

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/MrTugen/turnstile-edge/internal/logger"
)

// --- fake WS sender ---

type fakeSender struct {
	mu       sync.Mutex
	sent     [][]byte
	open     bool
	sendErr  error
}

func newFakeSender() *fakeSender {
	return &fakeSender{open: true}
}

func (s *fakeSender) Send(msg []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.sendErr != nil {
		return s.sendErr
	}
	s.sent = append(s.sent, msg)
	return nil
}

func (s *fakeSender) IsOpen() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.open
}

func (s *fakeSender) close() {
	s.mu.Lock()
	s.open = false
	s.mu.Unlock()
}

// --- tests ---

func TestRegistryRegisterAndGet(t *testing.T) {
	reg := New(logger.Discard())
	ws := newFakeSender()

	conn := reg.Register("ZX01", ws)
	defer conn.Close()

	if conn.SN() != "ZX01" {
		t.Errorf("SN = %q", conn.SN())
	}
	if reg.Get("ZX01") != conn {
		t.Error("Get should return same connection")
	}
	if reg.Get("ZX99") != nil {
		t.Error("Get for unknown should return nil")
	}
}

func TestRegistryList(t *testing.T) {
	reg := New(logger.Discard())
	ws1 := newFakeSender()
	ws2 := newFakeSender()

	c1 := reg.Register("ZX01", ws1)
	c2 := reg.Register("ZX02", ws2)
	defer c1.Close()
	defer c2.Close()

	list := reg.List()
	if len(list) != 2 {
		t.Fatalf("list len = %d", len(list))
	}
}

func TestRegistryUnregister(t *testing.T) {
	reg := New(logger.Discard())
	ws := newFakeSender()

	conn := reg.Register("ZX01", ws)
	reg.Unregister("ZX01")

	if reg.Get("ZX01") != nil {
		t.Error("should be nil after unregister")
	}
	// pump should be shut down
	_ = conn
}

func TestRegistryReRegisterCancelsPending(t *testing.T) {
	reg := New(logger.Discard())
	ws := newFakeSender()

	conn := reg.Register("ZX01", ws)

	// Start a command that will block.
	errCh := make(chan error, 1)
	go func() {
		_, err := conn.SendCommandTimeout(context.Background(), json.RawMessage(`{"cmd":"test"}`), "test", 5000)
		errCh <- err
	}()

	// Give it a moment to send.
	time.Sleep(20 * time.Millisecond)

	// Re-register should cancel the pending command on the old connection.
	ws2 := newFakeSender()
	conn2 := reg.Register("ZX01", ws2)
	defer conn2.Close()

	select {
	case err := <-errCh:
		if err == nil {
			t.Error("expected error from cancelled command")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for cancellation")
	}
}

func TestConnectionSendAndResolve(t *testing.T) {
	reg := New(logger.Discard())
	ws := newFakeSender()
	conn := reg.Register("ZX01", ws)
	defer conn.Close()

	done := make(chan json.RawMessage, 1)
	go func() {
		resp, err := conn.SendCommandTimeout(context.Background(), json.RawMessage(`{"cmd":"ping"}`), "ping", 2000)
		if err != nil {
			t.Error(err)
		}
		done <- resp
	}()

	// Wait for the command to be sent.
	time.Sleep(20 * time.Millisecond)

	// Simulate device response.
	ok := conn.MaybeResolve(json.RawMessage(`{"ret":"ping","result":true}`))
	if !ok {
		t.Fatal("MaybeResolve should match")
	}

	select {
	case resp := <-done:
		var m map[string]any
		if json.Unmarshal(resp, &m) != nil {
			t.Fatalf("bad response: %s", resp)
		}
		if m["result"] != true {
			t.Errorf("result = %v", m["result"])
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out")
	}
}

func TestConnectionTimeout(t *testing.T) {
	reg := New(logger.Discard())
	ws := newFakeSender()
	conn := reg.Register("ZX01", ws)
	defer conn.Close()

	_, err := conn.SendCommandTimeout(context.Background(), json.RawMessage(`{"cmd":"slow"}`), "slow", 50)
	if err == nil {
		t.Fatal("expected timeout error")
	}
}

func TestMaybeResolveNoMatch(t *testing.T) {
	reg := New(logger.Discard())
	ws := newFakeSender()
	conn := reg.Register("ZX01", ws)
	defer conn.Close()

	go func() {
		conn.SendCommandTimeout(context.Background(), json.RawMessage(`{"cmd":"a"}`), "a", 2000)
	}()
	time.Sleep(20 * time.Millisecond)

	// Wrong ret should not match.
	ok := conn.MaybeResolve(json.RawMessage(`{"ret":"b","result":true}`))
	if ok {
		t.Error("should not match wrong ret")
	}

	// No pending → should not match.
	conn.CancelPending("test cleanup")
	time.Sleep(10 * time.Millisecond)
	ok = conn.MaybeResolve(json.RawMessage(`{"ret":"a","result":true}`))
	if ok {
		t.Error("should not match with no pending")
	}
}
