# Deploy PayFlow with Supabase Postgres

PayFlow uses PostgreSQL as its source of truth. The Go API applies the SQL files embedded in `internal/db/migrations/` automatically during startup, guarded by a PostgreSQL advisory lock. Do not run the embedded migration manually in Supabase before deploying the API.

## Supabase project

The production database project provisioned for PayFlow:

- Project: `payflow`
- Project reference: `vxdqgqzeemersnyzkdrh`
- Region: `ap-south-1` (Mumbai)

## Get the database connection string

1. Open the [PayFlow Supabase project](https://supabase.com/dashboard/project/vxdqgqzeemersnyzkdrh).
2. Select **Connect**.
3. Choose **Session pooler** and copy its PostgreSQL connection string.
4. Set that complete string as the backend's `DATABASE_URL` environment variable. Replace the password placeholder in the copied string with the database password configured for this project.
5. Keep the connection string private. Never put it in the Svelte frontend, source control, an issue, or a chat message.

Use **Session pooler** (port 5432) for a persistent Go API on an IPv4-only host such as Render. Do not use the Supabase publishable/anon API key as a PostgreSQL password or connection string. The API does not need the Supabase Data API key; it connects directly to Postgres.

## Render API environment

Create a Docker web service from this repository, branch `master`, using the root `Dockerfile`. Set:

| Variable | Value |
| --- | --- |
| `DATABASE_URL` | Supabase Session pooler connection string |
| `HTTP_ADDR` | `:10000` |
| `ADMIN_TOKEN` | A unique, randomly generated secret |
| `CALLBACK_SECRET` | A different unique, randomly generated secret |
| `PUBLIC_BASE_URL` | The deployed HTTPS URL of the PayFlow API |
| `CORS_ORIGINS` | Exact HTTPS origin(s) of the merchant dashboard, comma-separated |
| `PROVIDER_MODE` | `sim` until Daraja sandbox credentials are configured |
| `ALLOW_PRIVATE_WEBHOOKS` | `false` |
| `TRUST_XFF` | `false` unless the proxy chain is explicitly trusted |

Set `MPESA_CONSUMER_KEY`, `MPESA_CONSUMER_SECRET`, and `MPESA_PASSKEY` only when enabling the Daraja sandbox. Then set `PROVIDER_MODE=daraja`. Keep all credentials in the hosting provider's secret environment settings.

## Merchant dashboard

Build the `web/` directory as a separate static site:

- Build command: `npm ci && npm run build`
- Publish directory: `web/dist` (if the host's root directory is the repository root; otherwise `dist`)
- Build environment: `VITE_API_BASE_URL=https://<your-payflow-api-host>`

Add the dashboard's exact HTTPS origin to the API's `CORS_ORIGINS`. Do not use `*` in production.

## First-start verification

After the API starts, check:

- `GET /healthz` — process health
- `GET /readyz` — database readiness
- Supabase Table Editor — the PayFlow migration should have created the application tables and `schema_migrations`

Create the first merchant through the protected `POST /admin/merchants` endpoint using the `ADMIN_TOKEN`. The returned merchant API key is shown only once; store it securely and use it to sign in to the dashboard.

## Operational notes

- The Supabase database is the source of truth. Redis is optional.
- Keep Supabase backups/PITR settings appropriate for the data's importance and the project's plan.
- Start with simulated payment providers. Do not process real customer funds until the Daraja sandbox and callback flow have been tested end-to-end.


## Merchant signup and login

The dashboard uses Supabase Auth for email/password registration and sign-in. Configure these variables:

- Go API (Render): `SUPABASE_URL` and `SUPABASE_PUBLISHABLE_KEY`.
- Dashboard (Render): `VITE_SUPABASE_URL` and `VITE_SUPABASE_PUBLISHABLE_KEY`.

Use the project's publishable key, never its secret/service-role key, in the dashboard. Add the deployed dashboard origin to **Supabase Dashboard → Authentication → URL Configuration → Redirect URLs** so email confirmation links return to PayFlow.

After a user verifies their email and signs in, the dashboard calls `POST /v1/onboarding`. The API validates the session against Supabase Auth, creates one merchant workspace for that Auth user, and returns a unique `pf_` API key once. The database stores only the SHA-256 hash of that key. Subsequent dashboard API calls use the user's short-lived Supabase access token; server-to-server integrations can use the merchant API key.

Public-schema tables have RLS enabled without direct `anon` or `authenticated` policies. Browser clients must use the Go API for payment and merchant data. The Go API uses its trusted PostgreSQL connection, which must remain server-side.
