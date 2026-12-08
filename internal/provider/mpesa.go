package provider

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// MPesaConfig holds Safaricom Daraja credentials. Defaults target the sandbox
// (shortcode 174379 with the public sandbox passkey from the Daraja portal).
type MPesaConfig struct {
	BaseURL        string
	ConsumerKey    string
	ConsumerSecret string
	ShortCode      string
	PassKey        string
	CallbackURL    string
	Timeout        time.Duration // per-request HTTP timeout (default 15s)
}

// MPesa implements STK Push (Lipa na M-Pesa Online) collections against Daraja.
// Payouts (B2C) need Safaricom's X.509 certificate to encrypt the initiator
// password, so they're intentionally left to the bank adapter in this project.
type MPesa struct {
	cfg  MPesaConfig
	http *http.Client

	mu    sync.Mutex
	token string
	exp   time.Time
}

func NewMPesa(cfg MPesaConfig) *MPesa {
	if cfg.Timeout == 0 {
		cfg.Timeout = 15 * time.Second
	}
	return &MPesa{cfg: cfg, http: &http.Client{Timeout: cfg.Timeout}}
}

// classifyNetErr separates "never connected" (safe to retry) from everything else
// (the request may have been delivered, so the outcome is unknown).
func classifyNetErr(err error) error {
	var oe *net.OpError
	if errors.As(err, &oe) && oe.Op == "dial" {
		return err
	}
	return &AmbiguousError{Err: err}
}

func (m *MPesa) Name() string { return "mpesa" }

var msisdnRe = regexp.MustCompile(`^254[17]\d{8}$`)

func (m *MPesa) Validate(kind string, amount int64, dest string) error {
	return validateMPesa(kind, amount, dest)
}

func validateMPesa(kind string, amount int64, dest string) error {
	if kind != "collection" {
		return validationErr("mpesa supports collections only")
	}
	if !msisdnRe.MatchString(dest) {
		return validationErr("destination must be a Kenyan MSISDN in 2547XXXXXXXX / 2541XXXXXXXX format")
	}
	if amount%100 != 0 {
		return validationErr("mpesa amounts must be whole shillings (multiple of 100 minor units)")
	}
	if amount < 100 || amount > 25_000_000 { // KES 1 .. 250,000
		return validationErr("mpesa amount must be between KES 1 and KES 250,000")
	}
	return nil
}

func (m *MPesa) accessToken(ctx context.Context) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.token != "" && time.Now().Before(m.exp) {
		return m.token, nil
	}
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, m.cfg.BaseURL+"/oauth/v1/generate?grant_type=client_credentials", nil)
	req.SetBasicAuth(m.cfg.ConsumerKey, m.cfg.ConsumerSecret)
	resp, err := m.http.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
	if resp.StatusCode != 200 {
		return "", fmt.Errorf("daraja oauth: http %d: %s", resp.StatusCode, truncate(body))
	}
	var out struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   string `json:"expires_in"`
	}
	if err := json.Unmarshal(body, &out); err != nil || out.AccessToken == "" {
		return "", fmt.Errorf("daraja oauth: bad response: %s", truncate(body))
	}
	secs, _ := strconv.Atoi(out.ExpiresIn)
	if secs <= 0 {
		secs = 3500
	}
	m.token = out.AccessToken
	m.exp = time.Now().Add(time.Duration(secs-60) * time.Second)
	return m.token, nil
}

func (m *MPesa) stkPassword() (password, timestamp string) {
	ts := time.Now().In(time.FixedZone("EAT", 3*3600)).Format("20060102150405")
	return base64.StdEncoding.EncodeToString([]byte(m.cfg.ShortCode + m.cfg.PassKey + ts)), ts
}

// post sends a JSON request. If Daraja answers 401 (token revoked or expired before
// its stated lifetime) the cached token is dropped and the call is retried once with
// a fresh one. Classifying the HTTP status is left to the caller.
func (m *MPesa) post(ctx context.Context, path string, payload any, out any) (status int, raw []byte, err error) {
	b, _ := json.Marshal(payload)
	for attempt := 0; ; attempt++ {
		tok, err := m.accessToken(ctx)
		if err != nil {
			return 0, nil, err
		}
		req, _ := http.NewRequestWithContext(ctx, http.MethodPost, m.cfg.BaseURL+path, bytes.NewReader(b))
		req.Header.Set("Authorization", "Bearer "+tok)
		req.Header.Set("Content-Type", "application/json")
		resp, err := m.http.Do(req)
		if err != nil {
			return 0, nil, classifyNetErr(err)
		}
		raw, _ = io.ReadAll(io.LimitReader(resp.Body, 1<<16))
		resp.Body.Close()
		if resp.StatusCode == http.StatusUnauthorized && attempt == 0 {
			m.dropToken(tok)
			continue
		}
		if out != nil && resp.StatusCode == 200 {
			if err := json.Unmarshal(raw, out); err != nil {
				return resp.StatusCode, raw, err
			}
		}
		return resp.StatusCode, raw, nil
	}
}

// dropToken forgets tok if it is still the cached token.
func (m *MPesa) dropToken(tok string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.token == tok {
		m.token = ""
	}
}

func (m *MPesa) Collect(ctx context.Context, r InitRequest) (InitResult, error) {
	pw, ts := m.stkPassword()
	ref := r.Reference
	if ref == "" {
		ref = r.PaymentID
	}
	payload := map[string]any{
		"BusinessShortCode": m.cfg.ShortCode,
		"Password":          pw,
		"Timestamp":         ts,
		"TransactionType":   "CustomerPayBillOnline",
		"Amount":            r.Amount / 100,
		"PartyA":            r.Destination,
		"PartyB":            m.cfg.ShortCode,
		"PhoneNumber":       r.Destination,
		"CallBackURL":       m.cfg.CallbackURL,
		"AccountReference":  trunc(ref, 12),
		"TransactionDesc":   trunc(orDefault(r.Description, "Payment"), 13),
	}
	var out struct {
		CheckoutRequestID   string `json:"CheckoutRequestID"`
		ResponseCode        string `json:"ResponseCode"`
		ResponseDescription string `json:"ResponseDescription"`
	}
	status, raw, err := m.post(ctx, "/mpesa/stkpush/v1/processrequest", payload, &out)
	if err != nil {
		return InitResult{}, err // transient: network / parse
	}
	switch {
	case status == 200 && out.ResponseCode == "0" && out.CheckoutRequestID != "":
		return InitResult{Ref: out.CheckoutRequestID}, nil
	case status == 200:
		return InitResult{}, &RejectedError{Reason: out.ResponseDescription}
	case status == http.StatusUnauthorized, status == http.StatusRequestTimeout, status == http.StatusTooManyRequests:
		// Not a verdict on this payment: bad/revoked credentials or Daraja's spike arrest.
		// Retryable, so the payment stays pending instead of being failed for good.
		return InitResult{}, fmt.Errorf("daraja stkpush: http %d (retryable): %s", status, truncate(raw))
	case status >= 400 && status < 500:
		return InitResult{}, &RejectedError{Reason: fmt.Sprintf("http %d: %s", status, truncate(raw))}
	case status >= 500 && status != http.StatusServiceUnavailable:
		// 500/502/504: the gateway may have forwarded the request before failing.
		return InitResult{}, &AmbiguousError{Err: fmt.Errorf("daraja stkpush: http %d: %s", status, truncate(raw))}
	default:
		return InitResult{}, fmt.Errorf("daraja stkpush: http %d: %s", status, truncate(raw))
	}
}

func (m *MPesa) Payout(context.Context, InitRequest) (InitResult, error) {
	return InitResult{}, ErrUnsupported
}

// Status uses the STK Push Query API. It reports the final result code but, unlike
// the callback, not the receipt number or amount.
func (m *MPesa) Status(ctx context.Context, ref string) (StatusResult, error) {
	pw, ts := m.stkPassword()
	payload := map[string]any{
		"BusinessShortCode": m.cfg.ShortCode, "Password": pw, "Timestamp": ts, "CheckoutRequestID": ref,
	}
	var out struct {
		ResultCode string `json:"ResultCode"`
		ResultDesc string `json:"ResultDesc"`
	}
	status, raw, err := m.post(ctx, "/mpesa/stkpushquery/v1/query", payload, &out)
	if err != nil {
		return StatusResult{}, err
	}
	if status == 200 {
		if out.ResultCode == "0" {
			return StatusResult{Status: StatusSucceeded}, nil
		}
		return StatusResult{Status: StatusFailed, Reason: out.ResultCode + ": " + out.ResultDesc}, nil
	}
	// Daraja answers 500 "The transaction is being processed" while the customer is deciding.
	if strings.Contains(string(raw), "being processed") {
		return StatusResult{Status: StatusPending}, nil
	}
	return StatusResult{}, fmt.Errorf("daraja query: http %d: %s", status, truncate(raw))
}

func (m *MPesa) ParseCallback(body []byte) (Callback, error) { return parseDarajaCallback(body) }

type darajaCallback struct {
	Body struct {
		STK struct {
			MerchantRequestID string `json:"MerchantRequestID"`
			CheckoutRequestID string `json:"CheckoutRequestID"`
			ResultCode        int    `json:"ResultCode"`
			ResultDesc        string `json:"ResultDesc"`
			CallbackMetadata  struct {
				Item []struct {
					Name  string          `json:"Name"`
					Value json.RawMessage `json:"Value"`
				} `json:"Item"`
			} `json:"CallbackMetadata"`
		} `json:"stkCallback"`
	} `json:"Body"`
}

func parseDarajaCallback(body []byte) (Callback, error) {
	var d darajaCallback
	if err := json.Unmarshal(body, &d); err != nil {
		return Callback{}, fmt.Errorf("invalid daraja callback: %w", err)
	}
	stk := d.Body.STK
	if stk.CheckoutRequestID == "" {
		return Callback{}, fmt.Errorf("invalid daraja callback: missing CheckoutRequestID")
	}
	cb := Callback{Ref: stk.CheckoutRequestID}
	if stk.ResultCode != 0 {
		cb.Status = StatusFailed
		cb.Reason = fmt.Sprintf("%d: %s", stk.ResultCode, stk.ResultDesc)
		return cb, nil
	}
	cb.Status = StatusSucceeded
	for _, it := range stk.CallbackMetadata.Item {
		switch it.Name {
		case "MpesaReceiptNumber":
			_ = json.Unmarshal(it.Value, &cb.Receipt)
		case "Amount":
			var f float64
			if json.Unmarshal(it.Value, &f) == nil {
				cb.Amount = int64(math.Round(f * 100))
			}
		}
	}
	return cb, nil
}

func trunc(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

func orDefault(s, d string) string {
	if s == "" {
		return d
	}
	return s
}

func truncate(b []byte) string {
	if len(b) > 300 {
		b = b[:300]
	}
	return string(b)
}
