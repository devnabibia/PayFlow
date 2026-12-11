<script lang="ts">
  type Props = {
    perform: (method: string, path: string, body?: unknown, idempotencyKey?: string) => Promise<any>;
    onRefresh: () => Promise<void>;
    cards: any[];
  };
  let { perform, onRefresh, cards }: Props = $props();
  let recipient = $state("");
  let amount = $state("100");
  let memo = $state("");
  let pin = $state("");
  let cardLabel = $state("");
  let cardNumber = $state("");
  let merchant = $state<any>(null);
  let businessName = $state("");
  let merchantCode = $state("");
  let payCode = $state("");
  let payMerchantName = $state("");
  let payAmount = $state("100");
  let payMemo = $state("");
  let payPin = $state("");
  let newPin = $state("");
  let currentPin = $state("");
  let busy = $state(false);
  let message = $state("");
  let failure = $state("");

  $effect(() => {
    let active = true;
    perform("GET", "/api/v1/wallet/merchant/me").then((result) => {
      if (active) merchant = result?.merchant || null;
    }).catch(() => {});
    return () => { active = false; };
  });

  async function run(action: () => Promise<any>, success: string) {
    busy = true; message = ""; failure = "";
    try { await action(); message = success; await onRefresh(); }
    catch (e: any) { failure = e?.message || "Wallet operation failed."; }
    finally { busy = false; }
  }
  function createCard() {
    return run(async () => {
      await perform("POST", "/api/v1/cards", { label: cardLabel.trim(), card_no: cardNumber.trim() });
      cardLabel = ""; cardNumber = "";
    }, "Card created.");
  }
  function changeCardStatus(id: number, active: boolean) {
    return run(() => perform("POST", `/api/v1/cards/${id}/${active ? "deactivate" : "activate"}`), active ? "Card deactivated." : "Card activated.");
  }
  function sendTransfer() {
    if (!recipient.trim() || !pin || Number(amount) < 1) { failure = "Enter a recipient, a positive amount and your six-digit PIN."; return; }
    return run(async () => {
      await perform("POST", "/api/v1/wallet/transfers", {
        recipient_email: recipient.trim(), amount: Math.round(Number(amount)), memo: memo.trim(), pin
      }, crypto.randomUUID());
      recipient = ""; memo = ""; pin = "";
    }, "Wallet transfer submitted.");
  }
  function registerMerchant() {
    if (businessName.trim().length < 2) { failure = "Enter your business name."; return; }
    return run(async () => {
      const result = await perform("POST", "/api/v1/wallet/merchant/register", { business_name: businessName.trim() });
      merchant = result?.merchant || null;
      businessName = "";
    }, "Merchant account is ready.");
  }
  async function resolveMerchant() {
    failure = ""; message = ""; payMerchantName = "";
    try {
      const result = await perform("POST", "/api/v1/wallet/merchant/resolve", { merchant_code: payCode.trim() });
      payMerchantName = result?.business_name || "Merchant found";
    } catch (e: any) { failure = e?.message || "Merchant could not be found."; }
  }
  function payMerchant() {
    if (!payMerchantName || !/^PF-[A-F0-9]{12}$/i.test(payCode.trim()) || !/^\\d{6}$/.test(payPin) || Number(payAmount) < 1) {
      failure = "Find a valid merchant first, then enter an amount and your six-digit PIN."; return;
    }
    return run(async () => {
      await perform("POST", "/api/v1/wallet/merchant/pay", { merchant_code: payCode.trim(), amount: Math.round(Number(payAmount)), memo: payMemo.trim(), pin: payPin }, crypto.randomUUID());
      payCode = ""; payMerchantName = ""; payMemo = ""; payPin = "";
    }, "Merchant payment completed.");
  }
  function savePin() {
    return run(async () => {
      await perform("PUT", "/api/v1/wallet/pin", { pin: newPin, current_pin: currentPin });
      newPin = ""; currentPin = "";
    }, "Cardspace transaction PIN saved.");
  }
  function markAllRead() {
    return run(() => perform("POST", "/api/v1/notifications/read-all"), "All notifications marked as read.");
  }
</script>

<section class="cs-actions">
  <div class="cs-heading"><div><span class="cs-kicker">CARDS & WALLET</span><h3>Manage your cards and wallet</h3><p>Manage your cards, wallet and notifications.</p></div></div>
  {#if failure}<p class="cs-alert cs-error">{failure}</p>{/if}
  {#if message}<p class="cs-alert cs-success">{message}</p>{/if}
  <div class="cs-grid cs-merchant-grid">
    <div class="cs-panel">
      <h4>Merchant account</h4>
      {#if merchant}
        <p>Your business can receive payments directly into its Cardspace wallet.</p>
        <div class="cs-merchant-code"><small>BUSINESS</small><b>{merchant.business_name}</b><small>MERCHANT CODE</small><strong>{merchant.merchant_code}</strong><small>QR PAYMENT DATA</small><code>{merchant.qr_payload}</code></div>
      {:else}
        <p>Register your business to receive payments from PayFlow customers.</p>
        <label>Business name<input bind:value={businessName} maxlength="100" placeholder="e.g. Nabibia Stores" /></label>
        <button type="button" onclick={registerMerchant} disabled={busy || businessName.trim().length < 2}>Create merchant account</button>
      {/if}
    </div>
    <form class="cs-panel" onsubmit={(e)=>{e.preventDefault();payMerchant();}}>
      <h4>Pay a merchant</h4><p>Enter the merchant code shown on the business's payment details. Payment is made from your Cardspace wallet.</p>
      <label>Merchant code<input bind:value={payCode} maxlength="15" placeholder="PF-XXXXXXXXXXXX" required /></label>
      <button type="button" class="cs-secondary" onclick={resolveMerchant} disabled={busy || !payCode.trim()}>Find merchant</button>
      {#if payMerchantName}<div class="cs-merchant-confirm"><small>PAYING</small><b>{payMerchantName}</b></div>{/if}
      <label>Amount (KES)<input type="number" min="1" max="70000" step="1" bind:value={payAmount} required /></label>
      <label>Reference (optional)<input bind:value={payMemo} maxlength="140" placeholder="Invoice or order number" /></label>
      <label>Six-digit transaction PIN<input type="password" inputmode="numeric" maxlength="6" bind:value={payPin} placeholder="••••••" required /></label>
      <button disabled={busy || !payMerchantName || !/^\\d{6}$/.test(payPin) || Number(payAmount)<1}>Pay merchant</button>
    </form>
  </div>
  <div class="cs-grid">
    <form class="cs-panel" onsubmit={(e)=>{e.preventDefault();createCard();}}>
      <h4>Create a card record</h4><p>Creates an account card record. It is not a Visa or Mastercard payment card.</p>
      <label>Card label<input bind:value={cardLabel} maxlength="100" placeholder="e.g. Everyday card" required /></label>
      <label>Card number / identifier<input bind:value={cardNumber} maxlength="32" placeholder="Unique Cardspace identifier" required /></label>
      <button disabled={busy || !cardLabel.trim() || !cardNumber.trim()}>Create card</button>
    </form>
    <form class="cs-panel" onsubmit={(e)=>{e.preventDefault();sendTransfer();}}>
      <h4>Send wallet transfer</h4><p>Transfers wallet funds to another account on this platform.</p>
      <label>Recipient email<input type="email" bind:value={recipient} placeholder="recipient@example.com" required /></label>
      <label>Amount (KES)<input type="number" min="1" max="70000" step="1" bind:value={amount} required /></label>
      <label>Memo (optional)<input bind:value={memo} maxlength="140" placeholder="What is this for?" /></label>
      <label>Six-digit transaction PIN<input type="password" inputmode="numeric" maxlength="6" bind:value={pin} placeholder="••••••" required /></label>
      <button disabled={busy || !recipient.trim() || !/^\d{6}$/.test(pin) || Number(amount)<1}>Send transfer</button>
    </form>
    <form class="cs-panel" onsubmit={(e)=>{e.preventDefault();savePin();}}>
      <h4>Set or change transaction PIN</h4><p>New PIN must contain exactly six digits. Current PIN is needed when changing an existing one.</p>
      <label>New six-digit PIN<input type="password" inputmode="numeric" maxlength="6" bind:value={newPin} placeholder="••••••" required /></label>
      <label>Current PIN (if already set)<input type="password" inputmode="numeric" maxlength="6" bind:value={currentPin} placeholder="Leave blank for first setup" /></label>
      <button disabled={busy || !/^\d{6}$/.test(newPin)}>Save transaction PIN</button>
    </form>
    <div class="cs-panel cs-manage">
      <h4>Card status</h4><p>Activate or deactivate one of your cards below.</p>
      {#each cards as card}<div class="cs-card-row"><span><b>{card.label}</b><small>{card.card_no} · {card.status}</small></span><button type="button" class="cs-secondary" onclick={()=>changeCardStatus(card.id,card.status==="ACTIVE")} disabled={busy}>{card.status==="ACTIVE"?"Deactivate":"Activate"}</button></div>{:else}<p class="cs-muted">You have no cards yet.</p>{/each}
      <button type="button" class="cs-secondary" onclick={markAllRead} disabled={busy}>Mark all notifications read</button>
    </div>
  </div>
</section>

<style>
  .cs-actions{margin:20px 0}.cs-merchant-grid{margin-bottom:14px}.cs-merchant-code{display:flex;flex-direction:column;gap:5px;padding:12px;border:1px dashed #94a3b8;border-radius:10px}.cs-merchant-code small,.cs-merchant-confirm small{font-size:9px;letter-spacing:.12em;color:#64748b;font-weight:800}.cs-merchant-code strong{font-size:20px;letter-spacing:.1em}.cs-merchant-code code{font-size:11px;overflow-wrap:anywhere;color:#334155}.cs-merchant-confirm{padding:10px;border-radius:9px;background:#ecfdf5;display:flex;flex-direction:column;gap:3px;color:#065f46}.cs-heading{display:flex;justify-content:space-between;align-items:flex-start;margin-bottom:14px}.cs-kicker{font-size:10px;letter-spacing:.14em;font-weight:800;color:#64748b}.cs-heading h3{font-size:18px;margin:5px 0}.cs-heading p,.cs-panel p{font-size:12px;color:#64748b;margin:5px 0 13px}.cs-grid{display:grid;grid-template-columns:repeat(2,minmax(0,1fr));gap:14px}.cs-panel{border:1px solid #e2e8f0;border-radius:14px;padding:16px;background:#fff;display:flex;flex-direction:column;gap:9px}.cs-panel h4{font-size:14px;margin:0}.cs-panel label{font-size:12px;font-weight:650;display:flex;flex-direction:column;gap:6px}.cs-panel input{width:100%;border:1px solid #cbd5e1;border-radius:8px;padding:10px;font:inherit;font-size:13px;background:#fff;color:#0f172a}.cs-panel button{border:0;border-radius:8px;padding:10px 13px;background:#0f172a;color:#fff;font-weight:700;font-size:12px;cursor:pointer;margin-top:3px}.cs-panel button:disabled{opacity:.5;cursor:not-allowed}.cs-panel .cs-secondary{background:#e2e8f0;color:#0f172a}.cs-muted{margin-top:auto!important}.cs-card-row{display:flex;justify-content:space-between;align-items:center;gap:10px;border-top:1px solid #e2e8f0;padding-top:9px}.cs-card-row span{display:flex;flex-direction:column;gap:3px}.cs-card-row small{font-size:11px;color:#64748b}.cs-alert{border-radius:9px;padding:10px 12px;font-size:12px}.cs-error{background:#fef2f2;color:#991b1b}.cs-success{background:#ecfdf5;color:#065f46}@media(max-width:760px){.cs-grid{grid-template-columns:1fr}}
</style>
