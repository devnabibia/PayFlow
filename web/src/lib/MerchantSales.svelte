<script lang="ts">
  type Props = {
    perform: (method: string, path: string, body?: unknown, idempotencyKey?: string) => Promise<any>;
    refreshKey: number;
  };
  let { perform, refreshKey }: Props = $props();
  let payments = $state<any[]>([]);
  let loading = $state(true);
  let failure = $state("");

  $effect(() => {
    refreshKey;
    let active = true;
    loading = true;
    failure = "";
    perform("GET", "/api/v1/wallet/transfers")
      .then((result) => {
        if (!active) return;
        const rows = Array.isArray(result) ? result : result?.items || [];
        payments = rows
          .filter((item: any) => item.direction === "RECEIVED" && /^Merchant payment(?::|$)/i.test(item.memo || "") && item.status === "POSTED")
          .slice(0, 10);
      })
      .catch((error: any) => {
        if (active) failure = error?.message || "Merchant payment history is unavailable.";
      })
      .finally(() => { if (active) loading = false; });
    return () => { active = false; };
  });

  const money = (amount: number) => new Intl.NumberFormat("en-KE", { style: "currency", currency: "KES", maximumFractionDigits: 0 }).format(amount);
  const date = (value: string) => new Intl.DateTimeFormat("en-KE", { dateStyle: "medium", timeStyle: "short" }).format(new Date(value));
</script>

<section class="sales-panel" aria-labelledby="merchant-sales-title">
  <div class="sales-heading">
    <div><h4 id="merchant-sales-title">Recent merchant payments</h4><p>Payments received into this wallet from PayFlow customers.</p></div>
    <span>{payments.length} shown</span>
  </div>
  {#if loading}
    <p class="sales-muted">Loading payment history…</p>
  {:else if failure}
    <p class="sales-error">{failure}</p>
  {:else if payments.length}
    <div class="sales-list">
      {#each payments as payment (payment.id)}
        <article class="sales-row">
          <div class="sales-mark">↓</div>
          <div class="sales-detail"><b>{payment.counterparty || "PayFlow customer"}</b><small>{payment.memo || "Merchant payment"} · {date(payment.created_at)}</small><small>Ref: {payment.reference}</small></div>
          <strong>+{money(payment.amount)}</strong>
        </article>
      {/each}
    </div>
  {:else}
    <p class="sales-muted">No merchant payments received yet. Share your QR code or merchant code to get started.</p>
  {/if}
</section>

<style>
  .sales-panel{border:1px solid #e2e8f0;border-radius:14px;padding:16px;background:#fff;margin:0 0 14px}
  .sales-heading{display:flex;justify-content:space-between;align-items:flex-start;gap:12px;margin-bottom:10px}
  .sales-heading h4{font-size:14px;margin:0}
  .sales-heading p,.sales-muted{font-size:12px;color:#64748b;margin:5px 0 0}
  .sales-heading span{font-size:10px;color:#64748b;background:#f1f5f9;border-radius:20px;padding:4px 8px;white-space:nowrap}
  .sales-list{display:flex;flex-direction:column}
  .sales-row{display:flex;align-items:center;gap:10px;padding:10px 0;border-top:1px solid #e2e8f0;min-width:0}
  .sales-mark{width:30px;height:30px;border-radius:50%;display:grid;place-items:center;background:#ecfdf5;color:#047857;font-weight:800;flex:none}
  .sales-detail{display:flex;flex-direction:column;gap:3px;min-width:0;flex:1}
  .sales-detail b{font-size:12px;overflow-wrap:anywhere}
  .sales-detail small{font-size:10px;color:#64748b;overflow-wrap:anywhere}
  .sales-row>strong{font-size:12px;color:#047857;white-space:nowrap}
  .sales-error{font-size:12px;color:#991b1b}
</style>
