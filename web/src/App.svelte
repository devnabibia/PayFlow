<script lang="ts">
  import { onMount } from "svelte";
  type Payment = { id:string; kind:string; provider:string; amount:number; currency:string; destination:string; reference:string; status:string; created_at:string };
  const apiBase = (import.meta.env.VITE_API_BASE_URL || "http://localhost:8080").replace(/\/$/, "");
  let token = $state("");
  let saved = $state(false);
  let loading = $state(false);
  let error = $state("");
  let notice = $state("");
  let payments = $state<Payment[]>([]);
  let available = $state<number | null>(null);
  let page = $state("overview");
  let kind = $state("collection");
  let provider = $state("mpesa");
  let amount = $state("100");
  let destination = $state("");
  let reference = $state("");
  let endpointUrl = $state("");
  let endpointSecret = $state("");
  let endpoints = $state<any[]>([]);
  let deliveries = $state<any[]>([]);
  let merchantLabel = $state("Merchant workspace");
  onMount(() => { const t=sessionStorage.getItem("payflow_token"); if(t){token=t;saved=true;refresh();} });
  async function request(path:string, options:RequestInit={}) {
    const res=await fetch(apiBase+path,{...options,headers:{"Content-Type":"application/json","Authorization":"Bearer "+token,...(options.headers||{})}});
    const body=await res.json().catch(()=>({}));
    if(!res.ok) { const detail=body.error?.message || body.message || (typeof body.error === "string" ? body.error : ""); throw new Error(detail || `Request failed (${res.status})`); }
    return body;
  }
  async function refresh(){
    if(!token)return; loading=true;error="";
    try {
      const [p,b,e,d]=await Promise.all([request("/v1/payments?limit=50"),request("/v1/balance"),request("/v1/webhook-endpoints"),request("/v1/webhook-deliveries?limit=50")]);
      payments=p.data||[]; available=Number(b.available||0); endpoints=e.data||[]; deliveries=d.data||[]; saved=true;sessionStorage.setItem("payflow_token",token);
    } catch(e:any){error=e.message;saved=false;} finally{loading=false;}
  }
  async function createPayment(){
    error="";notice="";
    try {
      const cents=Math.round(Number(amount)*100);
      await request("/v1/payments",{method:"POST",headers:{"Idempotency-Key":crypto.randomUUID()},body:JSON.stringify({kind,provider,amount:cents,currency:"KES",destination,reference})});
      notice="Payment request accepted. The provider result will update automatically."; destination="";reference="";await refresh();
    } catch(e:any){error=e.message;}
  }
  async function addEndpoint(){
    error="";notice="";endpointSecret="";
    try{const result=await request("/v1/webhook-endpoints",{method:"POST",body:JSON.stringify({url:endpointUrl})});endpoints=[{...result,secret:undefined},...endpoints];endpointSecret=result.secret||"";notice=endpointSecret?"Endpoint created. Save the signing secret now; it will not be shown again.":"Endpoint created.";endpointUrl="";}
    catch(e:any){error=e.message;}
  }
  async function retryDelivery(id:string){
    error="";notice="";
    try{await request(`/v1/webhook-deliveries/${id}/retry`,{method:"POST"});notice="Webhook delivery queued for retry.";await refresh();}
    catch(e:any){error=e.message;}
  }
  async function copySecret(){
    try{await navigator.clipboard.writeText(endpointSecret);notice="Signing secret copied.";}
    catch{error="Clipboard access was blocked. Select and copy the secret manually."}
  }
  function signOut(){token="";saved=false;payments=[];available=null;sessionStorage.removeItem("payflow_token");page="overview";}
  const money=(n:number)=>new Intl.NumberFormat("en-KE",{style:"currency",currency:"KES"}).format((n||0)/100);
  const date=(s:string)=>new Date(s).toLocaleString("en-KE",{dateStyle:"medium",timeStyle:"short"});
</script>

<svelte:head><title>PayFlow — Merchant Console</title></svelte:head>
<div class="shell">
  <aside class="sidebar">
    <a class="brand" href="/" aria-label="PayFlow home"><span class="brand-mark">P</span><span>payflow<small>PAYMENT OPERATIONS</small></span></a>
    <div class="workspace"><span class="avatar">M</span><span><b>Merchant workspace</b><small>Live environment</small></span><span class="dot"></span></div>
    <p class="nav-label">WORKSPACE</p>
    <button class:active={page==="overview"} onclick={()=>page="overview"}><span>▦</span> Overview</button>
    <button class:active={page==="payments"} onclick={()=>page="payments"}><span>⇄</span> Payments</button>
    <button class:active={page==="new"} onclick={()=>page="new"}><span>＋</span> New payment</button>
    <p class="nav-label">DEVELOPERS</p>
    <button class:active={page==="webhooks"} onclick={()=>page="webhooks"}><span>⌘</span> Webhooks</button>
    <button class:active={page==="deliveries"} onclick={()=>page="deliveries"}><span>↗</span> Deliveries</button>
    <div class="side-bottom"><div class="secure"><span>✓</span><div><b>Secure by design</b><small>Token-based API access</small></div></div><button class="signout" onclick={signOut}>↪ Sign out</button></div>
  </aside>
  <main class="main">
    <header class="topbar"><div><span class="eyebrow">MERCHANT CONSOLE</span><h1>{page==="new"?"Create payment":page==="payments"?"Payments":page==="webhooks"?"Webhook endpoints":page==="deliveries"?"Webhook deliveries":"Overview"}</h1></div><div class="top-actions"><span class="status-pill"><i></i> API workspace</span><button class="refresh" onclick={refresh} disabled={!token||loading}>↻ Refresh</button><span class="avatar user">M</span></div></header>
    {#if !saved}
      <section class="connect card"><div class="connect-icon">⌁</div><span class="eyebrow">CONNECT YOUR ACCOUNT</span><h2>Welcome to PayFlow</h2><p>Enter your merchant API key to securely load your payments, wallet balance and webhook activity.</p><label>Merchant API key</label><input type="password" bind:value={token} placeholder="pf_••••••••••••••••" onkeydown={(e)=>e.key==="Enter"&&refresh()} /><button class="primary full" onclick={refresh} disabled={!token||loading}>{loading?"Connecting…":"Connect workspace →"}</button><small class="hint">Your key is kept in this browser session and is never sent anywhere except your PayFlow API.</small></section>
    {:else}
      {#if error}<div class="alert error">{error}</div>{/if}
      {#if notice}<div class="alert success">{notice}</div>{/if}
      {#if endpointSecret}<section class="alert success secret-panel"><b>Webhook signing secret — save it now</b><code>{endpointSecret}</code><button class="text-btn" onclick={copySecret}>Copy secret</button></section>{/if}
      {#if page==="overview"}
        <div class="welcome"><div><h2>Your payments, in control.</h2><p>Monitor collections, payouts and settlement activity in one place.</p></div><button class="primary" onclick={()=>page="new"}>＋ New payment</button></div>
        <section class="stats">
          <article class="stat"><div class="stat-head">Available balance <span>◉</span></div><strong>{available===null?"—":money(available)}</strong><small>Merchant wallet · KES</small></article>
          <article class="stat"><div class="stat-head">Total payments <span>⇄</span></div><strong>{payments.length}</strong><small>Latest 50 transactions</small></article>
          <article class="stat"><div class="stat-head">Successful <span>✓</span></div><strong>{payments.filter(p=>p.status==="succeeded").length}</strong><small>In the loaded activity</small></article>
          <article class="stat"><div class="stat-head">Webhook endpoints <span>⌘</span></div><strong>{endpoints.length}</strong><small>Configured destinations</small></article>
        </section>
        <section class="panel"><div class="panel-head"><div><h3>Recent payments</h3><p>Your latest payment activity</p></div><button class="text-btn" onclick={()=>page="payments"}>View all →</button></div>{@render PaymentTable({payments, money, date})}</section>
      {:else if page==="new"}
        <section class="panel form-panel"><div class="panel-head"><div><h3>Payment request</h3><p>Create a collection or payout using your merchant account.</p></div></div><form onsubmit={(e)=>{e.preventDefault();createPayment();}}><div class="field-grid"><label>Payment type<select bind:value={kind}><option value="collection">Collection — receive money</option><option value="payout">Payout — send money</option></select></label><label>Provider<select bind:value={provider}><option value="mpesa">M-Pesa</option><option value="bank">Bank</option></select></label><label>Amount (KES)<input type="number" min="1" step="0.01" bind:value={amount} required /></label><label>Destination<input bind:value={destination} placeholder={provider==="mpesa"?"2547XXXXXXXX":"Account / destination"} required /></label><label class="wide">Reference (optional)<input bind:value={reference} maxlength="64" placeholder="Invoice or order reference" /></label></div><div class="form-note">Amounts are sent to the API in minor units (cents). Each request receives a unique idempotency key.</div><button class="primary" type="submit">Submit payment request →</button></form></section>
      {:else if page==="payments"}
        <section class="panel"><div class="panel-head"><div><h3>All payments</h3><p>Latest 50 transactions for this merchant</p></div><button class="primary small" onclick={()=>page="new"}>＋ New payment</button></div>{@render PaymentTable({payments, money, date})}</section>
      {:else if page==="webhooks"}
        <section class="panel"><div class="panel-head"><div><h3>Webhook endpoints</h3><p>Receive signed payment lifecycle events.</p></div></div><form class="inline-form" onsubmit={(e)=>{e.preventDefault();addEndpoint();}}><input type="url" bind:value={endpointUrl} placeholder="https://your-domain.com/payflow/webhook" required/><button class="primary" type="submit">Add endpoint</button></form><div class="endpoint-list">{#each endpoints as ep}<div class="endpoint"><span class="endpoint-icon">⌘</span><div><b>{ep.url||ep.endpoint_url||"Webhook endpoint"}</b><small>{ep.id||"Configured endpoint"}</small></div><span class="status">{ep.active===false?"Disabled":"Active"}</span></div>{:else}<p class="empty">No webhook endpoints configured yet.</p>{/each}</div></section>
      {:else}
        <section class="panel"><div class="panel-head"><div><h3>Webhook deliveries</h3><p>Recent event delivery attempts and their status.</p></div></div><div class="table-wrap"><table><thead><tr><th>EVENT</th><th>STATUS</th><th>ATTEMPTS</th><th>HTTP</th><th>CREATED</th><th>ACTION</th></tr></thead><tbody>{#each deliveries as d}<tr><td><b>{d.event_type||d.event||d.id}</b></td><td><span class="badge" class:good={d.status==="delivered"}>{d.status||"pending"}</span></td><td>{d.attempts??"—"}</td><td>{d.last_http_status??"—"}</td><td>{d.next_attempt_at?date(d.next_attempt_at):"—"}</td><td>{#if d.status!=="delivered"}<button class="text-btn" onclick={()=>retryDelivery(d.id)}>Retry</button>{:else}—{/if}</td></tr>{:else}<tr><td colspan="6" class="empty">No webhook deliveries found.</td></tr>{/each}</tbody></table></div></section>
      {/if}
      <footer>PayFlow · Secure payment infrastructure <span>All amounts displayed in KES</span></footer>
    {/if}
  </main>
</div>

{#snippet PaymentTable({payments,money,date}:{payments:Payment[],money:(n:number)=>string,date:(s:string)=>string})}
  <div class="table-wrap"><table><thead><tr><th>PAYMENT</th><th>TYPE</th><th>PROVIDER</th><th>AMOUNT</th><th>STATUS</th><th>CREATED</th></tr></thead><tbody>{#each payments as p}<tr><td><b>{p.reference||p.id.slice(0,12)}</b><small>{p.id.slice(0,18)}</small></td><td>{p.kind}</td><td>{p.provider}</td><td class="amount">{money(p.amount)}</td><td><span class="badge" class:good={p.status==="succeeded"} class:bad={p.status==="failed"}>{p.status}</span></td><td>{date(p.created_at)}</td></tr>{:else}<tr><td colspan="6" class="empty">No payments yet. Create your first payment request.</td></tr>{/each}</tbody></table></div>
{/snippet}
