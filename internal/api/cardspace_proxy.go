package api

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"
)

type cardspaceProxyInput struct {
	Method         string          `json:"method"`
	Path           string          `json:"path"`
	Body           json.RawMessage `json:"body"`
	IdempotencyKey string          `json:"idempotency_key"`
}

var cardspaceCardPath = regexp.MustCompile(`^/api/v1/cards/[0-9]+(?:/(?:activate|deactivate|limit))?$`)
var cardspaceTransferReceiptPath = regexp.MustCompile(`^/api/v1/wallet/transfers/[0-9]+/receipt$`)
var cardspaceNotificationPath = regexp.MustCompile(`^/api/v1/notifications/[0-9]+/read$`)
var cardspaceTransactionPath = regexp.MustCompile(`^/api/v1/transactions/[0-9]+$`)
var cardspaceSessionPath = regexp.MustCompile(`^/api/v1/wallet/sessions/[A-Za-z0-9_-]+$`)

func allowedCardspaceOperation(method, path string) bool {
	if strings.Contains(path, "..") || strings.Contains(path, "//") || strings.ContainsAny(path, "\\\x00") {
		return false
	}
	exact := map[string]map[string]bool{
		"/api/v1/wallet":                    {"GET": true},
		"/api/v1/wallet/limits":             {"GET": true},
		"/api/v1/wallet/sessions":           {"GET": true},
		"/api/v1/wallet/disputes":           {"GET": true, "POST": true},
		"/api/v1/wallet/transfers":          {"GET": true, "POST": true},
		"/api/v1/wallet/merchant/me":           {"GET": true},
		"/api/v1/wallet/merchant/register":     {"POST": true},
		"/api/v1/wallet/merchant/resolve":      {"POST": true},
		"/api/v1/wallet/merchant/pay":          {"POST": true},
		"/api/v1/wallet/statements":         {"GET": true},
		"/api/v1/wallet/profile":            {"GET": true, "PUT": true},
		"/api/v1/wallet/recipients/resolve": {"POST": true},
		"/api/v1/wallet/pin":                {"GET": true, "PUT": true},
		"/api/v1/notifications":             {"GET": true},
		"/api/v1/notifications/read-all":    {"POST": true},
		"/api/v1/cards":                     {"GET": true, "POST": true},
		"/api/v1/transactions":              {"GET": true, "POST": true},
		"/api/v1/transactions/summary":      {"GET": true},
		"/api/v1/transactions/trend":        {"GET": true},
		"/api/v1/transactions/report":       {"GET": true},
		"/api/v1/approvals":                 {"GET": true, "POST": true},
	}
	if methods, ok := exact[path]; ok && methods[method] {
		return true
	}
	if method == "POST" && (strings.HasSuffix(path, "/activate") || strings.HasSuffix(path, "/deactivate")) && cardspaceCardPath.MatchString(path) {
		return true
	}
	if method == "GET" && (cardspaceCardPath.MatchString(path) || cardspaceTransferReceiptPath.MatchString(path) || cardspaceNotificationPath.MatchString(path) || cardspaceTransactionPath.MatchString(path) || cardspaceSessionPath.MatchString(path)) {
		return true
	}
	if method == "PUT" && cardspaceCardPath.MatchString(path) {
		return true
	}
	if method == "DELETE" && (cardspaceCardPath.MatchString(path) || cardspaceSessionPath.MatchString(path)) {
		return true
	}
	return false
}

func (s *Server) cardspaceProxy(w http.ResponseWriter, r *http.Request, _ string) {
	user, err := s.authenticatedUser(r.Context(), bearerToken(r))
	if err != nil {
		writeErr(w, http.StatusUnauthorized, "unauthorized", "valid PayFlow login required")
		return
	}
	if strings.TrimSpace(user.Email) == "" || strings.TrimSpace(user.EmailConfirmedAt) == "" {
		writeErr(w, http.StatusForbidden, "email_not_verified", "verify your PayFlow email before using Cardspace")
		return
	}
	if strings.TrimSpace(s.Cfg.CardspaceURL) == "" || len(strings.TrimSpace(s.Cfg.CardspaceServiceSecret)) < 32 {
		writeErr(w, http.StatusServiceUnavailable, "cardspace_not_configured", "Cardspace operations are not configured")
		return
	}
	var in cardspaceProxyInput
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&in); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid_request", "invalid Cardspace operation")
		return
	}
	in.Method = strings.ToUpper(strings.TrimSpace(in.Method))
	path := in.Path
	if q := strings.IndexByte(path, '?'); q >= 0 {
		path = path[:q]
	}
	if !strings.HasPrefix(path, "/api/v1/") || !allowedCardspaceOperation(in.Method, path) {
		writeErr(w, http.StatusForbidden, "operation_not_allowed", "this Cardspace operation is not available through PayFlow")
		return
	}
	payload, err := json.Marshal(map[string]any{
		"subject":         user.ID,
		"email":           strings.ToLower(strings.TrimSpace(user.Email)),
		"method":          in.Method,
		"path":            in.Path,
		"body":            in.Body,
		"idempotency_key": in.IdempotencyKey,
	})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "internal_error", "could not prepare Cardspace operation")
		return
	}
	req, err := http.NewRequestWithContext(r.Context(), http.MethodPost, strings.TrimRight(s.Cfg.CardspaceURL, "/")+"/internal/v1/payflow/proxy", bytes.NewReader(payload))
	if err != nil {
		writeErr(w, http.StatusBadGateway, "cardspace_unavailable", "could not connect to Cardspace")
		return
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-PayFlow-Service-Secret", s.Cfg.CardspaceServiceSecret)
	resp, err := (&http.Client{Timeout: 12 * time.Second}).Do(req)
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
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(resp.StatusCode)
	_, _ = w.Write(body)
}
