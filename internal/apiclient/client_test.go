package apiclient

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/MrTugen/turnstile-edge/internal/config"
	"github.com/MrTugen/turnstile-edge/internal/db"
)

func newTestConfig(baseURL string) *config.Config {
	return &config.Config{
		EdgeID:     "edge-test-01",
		EdgeSecret: "s3cret",
		API: config.APIConfig{
			BaseURL:              baseURL,
			SnapshotFullPath:     "/internal/edge/snapshot/full",
			EventsBatchPath:      "/internal/edge/events/batch",
			HealthPath:           "/internal/edge/health",
			SnapshotTimeoutMs:    2000,
			EventUploadTimeoutMs: 2000,
		},
	}
}

func TestFetchFullSnapshotSendsHeadersAndDecodesBody(t *testing.T) {
	var seenAuthEdge, seenAuthSecret, seenContentType, seenPath, seenMethod string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenAuthEdge = r.Header.Get("x-edge-id")
		seenAuthSecret = r.Header.Get("x-edge-secret")
		seenContentType = r.Header.Get("content-type")
		seenPath = r.URL.Path
		seenMethod = r.Method
		w.Header().Set("content-type", "application/json")
		_, _ = w.Write([]byte(`{"version":"v42","participants":[{"id":1,"firstName":"A","lastName":"B","image":"face.jpg","accessRule":0,"stop":0,"status":0}]}`))
	}))
	defer srv.Close()

	c := New(newTestConfig(srv.URL))
	snap, err := c.FetchFullSnapshot(context.Background())
	if err != nil {
		t.Fatalf("FetchFullSnapshot: %v", err)
	}

	if seenMethod != http.MethodGet {
		t.Errorf("method = %q", seenMethod)
	}
	if seenPath != "/internal/edge/snapshot/full" {
		t.Errorf("path = %q", seenPath)
	}
	if seenAuthEdge != "edge-test-01" {
		t.Errorf("x-edge-id = %q", seenAuthEdge)
	}
	if seenAuthSecret != "s3cret" {
		t.Errorf("x-edge-secret = %q", seenAuthSecret)
	}
	if seenContentType != "application/json" {
		t.Errorf("content-type = %q", seenContentType)
	}
	if string(snap.Version) != "v42" {
		t.Errorf("version = %q", snap.Version)
	}
	if len(snap.Participants) != 1 || snap.Participants[0].FirstName != "A" {
		t.Errorf("participants = %+v", snap.Participants)
	}
	if snap.Participants[0].Image == nil || *snap.Participants[0].Image != "face.jpg" {
		t.Errorf("participant image = %v", snap.Participants[0].Image)
	}
}

func TestFetchFullSnapshotNon2xxIsError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	defer srv.Close()

	c := New(newTestConfig(srv.URL))
	_, err := c.FetchFullSnapshot(context.Background())
	if err == nil {
		t.Fatal("expected error on 500")
	}
}

func TestFetchFullSnapshotTimeoutTranslatesToErrTimeout(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(200 * time.Millisecond)
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()

	cfg := newTestConfig(srv.URL)
	cfg.API.SnapshotTimeoutMs = 20
	c := New(cfg)

	_, err := c.FetchFullSnapshot(context.Background())
	if err == nil {
		t.Fatal("expected timeout error")
	}
	if !errors.Is(err, ErrTimeout) {
		t.Errorf("err = %v, want ErrTimeout", err)
	}
}

func TestUploadEventsBodyIsByteCompatibleWithJS(t *testing.T) {
	var seenBody []byte
	var seenMethod, seenPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenMethod = r.Method
		seenPath = r.URL.Path
		seenBody, _ = io.ReadAll(r.Body)
		w.Header().Set("content-type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"acceptedEventIds":["evt-1"]}`))
	}))
	defer srv.Close()

	c := New(newTestConfig(srv.URL))

	checkin := int64(123)
	rfid := "aabbccdd"
	old := int64(0)
	newSt := int64(1)
	logIdx := int64(42)

	events := []*db.AccessEvent{
		{
			EventID:    "evt-1",
			CheckinID:  sql.NullInt64{Int64: checkin, Valid: true},
			RFID:       sql.NullString{String: rfid, Valid: true},
			DeviceSN:   "ZX01",
			Direction:  "entry",
			Decision:   "allow",
			Reason:     "OK",
			OldStatus:  sql.NullInt64{Int64: old, Valid: true},
			NewStatus:  sql.NullInt64{Int64: newSt, Valid: true},
			HappenedAt: "2024-06-15T12:00:00.000Z",
			LogIndex:   sql.NullInt64{Int64: logIdx, Valid: true},
		},
		{
			// nullable fields all unset → must serialize as JSON null
			EventID:    "evt-2",
			DeviceSN:   "ZX02",
			Direction:  "entry",
			Decision:   "deny",
			Reason:     "UNKNOWN_CARD",
			HappenedAt: "2024-06-15T12:00:01.000Z",
		},
	}

	resp, err := c.UploadEvents(context.Background(), events)
	if err != nil {
		t.Fatalf("UploadEvents: %v", err)
	}

	if seenMethod != http.MethodPost {
		t.Errorf("method = %q", seenMethod)
	}
	if seenPath != "/internal/edge/events/batch" {
		t.Errorf("path = %q", seenPath)
	}
	if !resp.OK || len(resp.AcceptedEventIDs) != 1 || resp.AcceptedEventIDs[0] != "evt-1" {
		t.Errorf("response = %+v", resp)
	}

	want := `{"edgeId":"edge-test-01","events":[` +
		`{"eventId":"evt-1","checkinId":123,"rfid":"aabbccdd","deviceSn":"ZX01","direction":"entry","decision":"allow","reason":"OK","oldStatus":0,"newStatus":1,"happenedAt":"2024-06-15T12:00:00.000Z","logIndex":42},` +
		`{"eventId":"evt-2","checkinId":null,"rfid":null,"deviceSn":"ZX02","direction":"entry","decision":"deny","reason":"UNKNOWN_CARD","oldStatus":null,"newStatus":null,"happenedAt":"2024-06-15T12:00:01.000Z","logIndex":null}` +
		`]}`
	if string(seenBody) != want {
		t.Errorf("body mismatch\n got: %s\nwant: %s", string(seenBody), want)
	}

	// Sanity: re-decode and compare structurally too.
	var decoded map[string]any
	if err := json.Unmarshal(seenBody, &decoded); err != nil {
		t.Fatalf("re-decode: %v", err)
	}
	if decoded["edgeId"] != "edge-test-01" {
		t.Errorf("decoded edgeId = %v", decoded["edgeId"])
	}
}

func TestUploadEventsNon2xxIsError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "nope", http.StatusBadRequest)
	}))
	defer srv.Close()

	c := New(newTestConfig(srv.URL))
	_, err := c.UploadEvents(context.Background(), []*db.AccessEvent{
		{EventID: "x", DeviceSN: "ZX01", Direction: "entry", Decision: "allow", Reason: "OK", HappenedAt: "2024-06-15T12:00:00.000Z"},
	})
	if err == nil {
		t.Fatal("expected error on 400")
	}
}
