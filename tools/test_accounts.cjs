'use strict';
// Account switching (customer side vs business side) helpers, run against the website's actual helper code.
const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const html = fs.readFileSync(path.join(__dirname, '../web/index.html'), 'utf8');
function helpers() {
  const start = html.indexOf('// ---------- account helpers ----------');
  const end = html.indexOf('// ---------- end account helpers ----------', start);
  assert.ok(start >= 0 && end > start, 'account helpers are a separately testable block');
  const ctx = vm.createContext({});
  vm.runInContext(html.slice(start, end) + ';this.out={sideOf,wrongSideTarget,accountRows,canStartBusiness,startCards,ORDER_TABS,isOrderTab};', ctx);
  return ctx.out;
}
const plain = v => JSON.parse(JSON.stringify(v));

test('mode routing: shop opens the Seller Hub, captain the Captain screen; customer, future and unknown modes open the customer app', () => {
  const { sideOf } = helpers();
  assert.equal(sideOf('shop'), 'shop');
  assert.equal(sideOf('captain'), 'captain');
  assert.equal(sideOf('customer'), 'customer');
  for (const m of ['kitchen', '', 'SHOP', ' shop', 'CAPTAIN', null, undefined, 42, {}, '__proto__']) assert.equal(sideOf(m), 'customer', String(m));
});

test('a 403 switch_to_… code asks for a re-route; anything else does not', () => {
  const { wrongSideTarget } = helpers();
  assert.equal(wrongSideTarget(403, 'switch_to_customer'), 'customer');
  assert.equal(wrongSideTarget(403, 'switch_to_shop'), 'shop');
  assert.equal(wrongSideTarget(403, 'switch_to_captain'), 'captain');
  assert.equal(wrongSideTarget(403, 'switch_account'), '');
  for (const [s, c] of [[403, 'forbidden'], [403, 'paused'], [409, 'switch_to_shop'], [400, 'switch_to_customer'], [200, 'switch_to_shop'], [401, 'unauthorized'], [403, undefined], ['403', 'switch_to_shop']])
    assert.equal(wrongSideTarget(s, c), null, `${s} ${c}`);
});

test('accounts list: customer first, friendly labels, a check on the current side', () => {
  const { accountRows } = helpers();
  const res = { mode: 'shop', accounts: [{ mode: 'customer', name: 'Karan', ready: true }, { mode: 'shop', name: 'Sharma Store', id: 'abc', ready: true, status: 'active', logo: 'f1' }],
    start: [{ mode: 'kitchen', available: false, soon: true }] };
  const rows = plain(accountRows(res, 'shop'));
  assert.deepEqual(rows.map(r => [r.mode, r.name, r.label, r.current]), [['customer', 'Karan', 'Customer', false], ['shop', 'Sharma Store', 'Seller · Shop', true]]);
  assert.equal(rows[1].logo, 'f1');
  assert.deepEqual(plain(accountRows(res, 'customer')).map(r => r.current), [true, false]);
  assert.deepEqual(plain(accountRows(res, 'kitchen')).map(r => r.current), [true, false], 'unknown modes count as the customer side');
  // shop listed first by the server, unknown sides and duplicates dropped, empty names get a fallback
  const odd = plain(accountRows({ accounts: [{ mode: 'shop', name: '  ' }, { mode: 'captain', name: 'Captain CPT-1001' }, { mode: 'kitchen', name: 'K' }, null, { mode: 'customer', name: 'A' }, { mode: 'customer', name: 'B' }] }, 'customer'));
  assert.deepEqual(odd.map(r => [r.mode, r.name, r.label]), [['customer', 'A', 'Customer'], ['shop', 'My shop', 'Seller · Shop'], ['captain', 'Captain CPT-1001', 'Captain']]);
  // a broken answer still shows the customer account
  for (const bad of [null, undefined, {}, { accounts: 'x' }]) assert.deepEqual(plain(accountRows(bad, 'customer')).map(r => [r.mode, r.label, r.current]), [['customer', 'Customer', true]]);
});

test('"Start a business": shown only when the server offers something; Sell products and Deliver & Earn can be used today', () => {
  const { canStartBusiness, startCards } = helpers();
  const start = [{ mode: 'shop', available: true }, { mode: 'kitchen', available: false, soon: true }, { mode: 'captain', available: true }];
  assert.equal(canStartBusiness(start), true);
  for (const bad of [[], null, undefined, 'shop', [null], [{}]]) assert.equal(canStartBusiness(bad), false, JSON.stringify(bad));

  const fresh = plain(startCards(start, false));
  assert.deepEqual(fresh.map(c => [c.mode, c.title, c.enabled, c.soon]), [['shop', 'Sell products', true, false], ['kitchen', 'Sell food', false, true], ['captain', 'Deliver & Earn', true, false]]);
  assert.equal(fresh[0].text, 'Open your shop. Customers within 3 km can order from you.');
  assert.equal(fresh[1].text, 'Home cooks and restaurants');
  assert.equal(fresh[2].text, 'Deliver orders from nearby shops and earn per drop.');

  // already has a shop: the card switches to it instead
  const has = plain(startCards(start.slice(1), true));
  assert.equal(has[0].enabled, true); assert.equal(has[0].has, true); assert.equal(has[0].text, 'You already have a shop');
  // the server says no shop can be opened (and there is none): disabled
  assert.equal(startCards([{ mode: 'shop', available: false }], false)[0].enabled, false);
  assert.equal(startCards(null, false)[0].enabled, false);
  // kitchen stays "coming soon" even if a server marks it available too early; the captain card follows the server (see test_captains.cjs)
  const early = plain(startCards([{ mode: 'kitchen', available: true }, { mode: 'captain', available: false }], false));
  assert.deepEqual(early.slice(1).map(c => [c.mode, c.enabled, c.soon]), [['kitchen', false, true]]);
});

test('seller order tabs are the four server views; anything else is not a tab', () => {
  const { ORDER_TABS, isOrderTab } = helpers();
  assert.deepEqual(plain(ORDER_TABS), [['new', 'New'], ['preparing', 'Preparing'], ['ready', 'Ready'], ['done', 'Done']]);
  for (const t of ['new', 'preparing', 'ready', 'done']) assert.equal(isOrderTab(t), true, t);
  for (const bad of ['all', 'placed', '', 'NEW', null, undefined, 0, 'constructor']) assert.equal(isOrderTab(bad), false, String(bad));
});
