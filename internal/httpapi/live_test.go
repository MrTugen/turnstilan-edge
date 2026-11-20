package httpapi

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MrTugen/turnstile-edge/internal/config"
	"github.com/MrTugen/turnstile-edge/internal/db"
	"github.com/MrTugen/turnstile-edge/internal/decision"
	"github.com/MrTugen/turnstile-edge/internal/registry"
)

func liveTestServer(t *testing.T) (*Server, *db.EdgeDB) {
	t.Helper()
	store, err := db.Open(filepath.Join(t.TempDir(), "edge.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	cfg := &config.Config{EdgeID: "test-edge", API: config.APIConfig{BaseURL: "https://ic.example/api"}}
	s := New(cfg, store, registry.New(logger), decision.New(store, logger), nil, nil, logger)
	return s, store
}

func TestLivePageAndEmbeddedAssets(t *testing.T) {
	s, _ := liveTestServer(t)
	for path, contentType := range map[string]string{
		"/": "text/html", "/live.css": "text/css", "/live.js": "text/javascript",
		"/favicon.svg": "image/svg+xml",
	} {
		r := httptest.NewRecorder()
		s.httpSrv.Handler.ServeHTTP(r, httptest.NewRequest(http.MethodGet, path, nil))
		if r.Code != http.StatusOK || !strings.HasPrefix(r.Header().Get("Content-Type"), contentType) || r.Body.Len() == 0 {
			t.Errorf("%s: status %d, headers %v", path, r.Code, r.Header())
		}
	}
}

func TestLiveAPIReflectsScanAndCancel(t *testing.T) {
	s, store := liveTestServer(t)
	image, uid := "ada.jpg", "aabb"
	if err := store.ApplySnapshot([]db.SnapshotParticipant{{ID: 1, FirstName: "Ada", LastName: "Lovelace", RFID: &uid, Image: &image}}, "v1"); err != nil {
		t.Fatal(err)
	}
	request := func(method, path, body string) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRecorder()
		s.httpSrv.Handler.ServeHTTP(r, httptest.NewRequest(method, path, strings.NewReader(body)))
		if r.Code != http.StatusOK {
			t.Fatalf("%s %s: %d %s", method, path, r.Code, r.Body.String())
		}
		return r
	}
	initial := request(http.MethodGet, "/api/passages", "")
	if !strings.Contains(initial.Body.String(), `"passages":[]`) {
		t.Fatalf("empty history must be an array: %s", initial.Body.String())
	}
	request(http.MethodPost, "/scan", `{"uid":"aabb","deviceName":"gate-1"}`)
	r := request(http.MethodGet, "/api/passages", "")
	var response struct {
		OK       bool         `json:"ok"`
		Passages []db.Passage `json:"passages"`
	}
	if err := json.Unmarshal(r.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if !response.OK || len(response.Passages) != 1 || response.Passages[0].ImageURL != "https://ic.example/api/img/tmp/ada.jpg" {
		t.Fatalf("unexpected live response: %s", r.Body.String())
	}
	for _, secret := range []string{"rfid", "birthday", "rawPayload", "accessRule"} {
		if strings.Contains(r.Body.String(), `"`+secret+`"`) {
			t.Errorf("live response leaks %s", secret)
		}
	}
	if r.Header().Get("Cache-Control") != "no-store" {
		t.Error("live response must not be cached")
	}
	request(http.MethodPost, "/passage-cancel", `{"uid":"aabb","deviceName":"gate-1"}`)
	r = request(http.MethodGet, "/api/passages", "")
	if !strings.Contains(r.Body.String(), `"passages":[]`) {
		t.Fatalf("cancelled entry must disappear: %s", r.Body.String())
	}
	// History filtering must leave the upload/outbox contract unchanged.
	events, err := store.ListPendingEvents(100)
	if err != nil || len(events) != 2 {
		t.Fatalf("outbox: %d events, err: %v", len(events), err)
	}
}

func TestParticipantImageURL(t *testing.T) {
	s, _ := liveTestServer(t)
	for _, filename := range []string{"", "../secret", "https://evil.example/face.jpg", `..\secret`, ".", ".."} {
		if got := s.participantImageURL(filename); got != "" {
			t.Errorf("unsafe image %q produced %q", filename, got)
		}
	}
	s.cfg.ParticipantImageBaseURL = "https://images.example/people"
	if got := s.participantImageURL("ada #1.jpg"); got != "https://images.example/people/ada%20%231.jpg" {
		t.Errorf("custom image base: %q", got)
	}
	s.cfg.ParticipantImageBaseURL = "javascript:alert(1)"
	if got := s.participantImageURL("ada.jpg"); got != "" {
		t.Errorf("unsafe image base produced %q", got)
	}
}
