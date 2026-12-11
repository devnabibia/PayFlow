package api

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"
)

type supabaseUser struct {
	ID               string `json:"id"`
	Email            string `json:"email"`
	EmailConfirmedAt string `json:"email_confirmed_at"`
}

func (s *Server) authenticatedUser(ctx context.Context, token string) (*supabaseUser, error) {
	if token == "" || s.Cfg.SupabaseURL == "" || s.Cfg.SupabasePublishableKey == "" {
		return nil, sql.ErrNoRows
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(s.Cfg.SupabaseURL, "/")+"/auth/v1/user", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("apikey", s.Cfg.SupabasePublishableKey)
	req.Header.Set("Authorization", "Bearer "+token)
	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, sql.ErrNoRows
	}
	var user supabaseUser
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&user); err != nil {
		return nil, err
	}
	if user.ID == "" {
		return nil, sql.ErrNoRows
	}
	return &user, nil
}

func bearerToken(r *http.Request) string {
	value := r.Header.Get("Authorization")
	if !strings.HasPrefix(value, "Bearer ") {
		return ""
	}
	return strings.TrimSpace(strings.TrimPrefix(value, "Bearer "))
}

func (s *Server) currentMerchant(w http.ResponseWriter, r *http.Request) {
	user, err := s.authenticatedUser(r.Context(), bearerToken(r))
	if err != nil {
		writeErr(w, http.StatusUnauthorized, "unauthorized", "valid PayFlow login required")
		return
	}
	var id, name string
	err = s.DB.QueryRowContext(r.Context(), "SELECT id, name FROM merchants WHERE owner_user_id=$1", user.ID).Scan(&id, &name)
	if err == sql.ErrNoRows {
		writeJSON(w, http.StatusOK, map[string]any{"onboarded": false, "email": user.Email})
		return
	}
	if err != nil {
		s.serverError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"onboarded": true, "merchant_id": id, "merchant_name": name, "email": user.Email})
}

var merchantSlugRe = regexp.MustCompile(`[^a-z0-9]+`)

func (s *Server) onboardMerchant(w http.ResponseWriter, r *http.Request) {
	user, err := s.authenticatedUser(r.Context(), bearerToken(r))
	if err != nil {
		writeErr(w, http.StatusUnauthorized, "unauthorized", "verify your email and sign in before creating a workspace")
		return
	}
	var body struct {
		Name string `json:"name"`
	}
	if err := decode(r, &body); err != nil || len(strings.TrimSpace(body.Name)) < 2 || len(body.Name) > 100 {
		writeErr(w, http.StatusBadRequest, "invalid_request", "business name must contain 2 to 100 characters")
		return
	}
	name := strings.TrimSpace(body.Name)
	var existingID string
	err = s.DB.QueryRowContext(r.Context(), "SELECT id FROM merchants WHERE owner_user_id=$1", user.ID).Scan(&existingID)
	if err == nil {
		writeErr(w, http.StatusConflict, "workspace_exists", "this login already has a merchant workspace")
		return
	}
	if err != sql.ErrNoRows {
		s.serverError(w, err)
		return
	}

	random := make([]byte, 6)
	if _, err := rand.Read(random); err != nil {
		s.serverError(w, err)
		return
	}
	slug := strings.Trim(merchantSlugRe.ReplaceAllString(strings.ToLower(name), "-"), "-")
	if len(slug) < 2 {
		slug = "merchant"
	}
	if len(slug) > 25 {
		slug = slug[:25]
	}
	merchantID := slug + "-" + hex.EncodeToString(random[:3])

	keyBytes := make([]byte, 32)
	if _, err := rand.Read(keyBytes); err != nil {
		s.serverError(w, err)
		return
	}
	apiKey := "pf_" + hex.EncodeToString(keyBytes)
	sum := sha256.Sum256([]byte(apiKey))
	_, err = s.DB.ExecContext(r.Context(),
		"INSERT INTO merchants (id,name,api_key_hash,owner_user_id) VALUES ($1,$2,$3,$4)",
		merchantID, name, hex.EncodeToString(sum[:]), user.ID)
	if err != nil {
		s.serverError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{
		"merchant_id": merchantID, "merchant_name": name, "api_key": apiKey,
	})
}

func (s *Server) merchantByBearer(ctx context.Context, token string) (string, error) {
	user, err := s.authenticatedUser(ctx, token)
	if err != nil {
		return "", err
	}
	var id string
	err = s.DB.QueryRowContext(ctx, "SELECT id FROM merchants WHERE owner_user_id=$1", user.ID).Scan(&id)
	return id, err
}
