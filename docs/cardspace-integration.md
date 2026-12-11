# Cardspace integration in PayFlow

## Current integration boundary

The PayFlow merchant dashboard includes a **Cards & Wallet** navigation entry that opens the separately hosted Cardspace application. Configure the frontend build variable:

`VITE_CARDSPACE_URL=https://card-application-api-production.up.railway.app`

The value is a public HTTPS origin for the Cardspace Go application. It is a Vite build-time variable; changing it requires rebuilding and redeploying the PayFlow dashboard.

## Authentication and data boundaries

- PayFlow continues to authenticate merchant users through its existing Supabase session and PayFlow API.
- Cardspace continues to authenticate its users with its own JWT session.
- The navigation link does not forward PayFlow access tokens, API keys, passwords, or other credentials to Cardspace.
- Users sign in separately to Cardspace until a deliberate identity federation or token-exchange design is implemented.
- PayFlow PostgreSQL and Cardspace MySQL remain separate sources of truth.
- Cardspace wallet balances and internal wallet transfers are not PayFlow merchant balances or PayFlow provider settlements. Do not add them together in reports.
- Cardspace currently manages card records and internal account activity; it is not a Visa/Mastercard issuer or card-network processor.

## Deployment sequence

1. Cardspace is already deployed on Railway at `https://card-application-api-production.up.railway.app`, backed by its own Railway MySQL 8 database and a persistent volume.
2. Configure Cardspace's exact production `CORS_ORIGIN` and HTTPS domain.
3. Set `VITE_CARDSPACE_URL` in the PayFlow dashboard build environment.
4. Rebuild the PayFlow dashboard and verify that the Cards & Wallet entry opens Cardspace.
5. Verify that signing out of one product does not falsely imply signing out of the other.

## Future deeper integration

A later phase can add a server-to-server identity exchange and a small, documented Cardspace API client. That work must first define a stable customer/business identity mapping, account ownership rules, audit events, and explicit consent. Do not share JWT signing secrets between services or trust a browser-supplied user ID. Any actual movement of funds between products must be implemented as an explicit, reconciled transfer—not as a displayed combined balance.
