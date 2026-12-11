<script lang="ts">
  import { onMount } from "svelte";
  import { createClient } from "@supabase/supabase-js";
  import CardspaceControls from "./lib/CardspaceControls.svelte";
  type Payment = { id:string; kind:string; provider:string; amount:number; fee?:number; currency:string; destination:string; reference:string; description?:string; status:string; provider_ref?:string; provider_receipt?:string; failure_reason?:string; settled_at?:string; created_at:string; updated_at:string };
  type PaymentEvent = { from?:string; to:string; reason?:string; created_at:string };
  const apiBase = (import.meta.env.VITE_API_BASE_URL || "http://localhost:8080").replace(/\/$/, "");
  const supabaseUrl = import.meta.env.VITE_SUPABASE_URL || "";
  const supabaseKey = import.meta.env.VITE_SUPABASE_PUBLISHABLE_KEY || "";
  const supabase = supabaseUrl && supabaseKey ? createClient(supabaseUrl, supabaseKey) : null;
  let token = $state("");
  let saved = $state(false);
  let authReady = $state(false);
  let authMode = $state("signup");
  let email = $state("");
  let password = $state("");
  let businessName = $state("");
  let onboardingRequired = $state(false);
  let newApiKey = $state("");
  let loading = $state(false);
  let error = $state("");
  let notice = $state("");
  let payments = $state<Payment[]>([]);
  let selectedPayment = $state<Payment | null>(null);
  let paymentEvents = $state<PaymentEvent[]>([]);
  let detailLoading = $state(false);
  let available = $state<number | null>(null);
  let cardspaceDashboard = $state<any | null>(null);
  let cardspaceLoading = $state(false);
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
  onMount(() => {
    if (!supabase) { error = "PayFlow sign-in is not configured yet. Please contact the platform administrator."; authReady = true; return; }
    const { data: { subscription } } = supabase.auth.onAuthStateChange((_event, session) => {
      token = session?.access_token || "";
      if (token) queueMicrotask(() => loadMerchant());
      else { saved = false; onboardingRequired = false; }
    });
    (async () => {
      const { data, error: sessionError } = await supabase.auth.getSession();
      if (sessionError) error = sessionError.message;
      token = data.session?.access_token || "";
      if (token) await loadMerchant();
      authReady = true;
    })();
    return () => subscription.unsubscribe();
  });
  async function request(path:string, options:RequestInit={}) {
    const res=await fetch(apiBase+path,{...options,headers:{"Content-Type":"application/json","Authorization":"Bearer "+token,...(options.headers||{})}});
    const body=await res.json().catch(()=>({}));
    if(!res.ok) { const detail=body.error?.message || body.message || (typeof body.error === "string" ? body.error : ""); throw new Error(detail || `Request failed (${res.status})`); }
    return body;
  }
  async function loadMerchant(){
    if(!token)return;
    try {
      const me=await request("/v1/me");
      onboardingRequired=!me.onboarded;
      if(me.onboarded){merchantLabel=me.merchant_name||"Merchant workspace";saved=true;await refresh();}
      else {saved=false;businessName=businessName||"";}
    } catch(e:any){error=e.message;saved=false;}
  }
  async function signUp(){
    if(!supabase)return;
    error="";notice="";
    try {
      const {data,error:authError}=await supabase.auth.signUp({email,password,options:{emailRedirectTo:window.location.origin,data:{business_name:businessName}}});
      if(authError)throw authError;
      if(data.session){token=data.session.access_token;await createWorkspace();}
      else notice="Account created. Check your email to confirm your address, then sign in.";
    } catch(e:any){error=e.message;}
  }
  async function signIn(){
    if(!supabase)return;
    error="";notice="";
    try {
      const {data,error:authError}=await supabase.auth.signInWithPassword({email,password});
      if(authError)throw authError;
      token=data.session.access_token;
      await loadMerchant();
    } catch(e:any){error=e.message;}
  }
  async function createWorkspace(){
    error="";notice="";
    try {
      const result=await request("/v1/onboarding",{method:"POST",body:JSON.stringify({name:businessName})});
      newApiKey=result.api_key||"";merchantLabel=result.merchant_name||businessName;saved=true;onboardingRequired=false;
      notice="Your merchant workspace is ready. Save your API key now; it is shown only once.";
      await refresh();
    } catch(e:any){error=e.message;}
  }
  async function refresh(){
    if(!token)return; loading=true;error="";
    try {
      const [p,b,e,d]=await Promise.all([request("/v1/payments?limit=50"),request("/v1/balance"),request("/v1/webhook-endpoints"),request("/v1/webhook-deliveries?limit=50")]);
      payments=p.data||[]; available=Number(b.available?.KES??0); endpoints=e.data||[]; deliveries=d.data||[]; saved=true;
    } catch(e:any){error=e.message;saved=false;} finally{loading=false;}
  }
  async function loadCardspace(){
    if(!token)return;
    cardspaceLoading=true;
    try { cardspaceDashboard=await request("/v1/cardspace/dashboard"); }
    catch(e:any){error=e.message;}
    finally{cardspaceLoading=false;}
  }
  async function cardspaceOperation(method:string,path:string,body:unknown={},idempotencyKey?:string){\n    return request("/v1/cardspace/proxy",{method:"POST",body:JSON.stringify({method,path,body,idempotency_key:idempotencyKey||""})});\n  }\n  async function openPayment(id:string){
    error=""; notice=""; detailLoading=true; selectedPayment=null; paymentEvents=[]; page="detail";
    try { const result=await request("/v1/payments/"+id); selectedPayment=result.payment||null; paymentEvents=result.events||[]; }
    catch(e:any){error=e.message;page="payments";}
    finally{detailLoading=false;}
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
  async function signOut(){if(supabase)await supabase.auth.signOut();token="";saved=false;onboardingRequired=false;payments=[];available=null;newApiKey="";page="overview";}
  const money=(n:number)=>new Intl.NumberFormat("en-KE",{style:"currency",currency:"KES"}).format((n||0)/100);
  const date=(s:string)=>new Date(s).toLocaleString("en-KE",{dateStyle:"medium",timeStyle:"short"});
</script>

<svelte:head><title>PayFlow — Merchant Console</title></svelte:head>
<div class="shell">
  <aside class="sidebar">
    <a class="brand" href="/" aria-label="PayFlow home"><img class="brand-mark" src="/payflow-icon.svg" alt="" /><span>payflow<small>PAYMENT OPERATIONS</small></span></a>
    <div class="workspace"><span class="avatar">M</span><span><b>{merchantLabel}</b><small>Live environment</small></span><span class="dot"></span></div>
    <p class="nav-label">WORKSPACE</p>
    <button class:active={page==="overview"} onclick={()=>page="overview"}><span>▦</span> Overview</button>
    <button class:active={page==="payments"} onclick={()=>page="payments"}><span>⇄</span> Payments</button>
    <button class:active={page==="new"} onclick={()=>page="new"}><span>＋</span> New payment</button>
    <button class:active={page==="cards"} onclick={()=>{page="cards";loadCardspace();}}><span>▣</span> Cards & Wallet</button>
    <p class="nav-label">DEVELOPERS</p>
    <button class:active={page==="webhooks"} onclick={()=>page="webhooks"}><span>⌘</span> Webhooks</button>
    <button class:active={page==="deliveries"} onclick={()=>page="deliveries"}><span>↗</span> Deliveries</button>
    <div class="side-bottom"><div class="secure"><span>✓</span><div><b>Secure by design</b><small>Token-based API access</small></div></div><button class="signout" onclick={signOut}>↪ Sign out</button></div>
  </aside>
  <main class="main">
    <header class="topbar"><div><span class="eyebrow">MERCHANT CONSOLE</span><h1>{page==="new"?"Create payment":page==="payments"?"Payments":page==="cards"?"Cards & Wallet":page==="webhooks"?"Webhook endpoints":page==="deliveries"?"Webhook deliveries":page==="detail"?"Payment details":"Overview"}</h1></div><div class="top-actions"><span class="status-pill"><i></i> API workspace</span><button class="refresh" onclick={refresh} disabled={!token||loading}>↻ Refresh</button><span class="avatar user">M</span></div></header>
    {#if !saved}
      {#if !authReady}
        <section class="connect card"><div class="connect-icon">⌁</div><h2>Loading PayFlow…</h2><p>Checking your secure session.</p></section>
      {:else if token && onboardingRequired}
        <section class="connect card"><div class="connect-icon">＋</div><span class="eyebrow">CREATE YOUR WORKSPACE</span><h2>Set up your business</h2><p>Your login is ready. Add your business name to create its private PayFlow merchant workspace.</p><label>Business name</label><input bind:value={businessName} placeholder="e.g. Acme Stores" maxlength="100" /><button class="primary full" onclick={createWorkspace} disabled={businessName.trim().length<2||loading}>Create merchant workspace →</button><button class="text-btn full" onclick={signOut}>Sign out</button></section>
      {:else}
        <section class="connect card"><div class="connect-icon">⌁</div><span class="eyebrow">MERCHANT ACCOUNT</span><h2>{authMode==="signup"?"Create your PayFlow account":"Welcome back"}</h2><p>{authMode==="signup"?"Register your business to get a private merchant workspace and API key.":"Sign in to securely access your merchant workspace."}</p>
          {#if error}<div class="alert error">{error}</div>{/if}{#if notice}<div class="alert success">{notice}</div>{/if}
          <label>Email address</label><input type="email" bind:value={email} placeholder="you@company.com" autocomplete="email" />
          <label>Password</label><input type="password" bind:value={password} placeholder="At least 8 characters" autocomplete={authMode==="signup"?"new-password":"current-password"} onkeydown={(e)=>e.key==="Enter"&&(authMode==="signup"?signUp():signIn())} />
          {#if authMode==="signup"}<label>Business name</label><input bind:value={businessName} placeholder="e.g. Acme Stores" maxlength="100" />{/if}
          <button class="primary full" onclick={authMode==="signup"?signUp:signIn} disabled={!email||password.length<8||(authMode==="signup"&&businessName.trim().length<2)}>{authMode==="signup"?"Create account →":"Sign in →"}</button>
          <button class="text-btn full auth-switch" onclick={()=>{authMode=authMode==="signup"?"signin":"signup";error="";notice="";}}>{authMode==="signup"?"Already registered? Sign in":"New to PayFlow? Create an account"}</button>
          <small class="hint">Each business gets its own workspace. Your login session is securely managed by Supabase Auth.</small>
        </section>
      {/if}
    {:else}
      {#if error}<div class="alert error">{error}</div>{/if}
      {#if notice}<div class="alert success">{notice}</div>{/if}
      {#if newApiKey}<section class="alert success secret-panel"><b>Your new merchant API key — copy it now</b><code>{newApiKey}</code><button class="text-btn" onclick={async()=>{await navigator.clipboard.writeText(newApiKey);notice="Merchant API key copied.";}}>Copy key</button></section>{/if}
      {#if endpointSecret}<section class="alert success secret-panel"><b>Webhook signing secret — save it now</b><code>{endpointSecret}</code><button class="text-btn" onclick={copySecret}>Copy secret</button></section>{/if}
      {#if page==="overview"}
        <div class="welcome"><div><h2>Your payments, in control.</h2><p>Monitor collections, payouts and settlement activity in one place.</p></div><button class="primary" onclick={()=>page="new"}>＋ New payment</button></div>
        <section class="stats">
          <article class="stat"><div class="stat-head">Available balance <span>◉</span></div><strong>{available===null?"—":money(available)}</strong><small>Merchant wallet · KES</small></article>
          <article class="stat"><div class="stat-head">Total payments <span>⇄</span></div><strong>{payments.length}</strong><small>Latest 50 transactions</small></article>
          <article class="stat"><div class="stat-head">Successful <span>✓</span></div><strong>{payments.filter(p=>p.status==="succeeded").length}</strong><small>In the loaded activity</small></article>
          <article class="stat"><div class="stat-head">Webhook endpoints <span>⌘</span></div><strong>{endpoints.length}</strong><small>Configured destinations</small></article>
        </section>
        <section class="panel"><div class="panel-head"><div><h3>Recent payments</h3><p>Your latest payment activity</p></div><button class="text-btn" onclick={()=>page="payments"}>View all →</button></div>{@render PaymentTable({payments, money, date, openPayment})}</section>
      {:else if page==="new"}
        <section class="panel form-panel"><div class="panel-head"><div><h3>Payment request</h3><p>Create a collection or payout using your merchant account.</p></div></div><form onsubmit={(e)=>{e.preventDefault();createPayment();}}><div class="field-grid"><label>Payment type<select bind:value={kind}><option value="collection">Collection — receive money</option><option value="payout">Payout — send money</option></select></label><label>Provider<select bind:value={provider}><option value="mpesa">M-Pesa</option><option value="bank">Bank</option></select></label><label>Amount (KES)<input type="number" min="1" step="0.01" bind:value={amount} required /></label><label>Destination<input bind:value={destination} placeholder={provider==="mpesa"?"2547XXXXXXXX":"Account / destination"} required /></label><label class="wide">Reference (optional)<input bind:value={reference} maxlength="64" placeholder="Invoice or order reference" /></label></div><div class="form-note">Amounts are sent to the API in minor units (cents). Each request receives a unique idempotency key.</div><button class="primary" type="submit">Submit payment request →</button></form></section>
      {:else if page==="payments"}
        <section class="panel"><div class="panel-head"><div><h3>All payments</h3><p>Latest 50 transactions for this merchant. Select a payment to inspect its receipt and timeline.</p></div><button class="primary small" onclick={()=>page="new"}>＋ New payment</button></div>{@render PaymentTable({payments, money, date, openPayment})}</section>
      {:else if page==="cards"}
        <div class="welcome"><div><h2>Your Cardspace account.</h2><p>It uses your verified PayFlow identity. There is no separate Cardspace sign-up or sign-in.</p></div><button class="refresh" onclick={loadCardspace} disabled={cardspaceLoading}>↻ Refresh Cardspace</button></div>
        {#if cardspaceLoading && !cardspaceDashboard}<section class="panel"><p class="empty">Preparing your Cardspace account…</p></section>
        {:else if cardspaceDashboard}
          <CardspaceControls perform={cardspaceOperation} onRefresh={loadCardspace} cards={cardspaceDashboard.cards||[]} />
          <section class="stats">
            <article class="stat"><div class="stat-head">Cardspace wallet <span>◉</span></div><strong>{new Intl.NumberFormat("en-KE",{style:"currency",currency:"KES"}).format(cardspaceDashboard.wallet?.balance||0)}</strong><small>{cardspaceDashboard.wallet?.frozen?"Wallet frozen":"Wallet active"} · Cardspace ledger</small></article>
            <article class="stat"><div class="stat-head">Cards <span>▣</span></div><strong>{cardspaceDashboard.cards?.length||0}</strong><small>Cards linked to your PayFlow identity</small></article>
            <article class="stat"><div class="stat-head">Unread notifications <span>♢</span></div><strong>{cardspaceDashboard.notifications?.unread_count||0}</strong><small>Cardspace account alerts</small></article>
            <article class="stat"><div class="stat-head">Account link <span>✓</span></div><strong>Connected</strong><small>Single PayFlow sign-in</small></article>
          </section>
          <section class="panel"><div class="panel-head"><div><h3>Your cards</h3><p>Card records managed by Cardspace.</p></div></div><div class="table-wrap"><table><thead><tr><th>CARD</th><th>NUMBER</th><th>STATUS</th><th>CREATED</th></tr></thead><tbody>{#each cardspaceDashboard.cards||[] as card}<tr><td><b>{card.label}</b></td><td>{card.card_no}</td><td><span class="badge" class:good={card.status==="ACTIVE"}>{card.status}</span></td><td>{date(card.created_at)}</td></tr>{:else}<tr><td colspan="4" class="empty">No cards are available on this account yet.</td></tr>{/each}</tbody></table></div></section>
          <section class="panel"><div class="panel-head"><div><h3>Wallet activity</h3><p>Recent Cardspace transfers. These are separate from PayFlow payment collections and payouts.</p></div></div><div class="table-wrap"><table><thead><tr><th>REFERENCE</th><th>DIRECTION</th><th>COUNTERPARTY</th><th>AMOUNT</th><th>STATUS</th><th>DATE</th></tr></thead><tbody>{#each cardspaceDashboard.transfers||[] as transfer}<tr><td><b>{transfer.reference}</b></td><td>{transfer.direction}</td><td>{transfer.counterparty}</td><td class="amount">{new Intl.NumberFormat("en-KE",{style:"currency",currency:transfer.currency||"KES"}).format(transfer.amount||0)}</td><td><span class="badge" class:good={transfer.status==="POSTED"}>{transfer.status}</span></td><td>{date(transfer.created_at)}</td></tr>{:else}<tr><td colspan="6" class="empty">No Cardspace wallet transfers yet.</td></tr>{/each}</tbody></table></div></section>
          <section class="panel"><div class="panel-head"><div><h3>Notifications</h3><p>Recent security and wallet notifications.</p></div></div><div class="endpoint-list">{#each cardspaceDashboard.notifications?.items||[] as item}<div class="endpoint"><span class="endpoint-icon">♢</span><div><b>{item.title}</b><small>{item.message} · {date(item.created_at)}</small></div><span class="status">{item.read_at?"Read":"Unread"}</span></div>{:else}<p class="empty">No Cardspace notifications yet.</p>{/each}</div></section>
          <p class="form-note">Your PayFlow login is the identity used by Cardspace. Cardspace wallet funds remain in its own ledger; they are not added to the PayFlow merchant balance.</p>
        {:else}<section class="panel"><p class="empty">Cardspace data is not available. Try refreshing, or contact support if the issue continues.</p></section>{/if}
      {:else if page==="detail"}
        <section class="panel detail-panel">
          <div class="panel-head"><div><h3>Payment details</h3><p>Provider confirmation, receipt information and the payment audit trail.</p></div><button class="text-btn" onclick={()=>page="payments"}>← Back to payments</button></div>
          {#if detailLoading}<p class="empty">Loading payment details…</p>
          {:else if selectedPayment}
            <div class="detail-summary"><div><span class="eyebrow">AMOUNT</span><strong>{money(selectedPayment.amount)}</strong><small>{selectedPayment.currency} · {selectedPayment.kind}</small></div><span class="badge" class:good={selectedPayment.status==="succeeded"} class:bad={selectedPayment.status==="failed"}>{selectedPayment.status}</span></div>
            <div class="detail-grid">
              <div><small>Payment ID</small><b>{selectedPayment.id}</b></div><div><small>Provider</small><b>{selectedPayment.provider}</b></div>
              <div><small>Customer / destination</small><b>{selectedPayment.destination||"—"}</b></div><div><small>Merchant reference</small><b>{selectedPayment.reference||"—"}</b></div>
              <div><small>Provider request reference</small><b>{selectedPayment.provider_ref||"Not available"}</b></div><div><small>Created</small><b>{date(selectedPayment.created_at)}</b></div>
              <div><small>Last updated</small><b>{date(selectedPayment.updated_at)}</b></div><div><small>Settled</small><b>{selectedPayment.settled_at?date(selectedPayment.settled_at):"Not settled"}</b></div>
              <div><small>Processing fee</small><b>{money(selectedPayment.fee||0)}</b></div><div><small>Provider receipt</small><b class="receipt-value">{selectedPayment.provider_receipt||"Awaiting provider receipt"}</b></div>
            </div>
            {#if selectedPayment.failure_reason}<div class="alert error">Failure reason: {selectedPayment.failure_reason}</div>{/if}
            {#if selectedPayment.description}<p class="detail-description">{selectedPayment.description}</p>{/if}
            <div class="timeline-heading"><h3>Payment timeline</h3><p>Recorded state transitions from PayFlow's payment audit log.</p></div>
            <div class="timeline">{#each paymentEvents as event}<div class="timeline-item"><span class="timeline-dot" class:timeline-success={event.to==="succeeded"} class:timeline-failed={event.to==="failed"}></span><div><b>{event.from?event.from+" → ":""}{event.to}</b><small>{event.reason||"Status updated"} · {date(event.created_at)}</small></div></div>{:else}<p class="empty">No timeline events are available for this payment.</p>{/each}</div>
            <button class="secondary-action" onclick={()=>openPayment(selectedPayment!.id)}>↻ Refresh payment status</button>
          {:else}<p class="empty">Payment details could not be loaded.</p>{/if}
        </section>
      {:else if page==="webhooks"}
        <section class="panel"><div class="panel-head"><div><h3>Webhook endpoints</h3><p>Receive signed payment lifecycle events.</p></div></div><form class="inline-form" onsubmit={(e)=>{e.preventDefault();addEndpoint();}}><input type="url" bind:value={endpointUrl} placeholder="https://your-domain.com/payflow/webhook" required/><button class="primary" type="submit">Add endpoint</button></form><div class="endpoint-list">{#each endpoints as ep}<div class="endpoint"><span class="endpoint-icon">⌘</span><div><b>{ep.url||ep.endpoint_url||"Webhook endpoint"}</b><small>{ep.id||"Configured endpoint"}</small></div><span class="status">{ep.active===false?"Disabled":"Active"}</span></div>{:else}<p class="empty">No webhook endpoints configured yet.</p>{/each}</div></section>
      {:else}
        <section class="panel"><div class="panel-head"><div><h3>Webhook deliveries</h3><p>Recent event delivery attempts and their status.</p></div></div><div class="table-wrap"><table><thead><tr><th>EVENT</th><th>STATUS</th><th>ATTEMPTS</th><th>HTTP</th><th>CREATED</th><th>ACTION</th></tr></thead><tbody>{#each deliveries as d}<tr><td><b>{d.event_type||d.event||d.id}</b></td><td><span class="badge" class:good={d.status==="delivered"}>{d.status||"pending"}</span></td><td>{d.attempts??"—"}</td><td>{d.last_http_status??"—"}</td><td>{d.next_attempt_at?date(d.next_attempt_at):"—"}</td><td>{#if d.status!=="delivered"}<button class="text-btn" onclick={()=>retryDelivery(d.id)}>Retry</button>{:else}—{/if}</td></tr>{:else}<tr><td colspan="6" class="empty">No webhook deliveries found.</td></tr>{/each}</tbody></table></div></section>
      {/if}
      <footer>PayFlow · Secure payment infrastructure <span>All amounts displayed in KES</span></footer>
    {/if}
  </main>
</div>

{#snippet PaymentTable({payments,money,date,openPayment}:{payments:Payment[],money:(n:number)=>string,date:(s:string)=>string,openPayment:(id:string)=>void})}
  <div class="table-wrap"><table><thead><tr><th>PAYMENT</th><th>TYPE</th><th>PROVIDER</th><th>AMOUNT</th><th>STATUS</th><th>CREATED</th></tr></thead><tbody>{#each payments as p}<tr><td><button class="payment-link" onclick={()=>openPayment(p.id)}>{p.reference||p.id.slice(0,12)}</button><small>{p.id.slice(0,18)}</small></td><td>{p.kind}</td><td>{p.provider}</td><td class="amount">{money(p.amount)}</td><td><span class="badge" class:good={p.status==="succeeded"} class:bad={p.status==="failed"}>{p.status}</span></td><td>{date(p.created_at)}</td></tr>{:else}<tr><td colspan="6" class="empty">No payments yet. Create your first payment request.</td></tr>{/each}</tbody></table></div>
{/snippet}
