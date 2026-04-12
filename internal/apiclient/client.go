// Package apiclient is the HTTP client used to talk to the central API. It
// fetches participant snapshots and uploads access event batches. Headers,
// timeouts, and request body shapes are byte-compatible with the previous
// Node.js src/api-client.js so the central API does not need any changes.
package apiclient

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/MrTugen/turnstile-edge/internal/config"
	"github.com/MrTugen/turnstile-edge/internal/db"
)

// Client is the HTTP client.
type Client struct {
	cfg  *config.Config
	http *http.Client
}

// New constructs a Client backed by an http.Client without an outer timeout —
// per-request timeouts are applied via context.WithTimeout in each method.
func New(cfg *config.Config) *Client {
	return &Client{
		cfg:  cfg,
		http: &http.Client{},
	}
}

// FetchFullSnapshot performs GET {baseURL}{snapshotFullPath}. Errors include
// transport failures, non-2xx responses, JSON decode errors, and a timeout
// after cfg.API.SnapshotTimeoutMs.
func (c *Client) FetchFullSnapshot(ctx context.Context) (*SnapshotResponse, error) {
	timeout := time.Duration(c.cfg.API.SnapshotTimeoutMs) * time.Millisecond
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.cfg.API.BaseURL+c.cfg.API.SnapshotFullPath, nil)
	if err != nil {
		return nil, err
	}
	c.applyHeaders(req)

	body, err := c.do(req, timeout)
	if err != nil {
		return nil, err
	}

	var out SnapshotResponse
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, fmt.Errorf("decode snapshot: %w", err)
	}
	return &out, nil
}

// UploadEvents performs POST {baseURL}{eventsBatchPath} with the provided
// events. The request body shape is byte-identical to the Node.js client.
func (c *Client) UploadEvents(ctx context.Context, events []*db.AccessEvent) (*EventBatchResponse, error) {
	timeout := time.Duration(c.cfg.API.EventUploadTimeoutMs) * time.Millisecond
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	payloads := make([]EventPayload, 0, len(events))
	for _, ev := range events {
		payloads = append(payloads, EventFromAccessEvent(ev))
	}
	body, err := json.Marshal(EventBatchRequest{
		EdgeID: c.cfg.EdgeID,
		Events: payloads,
	})
	if err != nil {
		return nil, fmt.Errorf("encode events: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.cfg.API.BaseURL+c.cfg.API.EventsBatchPath, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	c.applyHeaders(req)

	respBody, err := c.do(req, timeout)
	if err != nil {
		return nil, err
	}

	var out EventBatchResponse
	if err := json.Unmarshal(respBody, &out); err != nil {
		return nil, fmt.Errorf("decode batch response: %w", err)
	}
	return &out, nil
}

func (c *Client) applyHeaders(req *http.Request) {
	req.Header.Set("content-type", "application/json")
	req.Header.Set("x-edge-id", c.cfg.EdgeID)
	req.Header.Set("x-edge-secret", c.cfg.EdgeSecret)
}

// do sends the request, surfaces non-2xx as an error containing the body, and
// translates context.DeadlineExceeded into ErrTimeout so callers can detect
// the abort case (matches the JS AbortError special case).
func (c *Client) do(req *http.Request, timeout time.Duration) ([]byte, error) {
	resp, err := c.http.Do(req)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return nil, fmt.Errorf("%w: %s after %s", ErrTimeout, req.URL.Path, timeout)
		}
		return nil, err
	}
	defer resp.Body.Close()

	body, readErr := io.ReadAll(resp.Body)
	if readErr != nil {
		return nil, readErr
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("API %d: %s", resp.StatusCode, string(body))
	}
	return body, nil
}

// ErrTimeout is returned when a request hits its per-call deadline. Callers
// (the sync service) special-case this for log wording so it remains visually
// distinct from generic transport failures.
var ErrTimeout = errors.New("API request aborted")
