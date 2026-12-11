package api

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"
)

func (s *Server) cardspaceDashboard(w http.ResponseWriter, r *http.Request, _ string) {
	user, err := s.authenticatedUser(r.Context(), bearerToken(r))
	if err != nil {
		writeErr(w, http.StatusUnauthorized, "unauthorized", "valid PayFlow login required")
		return
	}
	if strings.TrimSpace(user.Email) == "" || strings.TrimSpace(user.EmailConfirmedAt) == "" {
		writeErr(w, http.StatusForbidden, "email_not_verified", "verify your PayFlow email before activating Cardspace")
		return
	}
	if strings.TrimSpace(s.Cfg.CardspaceURL) == "" || len(strings.TrimSpace(s.Cfg.CardspaceServiceSecret)) < 32 {
		writeErr(w, http.StatusServiceUnavailable, "cardspace_not_configured", "Cardspace account linking is not configured")
		return
	}

	payload, err := json.Marshal(map[string]string{
		"subject": user.ID,
		"email":   strings.ToLower(strings.TrimSpace(user.Email)),
	})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "internal_error", "could not prepare Cardspace identity")
		return
	}
	ctx := r.Context()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(s.Cfg.CardspaceURL, "/")+"/internal/v1/payflow/dashboard", bytes.NewReader(payload))
	if err != nil {
		writeErr(w, http.StatusBadGateway, "cardspace_unavailable", "could not connect to Cardspace")
		return
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-PayFlow-Service-Secret", s.Cfg.CardspaceServiceSecret)

	client := &http.Client{Timeout: 8 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		writeErr(w, http.StatusBadGateway, "cardspace_unavailable", "Cardspace is temporarily unavailable")
		return
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		writeErr(w, http.StatusBadGateway, "cardspace_unavailable", "could not read Cardspace response")
		return
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(resp.StatusCode)
		_, _ = w.Write(body)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}
