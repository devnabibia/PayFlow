# PayFlow and Cardspace identity integration

## Intended user experience

PayFlow is the identity provider for the connected experience. A user signs up, verifies their email, and signs in to PayFlow once. When they open **Cards & Wallet**, PayFlow's Go API verifies the Supabase session and calls Cardspace over HTTPS using a server-only service credential. Cardspace creates or links a managed internal account keyed by the immutable Supabase user ID.

There is no second Cardspace registration or login in this flow. Cardspace retains an internal user row because its existing wallet, cards, notifications, and audit tables use a local numeric user key. That row is a linked service identity, not a second customer login.

## Service configuration

Set these variables on the PayFlow API service:

- `CARDSPACE_URL=https://card-application-api-production.up.railway.app`
- `CARDSPACE_SERVICE_SECRET` — a random secret of at least 32 characters.

Set this matching variable on the Cardspace Railway API service:

- `PAYFLOW_SERVICE_SECRET` — exactly the same secret value as PayFlow's `CARDSPACE_SERVICE_SECRET`.

Generate a secret with `openssl rand -hex 32`. Store it only in the two service secret stores; never put it in a Vite variable, browser code, Git, or a URL. Both services must use HTTPS.

## Request flow

1. PayFlow validates the caller's bearer token against Supabase Auth.
2. PayFlow requires a verified email and obtains the immutable Supabase user UUID and verified email from the Auth response.
3. PayFlow sends the subject and email to Cardspace's private `POST /internal/v1/payflow/dashboard` endpoint with the server-only shared secret.
4. Cardspace maps `provider=payflow` plus the Supabase subject to its internal user row. If an existing Cardspace account uses the same verified email, that account and its existing data are linked; otherwise Cardspace creates a managed user record with no user-known password.
5. Cardspace ensures the linked account has a wallet and returns only that user's wallet, cards, transfer history, and notifications.
6. PayFlow returns that data to the authenticated dashboard.

The shared service secret authenticates PayFlow as a service; it is not a user token. Never share JWT signing secrets between services or accept a user ID from browser input.

## Data and money boundaries

- PayFlow's Supabase identity is authoritative for sign-in.
- Cardspace's MySQL user row is an internal foreign-key identity mapped to the Supabase subject. It is not a separate registration step.
- PayFlow PostgreSQL and Cardspace MySQL remain separate sources of truth.
- Cardspace wallet balances and internal transfers are not PayFlow merchant balances, provider settlements, or M-Pesa funds. Never add the balances together or imply that this integration moves money between them.
- Cardspace card records are internal application records; Cardspace is not a Visa/Mastercard issuer or external card-network processor.

## Existing Cardspace accounts

The bridge links an existing Cardspace row by exact verified email and preserves its wallet, cards, transfers, and notifications. Once linked, its old local password is rotated to a random unknown value so the user has one sign-in path through PayFlow. No existing account or transaction data is deleted.

## Rollout

1. Configure the matching service secret in Railway and Render.
2. Deploy Cardspace first so its migration and private endpoint are live.
3. Deploy PayFlow API and dashboard.
4. Sign in with a verified PayFlow account and open Cards & Wallet.
5. Confirm the dashboard shows Cardspace data for that account and that another PayFlow account cannot access it.
6. Check logs and health endpoints; do not enable real money movement between the products as part of this rollout.
