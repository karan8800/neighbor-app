'use strict';
// NeighborDoor store helpers (web/index.html): the store cart, store order progress, bags, jobs and the ledger,
// run against the website's actual helper code.
const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const html = fs.readFileSync(path.join(__dirname, '../web/index.html'), 'utf8');
function helpers() {
  const start = html.indexOf('// ---------- store helpers ----------');
  const end = html.indexOf('// ---------- end store helpers ----------', start);
  assert.ok(start >= 0 && end > start, 'store helpers are a separately testable block');
  const ctx = vm.createContext({});
  vm.runInContext(html.slice(start, end) + ';this.out={STORE_MAX_LINES,STORE_MAX_QTY,okStoreItem,okJobId,emptyStoreCart,storeCartNormalize,storeCartSet,storeCartQty,'
    + 'storeCartCount,storeCartTotal,storeCartBody,storePlaceBody,storeSyncCart,STORE_STEPS,storeStep,storeStatusLabel,storeCancelText,bagStatusLabel,bagTone,'
    + 'bagActionLabel,jobNextText,ledgerKindLabel,ledgerBalanceText};', ctx);
  return ctx.out;
}
const plain = v => JSON.parse(JSON.stringify(v));
const atta = { id: 'c_aaaaaaaaaaaaaaaa', name: 'Aashirvaad Atta', unit: '5 kg', photo: 'ph1', price: 245, maxQty: 3 };
const salt = { id: 'c_bbbbbbbbbbbbbbbb', name: 'Tata Salt', unit: '1 kg', photo: '', price: 28, maxQty: 50 };

test('catalogue and job ids', () => {
  const { okStoreItem, okJobId } = helpers();
  assert.equal(okStoreItem('c_aaaaaaaaaaaaaaaa'), true);
  for (const bad of ['c_aaaaaaaaaaaaaaa1', 'g_aaaaaaaaaaaaaaaa', 'c_AAAAAAAAAAAAAAAA', '', null, 5]) assert.equal(okStoreItem(bad), false, String(bad));
  assert.equal(okJobId('j_abcdefghijklmnop'), true);
  assert.equal(okJobId('j_abc'), false);
});

test('store cart: add, cap at what the store has, remove; a different store starts over', () => {
  const { emptyStoreCart, storeCartSet, storeCartQty, storeCartCount, storeCartTotal } = helpers();
  let r = storeCartSet(emptyStoreCart(), 'SP1', atta, 1);
  assert.deepEqual(plain(r.cart), { store: 'SP1', items: [{ item: atta.id, name: 'Aashirvaad Atta', unit: '5 kg', photo: 'ph1', price: 245, qty: 1, max: 3 }] });
  r = storeCartSet(r.cart, 'SP1', atta, 5);
  assert.equal(r.capped, true); assert.equal(storeCartQty(r.cart, atta.id), 3);
  r = storeCartSet(r.cart, 'SP1', salt, 2);
  assert.equal(storeCartCount(r.cart), 5); assert.equal(storeCartTotal(r.cart), 3 * 245 + 2 * 28);
  r = storeCartSet(r.cart, 'SP1', atta, 0);
  assert.deepEqual(plain(r.cart.items.map(x => x.item)), [salt.id]);
  r = storeCartSet(r.cart, 'SP2', atta, 1);
  assert.deepEqual(plain(r.cart.items.map(x => x.item)), [atta.id], 'another store: the old lines are gone');
  assert.equal(r.cart.store, 'SP2');
  assert.deepEqual(plain(storeCartSet(emptyStoreCart(), 'SP1', salt, 0).cart), { store: '', items: [] });
  assert.equal(storeCartSet(emptyStoreCart(), 'shop1', salt, 1).cart.items.length, 0, 'not a store code');
});

test('store cart: line limit and tampered saved carts', () => {
  const { storeCartNormalize, storeCartSet, STORE_MAX_LINES } = helpers();
  const items = []; for (let i = 0; i < STORE_MAX_LINES; i++) items.push({ item: 'c_' + 'abcdefghijklmnopqrstuvwxyz234567'.slice(i, i + 1).padEnd(16, 'a'), qty: 1 });
  const full = storeCartNormalize({ store: 'SP1', items });
  assert.equal(full.items.length, STORE_MAX_LINES);
  assert.equal(storeCartSet(full, 'SP1', { ...salt, id: 'c_zzzzzzzzzzzzzzzz' }, 1).full, true);
  const dirty = storeCartNormalize({ store: 'SP1', items: [{ item: atta.id, qty: '2' }, { item: 'bad', qty: 1 }, { item: salt.id, qty: 900, name: 'Salt\u0000', price: -5 }, { item: salt.id, qty: 1 }, null] });
  assert.deepEqual(plain(dirty.items.map(x => [x.item, x.qty, x.name, x.price])), [[salt.id, 50, 'Salt', 0]]);
  assert.deepEqual(plain(storeCartNormalize({ store: '<script>', items: [{ item: atta.id, qty: 1 }] })), { store: '', items: [] });
  assert.deepEqual(plain(storeCartNormalize('junk')), { store: '', items: [] });
});

test('store order body: delivery only, prices never sent, expectSubtotal from a good quote', () => {
  const { storeCartSet, emptyStoreCart, storeCartBody, storePlaceBody } = helpers();
  const cart = storeCartSet(emptyStoreCart(), 'SP1', atta, 2).cart;
  const o = { payment: 'upi', address: '  Flat 302  ', landmark: 'Park', note: 'Ring', lat: 12.9, lng: 77.6 };
  assert.deepEqual(plain(storeCartBody(cart, o)), { items: [{ item: atta.id, qty: 2 }], payment: 'upi', address: 'Flat 302', landmark: 'Park', note: 'Ring', lat: 12.9, lng: 77.6 });
  assert.equal(storeCartBody(cart, { payment: 'card' }).payment, 'cash');
  assert.equal(storePlaceBody(cart, o, { ok: true, subtotal: 490 }).expectSubtotal, 490);
  assert.equal(storePlaceBody(cart, o, { ok: false, subtotal: 490 }).expectSubtotal, undefined);
  assert.equal(storePlaceBody(cart, o, null).expectSubtotal, undefined);
});

test('the quote updates names and prices; Fix cart drops what is gone and trims to what is left', () => {
  const { storeCartSet, emptyStoreCart, storeSyncCart } = helpers();
  let cart = storeCartSet(emptyStoreCart(), 'SP1', atta, 3).cart;
  cart = storeCartSet(cart, 'SP1', salt, 4).cart;
  const quote = { items: [{ item: atta.id, name: 'Atta 5kg', price: 250, problem: 'only_1_left' }, { item: salt.id, problem: 'out_of_stock' }] };
  const live = storeSyncCart(cart, quote, false);
  assert.deepEqual(plain(live.items.map(x => [x.name, x.price, x.qty])), [['Atta 5kg', 250, 3], ['Tata Salt', 28, 4]]);
  const fixed = storeSyncCart(cart, quote, true);
  assert.deepEqual(plain(fixed.items.map(x => [x.item, x.qty])), [[atta.id, 1]]);
  assert.deepEqual(plain(storeSyncCart(cart, { items: [{ item: atta.id, problem: 'removed' }, { item: salt.id, problem: 'removed' }] }, true)), { store: '', items: [] });
});

test('store order progress and words', () => {
  const { storeStep, storeStatusLabel, storeCancelText } = helpers();
  assert.equal(storeStep({ status: 'placed' }), 0); assert.equal(storeStep({ status: 'delivered' }), 4); assert.equal(storeStep({ status: 'cancelled' }), -1);
  assert.equal(storeStatusLabel({ status: 'packing' }), 'Packing');
  assert.equal(storeStatusLabel({ status: 'ready' }), 'Packed');
  assert.equal(storeStatusLabel({ status: 'ready', rider: { number: 'CPT-1001' } }), 'Captain collecting');
  assert.equal(storeStatusLabel({ status: 'picked' }), 'On the way');
  assert.equal(storeStatusLabel({ status: 'cancelled' }), 'Cancelled');
  assert.equal(storeStatusLabel({ status: 'weird' }), 'Order');
  assert.equal(storeCancelText({ cancelledBy: 'customer' }), 'You cancelled this order');
  assert.match(storeCancelText({ cancelledBy: 'system' }), /couldn't supply/);
  assert.equal(storeCancelText({ cancelledBy: 'admin' }), 'NeighborDoor cancelled this order');
});

test('bags: status words, tones and only the known buttons', () => {
  const { bagStatusLabel, bagTone, bagActionLabel } = helpers();
  assert.equal(bagStatusLabel({ status: 'placed' }), 'To pack');
  assert.equal(bagStatusLabel({ status: 'constructor' }), 'Bag');
  assert.equal(bagTone('picked'), 'ok'); assert.equal(bagTone('rejected'), 'bad'); assert.equal(bagTone('placed'), '');
  assert.equal(bagActionLabel('packed'), 'Packed'); assert.equal(bagActionLabel('cant_supply'), "Can't supply"); assert.equal(bagActionLabel('toString'), '');
});

test('captain: the next step of a job', () => {
  const { jobNextText } = helpers();
  assert.equal(jobNextText({ status: 'assigned', bags: [{ status: 'packed' }, { status: 'picked' }] }), 'Collect 1 bag. Ask each shop for its pickup code.');
  assert.equal(jobNextText({ status: 'assigned', bags: [{ status: 'packed' }, { status: 'packed' }] }), 'Collect 2 bags. Ask each shop for its pickup code.');
  assert.match(jobNextText({ status: 'picked' }), /4-digit code/);
  assert.equal(jobNextText(null), '');
});

test('ledger words: + NeighborDoor owes the party, − the party owes NeighborDoor', () => {
  const { ledgerBalanceText, ledgerKindLabel } = helpers();
  assert.equal(ledgerBalanceText(1200), 'NeighborDoor owes you ₹1,200');
  assert.equal(ledgerBalanceText(-196), 'You owe NeighborDoor ₹196');
  assert.equal(ledgerBalanceText(0), 'All settled');
  assert.equal(ledgerBalanceText(120, 'them'), 'NeighborDoor owes ₹120');
  assert.equal(ledgerBalanceText(-120, 'them'), 'Owes NeighborDoor ₹120');
  assert.equal(ledgerKindLabel('cash_collected'), 'Cash collected'); assert.equal(ledgerKindLabel('__proto__'), 'Entry');
});
