// A small browser app on top of the inventory API. No build step, no framework.
const $ = (id) => document.getElementById(id);
const state = { products: [], selected: null };
const esc = (s) => String(s ?? '').replace(/[&<>"']/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' })[c]);
const eur = (cents) => new Intl.NumberFormat('en-IE', { style: 'currency', currency: 'EUR' }).format(cents / 100);
const when = (t) => new Date(t).toLocaleString('en-GB', { day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit', second: '2-digit' });

async function call(path, { method = 'GET', body, key } = {}) {
  const headers = { 'Content-Type': 'application/json' };
  if (key) headers['Idempotency-Key'] = key;
  const r = await fetch(path, { method, headers, body: body ? JSON.stringify(body) : undefined });
  return { status: r.status, data: await r.json().catch(() => ({})) };
}

async function load() {
  const [{ data: p }, { data: o }] = await Promise.all([call('/v1/products?limit=200'), call('/v1/orders')]);
  state.products = p.data ?? [];
  if (!state.selected && state.products.length) state.selected = state.products[0].id;
  $('products').tBodies[0].innerHTML = state.products.map((x) => `<tr data-id="${x.id}" class="${x.id === state.selected ? 'sel' : ''}">
    <td class="muted">${esc(x.sku)}</td><td>${esc(x.name)}</td><td class="num">${eur(x.price_cents)}</td>
    <td class="num ${x.stock <= 3 ? 'low' : ''}">${x.stock}</td><td class="num"><button class="mini" data-restock="${x.id}" type="button">+10</button></td></tr>`).join('');
  const chosen = $('o-product').value;
  $('o-product').innerHTML = state.products.map((x) => `<option value="${x.id}">${esc(x.name)} (${x.stock} left)</option>`).join('');
  if (chosen) $('o-product').value = chosen;
  const names = new Map(state.products.map((x) => [x.id, x.name]));
  $('orders').tBodies[0].innerHTML = (o.data ?? []).slice(0, 8).map((x) => `<tr><td class="muted">…${x.id.slice(-6)}</td><td>${esc(x.customer_email)}</td>
    <td>${x.lines.map((l) => `${l.quantity} × ${esc(names.get(l.product_id) ?? l.sku)}`).join('<br>')}</td><td class="num">${eur(x.total_cents)}</td></tr>`).join('')
    || '<tr><td colspan="4" class="muted">No orders yet.</td></tr>';
  await loadMovements();
}

async function loadMovements() {
  const p = state.products.find((x) => x.id === state.selected);
  if (!p) return;
  $('mv-title').textContent = `Stock history: ${p.name}`;
  const { data } = await call(`/v1/products/${p.id}/movements`);
  const list = data.data ?? [];
  $('movements').tBodies[0].innerHTML = list.slice(0, 10).map((m) => `<tr><td>${when(m.at)}</td><td>${esc(m.reason)}</td>
    <td class="num ${m.delta < 0 ? 'neg' : 'pos'}">${m.delta > 0 ? '+' : ''}${m.delta}</td></tr>`).join('') || '<tr><td colspan="3" class="muted">No changes yet.</td></tr>';
}

$('products').addEventListener('click', async (e) => {
  const restock = e.target.dataset?.restock;
  if (restock) {
    await call(`/v1/products/${restock}/stock`, { method: 'POST', body: { delta: 10, reason: 'Restocked from the web app' } });
    state.selected = restock;
    return load();
  }
  const tr = e.target.closest('tr[data-id]');
  if (tr) { state.selected = tr.dataset.id; load(); }
});

function show(el, kind, html) { el.hidden = false; el.className = `result ${kind}`; el.innerHTML = html; }

$('order-form').addEventListener('submit', async (e) => {
  e.preventDefault();
  const r = await call('/v1/orders', { method: 'POST', key: crypto.randomUUID(), body: {
    customer_email: $('o-email').value, items: [{ product_id: $('o-product').value, quantity: Number($('o-qty').value) }],
  } });
  if (r.status === 201) show($('o-result'), 'ok', `Order placed: ${eur(r.data.total_cents)}. Stock was taken and the change recorded in the same transaction.`);
  else if (r.status === 409 && r.data.sku) show($('o-result'), 'bad', `Not enough stock for ${esc(r.data.sku)}: asked for ${r.data.requested}, ${r.data.available} left. Nothing was taken. <span class="muted">HTTP 409</span>`);
  else show($('o-result'), 'bad', `Refused: ${esc(r.data.error)} <span class="muted">HTTP ${r.status}</span>`);
  state.selected = $('o-product').value;
  await load();
});

$('rush').addEventListener('click', async () => {
  $('rush').disabled = true;
  const kettle = state.products.find((x) => x.sku === 'KETTLE-GOOSE') ?? state.products[0];
  const before = kettle.stock;
  const results = await Promise.all(Array.from({ length: 30 }, (_, i) => call('/v1/orders', {
    method: 'POST', key: crypto.randomUUID(),
    body: { customer_email: `buyer${i + 1}@example.com`, items: [{ product_id: kettle.id, quantity: 1 }] },
  })));
  const sold = results.filter((r) => r.status === 201).length;
  const refused = results.filter((r) => r.status === 409).length;
  state.selected = kettle.id;
  await load();
  const after = state.products.find((x) => x.id === kettle.id).stock;
  show($('rush-result'), sold === before && after === 0 ? 'ok' : 'bad',
    `${before} kettles were in stock. ${sold} customers got one and ${refused} were told it sold out. Stock is now ${after}, never below zero.`);
  $('rush').disabled = false;
});

fetch('/config').then((r) => r.json()).then((c) => { $('demo-banner').hidden = !c.demo; }).catch(() => {});
load();
