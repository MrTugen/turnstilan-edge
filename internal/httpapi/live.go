package httpapi

import (
	"embed"
	"net/http"
	"net/url"
	"strings"
)

//go:embed web/*
var liveFiles embed.FS

func (s *Server) handleLivePage(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Security-Policy", "default-src 'self'; img-src 'self' http: https:; object-src 'none'; base-uri 'none'; frame-ancestors 'self'")
	w.Header().Set("Referrer-Policy", "no-referrer")
	s.serveLiveFile(w, "index.html", "text/html; charset=utf-8")
}

func (s *Server) handleLiveAsset(w http.ResponseWriter, r *http.Request) {
	contentType := "text/javascript; charset=utf-8"
	switch r.URL.Path {
	case "/live.css":
		contentType = "text/css; charset=utf-8"
	case "/favicon.svg":
		contentType = "image/svg+xml"
	}
	w.Header().Set("Cache-Control", "no-cache")
	s.serveLiveFile(w, strings.TrimPrefix(r.URL.Path, "/"), contentType)
}

func (s *Server) serveLiveFile(w http.ResponseWriter, name, contentType string) {
	data, err := liveFiles.ReadFile("web/" + name)
	if err != nil {
		http.Error(w, "File not found", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write(data)
}

func (s *Server) handlePassages(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	passages, err := s.db.ListRecentPassages(r.Context())
	if err != nil {
		s.logger.Error("List live passages failed", "error", err.Error())
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "database error"})
		return
	}
	for i := range passages {
		passages[i].ImageURL = s.participantImageURL(passages[i].Image)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "edgeId": s.cfg.EdgeID, "passages": passages,
	})
}

func (s *Server) participantImageURL(filename string) string {
	filename = strings.TrimSpace(filename)
	// ICv4 stores a filename, never a URL or path. Refuse paths and schemes
	// rather than letting snapshot data choose a different image origin.
	if filename == "" || filename == "." || filename == ".." || strings.ContainsAny(filename, "/\\:") {
		return ""
	}
	base := s.cfg.ParticipantImageBaseURL
	if base == "" {
		api, err := url.Parse(s.cfg.API.BaseURL)
		if err != nil {
			return ""
		}
		base = api.Scheme + "://" + api.Host + "/api/img/tmp/"
	}
	u, err := url.Parse(strings.TrimRight(base, "/") + "/")
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil {
		return ""
	}
	u.Path += filename
	u.RawPath = ""
	u.RawQuery = ""
	u.Fragment = ""
	return u.String()
}
