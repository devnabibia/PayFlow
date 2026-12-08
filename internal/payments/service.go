package payments

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/example/payflow/internal/cache"
	"github.com/example/payflow/internal/db"
	"github.com/example/payflow/internal/idempotency"
	"github.com/example/payflow/internal/ledger"
	"github.com/example/payflow/internal/metrics"
	"github.com/example/payflow/internal/provider"
	"github.com/example/payflow/internal/recon"
	"github.com/example/payflow/internal/webhook"
)

// ErrIdempotencyMismatch: same Idempotency-Key, different request body.
var ErrIdempotencyMismatch = idempotency.ErrMismatch

type Settings struct {
	Currency        string
	FeeBPS          int64         // collection fee in basis points
	MaxInitAttempts int           // give up initiating after this many tries
	InitLease       time.Duration // a claimed pending payment is invisible this long
	FirstStatusWait time.Duration // wait this long for a callback before querying the provider
	StatusLease     time.Duration // re-query interval for processing payments
	StuckAfter      time.Duration // flag a processing payment older than this
	PollInterval    time.Duration
}

func DefaultSettings() Settings {
	return Settings{
		Currency: "KES", FeeBPS: 150, MaxInitAttempts: 5,
		InitLease: 30 * time.Second, FirstStatusWait: 45 * time.Second,
		StatusLease: 30 * time.Second, StuckAfter: 15 * time.Minute,
		PollInterval: 300 * time.Millisecond,
	}
}

type Service struct {
	DB        *sql.DB
	Providers map[string]provider.Provider
	Cache     cache.Cache
	Log       *slog.Logger
	Cfg       Settings
}

func New(d *sql.DB, providers map[string]provider.Provider, c cache.Cache, log *slog.Logger, cfg Settings) *Service {
	if c == nil {
		c = cache.Noop{}
	}
	return &Service{DB: d, Providers: providers, Cache: c, Log: log, Cfg: cfg}
}

// CreateRequest is the body of POST /v1/payments.
type CreateRequest struct {
	Kind        Kind   `json:"kind"`
	Provider    string `json:"provider"`
	Amount      int64  `json:"amount"` // minor units (KES cents)
	Currency    string `json:"currency"`
	Destination string `json:"destination"`
	Reference   string `json:"reference,omitempty"`
	Description string `json:"description,omitempty"`
}

func (s *Service) validate(r CreateRequest) error {
	if r.Kind != KindCollection && r.Kind != KindPayout {
		return invalid("kind must be 'collection' or 'payout'")
	}
	if r.Amount <= 0 {
		return invalid("amount must be a positive integer in minor units")
	}
	if r.Currency != s.Cfg.Currency {
		return invalid("currency must be %s", s.Cfg.Currency)
	}
	if len(r.Reference) > 64 || len(r.Description) > 140 {
		return invalid("reference (max 64) or description (max 140) too long")
	}
	prov, ok := s.Providers[r.Provider]
	if !ok {
		return invalid("unknown provider %q", r.Provider)
	}
	if err := prov.Validate(string(r.Kind), r.Amount, r.Destination); err != nil {
		return invalid("%s", err.Error())
	}
	return nil
}

// CreateResult is what the HTTP layer returns to the client.
type CreateResult struct {
	Status   int
	Body     []byte
	Replayed bool
}

// Create accepts a payment exactly once per (merchant, idempotency key).
//
// One DB transaction: claim the key -> insert the payment (+ funds hold for payouts)
// -> store the response against the key. Either all of it commits or none does.
// The provider is never called here; the initiator worker does that, so a crash at
// any point can't leave a payment half-created.
func (s *Service) Create(ctx context.Context, merchantID, key string, req CreateRequest) (*CreateResult, error) {
	if err := s.validate(req); err != nil {
		return nil, err
	}
	hash, err := idempotency.Hash(req)
	if err != nil {
		return nil, err
	}

	// Fast path: Redis remembers completed responses. Misses and errors fall through.
	cacheKey := "idem:" + merchantID + ":" + key
	if b, ok := s.Cache.Get(ctx, cacheKey); ok {
		var rec idempotency.Record
		if json.Unmarshal(b, &rec) == nil {
			if rec.RequestHash != hash {
				return nil, ErrIdempotencyMismatch
			}
			metrics.Default.Inc("payflow_idempotent_replays_total", "source", "redis")
			return &CreateResult{Status: rec.Status, Body: rec.Body, Replayed: true}, nil
		}
	}

	var res *CreateResult
	err = db.InTx(ctx, s.DB, func(tx *sql.Tx) error {
		res = nil
		existing, err := idempotency.Claim(ctx, tx, merchantID, key, hash)
		if err != nil {
			return err
		}
		if existing != nil {
			res = &CreateResult{Status: existing.Status, Body: existing.Body, Replayed: true}
			return nil
		}

		var fee int64
		if req.Kind == KindCollection {
			fee = req.Amount * s.Cfg.FeeBPS / 10000
		}
		p, err := scanPayment(tx.QueryRowContext(ctx, `
			INSERT INTO payments (merchant_id, kind, provider, amount, fee, currency, destination,
			                      reference, description, status)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,'pending') RETURNING `+paymentCols,
			merchantID, req.Kind, req.Provider, req.Amount, fee, req.Currency, req.Destination,
			req.Reference, req.Description))
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO payment_events (payment_id, to_status, reason) VALUES ($1,'pending','created')`, p.ID); err != nil {
			return err
		}
		if err := ensureAccounts(ctx, tx, p); err != nil {
			return err
		}
		if p.Kind == KindPayout {
			if err := postHold(ctx, tx, p); err != nil {
				return err // insufficient funds => nothing is created, key is not consumed
			}
		}
		body, err := json.Marshal(p)
		if err != nil {
			return err
		}
		if err := idempotency.Complete(ctx, tx, merchantID, key, 202, body, p.ID); err != nil {
			return err
		}
		res = &CreateResult{Status: 202, Body: body}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if res.Replayed {
		metrics.Default.Inc("payflow_idempotent_replays_total", "source", "postgres")
	} else {
		metrics.Default.Inc("payflow_payments_created_total", "kind", string(req.Kind), "provider", req.Provider)
	}
	if b, err := json.Marshal(idempotency.Record{RequestHash: hash, Status: res.Status, Body: res.Body}); err == nil {
		s.Cache.Set(ctx, cacheKey, b, 24*time.Hour)
	}
	return res, nil
}

// Get returns a payment owned by the merchant, with its audit trail.
func (s *Service) Get(ctx context.Context, merchantID, id string) (*Payment, []Event, error) {
	p, err := scanPayment(s.DB.QueryRowContext(ctx,
		`SELECT `+paymentCols+` FROM payments WHERE id::text=$1 AND merchant_id=$2`, id, merchantID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, ErrNotFound
	}
	if err != nil {
		return nil, nil, err
	}
	rows, err := s.DB.QueryContext(ctx, `
		SELECT from_status, to_status, reason, created_at FROM payment_events
		 WHERE payment_id=$1 ORDER BY id`, p.ID)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	events := []Event{}
	for rows.Next() {
		var e Event
		var from sql.NullString
		if err := rows.Scan(&from, &e.To, &e.Reason, &e.CreatedAt); err != nil {
			return nil, nil, err
		}
		if from.Valid {
			e.From = &from.String
		}
		events = append(events, e)
	}
	return p, events, rows.Err()
}

// List returns a merchant's payments newest-first using keyset pagination on
// (created_at, id), which stays correct and fast while new payments are inserted.
// cursor is the opaque next_cursor of the previous page ("" for the first page).
func (s *Service) List(ctx context.Context, merchantID, status string, limit int, cursor string) ([]*Payment, string, error) {
	var curTime *time.Time
	var curID *string
	if cursor != "" {
		t, id, err := decodePaymentCursor(cursor)
		if err != nil {
			return nil, "", invalid("invalid cursor")
		}
		curTime, curID = &t, &id
	}
	rows, err := s.DB.QueryContext(ctx, `
		SELECT `+paymentCols+` FROM payments
		 WHERE merchant_id=$1 AND ($2 = '' OR status=$2)
		   AND ($3::timestamptz IS NULL OR (created_at, id) < ($3::timestamptz, $4::uuid))
		 ORDER BY created_at DESC, id DESC LIMIT $5`, merchantID, status, curTime, curID, limit+1)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()
	out := []*Payment{}
	for rows.Next() {
		p, err := scanPayment(rows)
		if err != nil {
			return nil, "", err
		}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, "", err
	}
	next := ""
	if len(out) > limit {
		out = out[:limit]
		last := out[len(out)-1]
		next = encodePaymentCursor(last.CreatedAt, last.ID)
	}
	return out, next, nil
}

func encodePaymentCursor(t time.Time, id string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(t.UTC().Format(time.RFC3339Nano) + "|" + id))
}

func decodePaymentCursor(c string) (time.Time, string, error) {
	b, err := base64.RawURLEncoding.DecodeString(c)
	if err != nil {
		return time.Time{}, "", err
	}
	ts, id, ok := strings.Cut(string(b), "|")
	if !ok || len(id) != 36 {
		return time.Time{}, "", errors.New("bad cursor")
	}
	t, err := time.Parse(time.RFC3339Nano, ts)
	return t, id, err
}

// StatementEntry is one line of a merchant's wallet statement.
type StatementEntry struct {
	ID           int64     `json:"id"`
	Amount       int64     `json:"amount"` // + money in, - money out (minor units)
	BalanceAfter int64     `json:"balance_after"`
	Type         string    `json:"type"` // settle | hold | hold-release | reversal
	PaymentID    *string   `json:"payment_id,omitempty"`
	Description  string    `json:"description"`
	CreatedAt    time.Time `json:"created_at"`
}

// Statement lists wallet movements newest-first with a running balance. cursor is the
// previous page's next_cursor (an entry id). The running balance is computed over the
// account's whole history, which is exact; for very large wallets materialise it.
func (s *Service) Statement(ctx context.Context, merchantID, currency string, limit int, cursor string) ([]StatementEntry, string, error) {
	var before int64
	if cursor != "" {
		n, err := strconv.ParseInt(cursor, 10, 64)
		if err != nil || n <= 0 {
			return nil, "", invalid("invalid cursor")
		}
		before = n
	}
	rows, err := s.DB.QueryContext(ctx, `
		WITH acct AS (SELECT id FROM accounts WHERE code=$1),
		e AS (
		  SELECT le.id, -le.amount AS amount, SUM(-le.amount) OVER (ORDER BY le.id) AS balance_after,
		         t.reference, t.description, t.created_at
		    FROM ledger_entries le JOIN ledger_transactions t ON t.id = le.transaction_id
		   WHERE le.account_id = (SELECT id FROM acct))
		SELECT id, amount, balance_after, reference, description, created_at FROM e
		 WHERE ($2::bigint = 0 OR id < $2) ORDER BY id DESC LIMIT $3`,
		walletCode(merchantID, currency), before, limit+1)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()
	out := []StatementEntry{}
	for rows.Next() {
		var e StatementEntry
		var ref string
		if err := rows.Scan(&e.ID, &e.Amount, &e.BalanceAfter, &ref, &e.Description, &e.CreatedAt); err != nil {
			return nil, "", err
		}
		if parts := strings.Split(ref, ":"); len(parts) == 3 && parts[0] == "payment" {
			id := parts[1]
			e.PaymentID, e.Type = &id, parts[2]
		}
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, "", err
	}
	next := ""
	if len(out) > limit {
		out = out[:limit]
		next = strconv.FormatInt(out[len(out)-1].ID, 10)
	}
	return out, next, nil
}

// Balances returns the merchant's wallet balances by currency.
func (s *Service) Balances(ctx context.Context, merchantID string) (map[string]int64, error) {
	prefix := "merchant:" + merchantID + ":wallet:"
	rows, err := s.DB.QueryContext(ctx, `
		SELECT currency, -balance FROM accounts WHERE left(code, length($1)) = $1`, prefix)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int64{}
	for rows.Next() {
		var cur string
		var bal int64
		if err := rows.Scan(&cur, &bal); err != nil {
			return nil, err
		}
		out[cur] = bal
	}
	return out, rows.Err()
}

// Reverse refunds a succeeded collection by posting the exact opposite ledger
// transaction. It fails with ledger.ErrInsufficientFunds if the merchant has
// already spent the money.
func (s *Service) Reverse(ctx context.Context, merchantID, id, reason string) (*Payment, error) {
	var out *Payment
	err := db.InTx(ctx, s.DB, func(tx *sql.Tx) error {
		p, err := scanPayment(tx.QueryRowContext(ctx,
			`SELECT `+paymentCols+` FROM payments WHERE id::text=$1 AND merchant_id=$2 FOR UPDATE`, id, merchantID))
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if p.Kind != KindCollection {
			return fmt.Errorf("%w: only collections can be reversed", ErrNotReversible)
		}
		if p.Status == StatusReversed { // idempotent
			out = p
			return nil
		}
		if err := s.transition(ctx, tx, p, StatusReversed, orDefault(reason, "reversed by merchant"), ""); err != nil {
			if errors.Is(err, ErrInvalidTransition) {
				return fmt.Errorf("%w: payment is %s", ErrNotReversible, p.Status)
			}
			return err
		}
		out = p
		return nil
	})
	return out, err
}

// transition is the ONLY place a payment's status changes. The caller must hold a
// row lock on p (SELECT ... FOR UPDATE). It enforces the state machine, performs
// the ledger side effects, writes the audit event and enqueues the webhook, all in
// the caller's transaction. On success p is refreshed with the new row.
func (s *Service) transition(ctx context.Context, tx *sql.Tx, p *Payment, to Status, reason, receipt string) error {
	from := p.Status
	if !CanTransition(from, to) {
		return fmt.Errorf("%w: %s -> %s", ErrInvalidTransition, from, to)
	}

	// Ledger side effects first: if they fail (e.g. insufficient funds on reversal)
	// the whole transition rolls back.
	switch {
	case to == StatusSucceeded:
		if err := postSettle(ctx, tx, p); err != nil {
			return err
		}
	case to == StatusFailed && p.Kind == KindPayout:
		if _, err := ledger.Reverse(ctx, tx, refHold(p.ID), refHoldRelease(p.ID), "payout failed: release hold"); err != nil {
			return err
		}
	case to == StatusReversed:
		if _, err := ledger.Reverse(ctx, tx, refSettle(p.ID), refReversal(p.ID), "collection reversed"); err != nil {
			return err
		}
	}

	res, err := tx.ExecContext(ctx, `
		UPDATE payments SET status=$2::text, updated_at=now(),
		       failure_reason = CASE WHEN $2::text = 'failed' THEN NULLIF($3,'') ELSE failure_reason END,
		       provider_receipt = COALESCE(NULLIF($4,''), provider_receipt),
		       settled_at = CASE WHEN $2::text IN ('succeeded','failed') THEN now() ELSE settled_at END
		 WHERE id=$1 AND status=$5`, p.ID, string(to), reason, receipt, string(from))
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return ErrConflict
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO payment_events (payment_id, from_status, to_status, reason) VALUES ($1,$2,$3,$4)`,
		p.ID, string(from), string(to), reason); err != nil {
		return err
	}

	fresh, err := scanPayment(tx.QueryRowContext(ctx, `SELECT `+paymentCols+` FROM payments WHERE id=$1`, p.ID))
	if err != nil {
		return err
	}
	*p = *fresh

	switch to {
	case StatusSucceeded, StatusFailed, StatusReversed:
		if _, err := webhook.Enqueue(ctx, tx, p.MerchantID, "payment."+string(to), p); err != nil {
			return err
		}
	}
	return nil
}

func orDefault(s, d string) string {
	if s == "" {
		return d
	}
	return s
}

func (s *Service) flag(ctx context.Context, tx *sql.Tx, p *Payment, kind, detail string, providerAmount int64) error {
	d := recon.Discrepancy{
		Provider: p.Provider, Kind: kind, Subject: p.ID, PaymentID: &p.ID, ProviderRef: p.ProviderRef,
		LedgerAmount: &p.Amount, Detail: detail,
	}
	if providerAmount > 0 {
		d.ProviderAmount = &providerAmount
	}
	if _, err := recon.Flag(ctx, tx, d); err != nil {
		return err
	}
	s.Log.Warn("discrepancy raised", "kind", kind, "payment", p.ID, "detail", detail)
	return nil
}
