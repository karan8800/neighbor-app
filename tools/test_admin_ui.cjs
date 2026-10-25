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
  assert.deepEqual(Array.from(c.adminTabs({ permissions: ['view_users', 'view_orders'] })), ['dashboard', 'customers', 'orders']);
  assert.deepEqual(Array.from(c.adminTabs({ permissions: ['view_finance', 'view_audit'] })), ['dashboard', 'payments', 'activity']);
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
