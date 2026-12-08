#!/usr/bin/env bash
# End-to-end demo against a running PayFlow (docker compose up, or `make run`).
#   ./scripts/demo.sh            # uses http://localhost:8080
set -euo pipefail
BASE=${BASE:-http://localhost:8080}
ADMIN=${ADMIN_TOKEN:-dev-admin-token}
M=demo-$RANDOM
j() { python3 -c "import sys,json; d=json.load(sys.stdin); print($1)"; }
say() { printf '\n\033[1m== %s\033[0m\n' "$*"; }

say "1. create merchant $M"
KEY=$(curl -fsS -X POST $BASE/admin/merchants -H "Authorization: Bearer $ADMIN" \
  -d "{\"id\":\"$M\",\"name\":\"Demo Shop\"}" | j 'd["api_key"]')
AUTH="Authorization: Bearer $KEY"

say "2. M-Pesa STK push for KES 1,500 (sent twice with the same Idempotency-Key)"
BODY='{"kind":"collection","provider":"mpesa","amount":150000,"currency":"KES","destination":"254712349999","reference":"INV-001"}'
for i in 1 2; do
  curl -fsS -i -X POST $BASE/v1/payments -H "$AUTH" -H "Idempotency-Key: demo-$M-1" -d "$BODY" \
    | grep -Ei '^(HTTP|Idempotent-Replayed)|"id"' | tr -d '\r'
done
ID=$(curl -fsS -X POST $BASE/v1/payments -H "$AUTH" -H "Idempotency-Key: demo-$M-1" -d "$BODY" | j 'd["id"]')

say "3. wait for the provider callback to settle it"
for i in $(seq 1 30); do
  S=$(curl -fsS $BASE/v1/payments/$ID -H "$AUTH" | j 'd["payment"]["status"]')
  echo "status: $S"; [ "$S" = succeeded ] || [ "$S" = failed ] && break; sleep 1
done
curl -fsS $BASE/v1/payments/$ID -H "$AUTH" | python3 -m json.tool | sed -n '1,60p'

say "4. wallet balance (collection minus 1.5% fee)"
curl -fsS $BASE/v1/balance -H "$AUTH"

say "5. payout KES 500 to a bank account (funds are held immediately)"
curl -fsS -X POST $BASE/v1/payments -H "$AUTH" -H "Idempotency-Key: demo-$M-2" \
  -d '{"kind":"payout","provider":"bank","amount":50000,"currency":"KES","destination":"123456789999"}' | python3 -m json.tool | sed -n '1,8p'
curl -fsS $BASE/v1/balance -H "$AUTH"

say "6. ledger invariants (debits == credits everywhere)"
curl -fsS $BASE/admin/ledger/invariants -H "Authorization: Bearer $ADMIN"

say "7. reconciliation against the simulated provider's statement"
curl -fsS -X POST "$BASE/admin/reconciliation/run?provider=mpesa&grace_seconds=0" -H "Authorization: Bearer $ADMIN" | python3 -m json.tool | sed -n '1,20p'
echo
