# PayFlow: a payment processing engine

A money-safe payment backend in Go, PostgreSQL and Redis. It takes **M-Pesa** and **bank** payments, books every shilling in a **double-entry ledger**, refuses to double-process anything, delivers **signed webhooks** reliably, and **reconciles** against what the provider says happened.

The project is about correctness under failure. Networks drop, providers send callbacks twice (or never), workers crash mid-flight, and clients retry. PayFlow is designed so none of that can create or lose money, and the test suite proves it.

```
make up && make demo        # docker compose + a scripted walkthrough
make test-race              # unit + integration tests under the race detector
```

## Architecture

```mermaid
flowchart LR
    C[Merchant] -- "POST /v1/payments + Idempotency-Key" --> API
    API -- "1 tx: claim key + payment + ledger hold" --> PG[(PostgreSQL)]
    API -. "replay cache / rate limit" .-> R[(Redis)]
    PG --> INIT[Initiator worker]
    INIT -- "STK push / transfer" --> P[Provider: M-Pesa Daraja / Bank]
    P -- "async callback" --> API
    API -- "inbox row, then apply" --> PG
    POLL[Status poller] -- "no callback? ask provider" --> P
    PG --> POLL
    PG -- "outbox rows (same tx as state change)" --> WH[Webhook dispatcher]
    WH -- "HMAC-signed, retried" --> C
    REC[Reconciliation] -- "ledger vs statement" --> PG
```

| Package | Responsibility |
|---|---|
| `internal/ledger` | Append-only double-entry ledger. Balanced postings, immutable entries, account locking, invariant audit |
| `internal/idempotency` | Claim/replay of `Idempotency-Key`s inside the creating transaction |
| `internal/payments` | State machine, creation, callback handling, initiator and status-poller workers |
| `internal/provider` | `Provider` interface; **Daraja** (STK Push + status query) adapter; configurable **simulator** |
| `internal/webhook` | Transactional outbox, signing, backoff with jitter, dead-lettering, SSRF guard |
| `internal/recon` | Statement ingestion, matching, discrepancy records |
| `internal/cache` | Redis replay cache + rate limiter that degrades gracefully |
| `internal/jobs` | Scheduled ledger audit, reconciliation and data retention |
| `internal/metrics` | Dependency-free Prometheus exporter (counters, histograms, DB-backed gauges) |
| `internal/api` | HTTP handlers and auth |

## Design decisions

### Ledger
* Amounts are **int64 minor units** (KES cents). There are no floats anywhere.
* Every transaction's entries **sum to zero**. This is enforced by a *deferred constraint trigger in Postgres*, so even a buggy code path cannot commit an unbalanced transaction.
* Entries and transactions are **immutable** (triggers reject `UPDATE`/`DELETE`). Corrections are *reversing* transactions.
* Each posting has a unique `reference` (e.g. `payment:<id>:settle`), so the same business event can never be booked twice, even by two racing workers.
* Account rows are locked in id order (no deadlocks). Cached balances are checked against the entries by `VerifyInvariants`.

Chart of accounts for a collection of KES 1,500 with a 1.5% fee:

```
Dr provider:mpesa:clearing:KES     1500.00      (money the provider owes us)
   Cr merchant:acme:wallet:KES              1477.50
   Cr revenue:fees:KES                        22.50
```
A payout first **holds** funds (`Dr wallet / Cr payouts_in_flight`), so a merchant can't spend the same money twice. It then either settles (`Dr in_flight / Cr clearing`) or, on failure, the hold is **reversed**.

### Payment state machine
```
pending ──► processing ──► succeeded ──► reversed
   │             │
   └─────────────┴──────► failed
```
All status changes go through one function (`Service.transition`), which enforces this table, performs the ledger effects, writes the audit event and enqueues the webhook **in one transaction**. A late or duplicate callback can never move a payment backwards. Contradictory callbacks become *discrepancies* for a human instead.

### Idempotency
`POST /v1/payments` requires an `Idempotency-Key`. In **one DB transaction** PayFlow does `INSERT ... ON CONFLICT DO NOTHING` on the key, creates the payment (and the funds hold), and stores the response against the key.
* Concurrent duplicates are serialised by Postgres' unique index. The loser blocks until the winner commits and then replays the stored, **byte-identical** response (`Idempotent-Replayed: true`).
* Same key with a different body returns `422`. The body is hashed canonically, so whitespace and field order don't matter.
* If the transaction rolls back (e.g. insufficient funds), the key is **not** consumed.
* Redis is only a fast-path replay cache. If it's down or unset, Postgres still guarantees correctness.

### Provider calls are never made inside a request
The API only records intent. A worker claims `pending` payments (`FOR UPDATE SKIP LOCKED` with a lease), calls the provider, then moves the payment to `processing` and stores the provider's reference. A crash anywhere leaves a payment that another worker picks up.

### Webhooks
Events are written to an **outbox in the same transaction** as the state change, so an event exists if and only if the change committed. The dispatcher claims due deliveries with a lease, signs them (`X-PayFlow-Signature: t=<unix>,v1=<hmac_sha256(secret, "t.body")>`), and retries with exponential backoff plus jitter (5s → 1h cap). After `WEBHOOK_MAX_ATTEMPTS` a delivery is **dead-lettered** and can be re-queued via the API. Delivery is **at-least-once**, so receivers dedupe on `X-PayFlow-Event-Id`. See `scripts/webhook_receiver.py`. Webhook targets are checked against private/loopback addresses at registration *and* at dial time (SSRF / DNS-rebinding guard).

### Reconciliation
`POST /admin/reconciliation/run?provider=...` compares succeeded payments with the provider's statement and records:

| Kind | Meaning |
|---|---|
| `missing_at_provider` | We settled it, the provider has no record |
| `missing_in_ledger` | Provider moved money we have no payment for |
| `amount_mismatch` | Both know it, amounts differ |
| `status_mismatch` | Provider settled it but we say failed/pending |
| `duplicate_at_provider` | Provider lists the same reference twice |
| `late_success_after_failure`, `failure_after_success`, `callback_amount_mismatch`, `stuck_processing` | Raised live by the callback handler / status poller |
| `ledger_invariant` | A ledger audit check failed |

Findings are de-duplicated, so re-running a window is safe. Each run also audits the whole ledger.

## Failure modes and how they are handled

| Failure | Handling | Test |
|---|---|---|
| Client retries a request / 100 identical requests in parallel | Idempotency key claimed in the creating tx. Exactly one payment, identical responses | `TestIdempotency_ConcurrentDuplicates` |
| Provider sends the same callback 3× | State machine + unique ledger reference. Settles once; the inbox records `applied`, `duplicate`, `duplicate` | `TestDuplicateCallbacks_SettleOnce` |
| Provider never sends the callback | Status poller queries the provider and applies the result | `TestDroppedCallback_RecoveredByStatusQuery` |
| Callback arrives before we've stored the provider ref | Callbacks are persisted to an inbox first. A replayer applies them once the payment catches up | `TestEarlyCallback_ReplayedFromInbox` |
| Success callback for a payment we already failed | Status stays `failed`, no ledger change, discrepancy raised | `TestFailedCollection_AndLateSuccessBecomesDiscrepancy` |
| Callback amount ≠ requested amount | Not settled, parked for review, discrepancy raised (the poller won't override it) | `TestCallbackAuthAndAmountMismatch` |
| Forged callback | Secret path token (constant-time compare); unknown token returns 404 | same |
| Payout exceeds balance | `422`, nothing created, key not consumed | `TestPayouts_HoldReleaseAndInsufficientFunds` |
| Payout fails or is rejected | Hold reversed by a reversing ledger transaction | same |
| Merchant endpoint returns 500s | Backoff with jitter, then dead-letter, then manual retry | `TestWebhook_RetriesThenSucceeds`, `..._DeadLetterAndManualRetry` |
| Dispatcher dies mid-delivery | Lease expires and another worker redelivers (at-least-once) | `TestWebhook_CrashedWorkerLeaseRecovers` |
| Bug tries to commit an unbalanced / edited ledger | Postgres trigger rejects it | `TestLedger_DatabaseEnforcesInvariants` |
| Two workers post the same reference | Exactly one wins | same |
| Daraja request times out / gateway 5xx after sending | **Not retried** (no double prompt); payment failed as "outcome unknown" + `ambiguous_initiation` discrepancy; orphan callback preserved | `TestDaraja_AmbiguousInitiation_NotRetried`, `..._GatewayErrorsAreAmbiguousToo`, `..._DialVersusTimeout` |
| Daraja 429 / 401 / 503 | Retried (token refreshed on 401); never a permanent rejection | `TestDaraja_TransientErrorsAreRetried`, `..._OAuthTokenCachedAndRefreshed...` |
| Callback from an address outside the allow-list | Refused with 404 *before* it is stored; counted in metrics | `TestCallbackAllowList_Enforced` |
| Cached balance edited behind the app's back | Continuous ledger audit detects it, logs an error and flips `payflow_ledger_invariants_ok` to 0 | `TestJobs_InvariantAuditDetectsTampering` |
| Redis down | Replay cache and rate limiter fail open; Postgres stays authoritative (40 concurrent duplicates, still exactly one payment) | `TestRedis_DownFailsOpen_PostgresStillAuthoritative` |
| Provider/ledger disagree | Reconciliation flags it, and re-runs don't duplicate findings | `TestReconciliation` |

### Known limitations (read these)
* **Ambiguous initiation is now fail-safe, not silent.** If a request to a rail *without* client-side idempotency (Daraja) times out or the gateway answers 500/502/504, we cannot know whether the customer was prompted. PayFlow does **not** retry: it fails the payment ("outcome unknown"), raises an `ambiguous_initiation` discrepancy, and the merchant can safely create a new payment. If the customer *did* pay, the stray callback is kept in the inbox and reconciliation reports `missing_in_ledger`. Connection-refused, 503, 429 and 401 are provably "not accepted" and are retried. Rails that honour our payment id (the simulated bank) retry safely. The trade-off is deliberate: a rare unnecessary failure instead of a possible double charge.
* **The Daraja adapter has not been run against Safaricom's live sandbox** (no credentials, and no network route to it, when this was built). It *has* been run end to end against a Daraja-faithful mock that follows the documented request/response shapes (see "Verification"). That proves the adapter's own HTTP logic, not that Safaricom behaves identically. Run it with your sandbox keys before relying on it.
* **The bank is simulated** and M-Pesa is simulated by default. Simulator state is in-memory, so run `-role=all` (the default) in sim mode. A side effect: after the container restarts, the simulator forgets its transactions, so reconciliation against it reports previously settled payments as `missing_at_provider`. That is the simulator's amnesia, not a ledger problem.
* M-Pesa B2C payouts are not implemented (they need Safaricom's X.509 certificate to build the security credential).
* Single currency per deployment, a flat percentage fee, and no auth beyond API keys and an admin token. These are scoping choices, not oversights.
* Daraja doesn't sign callbacks; here the callback URL carries a secret token. In production, also allow-list Safaricom's source IPs at your edge.

## Operations

**Metrics.** `GET /metrics` (admin bearer token) exports Prometheus text format. Process counters: `payflow_http_requests_total`, `payflow_http_request_duration_seconds`, `payflow_payments_created_total`, `payflow_provider_calls_total{result=ok|rejected|ambiguous|error}`, `payflow_callbacks_total{result}`, `payflow_callbacks_rejected_total`, `payflow_webhook_attempts_total`, `payflow_idempotent_replays_total{source}`. Scrape-time database gauges: `payflow_payments{status}`, `payflow_oldest_pending_payment_seconds`, `payflow_oldest_processing_payment_seconds`, `payflow_webhook_deliveries{status}`, `payflow_webhook_oldest_overdue_seconds`, `payflow_callbacks_unprocessed`, `payflow_discrepancies_open{kind}`, and `payflow_ledger_invariants_ok`. Route labels collapse ids, so cardinality stays bounded.

Alerts worth having:

| Alert | Expression |
|---|---|
| Ledger corrupted (page immediately) | `payflow_ledger_invariants_ok == 0` |
| Payments not being sent to providers | `payflow_oldest_pending_payment_seconds > 120` |
| Results not arriving | `payflow_oldest_processing_payment_seconds > 900` |
| Webhooks backing up | `payflow_webhook_oldest_overdue_seconds > 300` |
| Callbacks failing to apply | `payflow_callbacks_unprocessed > 0` for 10m |
| Money needs a human | `sum(payflow_discrepancies_open) > 0` |
| Provider trouble | `rate(payflow_provider_calls_total{result=~"ambiguous|error"}[5m]) > 0` |

**Request ids.** Every response carries `X-Request-ID` (a caller's safe id is propagated, otherwise one is generated); error bodies include it as `request_id` and it appears in access logs, so a support ticket maps to a log line.

**Callback hardening.** On top of the secret URL token, `CALLBACK_ALLOWED_CIDRS` restricts who may call back. A misconfigured list fails *closed*. `TRUST_XFF=true` uses the **last** `X-Forwarded-For` entry (the one your own proxy appended; earlier entries are client-forged).

**Background jobs** (run inside `-role=all|worker`): a full ledger audit every `INVARIANT_CHECK_SECONDS`; optional scheduled reconciliation (`RECON_INTERVAL_HOURS`, off by default) that *skips providers with no statement for the window*, because reconciling against nothing would flag every settled payment; and daily retention that prunes delivered webhooks (`RETENTION_DAYS`), old dead-letters (180d) and processed callbacks (90d) while keeping dead deliveries, pending work, unprocessed callbacks and discrepancies, which are waiting for a human.

**Reading data.** `GET /v1/payments` uses keyset pagination (`next_cursor`), which stays correct while new payments arrive. `GET /v1/wallet/entries` is a wallet statement with a running balance, entry type and payment id.

## Running it

### Docker
```bash
docker compose up --build -d     # PG_PORT=15432 docker compose up ... if 5432 is taken
./scripts/demo.sh
```
Postgres and Redis are published on `127.0.0.1` only (override with `PG_PORT` / `REDIS_PORT`).

Postgres and Redis are published on `127.0.0.1` only. If those ports are taken, run e.g. `PG_PORT=15432 REDIS_PORT=16379 docker compose up -d`. In sim mode the simulators keep state in memory, so payments in flight when the app is SIGKILLed lose their simulator and stay `processing` (a real provider would answer the status query instead).

### Locally: just `go run .`
```bash
go run .
```
That is the whole command. Requirements: Go 1.22+ and a PostgreSQL server. With no configuration PayFlow connects to `postgres://payflow:payflow@localhost:5432/payflow`, **creates the database if it doesn't exist**, runs the migrations, and serves on `:8080` with simulated M-Pesa and bank. Redis is optional (set `REDIS_URL` to enable it).

No Postgres yet? One command:
```bash
docker run -d --name payflow-pg -e POSTGRES_USER=payflow -e POSTGRES_PASSWORD=payflow -p 5432:5432 postgres:16
```
Configuration: copy `.env.example` to `.env` and edit it. `go run .` loads `.env` automatically (real environment variables take precedence). If Postgres is unreachable it waits `DB_WAIT_SECONDS` (default 10) and then prints how to start one.

**On Windows (PowerShell):** set variables with `$env:NAME="value"; go run .`, use `curl.exe` (plain `curl` is an alias for `Invoke-WebRequest`), and run the walkthrough with `.\scripts\demo.ps1`. The banner printed at start-up shows PowerShell-ready commands. (`demo.ps1` was written without access to a PowerShell interpreter and has not been executed, so treat it as untested.)

**"port is already allocated" / "address already in use"?** Something already holds the port, very often an earlier `docker compose up` of this project, which publishes `8080` (the app) and `5432` (Postgres). In that case PayFlow is *already running* at `http://localhost:8080`; you don't need `go run .` as well. Check with `docker ps`; stop it with `docker compose down`, or run the second copy on another port (`$env:HTTP_ADDR=":8081"; go run .`).

Flags: `go run . -role=api` (HTTP only) or `go run . -role=worker` (background workers only).

### Real M-Pesa sandbox
1. Create an app at <https://developer.safaricom.co.ke> and note the consumer key and secret. Use the sandbox shortcode `174379` and its published passkey.
2. Expose the service publicly (e.g. `ngrok http 8080`), because Safaricom must be able to reach the callback.
3. Set `PROVIDER_MODE=daraja`, `MPESA_CONSUMER_KEY`, `MPESA_CONSUMER_SECRET`, `MPESA_PASSKEY` and `PUBLIC_BASE_URL=https://<your-tunnel>`.
4. `POST /v1/payments` with `"provider":"mpesa"` and a sandbox test MSISDN.

### Simulator magic numbers
The last four digits of the destination select an outcome, which makes failures reproducible:

| Suffix | Behaviour |
|---|---|
| `0001` | Rejected at initiation |
| `1111` | Declined (payment fails) |
| `2222` | Succeeds but the callback is **never sent** (poller must recover it) |
| `3333` | Succeeds and the callback is sent **three times** |
| `9999` | **Always succeeds** with one callback, regardless of the random settings (the demo scripts use this) |
| anything else | Random, per `SIM_FAIL_RATE` / `SIM_DUPLICATE_RATE` / `SIM_DROP_RATE` |

## API

Merchant endpoints use `Authorization: Bearer <api key>`; admin endpoints use the admin token.

| Method & path | Purpose |
|---|---|
| `POST /admin/merchants` | `{id,name}` → returns the API key **once** |
| `POST /v1/payments` | Create a collection or payout (**`Idempotency-Key` required**). Returns `202` |
| `GET /v1/payments/{id}` | Payment + audit trail |
| `GET /v1/payments?status=&limit=&cursor=` | List (newest first, keyset pagination; response has `next_cursor`) |
| `POST /v1/payments/{id}/reverse` | Refund a succeeded collection (fails if the wallet no longer holds the money) |
| `GET /v1/balance` | Wallet balance |
| `GET /v1/wallet/entries?currency=&limit=&cursor=` | Wallet statement with running balance |
| `GET /metrics` | Prometheus metrics (admin token) |
| `POST/GET /v1/webhook-endpoints` | Register a URL (secret returned once) / list |
| `GET /v1/webhook-deliveries?status=` · `POST .../{id}/retry` | Inspect and re-queue deliveries |
| `POST /v1/callbacks/{provider}/{token}` | Provider callback receiver |
| `GET /admin/ledger/invariants` | Audit the whole ledger |
| `POST /admin/reconciliation/statements/{provider}` | Upload a statement batch |
| `POST /admin/reconciliation/run?provider=&from=&to=&grace_seconds=` | Run reconciliation |
| `GET /admin/reconciliation/discrepancies` · `POST .../{id}/resolve` | Review findings |
| `POST /admin/sim/{provider}/tamper?ref=&mode=amount\|drop\|dup` | Corrupt a simulated statement to demo reconciliation |

```bash
curl -X POST localhost:8080/v1/payments \
  -H "Authorization: Bearer $KEY" -H "Idempotency-Key: order-1001" \
  -d '{"kind":"collection","provider":"mpesa","amount":150000,"currency":"KES",
       "destination":"254712345678","reference":"INV-1001"}'
```
`amount` is in minor units (150000 = KES 1,500.00).

## Verification (what was actually run)

| Check | How | Result |
|---|---|---|
| Unit tests | `go test ./...` | pass |
| 37 integration tests | real API + workers + simulators + fresh Postgres per test (engine, ops, jobs, metrics, pagination, statements) | pass under `-race`, none skipped |
| 13 unit tests | state machine, posting validation, webhook signing/backoff/SSRF, Daraja parsing, IP allow-list, XFF spoofing | pass |
| 3 Redis tests | real Redis: replay served from cache, per-merchant rate limit, **Redis completely down** | pass |
| 12 Daraja tests | the **real `MPesa` adapter** through the whole engine against a Daraja-faithful mock (`test/daraja_mock_test.go`): OAuth + token caching, password/timestamp check, field limits, 500 "being processed" polling, callback shape, 401 token revocation, 429/503 retries, permanent-4xx fail-fast, wrong-amount callback, **ambiguous-initiation (timeout / 504) not retried** | pass under `-race` |
| Docker | the unmodified `Dockerfile` and `docker-compose.yml`: multi-stage build, health-gated start-up, in-container migrations, non-root user (uid 10001), SIGTERM shutdown (0.2s, exit 0), data surviving container and daemon restarts | pass |
| Crash test | `scripts/chaos.sh`: `kill -9` Postgres, push 40 payments through the outage with stable idempotency keys | all 40 needed retries, then exactly 40 payments, 0 duplicate postings, wallet == sum of succeeded payments, invariants intact |

**Honest caveats about that verification**
* The Docker test ran in a sandbox with no route to Docker Hub or Alpine's package CDN, so the base images (`golang:1.22-alpine`, `alpine:3.20`, `postgres:16-alpine`, `redis:7-alpine`) were *stand-ins* built locally under the same tags (real Alpine rootfs; Postgres/Redis binaries from Ubuntu; `apk add` stubbed). The repo's files were not changed to accommodate that, but your first `docker compose up --build` against the real images is still the final test.
* The Daraja mock is my reading of Safaricom's documentation. It is not Safaricom.
* `.github/workflows/ci.yml` parses as valid YAML but has **never run** (no GitHub runner was available). It mirrors the commands that were run locally; expect to fix small things on its first execution.
* Bugs this testing found and fixed: Daraja `429` and `401` were treated as *permanent rejections* (a brief throttle or a revoked token would have permanently failed customers' payments); the adapter now refreshes the token and retries once, and treats 429/408/401 as retryable. The compose file published Postgres/Redis on all interfaces and collided with any local Postgres; they are now bound to `127.0.0.1` with `PG_PORT` / `REDIS_PORT` overrides. Reconciliation returned `found: null` instead of `[]` when clean.
* Second round of bugs found by testing: `jobs.ReconcileAll` ignored its default window when called directly (a zero-width window matched nothing); `scripts/demo.sh` raced `curl | head` under `pipefail` and failed intermittently. Both fixed.
* Status polling: the poller idles for up to 1s between passes, so a lost callback is detected within about `FirstStatusWait` (45s) + 1s.

```bash
make test-race            # needs Postgres; override with TEST_DATABASE_URL
./scripts/chaos.sh 40     # needs `docker compose up -d`
```
Integration tests skip themselves when Postgres is unreachable. Set `TEST_LOG=1` to see engine logs while debugging a test.

## Layout
```
main.go             entrypoint (api / worker / all): `go run .`
internal/           ledger, idempotency, payments, provider, webhook, recon, jobs, metrics, cache, api, db, config
internal/db/migrations/001_init.sql
test/               end-to-end tests, Daraja mock, Redis/ops/jobs tests
.github/workflows/  CI: gofmt, vet, race tests (Postgres+Redis services), docker stack + chaos test
scripts/            demo.sh, chaos.sh, chaos_burst.py, webhook_receiver.py
```


## Merchant dashboard

A Svelte 5 + Vite merchant console lives in `web/`. It provides API-key sign-in, balance and payment summaries, payment creation, transaction history, webhook endpoint registration and delivery monitoring.

```powershell
cd web
Copy-Item .env.example .env
npm install
npm run dev
```

Set `VITE_API_BASE_URL` to the reachable PayFlow API URL. Configure `CORS_ORIGINS` on the API as a comma-separated list of exact dashboard origins. The default wildcard is intended for local development only.

For Vercel, set the project root directory to `web`, configure `VITE_API_BASE_URL`, and deploy the dashboard separately from the Go API.


## Cardspace identity bridge

The merchant dashboard can load Cardspace wallet, card, transfer-history, and notification data using the verified PayFlow Supabase identity. Configure `CARDSPACE_URL` and a server-only `CARDSPACE_SERVICE_SECRET` on the PayFlow API; set the same value as `PAYFLOW_SERVICE_SECRET` on Cardspace. See [the integration guide](docs/cardspace-integration.md) for rollout steps and the separate-ledger security boundary. Do not expose either service secret in frontend environment variables.
