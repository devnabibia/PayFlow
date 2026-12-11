<script lang="ts">
  type Props = {
    perform: (method: string, path: string, body?: unknown, idempotencyKey?: string) => Promise<any>;
    refreshKey: number;
    businessName: string;
  };
  let { perform, refreshKey, businessName }: Props = $props();
  let payments = $state<any[]>([]);
  let allMerchantPayments = $state<any[]>([]);
  let loading = $state(true);
  let failure = $state("");

  const summaries = $derived.by(() => {
    const now = new Date();
    const todayStart = new Date(now.getFullYear(), now.getMonth(), now.getDate());
    const weekStart = new Date(todayStart);
    const mondayOffset = (todayStart.getDay() + 6) % 7;
    weekStart.setDate(weekStart.getDate() - mondayOffset);
    const monthStart = new Date(now.getFullYear(), now.getMonth(), 1);
    const periods = [
      { label: "Today", start: todayStart },
      { label: "This week", start: weekStart },
      { label: "This month", start: monthStart }
    ];
    return periods.map((period) => {
      const rows = allMerchantPayments.filter((item) => {
        const created = new Date(item.created_at);
        return !Number.isNaN(created.getTime()) && created >= period.start && created <= now;
      });
      const total = rows.reduce((sum, item) => sum + (Number(item.amount) || 0), 0);
      return { ...period, count: rows.length, total, average: rows.length ? total / rows.length : 0 };
    });
  });

  $effect(() => {
    refreshKey;
    let active = true;
    loading = true;
    failure = "";
    perform("GET", "/api/v1/wallet/transfers")
      .then((result) => {
        if (!active) return;
        const rows = Array.isArray(result) ? result : result?.items || [];
        allMerchantPayments = rows
          .filter((item: any) => item.direction === "RECEIVED" && /^Merchant payment(?::|$)/i.test(item.memo || "") && item.status === "POSTED")
          .filter((item: any) => !Number.isNaN(new Date(item.created_at).getTime()));
        payments = allMerchantPayments.slice(0, 10);
      })
      .catch((error: any) => {
        if (active) failure = error?.message || "Merchant payment history is unavailable.";
      })
      .finally(() => { if (active) loading = false; });
    return () => { active = false; };
  });

  const money = (amount: number) => new Intl.NumberFormat("en-KE", { style: "currency", currency: "KES", maximumFractionDigits: 0 }).format(amount);
  const date = (value: string) => new Intl.DateTimeFormat("en-KE", { dateStyle: "medium", timeStyle: "short" }).format(new Date(value));
  const escapeHTML = (value: unknown) => String(value ?? "").replace(/[&<>"']/g, (char) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" })[char]!);

  function printReceipt(payment: any) {
    const receiptWindow = window.open("", "_blank", "width=520,height=720");
    if (!receiptWindow) {
      failure = "Your browser blocked the receipt window. Allow pop-ups for PayFlow and try again.";
      return;
    }
    const business = escapeHTML(businessName || "PayFlow merchant");
    const payer = escapeHTML(payment.counterparty || "PayFlow customer");
    const reference = escapeHTML(payment.reference || "—");
    const memo = escapeHTML(String(payment.memo || "Merchant payment").replace(/^Merchant payment:?\s*/i, "") || "Merchant payment");
    const amount = escapeHTML(money(Number(payment.amount) || 0));
    const paidAt = escapeHTML(date(payment.created_at));
    receiptWindow.document.open();
    receiptWindow.document.write(`<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>Payment receipt · ${reference}</title><style>
      *{box-sizing:border-box}body{margin:0;padding:28px;background:#f1f5f9;color:#0f172a;font:14px/1.5 Arial,sans-serif}.receipt{max-width:440px;margin:0 auto;background:#fff;border:1px solid #e2e8f0;border-radius:14px;padding:28px}.brand{font-size:11px;font-weight:800;letter-spacing:.16em;color:#64748b}.business{font-size:23px;font-weight:800;margin:10px 0 4px;overflow-wrap:anywhere}.title{color:#64748b;margin:0 0 22px}.status{display:inline-block;padding:5px 10px;border-radius:20px;background:#ecfdf5;color:#047857;font-size:11px;font-weight:800}.amount{font-size:32px;font-weight:800;margin:12px 0 22px}.line{display:flex;justify-content:space-between;gap:16px;padding:10px 0;border-top:1px solid #e2e8f0}.line span{color:#64748b}.line b{text-align:right;overflow-wrap:anywhere}.foot{border-top:1px dashed #cbd5e1;margin-top:18px;padding-top:14px;color:#64748b;font-size:11px}.actions{text-align:center;margin-top:18px}.actions button{border:0;border-radius:8px;background:#0f172a;color:#fff;padding:11px 18px;font-weight:700;cursor:pointer}@media print{body{padding:0;background:#fff}.receipt{border:0;border-radius:0;padding:8px;max-width:none}.actions{display:none}}
    </style></head><body><main class="receipt"><div class="brand">PAYFLOW · PAYMENT RECEIPT</div><h1 class="business">${business}</h1><p class="title">Wallet payment confirmation</p><span class="status">PAYMENT POSTED</span><div class="amount">${amount}</div><div class="line"><span>Paid by</span><b>${payer}</b></div><div class="line"><span>Date</span><b>${paidAt}</b></div><div class="line"><span>Payment reference</span><b>${reference}</b></div><div class="line"><span>Description</span><b>${memo}</b></div><div class="line"><span>Payment method</span><b>PayFlow wallet</b></div><div class="foot">This receipt confirms an internal PayFlow wallet transfer recorded as posted. It is not a tax invoice or proof of external bank or mobile-money settlement.</div><div class="actions"><button onclick="window.print()">Print receipt</button></div></main></body></html>`);
    receiptWindow.document.close();
  }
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
          <button type="button" class="sales-receipt" onclick={() => printReceipt(payment)}>Receipt</button>
        </article>
      {/each}
    </div>
  {:else}
    <p class="sales-muted">No merchant payments received yet. Share your QR code or merchant code to get started.</p>
  {/if}
  <div class="sales-summary" aria-label="Merchant sales summary">
    {#each summaries as summary (summary.label)}
      <article class="sales-stat">
        <span>{summary.label}</span>
        <strong>{money(summary.total)}</strong>
        <small>{summary.count} {summary.count === 1 ? "payment" : "payments"} · Avg. {money(summary.average)}</small>
      </article>
    {/each}
  </div>
</section>

<style>
  .sales-panel{border:1px solid #e2e8f0;border-radius:14px;padding:16px;background:#fff;margin:0 0 14px}
  .sales-heading{display:flex;justify-content:space-between;align-items:flex-start;gap:12px;margin-bottom:10px}
  .sales-heading h4{font-size:14px;margin:0}
  .sales-heading p,.sales-muted{font-size:12px;color:#64748b;margin:5px 0 0}
  .sales-heading span{font-size:10px;color:#64748b;background:#f1f5f9;border-radius:20px;padding:4px 8px;white-space:nowrap}
  .sales-summary{display:grid;grid-template-columns:repeat(3,minmax(0,1fr));gap:9px;margin:12px 0 16px}
  .sales-stat{min-width:0;border:1px solid #e2e8f0;border-radius:10px;padding:11px;background:#f8fafc;display:flex;flex-direction:column;gap:5px}
  .sales-stat span{font-size:10px;color:#64748b;font-weight:700}
  .sales-stat strong{font-size:17px;color:#0f172a;overflow-wrap:anywhere}
  .sales-stat small{font-size:10px;color:#64748b;line-height:1.4}
  .sales-list{display:flex;flex-direction:column}
  .sales-row{display:flex;align-items:center;gap:10px;padding:10px 0;border-top:1px solid #e2e8f0;min-width:0}
  .sales-mark{width:30px;height:30px;border-radius:50%;display:grid;place-items:center;background:#ecfdf5;color:#047857;font-weight:800;flex:none}
  .sales-detail{display:flex;flex-direction:column;gap:3px;min-width:0;flex:1}
  .sales-detail b{font-size:12px;overflow-wrap:anywhere}
  .sales-detail small{font-size:10px;color:#64748b;overflow-wrap:anywhere}
  .sales-row>strong{font-size:12px;color:#047857;white-space:nowrap}
  .sales-receipt{border:1px solid #cbd5e1;border-radius:7px;background:#fff;color:#0f172a;padding:7px 9px;font-size:10px;font-weight:750;cursor:pointer;white-space:nowrap}
  .sales-error{font-size:12px;color:#991b1b}
  @media(max-width:560px){.sales-summary{grid-template-columns:1fr}.sales-stat{padding:10px}.sales-row{flex-wrap:wrap}.sales-detail{min-width:calc(100% - 44px)}.sales-row>strong{margin-left:40px}}
</style>
