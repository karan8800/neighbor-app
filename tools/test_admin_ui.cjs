'use strict';
const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const html = fs.readFileSync(path.join(__dirname, '../web/index.html'), 'utf8');
function logic() {
  const start = html.indexOf('// ---------- admin policy helpers ----------');
  const end = html.indexOf('// ---------- admin workspace ----------', start);
  assert.ok(start >= 0 && end > start, 'admin UI uses independently testable policy helpers');
  const context = vm.createContext({ URLSearchParams });
  vm.runInContext(html.slice(start, end), context);
  return context;
}
test('admin navigation follows explicit server permissions, never role names alone', () => {
  const c = logic();
  assert.deepEqual(Array.from(c.adminTabs({ role: 'owner', permissions: [] })), ['dashboard']);
  assert.deepEqual(Array.from(c.adminTabs({ permissions: ['view_users', 'view_orders'] })), ['dashboard', 'customers', 'orders', 'stores', 'catalog', 'storeorders']);
  assert.deepEqual(Array.from(c.adminTabs({ permissions: ['view_finance', 'view_audit'] })), ['dashboard', 'storeorders', 'payments', 'accounts', 'activity']);
});
test('paging and filters remain server queries, search resets to the first page', () => {
  const c = logic();
  const q = new URLSearchParams(c.adminPageQuery({ q: ' A&B ', offset: 25, kind: 'food', status: 'accepted' }));
  assert.equal(q.get('q'), 'A&B'); assert.equal(q.get('offset'), '25'); assert.equal(q.get('limit'), '25');
  assert.equal(q.get('kind'), 'food'); assert.equal(q.get('status'), 'accepted');
  assert.equal(new URLSearchParams(c.adminPageQuery({ offset: -25 })).get('offset'), '0');
  const result = c.adminFilterChange({ q: 'old', offset: 50, kind: 'food' }, 'q', 'new');
  assert.equal(result.offset, 0); assert.equal(result.q, 'new'); assert.equal(result.kind, 'food');
});
test('paid or reviewed requests cannot show cancel/close; finished history can only be archived', () => {
  const c = logic();
  for (const p of [{ status: 'accepted', pay: { state: 'paid' } }, { status: 'accepted', pay: { state: 'confirmed' } }, { status: 'accepted', paymentReview: true }]) {
    const actions = Array.from(c.adminPostActions(p, true));
    assert.ok(!actions.includes('cancel') && !actions.includes('close')); assert.ok(!actions.includes('delete'));
  }
  assert.ok(Array.from(c.adminPostActions({ status: 'accepted' }, true)).includes('cancel'));
  assert.ok(Array.from(c.adminPostActions({ status: 'done' }, true)).includes('archive'));
  assert.deepEqual(Array.from(c.adminPostActions({ status: 'open' }, false)), []);
});
test('slow old searches and requests after locking never replace current admin results', () => {
  const c = logic(), gate = c.createAdminRequestGate();
  const first = gate.begin(), second = gate.begin();
  assert.equal(gate.current(first), false); assert.equal(gate.current(second), true);
  gate.clear(); assert.equal(gate.current(second), false);
  assert.equal(gate.current(gate.begin()), true);
});
test('customer cards preserve full authorized contact strings and escape untrusted profile data', () => {
  const c = vm.createContext({
    esc: value => String(value).replace(/[&<>"']/g, char => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' })[char]),
    adminNumber: value => Math.max(0, Math.round(Number(value) || 0)),
  });
  vm.runInContext(html.slice(html.indexOf('function adminUserRows('), html.indexOf('function adminOrderRows(')), c);
  const fullEmail = 'long.customer.address@example.test';
  const card = c.adminUserRows([{ id: 'u_test', nick: '<img src=x onerror=alert(1)>', email: fullEmail,
    phone: '+919999123456', area: 'Area', role: 'user', posts: 1001 }]);
  assert.ok(card.includes(fullEmail)); assert.ok(card.includes('+919999123456')); assert.ok(card.includes('1001 requests'));
  assert.ok(!card.includes('<img')); assert.ok(card.includes('&lt;img'));
  assert.ok(c.adminUserRows([{ id: 'u_empty' }]).includes('Phone not provided'));
});
test('staff keep individual display names instead of being renamed to the business', () => {
  const c = vm.createContext({ S: { me: { id: 'u_owner', nick: 'Karan' }, cfg: { adminName: 'NeighborDoor' },
    people: new Map([['u_support', { nick: 'Support Person' }]]) } });
  vm.runInContext(html.slice(html.indexOf('function nameOf('), html.indexOf('const reservedName')), c);
  assert.equal(c.nameOf('u_owner'), 'Karan'); assert.equal(c.nameOf('u_support'), 'Support Person');
});
test('stores: same checks and words as the server, actions follow permission and status', () => {
  const c = logic();
  const ok = { name: 'HSR 27th Main', lat: 12.91, lng: 77.64, serveKm: 3 };
  assert.equal(c.storeFormError(ok), '');
  assert.equal(c.storeFormError({ ...ok, name: ' X ' }), 'Give the store a name, like the market or street.');
  assert.equal(c.storeFormError({ ...ok, name: '​​' }), 'Give the store a name, like the market or street.');
  assert.equal(c.storeFormError({ ...ok, name: '-- ..' }), 'Give the store a name, like the market or street.');
  assert.equal(c.storeFormError({ ...ok, name: 'सेक्टर 15' }), '');
  assert.equal(c.storeFormError({ ...ok, lat: 0, lng: 0 }), "Set the store's centre on the map.");
  assert.equal(c.storeFormError({ ...ok, lat: null }), "Set the store's centre on the map.");
  for (const km of [0.5, 5.5, NaN, '3']) assert.equal(c.storeFormError({ ...ok, serveKm: km }), 'Delivery distance must be between 1 and 5 km.');
  assert.deepEqual(Array.from(c.STORE_SERVE_KM), [1, 1.5, 2, 2.5, 3, 3.5, 4, 4.5, 5]);
  assert.equal(c.storeCodeOk('SP12'), true);
  for (const bad of ['sp1', 'SP', 'SP0', 'SP1234567', '<b>', null]) assert.equal(c.storeCodeOk(bad), false);
  assert.deepEqual(Array.from(c.storeActions({ status: 'active' }, true)), ['edit', 'pause']);
  assert.deepEqual(Array.from(c.storeActions({ status: 'paused' }, true)), ['edit', 'activate']);
  assert.deepEqual(Array.from(c.storeActions({ status: 'active' }, false)), []);
});
test('catalogue: same checks and words as the server, ids, queries and actions', () => {
  const c = logic(), cat = id => ['grocery', 'dairy-bakery'].includes(id);
  const ok = { name: 'Aashirvaad Atta', category: 'grocery', price: 260, shopPrice: 230, mrp: 280, photos: ['f_x'] };
  assert.equal(c.catalogFormError(ok, cat), '');
  assert.equal(c.catalogFormError({ ...ok, mrp: null }, cat), '');
  assert.equal(c.catalogFormError({ ...ok, name: ' A ' }, cat), "Write the product's name.");
  assert.equal(c.catalogFormError({ ...ok, category: 'cars' }, cat), 'Pick a category.');
  for (const price of [0, 500001, 12.5, null, '260']) assert.equal(c.catalogFormError({ ...ok, price }, cat), 'Set a price between ₹1 and ₹5,00,000.');
  for (const shopPrice of [0, 261, 2.5, null]) assert.equal(c.catalogFormError({ ...ok, shopPrice }, cat), "The shop's share must be between ₹1 and the price.");
  assert.equal(c.catalogFormError({ ...ok, shopPrice: 260 }, cat), '');
  for (const mrp of [259, 500001, 270.5]) assert.equal(c.catalogFormError({ ...ok, mrp }, cat), "The MRP can't be less than the price.");
  assert.equal(c.catalogFormError({ ...ok, photos: [] }, cat), 'Add 1 to 6 photos.');
  assert.equal(c.catalogFormError({ ...ok, photos: Array(7).fill('f_x') }, cat), 'Add 1 to 6 photos.');
  assert.equal(c.catalogIdOk('c_abcdefgh23456723'), true);
  for (const bad of ['p_abcdefgh23456712', 'c_ABC', 'c_abcdefgh2345671/', '<b>', null]) assert.equal(c.catalogIdOk(bad), false);
  const q = new URLSearchParams(c.catalogQuery({ q: ' aata ', cat: 'grocery', status: 'hidden', offset: 50 }));
  assert.equal(q.get('q'), 'aata'); assert.equal(q.get('cat'), 'grocery'); assert.equal(q.get('status'), 'hidden');
  assert.equal(q.get('offset'), '50'); assert.equal(q.get('limit'), '25');
  const q2 = new URLSearchParams(c.catalogQuery({ status: 'removed', offset: -3 }));
  assert.equal(q2.get('status'), null); assert.equal(q2.get('offset'), '0'); assert.equal(q2.get('q'), null);
  assert.deepEqual(Array.from(c.catalogActions({ status: 'active' }, true)), ['edit', 'hide']);
  assert.deepEqual(Array.from(c.catalogActions({ status: 'hidden' }, true)), ['edit', 'unhide']);
  assert.deepEqual(Array.from(c.catalogActions({ status: 'active' }, false)), []);
  assert.equal(c.catalogSplit(260, 230), 'Shop gets ₹230 · NeighborDoor keeps ₹30');
  assert.equal(c.catalogSplit(1500, 1500), 'Shop gets ₹1,500 · NeighborDoor keeps ₹0');
  assert.equal(c.catalogSplit(100, 0), '');
  assert.ok(Array.from(c.adminTabs({ permissions: ['view_orders'] })).includes('catalog'));
  assert.ok(!Array.from(c.adminTabs({ permissions: ['view_finance'] })).includes('catalog'));
});
test('the food app switch says what customers see and offers the opposite action', () => {
  const c = logic();
  const off = c.foodSwitchView(false), on = c.foodSwitchView(true);
  assert.equal(off.pill, 'Off'); assert.equal(off.button, 'Turn food app on'); assert.equal(off.next, true);
  assert.match(off.text, /old app/);
  assert.equal(on.pill, 'On'); assert.equal(on.button, 'Turn food app off'); assert.equal(on.next, false);
  assert.match(on.text, /only the food delivery app/);
  assert.match(off.confirm, /empty list/, 'turning it on warns about an empty app');
  assert.match(on.confirm, /old app again/);
  // anything but a real true from the server is shown as off
  for (const v of [undefined, null, 'true', 1]) assert.equal(c.foodSwitchView(v).pill, 'Off');
});
