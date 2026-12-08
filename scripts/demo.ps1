# End-to-end demo for Windows PowerShell 5.1 or PowerShell 7+.
#   .\scripts\demo.ps1                       # talks to http://localhost:8080
#   .\scripts\demo.ps1 -Base http://localhost:8081
# (If scripts are blocked:  powershell -ExecutionPolicy Bypass -File .\scripts\demo.ps1)
param(
    [string]$Base  = "http://localhost:8080",
    [string]$Admin = "dev-admin-token"
)
$ErrorActionPreference = "Stop"
$M = "demo-" + (Get-Random -Maximum 99999)
function Say($text) { Write-Host ""; Write-Host "== $text" -ForegroundColor Cyan }
function Json($obj) { $obj | ConvertTo-Json -Compress }

Say "1. create merchant $M"
$merchant = Invoke-RestMethod -Method Post -Uri "$Base/admin/merchants" `
    -Headers @{ Authorization = "Bearer $Admin" } -ContentType "application/json" `
    -Body (Json @{ id = $M; name = "Demo Shop" })
$auth = @{ Authorization = "Bearer $($merchant.api_key)" }
"api key (shown once): $($merchant.api_key)"

Say "2. M-Pesa STK push for KES 1,500, sent twice with the same Idempotency-Key"
$body = Json @{ kind = "collection"; provider = "mpesa"; amount = 150000; currency = "KES";
                destination = "254712349999"; reference = "INV-001" }
$hdr = @{ Authorization = $auth.Authorization; "Idempotency-Key" = "demo-$M-1" }
$first  = Invoke-WebRequest -UseBasicParsing -Method Post -Uri "$Base/v1/payments" -Headers $hdr -ContentType "application/json" -Body $body
$second = Invoke-WebRequest -UseBasicParsing -Method Post -Uri "$Base/v1/payments" -Headers $hdr -ContentType "application/json" -Body $body
"first : HTTP $($first.StatusCode)   replayed: $($first.Headers['Idempotent-Replayed'])"
"second: HTTP $($second.StatusCode)   replayed: $($second.Headers['Idempotent-Replayed'])   (same payment, not a second charge)"
$id = ($first.Content | ConvertFrom-Json).id

Say "3. wait for the provider callback to settle it"
$status = ""
for ($i = 0; $i -lt 30; $i++) {
    $p = Invoke-RestMethod -Uri "$Base/v1/payments/$id" -Headers $auth
    $status = $p.payment.status
    "status: $status"
    if ($status -eq "succeeded" -or $status -eq "failed") { break }
    Start-Sleep -Seconds 1
}
$p | ConvertTo-Json -Depth 6

Say "4. wallet balance (collection minus 1.5% fee)"
Invoke-RestMethod -Uri "$Base/v1/balance" -Headers $auth | ConvertTo-Json

Say "5. payout KES 500 to a bank account (funds are held immediately)"
$payout = Invoke-RestMethod -Method Post -Uri "$Base/v1/payments" `
    -Headers @{ Authorization = $auth.Authorization; "Idempotency-Key" = "demo-$M-2" } -ContentType "application/json" `
    -Body (Json @{ kind = "payout"; provider = "bank"; amount = 50000; currency = "KES"; destination = "123456789999" })
"payout $($payout.id): $($payout.status)"
Invoke-RestMethod -Uri "$Base/v1/balance" -Headers $auth | ConvertTo-Json

Say "6. wallet statement with running balance"
(Invoke-RestMethod -Uri "$Base/v1/wallet/entries" -Headers $auth).data | Format-Table type, amount, balance_after, created_at

Say "7. ledger invariants (debits == credits everywhere)"
Invoke-RestMethod -Uri "$Base/admin/ledger/invariants" -Headers @{ Authorization = "Bearer $Admin" } | ConvertTo-Json
