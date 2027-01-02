// Stockroom: the web app on top of the inventory API. Plain JavaScript, no build step.
const $ = (id) => document.getElementById(id);
const view = $('view');
const esc = (s) => String(s ?? '').replace(/[&<>"']/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' })[c]);
const eur = (cents, digits = 2) => new Intl.NumberFormat('en-IE', { style: 'currency', currency: 'EUR', maximumFractionDigits: digits, minimumFractionDigits: digits }).format(cents / 100);
const eur0 = (cents) => eur(cents, 0);
const num = (n) => Number(n).toLocaleString('en-GB');
const date = (v, opts = { day: 'numeric', month: 'short' }) => new Date(v).toLocaleDateString('en-GB', opts);
const time = (v) => new Date(v).toLocaleString('en-GB', { day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' });
function ago(v) {
  const s = (Date.now() - new Date(v)) / 1000;
  if (s < 60) return 'just now';
  if (s < 3600) return `${Math.floor(s / 60)} min ago`;
  if (s < 86400) return `${Math.floor(s / 3600)} h ago`;
  if (s < 172800) return 'yesterday';
  if (s < 7 * 86400) return `${Math.floor(s / 86400)} days ago`;
  return date(v);
}
const plural = (n, one, many = `${one}s`) => `${num(n)} ${n === 1 ? one : many}`;

async function api(path, { method = 'GET', body, headers = {} } = {}) {
  const key = sessionStorage.getItem('key');
  const r = await fetch(path, { method, headers: { 'Content-Type': 'application/json', ...(key && { Authorization: `Bearer ${key}` }), ...headers }, body: body ? JSON.stringify(body) : undefined });
  const data = await r.json().catch(() => ({}));
  if (r.status === 401) signIn(Boolean(key));
  if (!r.ok) throw Object.assign(new Error(data.error || `HTTP ${r.status}`), { status: r.status, data });
  return data;
}

// Outside the demo, the app needs an API key. It's kept for this tab only.
async function signIn(wrong) {
  if (signIn.open) return;
  signIn.open = true;
  sessionStorage.removeItem('key');
  let f = null;
  while (!f) {
    f = await modal(`<form><h3>Sign in</h3><p class="muted" style="margin:0">${wrong ? 'That key isn’t known. ' : ''}Enter the API key you were given. This tab keeps it until you close it.</p>
      <div class="fields"><label class="f">API key <input name="key" type="password" required autocomplete="off" spellcheck="false"></label></div>
      <div class="row"><button class="btn primary">Sign in</button></div></form>`);
  }
  sessionStorage.setItem('key', f.get('key').trim());
  location.reload();
}

function toast(text) {
  const t = $('toast');
  t.textContent = text;
  t.hidden = false;
  clearTimeout(toast.timer);
  toast.timer = setTimeout(() => (t.hidden = true), 3200);
}

function modal(html) {
  const m = $('modal');
  const card = m.querySelector('.modal-card');
  card.innerHTML = html;
  m.hidden = false;
  card.querySelector('input,select,textarea')?.focus();
  return new Promise((resolve) => {
    const close = (v) => { m.hidden = true; card.innerHTML = ''; resolve(v); };
    card.querySelector('[data-cancel]')?.addEventListener('click', () => close(null));
    m.onclick = (e) => { if (e.target === m) close(null); };
    card.querySelector('form')?.addEventListener('submit', (e) => { e.preventDefault(); close(new FormData(e.target)); });
  });
}

function drawer(html) {
  const d = $('drawer');
  const card = d.querySelector('.drawer-card');
  card.innerHTML = html;
  d.hidden = false;
  card.scrollTop = 0;
  d.onclick = (e) => { if (e.target === d) closeDrawer(); };
  card.querySelector('.x')?.addEventListener('click', closeDrawer);
  return card;
}
function closeDrawer() { $('drawer').hidden = true; }
document.addEventListener('keydown', (e) => { if (e.key === 'Escape') { closeDrawer(); $('modal').hidden = true; } });

const STATUS = {
  placed: ['To pack', 'warn'], packed: ['To ship', 'blue'], shipped: ['Shipped', 'ok'], cancelled: ['Cancelled', 'bad'],
  draft: ['Draft', ''], ordered: ['Ordered', 'blue'], partially_received: ['Part received', 'warn'], received: ['Received', 'ok'],
};
const badge = (s) => `<span class="badge ${STATUS[s]?.[1] ?? ''}">${esc(STATUS[s]?.[0] ?? s)}</span>`;
const stockBadge = (l) => ({ out: '<span class="badge bad">Sold out</span>', low: '<span class="badge warn">Reorder</span>', reordered: '<span class="badge blue">Reordered</span>' })[l.status] || '<span class="badge ok">In stock</span>';
const KIND = { order: ['Sold', ''], order_cancelled: ['Order cancelled', 'blue'], receipt: ['Received', 'ok'], adjustment: ['Adjusted', 'warn'], count: ['Counted', 'warn'], initial: ['Opening stock', ''] };
const overdue = (po) => ['ordered', 'partially_received'].includes(po.status) && po.expected_at && new Date(po.expected_at) < Date.now();
function daysLeft(l) {
  if (l.product.stock === 0) return '<span class="badge bad">0 days</span>';
  if (l.days_left < 0) return '<span class="muted">no sales</span>';
  const d = Math.round(l.days_left);
  return d <= 7 ? `<b style="color:var(--warn)">${d} days</b>` : `${d} days`;
}
function levelBar(l) {
  const p = l.product, max = Math.max(p.reorder_point * 3, p.stock, 1);
  return `<div class="level"><div><b>${num(p.stock)}</b> <span class="muted small">/ reorder at ${num(p.reorder_point)}</span></div>
    <div class="level-track"><div class="level-fill ${l.status}" style="width:${Math.max(2, (100 * p.stock) / max)}%"></div></div></div>`;
}

// Icons for the overview's attention list (Lucide, ISC licence).
const ICON = {
  ban: '<svg viewBox="0 0 24 24" width="16" height="16" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><circle cx="12" cy="12" r="10" /><path d="M4.929 4.929 19.07 19.071" /></svg>',
  clock_alert: '<svg viewBox="0 0 24 24" width="16" height="16" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M12 6v6l4 2" /><path d="M20 12v5" /><path d="M20 21h.01" /><path d="M21.25 8.2A10 10 0 1 0 16 21.16" /></svg>',
  arrow_down_to_line: '<svg viewBox="0 0 24 24" width="16" height="16" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M12 17V3" /><path d="m6 11 6 6 6-6" /><path d="M19 21H5" /></svg>',
  package: '<svg viewBox="0 0 24 24" width="16" height="16" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M11 21.73a2 2 0 0 0 2 0l7-4A2 2 0 0 0 21 16V8a2 2 0 0 0-1-1.73l-7-4a2 2 0 0 0-2 0l-7 4A2 2 0 0 0 3 8v8a2 2 0 0 0 1 1.73z" /><path d="M12 22V12" /><polyline points="3.29 7 12 12 20.71 7" /><path d="m7.5 4.27 9 5.15" /></svg>',
  pencil: '<svg viewBox="0 0 24 24" width="16" height="16" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M21.174 6.812a1 1 0 0 0-3.986-3.987L3.842 16.174a2 2 0 0 0-.5.83l-1.321 4.352a.5.5 0 0 0 .623.622l4.353-1.32a2 2 0 0 0 .83-.497z" /><path d="m15 5 4 4" /></svg>',
};

// ---------- charts (plain SVG) ----------
function barChart(points, { value, label, height = 220, color = '#d97706', format = num, line }) {
  const W = innerWidth < 760 ? innerWidth - 62 : 720, H = height, pad = 40, padR = line ? 30 : 0, bw = (W - pad - padR) / points.length;
  const max = Math.max(1, ...points.map(value)) * 1.1;
  const lmax = line ? Math.max(1, ...points.map(line.value)) * 1.1 : 1;
  const grid = [0, 0.5, 1].map((f) => `<line x1="${pad}" x2="${W - padR}" y1="${H - 22 - (H - 30) * f}" y2="${H - 22 - (H - 30) * f}" stroke="#f0ebe4"/><text x="0" y="${H - 18 - (H - 30) * f}">${esc(format(max * f))}</text>${line ? `<text x="${W}" y="${H - 18 - (H - 30) * f}" text-anchor="end">${Math.round(lmax * f)}</text>` : ''}`).join('');
  const bars = points.map((p, i) => {
    const h = ((H - 30) * value(p)) / max, x = pad + i * bw + bw * 0.16;
    return `<g><title>${esc(label(p))}</title><rect x="${x}" y="${H - 22 - h}" width="${bw * 0.68}" height="${Math.max(h, 0)}" rx="3" fill="${color}"/>
      ${i % 5 === 0 ? `<text x="${x + bw * 0.34}" y="${H - 4}" text-anchor="middle">${esc(date(p.day))}</text>` : ''}</g>`;
  }).join('');
  const path = line ? `<polyline fill="none" stroke="${line.color}" stroke-width="2" points="${points.map((p, i) => `${pad + i * bw + bw / 2},${H - 22 - ((H - 30) * line.value(p)) / lmax}`).join(' ')}"/>` : '';
  return `<svg class="chart" viewBox="0 0 ${W} ${H}" preserveAspectRatio="none" style="height:${H}px">${grid}${bars}${path}</svg>`;
}

function stockChart(days, reorderPoint) {
  const W = 600, H = 190, pad = 30;
  const max = Math.max(reorderPoint * 1.5, ...days.map((d) => d.stock), 1) * 1.1;
  const x = (i) => pad + (i * (W - pad - 6)) / (days.length - 1);
  const y = (v) => H - 20 - ((H - 30) * v) / max;
  const area = `M${x(0)},${y(0)} ` + days.map((d, i) => `L${x(i)},${y(d.stock)}`).join(' ') + ` L${x(days.length - 1)},${y(0)} Z`;
  const pts = days.map((d, i) => `${x(i)},${y(d.stock)}`).join(' ');
  const receipts = days.map((d, i) => (d.received ? `<circle cx="${x(i)}" cy="${y(d.stock)}" r="4" fill="#047857"><title>${esc(date(d.day))}: received ${d.received}</title></circle>` : '')).join('');
  const labels = days.map((d, i) => (i % 10 === 0 ? `<text x="${x(i)}" y="${H - 4}" text-anchor="middle">${esc(date(d.day))}</text>` : '')).join('');
  return `<svg class="chart" viewBox="0 0 ${W} ${H}" preserveAspectRatio="none" style="height:${H}px">
    <line x1="${pad}" x2="${W}" y1="${y(reorderPoint)}" y2="${y(reorderPoint)}" stroke="#f59e0b" stroke-dasharray="4 4"/>
    <text x="0" y="${y(reorderPoint) + 4}">${reorderPoint}</text><text x="0" y="${y(max / 1.1) + 4}">${Math.round(max / 1.1)}</text>
    <path d="${area}" fill="#fde7c7" opacity=".7"/><polyline points="${pts}" fill="none" stroke="#b45309" stroke-width="2"/>${receipts}${labels}</svg>`;
}

// ---------- overview ----------
async function home() {
  const [d, levels, pos] = await Promise.all([api('/v1/dashboard'), api('/v1/stock'), api('/v1/purchase-orders?open=1')]);
  const change = d.revenue_prev_30d_cents ? Math.round(((d.revenue_30d_cents - d.revenue_prev_30d_cents) / d.revenue_prev_30d_cents) * 100) : 0;
  const margin = d.revenue_30d_cents ? Math.round((d.margin_30d_cents / d.revenue_30d_cents) * 100) : 0;
  const attention = [
    ...levels.data.filter((l) => l.status === 'out').map((l) => ({ icon: ICON.ban, tone: 'bad', title: `${l.product.name} is sold out`, meta: l.inbound ? `${l.inbound} on order` : 'Nothing on order', go: `#/stock/${l.product.id}` })),
    ...pos.data.filter(overdue).map((po) => ({ icon: ICON.clock_alert, tone: 'bad', title: `${po.number} from ${po.supplier_name} is late`, meta: `Expected ${date(po.expected_at)}${po.note ? ` · ${po.note}` : ''}`, go: `#/purchasing/${po.id}` })),
    ...levels.data.filter((l) => l.status === 'low').map((l) => ({ icon: ICON.arrow_down_to_line, tone: 'warn', title: `${l.product.name} needs reordering`, meta: `${l.product.stock} left, about ${l.days_left < 0 ? '—' : Math.round(l.days_left)} days at the current pace, nothing on order`, go: '#/purchasing' })),
    ...(d.to_pack ? [{ icon: ICON.package, tone: 'blue', title: `${plural(d.to_pack, 'order')} to pack`, meta: `${d.to_ship} packed and waiting to ship`, go: '#/orders' }] : []),
    ...pos.data.filter((po) => po.status === 'draft').map((po) => ({ icon: ICON.pencil, tone: '', title: `${po.number} to ${po.supplier_name} is still a draft`, meta: po.note || 'Not sent yet', go: `#/purchasing/${po.id}` })),
  ];
  const chMax = Math.max(1, ...Object.values(d.channels));
  const cats = Object.entries(d.category_value_cents).sort((a, b) => b[1] - a[1]);
  const catMax = Math.max(1, ...cats.map((c) => c[1]));
  view.innerHTML = `
    <div class="cards">
      <div class="kpi"><div class="label">Sales, last 30 days</div><div class="value">${eur0(d.revenue_30d_cents)}</div><div class="sub"><span class="${change >= 0 ? 'up' : 'down'}">${change >= 0 ? '▲' : '▼'} ${Math.abs(change)}%</span> on the 30 days before</div></div>
      <div class="kpi"><div class="label">Orders, last 30 days</div><div class="value">${num(d.orders_30d)}</div><div class="sub">${num(d.units_30d)} units · ${eur(d.orders_30d ? d.revenue_30d_cents / d.orders_30d : 0)} average</div></div>
      <div class="kpi"><div class="label">Gross margin</div><div class="value">${margin}%</div><div class="sub">${eur0(d.margin_30d_cents)} over 30 days</div></div>
      <div class="kpi"><div class="label">Stock value</div><div class="value">${eur0(d.stock_cost_cents)}</div><div class="sub">at cost · ${eur0(d.stock_retail_cents)} at retail</div></div>
      <div class="kpi ${d.out_of_stock ? 'alert' : ''}"><div class="label">Sold out or to reorder</div><div class="value">${d.low_stock + d.out_of_stock}</div><div class="sub">${d.out_of_stock} sold out · ${d.low_stock} to reorder</div></div>
      <div class="kpi"><div class="label">On the way</div><div class="value">${num(d.inbound_units)}</div><div class="sub">units on ${plural(d.open_pos, 'open order')}${d.overdue_pos ? ` · <b style="color:var(--bad)">${d.overdue_pos} late</b>` : ''}</div></div>
    </div>
    <div class="grid2">
      <div class="panel"><h2>Sales per day <small>last 30 days</small></h2>
        ${barChart(d.days, { value: (p) => p.revenue_cents, label: (p) => `${date(p.day, { weekday: 'short', day: 'numeric', month: 'short' })}: ${eur(p.revenue_cents)}, ${p.orders} orders`, format: (v) => eur0(v), height: 285, line: { value: (p) => p.orders, color: '#292524' } })}
        <div class="legend"><span><i style="background:#d97706"></i>Sales in euros (left scale)</span><span><i style="background:#292524"></i>Orders a day (right scale)</span></div>
        ${(() => { const best = d.days.reduce((a, b) => (b.revenue_cents > a.revenue_cents ? b : a), d.days[0] || { revenue_cents: 0, orders: 0, day: '' }); const n = Math.max(1, d.days.length); return `<div class="daystats"><div><span>Average day</span><b>${eur0(d.days.reduce((t, x) => t + x.revenue_cents, 0) / n)}</b></div><div><span>Orders a day</span><b>${(d.days.reduce((t, x) => t + x.orders, 0) / n).toFixed(1)}</b></div><div><span>Best day</span><b>${best.day ? esc(date(best.day, { weekday: 'short', day: 'numeric', month: 'short' })) : '–'}</b><small>${eur0(best.revenue_cents)}</small></div></div>`; })()}</div>
      <div class="panel"><h2>Needs attention <small>${attention.length}</small></h2>
        <div class="list">${attention.slice(0, 5).map((a) => `<a class="item" href="${a.go}" style="color:inherit"><span class="icon ${a.tone}">${a.icon}</span><div><b>${esc(a.title)}</b><div class="meta">${esc(a.meta)}</div></div><span class="muted">›</span></a>`).join('') || '<p class="empty">All good.</p>'}</div>${attention.length > 5 ? `<p class="muted" style="margin:10px 0 0;font-size:13px">${attention.length - 5} more: sold-out items are under <a href="#/stock">Stock</a>, reorders and late deliveries under <a href="#/purchasing">Purchasing</a></p>` : ''}</div>
    </div>
    <div class="grid3">
      <div class="panel"><h2>Best sellers <small>30 days</small></h2><table class="t"><tbody>${d.top.map((t) => `<tr class="click" data-go="#/stock/${t.product_id}"><td class="prod"><b>${esc(t.name)}</b><span>${esc(t.sku)}</span></td><td class="num">${num(t.units)}</td><td class="num"><b>${eur0(t.revenue_cents)}</b></td></tr>`).join('')}</tbody></table></div>
      <div class="panel"><h2>Sales by channel <small>30 days</small></h2><div class="bars">${['web', 'shop', 'wholesale'].map((c) => `<div class="bar-row"><span>${{ web: 'Online shop', shop: 'Café counter', wholesale: 'Wholesale' }[c]}</span><div class="bar-track"><div class="bar-fill" style="width:${(100 * (d.channels[c] || 0)) / chMax}%"></div></div><b class="num">${eur0(d.channels[c] || 0)}</b></div>`).join('')}</div>
        <h2 style="margin-top:20px">Stock value by category</h2><div class="bars">${cats.map(([c, v]) => `<div class="bar-row"><span>${esc(c)}</span><div class="bar-track"><div class="bar-fill" style="width:${(100 * v) / catMax}%;background:#a8a29e"></div></div><b class="num">${eur0(v)}</b></div>`).join('')}</div></div>
      <div class="panel"><h2>Latest stock changes</h2><div class="list">${d.recent.map((m) => movementItem(m, true)).join('')}</div></div>
    </div>`;
  bindGo();
}

function movementItem(m, withProduct = false) {
  const [label, tone] = KIND[m.kind] || [m.kind, ''];
  return `<div class="item"><span class="icon ${m.delta > 0 ? 'ok' : tone}">${m.delta > 0 ? '+' : '−'}</span>
    <div><b>${withProduct ? esc(m.name) : esc(label)}</b> <span class="${m.delta > 0 ? 'up' : ''}" style="color:${m.delta > 0 ? 'var(--ok)' : 'var(--text)'}">${m.delta > 0 ? '+' : ''}${m.delta}</span>
    <div class="meta">${withProduct ? `${esc(label)} · ` : ''}${esc(m.reason)} · ${num(m.stock_after)} left${m.by && m.by !== 'demo' ? ` · by ${esc(m.by)}` : ''}</div></div><span class="meta">${esc(ago(m.at))}</span></div>`;
}

function bindGo() { view.querySelectorAll('[data-go]').forEach((r) => r.addEventListener('click', () => (location.hash = r.dataset.go))); }

// ---------- stock ----------
let stockFilter = { q: '', cat: '', status: '' };
async function stock(openId) {
  const { data } = await api('/v1/stock');
  const cats = [...new Set(data.map((l) => l.product.category))];
  const counts = { low: data.filter((l) => l.status === 'low').length, reordered: data.filter((l) => l.status === 'reordered').length, out: data.filter((l) => l.status === 'out').length };
  const q = stockFilter.q.toLowerCase();
  const rows = data.filter((l) => (!stockFilter.cat || l.product.category === stockFilter.cat) && (!stockFilter.status || l.status === stockFilter.status)
    && (!q || `${l.product.name} ${l.product.sku}`.toLowerCase().includes(q)));
  $('subtitle').textContent = `${data.length} products · ${num(data.reduce((a, l) => a + l.product.stock, 0))} units on the shelves`;
  $('actions').innerHTML = '<button class="btn primary" id="new-product">New product</button>';
  $('new-product').onclick = () => productForm();
  view.innerHTML = `
    <div class="toolbar"><input type="search" id="q" placeholder="Search name or SKU" value="${esc(stockFilter.q)}">
      <div class="chips">${[['', 'All'], ...cats.map((c) => [c, c])].map(([v, l]) => `<button class="chip ${stockFilter.cat === v ? 'on' : ''}" data-cat="${esc(v)}">${esc(l)}</button>`).join('')}</div>
      <span class="spacer"></span>
      <div class="chips"><button class="chip ${stockFilter.status === 'low' ? 'on' : ''}" data-status="low">To reorder<b>${counts.low}</b></button><button class="chip ${stockFilter.status === 'reordered' ? 'on' : ''}" data-status="reordered">Reordered<b>${counts.reordered}</b></button><button class="chip ${stockFilter.status === 'out' ? 'on' : ''}" data-status="out">Sold out<b>${counts.out}</b></button></div></div>
    <div class="panel" style="padding:4px 8px"><table class="t stock-t"><thead><tr><th>Product</th><th>Category</th><th>Stock</th><th>Status</th><th class="num">Sold, 30 days</th><th class="num">Lasts</th><th class="num">On order</th><th class="num">Price</th><th class="num">Margin</th></tr></thead>
      <tbody>${rows.map((l) => { const p = l.product; return `<tr class="click" data-go="#/stock/${p.id}">
        <td class="prod"><b>${esc(p.name)}</b><span>${esc(p.sku)} · bin ${esc(p.bin || '—')}</span></td><td class="muted">${esc(p.category)}</td>
        <td>${levelBar(l)}</td><td>${stockBadge(l)}</td><td class="num">${num(l.sold_30d)}</td><td class="num">${daysLeft(l)}</td>
        <td class="num">${l.inbound ? `<span class="badge blue">${num(l.inbound)}</span>` : '<span class="muted">—</span>'}</td>
        <td class="num">${eur(p.price_cents)}</td><td class="num">${p.price_cents ? Math.round(((p.price_cents - p.cost_cents) / p.price_cents) * 100) : 0}%</td></tr>`; }).join('') || '<tr><td colspan="9" class="empty">Nothing matches.</td></tr>'}</tbody></table></div>`;
  let t;
  $('q').addEventListener('input', (e) => { clearTimeout(t); t = setTimeout(() => { stockFilter.q = e.target.value; stock().then(() => { $('q').focus(); $('q').setSelectionRange(99, 99); }); }, 200); });
  view.querySelectorAll('[data-cat]').forEach((b) => (b.onclick = () => { stockFilter.cat = b.dataset.cat; stock(); }));
  view.querySelectorAll('[data-status]').forEach((b) => (b.onclick = () => { stockFilter.status = stockFilter.status === b.dataset.status ? '' : b.dataset.status; stock(); }));
  bindGo();
  if (openId) openProduct(openId, data);
}

async function openProduct(id, levels) {
  const [p, hist, moves, sups] = await Promise.all([api(`/v1/products/${id}`), api(`/v1/products/${id}/history?days=60`), api(`/v1/products/${id}/movements`), api('/v1/suppliers')]);
  const l = (levels || (await api('/v1/stock')).data).find((x) => x.product.id === id) || { status: 'ok', inbound: 0, sold_30d: 0, days_left: -1, product: p };
  const sup = sups.data.find((s) => s.id === p.supplier_id);
  const card = drawer(`
    <div class="drawer-head"><div><h2>${esc(p.name)}</h2><div class="muted">${esc(p.sku)} · ${esc(p.category)} · bin ${esc(p.bin || '—')}${sup ? ` · from ${esc(sup.name)}` : ''}</div></div><button class="btn ghost x">✕</button></div>
    <div class="facts"><div><span>In stock</span><b>${num(p.stock)}</b> ${stockBadge(l)}</div><div><span>Sold, 30 days</span><b>${num(l.sold_30d)}</b></div><div><span>Lasts</span><b>${daysLeft(l)}</b></div><div><span>On order</span><b>${num(l.inbound)}</b></div></div>
    <div class="panel"><h2>Stock, last 60 days <small>dashed line: reorder point · green: deliveries</small></h2>${stockChart(hist.data, p.reorder_point)}</div>
    <div class="row" style="justify-content:flex-start;margin-bottom:14px"><button class="btn" data-a="adjust">Add or remove stock</button><button class="btn" data-a="count">Record a count</button><button class="btn" data-a="edit">Edit</button></div>
    <div class="facts"><div><span>Price</span><b>${eur(p.price_cents)}</b></div><div><span>Cost</span><b>${eur(p.cost_cents)}</b></div><div><span>Reorder at</span><b>${num(p.reorder_point)}</b></div><div><span>Reorder</span><b>${num(p.reorder_qty)}</b></div></div>
    <div class="panel"><h2>History <small>every change, written with the stock in one transaction</small></h2><div class="list">${moves.data.slice(0, 25).map((m) => movementItem(m)).join('')}</div></div>`);
  card.querySelector('[data-a="adjust"]').onclick = async () => {
    const f = await modal(`<form><h3>Add or remove stock</h3><p class="muted" style="margin:0">Stock can't go below zero. The change and its reason go into the history.</p>
      <div class="fields"><label class="f">Change <input name="delta" type="number" required placeholder="-2 or 12"></label><label class="f">Reason <input name="reason" required maxlength="200" placeholder="Damaged in the shop"></label></div>
      <div class="row"><button type="button" class="btn" data-cancel>Cancel</button><button class="btn primary">Save</button></div></form>`);
    if (!f) return;
    try { await api(`/v1/products/${id}/stock`, { method: 'POST', body: { delta: Number(f.get('delta')), reason: f.get('reason'), version: p.version } }); toast('Stock updated'); refresh(); } catch (e) { toast(e.data?.available !== undefined ? `Only ${e.data.available} in stock` : e.message); }
  };
  card.querySelector('[data-a="count"]').onclick = async () => {
    const f = await modal(`<form><h3>Record a count</h3><p class="muted" style="margin:0">What's on the shelf becomes the stock. The system says <b>${num(p.stock)}</b>.</p>
      <div class="fields"><label class="f">Counted <input name="counted" type="number" min="0" required value="${p.stock}"></label><label class="f">Note <input name="note" maxlength="200" placeholder="Two chipped"></label></div>
      <div class="row"><button type="button" class="btn" data-cancel>Cancel</button><button class="btn primary">Save count</button></div></form>`);
    if (!f) return;
    try { const r = await api(`/v1/products/${id}/count`, { method: 'POST', body: { counted: Number(f.get('counted')), note: f.get('note') } }); toast(r.difference ? `Recorded, ${r.difference > 0 ? '+' : ''}${r.difference} against the system` : 'Recorded, matches the system'); refresh(); } catch (e) { toast(e.message); }
  };
  card.querySelector('[data-a="edit"]').onclick = () => productForm(p, sups.data);
}

async function productForm(p, suppliers) {
  suppliers ||= (await api('/v1/suppliers')).data;
  const f = await modal(`<form><h3>${p ? `Edit ${esc(p.name)}` : 'New product'}</h3>
    <div class="fields">
      ${p ? '' : '<label class="f">SKU <input name="sku" required maxlength="64"></label>'}
      <label class="f">Name <input name="name" required maxlength="200" value="${esc(p?.name || '')}"></label>
      <label class="f">Category <input name="category" maxlength="60" value="${esc(p?.category || '')}"></label>
      <label class="f">Bin <input name="bin" maxlength="20" value="${esc(p?.bin || '')}"></label>
      <label class="f">Price (€) <input name="price" type="number" step="0.01" min="0" required value="${p ? p.price_cents / 100 : ''}"></label>
      <label class="f">Cost (€) <input name="cost" type="number" step="0.01" min="0" value="${p ? p.cost_cents / 100 : ''}"></label>
      <label class="f">Reorder at <input name="rp" type="number" min="0" value="${p?.reorder_point ?? 0}"></label>
      <label class="f">Reorder quantity <input name="rq" type="number" min="0" value="${p?.reorder_qty ?? 0}"></label>
      ${p ? '' : '<label class="f">Opening stock <input name="stock" type="number" min="0" value="0"></label>'}
      <label class="f">Supplier <select name="supplier"><option value="">None</option>${suppliers.map((s) => `<option value="${s.id}" ${s.id === p?.supplier_id ? 'selected' : ''}>${esc(s.name)}</option>`).join('')}</select></label>
    </div>
    ${p ? `<p class="muted small" style="margin:0">Saved only if nobody changed it since you opened it (version ${p.version}).</p>` : ''}
    <div class="row"><button type="button" class="btn" data-cancel>Cancel</button><button class="btn primary">${p ? 'Save' : 'Add product'}</button></div></form>`);
  if (!f) return;
  const cents = (k) => Math.round(Number(f.get(k) || 0) * 100);
  const body = { name: f.get('name'), category: f.get('category'), bin: f.get('bin'), price_cents: cents('price'), cost_cents: cents('cost'), reorder_point: Number(f.get('rp')), reorder_qty: Number(f.get('rq')) };
  if (f.get('supplier')) body.supplier_id = f.get('supplier');
  try {
    if (p) { await api(`/v1/products/${p.id}`, { method: 'PATCH', body: { ...body, version: p.version } }); toast('Saved'); refresh(); }
    else { const c = await api('/v1/products', { method: 'POST', body: { ...body, sku: f.get('sku'), stock: Number(f.get('stock')) } }); toast('Product added'); location.hash = `#/stock/${c.id}`; }
  } catch (e) { toast(e.status === 409 ? `${e.message}` : e.message); }
}

function refresh() { route(); }

// ---------- orders ----------
let orderTab = 'placed';
async function orders(openId) {
  const counts = await Promise.all(['placed', 'packed'].map((s) => api(`/v1/orders?status=${s}&limit=500`)));
  const { data } = await api(`/v1/orders?limit=100${orderTab ? `&status=${orderTab}` : ''}`);
  $('actions').innerHTML = '<button class="btn primary" id="new-order">New order</button>';
  $('new-order').onclick = newOrder;
  const tabs = [['placed', 'To pack', counts[0].data.length], ['packed', 'To ship', counts[1].data.length], ['shipped', 'Shipped'], ['cancelled', 'Cancelled'], ['', 'All']];
  view.innerHTML = `
    <div class="toolbar"><div class="chips">${tabs.map(([v, l, n]) => `<button class="chip ${orderTab === v ? 'on' : ''}" data-tab="${v}">${l}${n !== undefined ? `<b>${n}</b>` : ''}</button>`).join('')}</div>
      <span class="spacer"></span>${orderTab === 'placed' && data.length ? '<button class="btn" id="pack-all">Mark all packed</button>' : ''}${orderTab === 'packed' && data.length ? '<button class="btn" id="ship-all">Mark all shipped</button>' : ''}</div>
    <div class="panel" style="padding:4px 8px"><table class="t orders-t"><thead><tr><th>Order</th><th>Placed</th><th>Customer</th><th>Channel</th><th>Items</th><th class="num">Total</th><th>Status</th></tr></thead>
      <tbody>${data.map((o) => `<tr class="click" data-go="#/orders/${o.id}"><td style="white-space:nowrap"><b>${esc(o.number)}</b></td><td style="white-space:nowrap">${esc(time(o.created_at))}</td><td>${esc(o.customer_email)}</td>
        <td><span class="badge">${esc({ web: 'Online', shop: 'Café', wholesale: 'Wholesale' }[o.channel] || o.channel)}</span></td>
        <td class="muted">${esc(o.lines.map((l) => `${l.quantity}× ${l.name || l.sku}`).join(', '))}</td><td class="num"><b>${eur(o.total_cents)}</b></td><td>${badge(o.status)}</td></tr>`).join('') || '<tr><td colspan="7" class="empty">No orders here.</td></tr>'}</tbody></table></div>`;
  view.querySelectorAll('[data-tab]').forEach((b) => (b.onclick = () => { orderTab = b.dataset.tab; orders(); }));
  const bulk = async (to) => { for (const o of data) await api(`/v1/orders/${o.id}/status`, { method: 'POST', body: { status: to } }); toast(`${plural(data.length, 'order')} marked ${to}`); orders(); refreshBadges(); };
  $('pack-all')?.addEventListener('click', () => bulk('packed'));
  $('ship-all')?.addEventListener('click', () => bulk('shipped'));
  bindGo();
  if (openId) openOrder(openId);
}

async function openOrder(id) {
  const o = await api(`/v1/orders/${id}`);
  const steps = ['placed', 'packed', 'shipped'];
  const card = drawer(`
    <div class="drawer-head"><div><h2>${esc(o.number)} ${badge(o.status)}</h2><div class="muted">${esc(o.customer_email)} · ${esc({ web: 'Online shop', shop: 'Café counter', wholesale: 'Wholesale' }[o.channel] || o.channel)}</div></div><button class="btn ghost x">✕</button></div>
    <div class="facts">${steps.map((s) => `<div><span>${{ placed: 'Placed', packed: 'Packed', shipped: 'Shipped' }[s]}</span><b style="font-size:13.5px">${o.status_at?.[s] ? esc(time(o.status_at[s])) : '—'}</b></div>`).join('')}<div><span>Cancelled</span><b style="font-size:13.5px">${o.status_at?.cancelled ? esc(time(o.status_at.cancelled)) : '—'}</b></div></div>
    <div class="panel"><table class="t"><thead><tr><th>Product</th><th class="num">Qty</th><th class="num">Price</th><th class="num">Line</th></tr></thead><tbody>
      ${o.lines.map((l) => `<tr><td class="prod"><b>${esc(l.name || l.sku)}</b><span>${esc(l.sku)}</span></td><td class="num">${l.quantity}</td><td class="num">${eur(l.price_cents)}</td><td class="num">${eur(l.price_cents * l.quantity)}</td></tr>`).join('')}
      <tr><td colspan="3"><b>Total</b></td><td class="num"><b>${eur(o.total_cents)}</b></td></tr></tbody></table></div>
    <div class="row" style="justify-content:flex-start">
      ${o.status === 'placed' ? '<button class="btn primary" data-to="packed">Mark packed</button>' : ''}${o.status === 'packed' ? '<button class="btn primary" data-to="shipped">Mark shipped</button>' : ''}
      ${['placed', 'packed'].includes(o.status) ? '<button class="btn danger" data-to="cancelled">Cancel and restock</button>' : ''}</div>
    <p class="muted small">The customer's email is stored encrypted (AES-256-GCM) and decrypted only to show it here.</p>`);
  card.querySelectorAll('[data-to]').forEach((b) => (b.onclick = async () => {
    try { await api(`/v1/orders/${id}/status`, { method: 'POST', body: { status: b.dataset.to } }); toast(b.dataset.to === 'cancelled' ? 'Cancelled; the stock is back on the shelf' : `Marked ${b.dataset.to}`); closeDrawer(); orders(); refreshBadges(); } catch (e) { toast(e.message); }
  }));
}

async function newOrder() {
  const { data } = await api('/v1/stock');
  const opts = data.map((l) => `<option value="${l.product.id}" ${l.product.stock ? '' : 'disabled'}>${esc(l.product.name)} (${l.product.stock} left)</option>`).join('');
  const line = (i) => `<div class="fields" style="grid-template-columns:1fr 90px"><select name="p${i}" class="f" style="padding:8px;border:1px solid var(--line);border-radius:8px"><option value="">—</option>${opts}</select><input name="q${i}" type="number" min="1" value="1" class="qty" style="width:auto"></div>`;
  const f = await modal(`<form><h3>New order</h3>
    <div class="fields"><label class="f">Customer email <input name="email" type="email" required value="walk-in@example.com"></label>
      <label class="f">Channel <select name="channel"><option value="shop">Café counter</option><option value="web">Online shop</option><option value="wholesale">Wholesale</option></select></label></div>
    ${[0, 1, 2].map(line).join('')}
    <p class="muted small" style="margin:0">Sent with an Idempotency-Key, so a double click can't order twice.</p>
    <div class="row"><button type="button" class="btn" data-cancel>Cancel</button><button class="btn primary">Place order</button></div></form>`);
  if (!f) return;
  const items = [0, 1, 2].filter((i) => f.get(`p${i}`)).map((i) => ({ product_id: f.get(`p${i}`), quantity: Number(f.get(`q${i}`)) }));
  if (!items.length) return toast('Pick at least one product');
  try {
    const o = await api('/v1/orders', { method: 'POST', body: { customer_email: f.get('email'), channel: f.get('channel'), items }, headers: { 'Idempotency-Key': crypto.randomUUID() } });
    toast(`${o.number} placed`); orderTab = 'placed'; location.hash = `#/orders/${o.id}`;
  } catch (e) { toast(e.data?.sku ? `Not enough ${e.data.sku}: ${e.data.available} left, ${e.data.requested} asked. Nothing was taken.` : e.message); }
}

// ---------- purchasing ----------
let showAllPOs = false;
async function purchasing(openId) {
  const [sugg, all] = await Promise.all([api('/v1/reorder-suggestions'), api('/v1/purchase-orders')]);
  const isOpen = (po) => ['draft', 'ordered', 'partially_received'].includes(po.status);
  const pos = { data: showAllPOs ? all.data : [...all.data.filter(isOpen), ...all.data.filter((p) => !isOpen(p)).slice(0, 12)] };
  view.innerHTML = `
    <div class="panel"><h2>Reorder now <small>stock plus what's on order is at or below the reorder point</small></h2>
      ${sugg.data.map((g, gi) => `<div style="margin-bottom:14px"><div class="toolbar" style="margin-bottom:6px"><b>${esc(g.supplier?.name || 'No supplier')}</b>${g.supplier ? `<span class="muted small">delivers in ${g.supplier.lead_time_days} days</span>` : ''}<span class="spacer"></span><span class="muted">${eur(g.total_cents)}</span>
          ${g.supplier ? `<button class="btn" data-draft="${gi}">Save as draft</button><button class="btn primary" data-send="${gi}">Send purchase order</button>` : ''}</div>
        <table class="t reorder-t"><thead><tr><th>Product</th><th class="num">In stock</th><th class="num">On order</th><th class="num">Sold, 30 days</th><th class="num">Lasts</th><th class="num">Order</th></tr></thead><tbody>
        ${g.lines.map((l, li) => `<tr><td class="prod"><b>${esc(l.product.name)}</b><span>${esc(l.product.sku)}</span></td><td class="num">${num(l.product.stock)}</td><td class="num">${num(l.inbound)}</td><td class="num">${num(l.sold_30d)}</td>
          <td class="num">${l.product.stock === 0 ? '<span class="badge bad">sold out</span>' : l.days_left < 0 ? '—' : `${Math.round(l.days_left)} days`}</td><td class="num"><input class="qty" type="number" min="0" aria-label="Units of ${esc(l.product.name)} to order" value="${l.suggest}" data-g="${gi}" data-l="${li}"></td></tr>`).join('')}</tbody></table></div>`).join('') || '<p class="empty">Nothing needs reordering.</p>'}
    </div>
    <div class="panel" style="padding:4px 8px"><table class="t pos-t"><thead><tr><th>Purchase order</th><th>Supplier</th><th>Created</th><th>Expected</th><th>Received</th><th class="num">Total</th><th>Status</th></tr></thead><tbody>
      ${pos.data.map((po) => { const q = po.lines.reduce((a, l) => a + l.quantity, 0), r = po.lines.reduce((a, l) => a + l.received, 0); return `<tr class="click" data-go="#/purchasing/${po.id}">
        <td style="white-space:nowrap"><b>${esc(po.number)}</b></td><td>${esc(po.supplier_name)}</td><td>${esc(date(po.created_at))}</td>
        <td>${po.expected_at ? esc(date(po.expected_at)) : '—'} ${overdue(po) ? '<span class="badge bad">late</span>' : ''}</td>
        <td><span class="progress"><i style="width:${(100 * r) / q}%"></i></span> <span class="muted small">${r}/${q}</span></td><td class="num">${eur(po.total_cents)}</td><td>${badge(po.status)}</td></tr>`; }).join('')}</tbody></table>
      ${!showAllPOs && all.data.length > pos.data.length ? `<p style="text-align:center"><button class="btn" id="all-pos">Show all ${all.data.length} purchase orders</button></p>` : ''}</div>`;
  $('all-pos')?.addEventListener('click', () => { showAllPOs = true; purchasing(); });
  const create = async (gi, submit) => {
    const g = sugg.data[gi];
    const lines = g.lines.map((l, li) => ({ product_id: l.product.id, quantity: Number(view.querySelector(`input[data-g="${gi}"][data-l="${li}"]`).value) })).filter((l) => l.quantity > 0);
    try { const po = await api('/v1/purchase-orders', { method: 'POST', body: { supplier_id: g.supplier.id, lines, submit } }); toast(`${po.number} ${submit ? 'sent' : 'saved as a draft'}`); purchasing(); refreshBadges(); } catch (e) { toast(e.message); }
  };
  view.querySelectorAll('[data-send]').forEach((b) => (b.onclick = () => create(Number(b.dataset.send), true)));
  view.querySelectorAll('[data-draft]').forEach((b) => (b.onclick = () => create(Number(b.dataset.draft), false)));
  bindGo();
  if (openId) openPO(openId);
}

async function openPO(id) {
  const po = await api(`/v1/purchase-orders/${id}`);
  const receiving = ['ordered', 'partially_received'].includes(po.status);
  const card = drawer(`
    <div class="drawer-head"><div><h2>${esc(po.number)} ${badge(po.status)} ${overdue(po) ? '<span class="badge bad">late</span>' : ''}</h2><div class="muted">${esc(po.supplier_name)}${po.note ? ` · ${esc(po.note)}` : ''}</div></div><button class="btn ghost x">✕</button></div>
    <div class="facts"><div><span>Created</span><b style="font-size:13.5px">${esc(date(po.created_at))}</b></div><div><span>Sent</span><b style="font-size:13.5px">${po.ordered_at ? esc(date(po.ordered_at)) : '—'}</b></div><div><span>Expected</span><b style="font-size:13.5px">${po.expected_at ? esc(date(po.expected_at)) : '—'}</b></div><div><span>Total</span><b style="font-size:13.5px">${eur(po.total_cents)}</b></div></div>
    <div class="panel"><table class="t"><thead><tr><th>Product</th><th class="num">Ordered</th><th class="num">Received</th><th class="num">Cost</th>${receiving ? '<th class="num">Arrived now</th>' : ''}</tr></thead><tbody>
      ${po.lines.map((l) => `<tr><td class="prod"><b>${esc(l.name)}</b><span>${esc(l.sku)}</span></td><td class="num">${l.quantity}</td><td class="num">${l.received === l.quantity ? `<span class="badge ok">${l.received}</span>` : l.received}</td><td class="num">${eur(l.cost_cents)}</td>
        ${receiving ? `<td class="num"><input class="qty" type="number" min="0" aria-label="Units of ${esc(l.name)} that arrived" max="${l.quantity - l.received}" value="${l.quantity - l.received}" data-p="${l.product_id}"></td>` : ''}</tr>`).join('')}</tbody></table></div>
    <div class="row" style="justify-content:flex-start">
      ${po.status === 'draft' ? '<button class="btn primary" data-a="submit">Send to supplier</button>' : ''}
      ${receiving ? '<button class="btn primary" data-a="receive">Book in what arrived</button>' : ''}
      ${['draft', 'ordered'].includes(po.status) ? '<button class="btn danger" data-a="cancel">Cancel order</button>' : ''}</div>
    ${receiving ? '<p class="muted small">Booking in adds the stock, writes the history and updates this order in one transaction. A line can’t take more than was ordered.</p>' : ''}`);
  const act = async (path, body, done) => { try { await api(`/v1/purchase-orders/${id}/${path}`, { method: 'POST', body }); toast(done); closeDrawer(); purchasing(); refreshBadges(); } catch (e) { toast(e.message); } };
  card.querySelector('[data-a="submit"]')?.addEventListener('click', () => act('submit', null, 'Sent to the supplier'));
  card.querySelector('[data-a="cancel"]')?.addEventListener('click', () => act('cancel', null, 'Purchase order cancelled'));
  card.querySelector('[data-a="receive"]')?.addEventListener('click', () => {
    const lines = Object.fromEntries([...card.querySelectorAll('input[data-p]')].map((i) => [i.dataset.p, Number(i.value)]).filter(([, v]) => v > 0));
    if (!Object.keys(lines).length) return toast('Nothing to book in');
    act('receive', { lines, version: po.version }, 'Booked in; the stock is on the shelf');
  });
}

// ---------- suppliers ----------
async function suppliers() {
  const [sups, levels, pos] = await Promise.all([api('/v1/suppliers'), api('/v1/stock'), api('/v1/purchase-orders')]);
  $('actions').innerHTML = '<button class="btn primary" id="new-sup">New supplier</button>';
  $('new-sup').onclick = async () => {
    const f = await modal(`<form><h3>New supplier</h3><label class="f">Name <input name="name" required maxlength="120"></label><div class="fields"><label class="f">Email <input name="email" type="email"></label><label class="f">Delivery time (days) <input name="lead" type="number" min="0" max="180" value="7"></label></div>
      <div class="row"><button type="button" class="btn" data-cancel>Cancel</button><button class="btn primary">Add supplier</button></div></form>`);
    if (!f) return;
    try { await api('/v1/suppliers', { method: 'POST', body: { name: f.get('name'), email: f.get('email'), lead_time_days: Number(f.get('lead')) } }); toast('Supplier added'); suppliers(); } catch (e) { toast(e.message); }
  };
  view.innerHTML = `<div class="grid3">${sups.data.map((s) => {
    const prods = levels.data.filter((l) => l.product.supplier_id === s.id);
    const mine = pos.data.filter((p) => p.supplier_id === s.id);
    const done = mine.filter((p) => p.status === 'received' && p.received_at && p.expected_at);
    const onTime = done.length ? Math.round((100 * done.filter((p) => new Date(p.received_at) <= new Date(new Date(p.expected_at).getTime() + 86400000)).length) / done.length) : null;
    const open = mine.filter((p) => ['ordered', 'partially_received'].includes(p.status));
    return `<div class="supplier-card"><div class="toolbar" style="margin:0"><b style="font-size:15px">${esc(s.name)}</b><span class="spacer"></span>${open.some(overdue) ? '<span class="badge bad">late delivery</span>' : ''}</div>
      <div class="muted small">${esc(s.email)} · delivers in ${s.lead_time_days} days</div>
      <div class="facts" style="grid-template-columns:repeat(3,1fr);margin:4px 0"><div><span>Products</span><b>${prods.length}</b></div><div><span>Open orders</span><b>${open.length}</b></div><div><span>On time</span><b>${onTime === null ? '—' : `${onTime}%`}</b></div></div>
      <div class="muted small">${esc(prods.map((l) => l.product.name).join(', '))}</div></div>`;
  }).join('')}</div>`;
}

// ---------- concurrency lab ----------
async function lab() {
  const { data } = await api('/v1/stock');
  const p = data.find((l) => l.product.sku === 'GRINDER-HAND')?.product || data[0]?.product;
  view.innerHTML = `
    <div class="grid2e">
      <div class="panel"><h2>The rush <small>30 buyers, 3 left</small></h2>
        <p class="muted" style="margin-top:0">Sets <b>${esc(p?.name || 'a product')}</b> to 3 in stock with a count, then sends 30 orders for one each at the same moment. Each removal only matches while enough stock is left, so exactly 3 succeed and the rest are refused with what's available. Nothing is oversold.</p>
        <button class="btn primary" id="rush" ${p ? '' : 'disabled'}>Run the rush</button>
        <div id="rush-grid" class="lab-grid">${'<i></i>'.repeat(30)}</div><div id="rush-result" class="muted"></div></div>
      <div class="panel"><h2>Retry-safe orders <small>the same Idempotency-Key twice</small></h2>
        <p class="muted" style="margin-top:0">A client that times out and retries sends the same key. The second answer is the first order, and stock is taken once.</p>
        <button class="btn primary" id="idem" ${p ? '' : 'disabled'}>Send the same order twice</button><div id="idem-result" style="margin-top:12px"></div></div>
    </div>`;
  $('rush').onclick = async () => {
    $('rush').disabled = true;
    const cells = [...$('rush-grid').children];
    cells.forEach((c) => (c.className = ''));
    await api(`/v1/products/${p.id}/count`, { method: 'POST', body: { counted: 3, note: 'concurrency lab: counted before the rush' } });
    const results = await Promise.all(cells.map(async (c, i) => {
      try {
        await api('/v1/orders', { method: 'POST', body: { customer_email: `buyer${i + 1}@example.com`, channel: 'web', items: [{ product_id: p.id, quantity: 1 }] }, headers: { 'Idempotency-Key': crypto.randomUUID() } });
        c.className = 'ok'; return true;
      } catch { c.className = 'no'; return false; }
    }));
    const after = await api(`/v1/products/${p.id}`);
    const ok = results.filter(Boolean).length;
    $('rush-result').className = ok === 3 && after.stock === 0 ? 'ok' : 'bad';
    $('rush-result').innerHTML = `<b>${ok} orders placed</b>, ${30 - ok} refused with “not enough stock”. Stock now: <b>${after.stock}</b>.`;
    $('rush').disabled = false;
    refreshBadges();
  };
  $('idem').onclick = async () => {
    const key = crypto.randomUUID();
    const body = { customer_email: 'retry@example.com', channel: 'web', items: [{ product_id: p.id, quantity: 1 }] };
    try {
      const before = (await api(`/v1/products/${p.id}`)).stock;
      if (!before) await api(`/v1/products/${p.id}/stock`, { method: 'POST', body: { delta: 5, reason: 'concurrency lab: restocked before the retry' } });
      const start = (await api(`/v1/products/${p.id}`)).stock;
      const a = await api('/v1/orders', { method: 'POST', body, headers: { 'Idempotency-Key': key } });
      const b = await api('/v1/orders', { method: 'POST', body, headers: { 'Idempotency-Key': key } });
      const end = (await api(`/v1/products/${p.id}`)).stock;
      $('idem-result').innerHTML = `<div class="code">Idempotency-Key: ${esc(key)}\n1st answer: ${esc(a.number)} (${esc(a.id)})\n2nd answer: ${esc(b.number)} (${esc(b.id)})\nStock: ${start} → ${end}</div>
        <p>${a.id === b.id && start - end === 1 ? '<span class="badge ok">Same order, stock taken once</span>' : '<span class="badge bad">Unexpected</span>'}</p>`;
    } catch (e) { toast(e.message); }
  };
}

// ---------- routing ----------
const VIEWS = {
  '': ['Overview', home, 'home', ''], stock: ['Stock', stock, 'stock', ''], orders: ['Orders', orders, 'orders', 'Pack, ship or cancel. Cancelling puts the stock back.'],
  purchasing: ['Purchasing', purchasing, 'purchasing', 'Reorder what’s running low and book in deliveries.'], suppliers: ['Suppliers', suppliers, 'suppliers', ''],
  lab: ['Concurrency lab', lab, 'lab', 'What happens when many requests hit the same stock at once.'],
};
async function route() {
  const [, page = '', id] = location.hash.replace(/^#/, '').split('/');
  const [title, fn, nav, sub] = VIEWS[page] || VIEWS[''];
  $('title').textContent = title;
  $('subtitle').textContent = sub;
  $('actions').innerHTML = '';
  closeDrawer();
  if (page !== route.last) window.scrollTo(0, 0);
  route.last = page;
  document.querySelectorAll('#nav a').forEach((a) => a.classList.toggle('on', a.dataset.view === nav));
  document.querySelector('#nav a.on')?.scrollIntoView({ block: 'nearest', inline: 'center' });
  try { await fn(id); } catch (e) { view.innerHTML = `<div class="panel"><p style="color:var(--bad)">${esc(e.message)}</p></div>`; }
}
let manager = true;
async function refreshBadges() {
  if (!manager) return;
  try {
    const [d, s] = await Promise.all([api('/v1/dashboard'), api('/v1/reorder-suggestions')]);
    $('nav-pack').textContent = d.to_pack; $('nav-pack').hidden = !d.to_pack;
    const n = s.data.reduce((a, g) => a + g.lines.length, 0);
    $('nav-reorder').textContent = n; $('nav-reorder').hidden = !n;
  } catch { /* the badges are a nicety */ }
}
window.addEventListener('hashchange', route);
(async () => {
  const cfg = await api('/config').catch(() => ({}));
  if (cfg.demo) { $('banner').hidden = false; $('shop-name').textContent = 'Northbeam Coffee'; }
  else {
    const me = await api('/v1/me').catch(() => null);
    if (!me) return;
    $('shop-name').textContent = `${me.name} · ${me.role}`;
    manager = me.role === 'manager';
    document.body.classList.toggle('limited', !manager);
    if (!manager) document.querySelectorAll('[data-view="home"],[data-view="lab"]').forEach((a) => (a.hidden = true));
    if (!manager && !location.hash.slice(2)) location.hash = '#/stock';
  }
  route();
  refreshBadges();
})();
