// Package registry manages the set of connected ACCR turnstile devices. Each
// device is represented by a *Connection that serialises commands through a
// per-device queue, matching the JS DeviceConnection/DeviceRegistry pattern in
// src/device-registry.js.
package registry

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/MrTugen/turnstile-edge/internal/devicesync"
)

// Sender abstracts the underlying WebSocket transport so the registry can be
// tested without a real WS library.
type Sender interface {
	Send(msg []byte) error
	IsOpen() bool
}

// Connection represents a single connected device. Commands are queued and
// sent sequentially (only one outstanding at a time, like the JS Promise
// chain). Responses are matched via maybeResolve, called from the message
// handler.
type Connection struct {
	sn     string
	ws     Sender
	logger *slog.Logger

	mu      sync.Mutex
	pending *pendingCmd
	queue   chan queueItem
	done    chan struct{}
}

type pendingCmd struct {
	expectedRet      string
	expectedEnrollID *int64
	ch               chan cmdResult
}

type cmdResult struct {
	payload json.RawMessage
	err     error
}

type queueItem struct {
	cmd         json.RawMessage
	expectedRet string
	timeoutMs   int
	result      chan cmdResult
}

const defaultTimeoutMs = 8000

// newConnection creates a connection and starts its command pump goroutine.
func newConnection(sn string, ws Sender, logger *slog.Logger) *Connection {
	c := &Connection{
		sn:     sn,
		ws:     ws,
		logger: logger,
		queue:  make(chan queueItem, 64),
		done:   make(chan struct{}),
	}
	go c.pump()
	return c
}

// SN returns the device serial number. Implements devicesync.DeviceConn.
func (c *Connection) SN() string { return c.sn }

// SendCommand queues a command and blocks until a matching response or timeout.
// Implements devicesync.DeviceConn.
func (c *Connection) SendCommand(ctx context.Context, cmd json.RawMessage, expectedRet string) (json.RawMessage, error) {
	return c.SendCommandTimeout(ctx, cmd, expectedRet, defaultTimeoutMs)
}

// SendCommandTimeout is like SendCommand with an explicit timeout.
func (c *Connection) SendCommandTimeout(ctx context.Context, cmd json.RawMessage, expectedRet string, timeoutMs int) (json.RawMessage, error) {
	ch := make(chan cmdResult, 1)
	qi := queueItem{cmd: cmd, expectedRet: expectedRet, timeoutMs: timeoutMs, result: ch}

	select {
	case c.queue <- qi:
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-c.done:
		return nil, fmt.Errorf("device %s connection closed", c.sn)
	}

	select {
	case r := <-ch:
		return r.payload, r.err
	case <-ctx.Done():
		// Cancel the pending command so the pump can proceed.
		c.mu.Lock()
		if c.pending != nil && c.pending.ch == ch {
			c.pending = nil
		}
		c.mu.Unlock()
		return nil, ctx.Err()
	}
}

// pump serialises command sends (like the JS Promise chain).
func (c *Connection) pump() {
	for {
		select {
		case qi := <-c.queue:
			c.execute(qi)
		case <-c.done:
			return
		}
	}
}

func (c *Connection) execute(qi queueItem) {
	if !c.ws.IsOpen() {
		qi.result <- cmdResult{err: fmt.Errorf("device %s is not connected", c.sn)}
		return
	}

	ch := make(chan cmdResult, 1)

	// Parse enrollid from the command for response matching.
	var enrollID *int64
	var parsed struct {
		EnrollID *int64 `json:"enrollid"`
	}
	if json.Unmarshal(qi.cmd, &parsed) == nil && parsed.EnrollID != nil {
		enrollID = parsed.EnrollID
	}

	c.mu.Lock()
	c.pending = &pendingCmd{
		expectedRet:      qi.expectedRet,
		expectedEnrollID: enrollID,
		ch:               ch,
	}
	c.mu.Unlock()

	c.logger.Debug("Send command to device", "sn", c.sn)
	if err := c.ws.Send(qi.cmd); err != nil {
		c.mu.Lock()
		c.pending = nil
		c.mu.Unlock()
		qi.result <- cmdResult{err: err}
		return
	}

	timer := time.NewTimer(time.Duration(qi.timeoutMs) * time.Millisecond)
	defer timer.Stop()

	select {
	case r := <-ch:
		qi.result <- r
	case <-timer.C:
		c.mu.Lock()
		c.pending = nil
		c.mu.Unlock()
		qi.result <- cmdResult{err: fmt.Errorf("timeout waiting for %s from %s", qi.expectedRet, c.sn)}
	case <-c.done:
		qi.result <- cmdResult{err: fmt.Errorf("device %s connection closed", c.sn)}
	}
}

// MaybeResolve tries to match an incoming device message to the currently
// pending command. Returns true if matched (message was consumed).
func (c *Connection) MaybeResolve(payload json.RawMessage) bool {
	var hdr struct {
		Ret      string `json:"ret"`
		EnrollID *int64 `json:"enrollid"`
	}
	if json.Unmarshal(payload, &hdr) != nil {
		return false
	}

	c.mu.Lock()
	p := c.pending
	if p == nil {
		c.mu.Unlock()
		return false
	}
	if hdr.Ret != p.expectedRet {
		c.mu.Unlock()
		return false
	}
	if p.expectedEnrollID != nil && hdr.EnrollID != nil && *hdr.EnrollID != *p.expectedEnrollID {
		c.mu.Unlock()
		return false
	}
	c.pending = nil
	ch := p.ch
	c.mu.Unlock()

	ch <- cmdResult{payload: payload}
	return true
}

// CancelPending cancels any outstanding command with the given reason.
func (c *Connection) CancelPending(reason string) {
	c.mu.Lock()
	p := c.pending
	c.pending = nil
	c.mu.Unlock()

	if p != nil {
		p.ch <- cmdResult{err: errors.New(reason)}
	}
}

// Close shuts down the command pump and cancels any pending work.
func (c *Connection) Close() {
	select {
	case <-c.done:
		return // already closed
	default:
		close(c.done)
	}
	c.CancelPending(fmt.Sprintf("device %s connection closed", c.sn))
}

// Registry manages the set of connected devices.
type Registry struct {
	logger *slog.Logger

	mu    sync.RWMutex
	conns map[string]*Connection
}

// New creates a Registry.
func New(logger *slog.Logger) *Registry {
	return &Registry{
		logger: logger,
		conns:  make(map[string]*Connection),
	}
}

// Register creates or replaces a device connection. If the device is already
// registered, the old connection's pending command is cancelled (matching the
// JS re-register semantics).
func (r *Registry) Register(sn string, ws Sender) *Connection {
	r.mu.Lock()
	defer r.mu.Unlock()

	if old, exists := r.conns[sn]; exists {
		old.CancelPending(fmt.Sprintf("device %s re-registered", sn))
		old.Close()
	}

	conn := newConnection(sn, ws, r.logger)
	r.conns[sn] = conn
	return conn
}

// Unregister removes a device. Its pending command is cancelled.
func (r *Registry) Unregister(sn string) {
	r.mu.Lock()
	conn, exists := r.conns[sn]
	if exists {
		delete(r.conns, sn)
	}
	r.mu.Unlock()

	if conn != nil {
		conn.CancelPending(fmt.Sprintf("device %s disconnected", sn))
		conn.Close()
	}
}

// Get returns the connection for sn, or nil.
func (r *Registry) Get(sn string) *Connection {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.conns[sn]
}

// List returns all active connections. Implements devicesync.Registry.
func (r *Registry) List() []devicesync.DeviceConn {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]devicesync.DeviceConn, 0, len(r.conns))
	for _, c := range r.conns {
		out = append(out, c)
	}
	return out
}
