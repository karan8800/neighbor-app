'use strict';
// Cart and bazaar order helpers (web/index.html), run against the website's actual helper code.
const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const html = fs.readFileSync(path.join(__dirname, '../web/index.html'), 'utf8');
function helpers() {
  const start = html.indexOf('// ---------- order helpers ----------');
  const end = html.indexOf('// ---------- end order helpers ----------', start);
  assert.ok(start >= 0 && end > start, 'order helpers are a separately testable block');
  const ctx = vm.createContext({});
  vm.runInContext(html.slice(start, end) + ';this.out={CART_MAX_LINES,CART_MAX_QTY,okOrderId,emptyCart,cartNormalize,cartSet,cartQty,cartCount,cartTotal,cartBody,placeBody,'
    + 'quoteProblem,quoteAllowed,syncCart,fixCart,ORDER_STEPS,orderSteps,orderStep,orderStatusLabel,orderTone,sellerActionLabel,itemsSummary,orderAgo,payLabel,orderTimeline};', ctx);
  return ctx.out;
}
const plain = v => JSON.parse(JSON.stringify(v));
const sharma = { id: 'shop1', name: 'Sharma Store' };
const gupta = { id: 'shop2', name: 'Gupta Dairy' };
const atta = { id: 'p1', name: 'Aashirvaad Atta', unit: '5 kg', photo: 'ph1', price: 250, inStock: true };
const milk = { id: 'p2', name: 'Amul Milk', unit: '500 ml', photo: '', price: 27, inStock: true };

test('order ids look like ND-100001', () => {
  const { okOrderId } = helpers();
  for (const ok of ['ND-1', 'ND-100001', 'ND-999999999999']) assert.equal(okOrderId(ok), true, ok);
  for (const bad of ['nd-1', 'ND-', 'ND-1x', 'ND 1', '100001', '', null, undefined, 5, 'ND-1234567890123']) assert.equal(okOrderId(bad), false, String(bad));
});

test('cart: add, step up and down, remove; totals follow', () => {
  const { emptyCart, cartSet, cartQty, cartCount, cartTotal } = helpers();
  let r = cartSet(emptyCart(), sharma, atta, 1);
  assert.deepEqual(plain(r), { cart: { shop: { id: 'shop1', name: 'Sharma Store' }, items: [{ product: 'p1', name: 'Aashirvaad Atta', unit: '5 kg', photo: 'ph1', price: 250, qty: 1 }] }, conflict: false, full: false, capped: false });
  r = cartSet(r.cart, sharma, atta, 2);
  r = cartSet(r.cart, sharma, milk, 3);
  assert.equal(cartQty(r.cart, 'p1'), 2);
  assert.equal(cartQty(r.cart, 'p2'), 3);
  assert.equal(cartQty(r.cart, 'nope'), 0);
  assert.equal(cartCount(r.cart), 5);
  assert.equal(cartTotal(r.cart), 2 * 250 + 3 * 27);
  // stepping down keeps the line in place; 0 removes it
  r = cartSet(r.cart, sharma, atta, 1);
  assert.deepEqual(plain(r.cart.items.map(x => [x.product, x.qty])), [['p1', 1], ['p2', 3]]);
  r = cartSet(r.cart, sharma, atta, 0);
  assert.deepEqual(plain(r.cart.items.map(x => x.product)), ['p2']);
  // removing the last line empties the cart completely (no shop left behind)
  r = cartSet(r.cart, sharma, milk, -1);
  assert.deepEqual(plain(r.cart), { shop: null, items: [] });
  assert.equal(cartCount(r.cart), 0);
  assert.equal(cartTotal(r.cart), 0);
});

test('cart: one shop at a time — another shop is a conflict and changes nothing', () => {
  const { emptyCart, cartSet } = helpers();
  const first = cartSet(emptyCart(), sharma, atta, 1).cart;
  const r = cartSet(first, gupta, milk, 1);
  assert.equal(r.conflict, true);
  assert.deepEqual(plain(r.cart), plain(first));
  // removing (qty 0) a product from another shop is never a conflict
  assert.equal(cartSet(first, gupta, milk, 0).conflict, false);
  // a fresh cart takes the new shop
  const fresh = cartSet(emptyCart(), gupta, milk, 2);
  assert.equal(fresh.conflict, false);
  assert.equal(fresh.cart.shop.name, 'Gupta Dairy');
});

test('cart: the same limits as the server — 50 of one item, 30 different items', () => {
  const { CART_MAX_LINES, CART_MAX_QTY, emptyCart, cartSet, cartQty } = helpers();
  assert.equal(CART_MAX_QTY, 50);
  assert.equal(CART_MAX_LINES, 30);
  let r = cartSet(emptyCart(), sharma, atta, 80);
  assert.equal(r.capped, true);
  assert.equal(cartQty(r.cart, 'p1'), 50);
  let c = emptyCart();
  for (let i = 0; i < 30; i++) c = cartSet(c, sharma, { ...atta, id: 'x' + i }, 1).cart;
  r = cartSet(c, sharma, { ...atta, id: 'one-more' }, 1);
  assert.equal(r.full, true);
  assert.equal(r.cart.items.length, 30);
  // changing an existing line in a full cart is fine
  assert.equal(cartSet(c, sharma, { ...atta, id: 'x3' }, 4).full, false);
});

test('a saved cart is untrusted: bad shapes, duplicates and junk are dropped', () => {
  const { cartNormalize } = helpers();
  assert.deepEqual(plain(cartNormalize(null)), { shop: null, items: [] });
  assert.deepEqual(plain(cartNormalize('x')), { shop: null, items: [] });
  assert.deepEqual(plain(cartNormalize({ shop: { id: 'bad id' }, items: [{ product: 'p1', qty: 1 }] })), { shop: null, items: [] });
  assert.deepEqual(plain(cartNormalize({ shop: { id: 's1', name: '' }, items: [] })), { shop: null, items: [] }, 'a shop with no lines is no cart');
  const c = plain(cartNormalize({ shop: { id: 's1', name: '  Sharma  ' }, items: [
    { product: 'p1', name: 'Atta', qty: 2, price: 250 }, { product: 'p1', qty: 9 }, null, 'x', { product: 'p2', qty: 0 }, { product: 'p3', qty: 2.5 },
    { product: 'p4', qty: 500, price: -3, name: 7 }, { product: 'bad id', qty: 1 }, { product: 'p5', qty: '2' }] }));
  assert.deepEqual(c, { shop: { id: 's1', name: 'Sharma' }, items: [{ product: 'p1', name: 'Atta', unit: '', photo: '', price: 250, qty: 2 }, { product: 'p4', name: 'Item', unit: '', photo: '', price: 0, qty: 50 }] });
});

test('the order body: items and choices; address and point only for delivery', () => {
  const { emptyCart, cartSet, cartBody } = helpers();
  const cart = cartSet(cartSet(emptyCart(), sharma, atta, 2).cart, sharma, milk, 1).cart;
  const d = plain(cartBody(cart, { fulfilment: 'delivery', payment: 'upi', address: '  Flat 12, Tower B  ', landmark: 'Near temple', lat: 28.41, lng: 77.31, note: ' call me ' }));
  assert.deepEqual(d, { shop: 'shop1', items: [{ product: 'p1', qty: 2 }, { product: 'p2', qty: 1 }], fulfilment: 'delivery', payment: 'upi', note: 'call me', address: 'Flat 12, Tower B', landmark: 'Near temple', lat: 28.41, lng: 77.31 });
  const p = plain(cartBody(cart, { fulfilment: 'pickup', payment: 'cash', address: 'x', lat: 1, lng: 2 }));
  assert.deepEqual(p, { shop: 'shop1', items: [{ product: 'p1', qty: 2 }, { product: 'p2', qty: 1 }], fulfilment: 'pickup', payment: 'cash', note: '' });
  // unknown choices fall back to delivery + cash; an empty cart has no shop
  assert.equal(cartBody(cart, { fulfilment: 'drone', payment: 'gold' }).fulfilment, 'delivery');
  assert.equal(cartBody(cart, { fulfilment: 'drone', payment: 'gold' }).payment, 'cash');
  assert.equal(cartBody(emptyCart(), {}).shop, '');
  assert.equal(cartBody(cart, { note: 'n'.repeat(300) }).note.length, 200);
});

test('quote problems in words, and how many can still be bought', () => {
  const { quoteProblem, quoteAllowed } = helpers();
  assert.equal(quoteProblem('out_of_stock'), 'Out of stock');
  assert.equal(quoteProblem('only_3_left'), 'Only 3 left');
  assert.equal(quoteProblem('only_0_left'), 'Out of stock');
  assert.equal(quoteProblem('removed'), 'No longer available');
  for (const none of ['', undefined, null, 'weird', 'only_x_left']) assert.equal(quoteProblem(none), '', String(none));
  assert.equal(quoteAllowed(5, ''), 5);
  assert.equal(quoteAllowed(5, undefined), 5);
  assert.equal(quoteAllowed(5, 'only_3_left'), 3);
  assert.equal(quoteAllowed(2, 'only_3_left'), 2);
  assert.equal(quoteAllowed(5, 'out_of_stock'), 0);
  assert.equal(quoteAllowed(5, 'removed'), 0);
  assert.equal(quoteAllowed(5, 'something_new'), 0, 'an unknown problem is treated as unavailable');
});

test('"Fix cart" removes what is gone and trims to what is left; a plain sync only refreshes prices', () => {
  const { emptyCart, cartSet, fixCart, syncCart } = helpers();
  let cart = cartSet(emptyCart(), sharma, atta, 4).cart;
  cart = cartSet(cart, sharma, milk, 2).cart;
  cart = cartSet(cart, sharma, { id: 'p3', name: 'Ghee', price: 600, inStock: true }, 1).cart;
  const quote = { items: [{ id: 'p1', name: 'Aashirvaad Atta 5kg', price: 260, qty: 4, problem: 'only_2_left' }, { id: 'p2', name: 'Amul Milk', price: 27, qty: 2, problem: 'out_of_stock' }, { id: 'p3', price: 'x', qty: 1 }] };
  const fixed = plain(fixCart(cart, quote));
  assert.deepEqual(fixed.items.map(x => [x.product, x.qty, x.price, x.name]), [['p1', 2, 260, 'Aashirvaad Atta 5kg'], ['p3', 1, 600, 'Ghee']]);
  assert.equal(fixed.shop.id, 'shop1');
  const synced = plain(syncCart(cart, quote, false));
  assert.deepEqual(synced.items.map(x => [x.product, x.qty, x.price]), [['p1', 4, 260], ['p2', 2, 27], ['p3', 1, 600]]);
  // everything gone → an empty cart; a missing or broken quote changes nothing
  assert.deepEqual(plain(fixCart(cart, { items: [{ id: 'p1', problem: 'removed' }, { id: 'p2', problem: 'removed' }, { id: 'p3', problem: 'out_of_stock' }] })), { shop: null, items: [] });
  assert.deepEqual(plain(fixCart(cart, null)), plain(cart));
  assert.deepEqual(plain(fixCart(cart, { items: 'x' })), plain(cart));
});

test('status stepper: five steps for delivery, four for pickup; the current step is found', () => {
  const { ORDER_STEPS, orderSteps, orderStep } = helpers();
  assert.deepEqual(plain(ORDER_STEPS.delivery).map(s => s[1]), ['Placed', 'Accepted', 'Packed', 'On the way', 'Delivered']);
  assert.deepEqual(plain(ORDER_STEPS.pickup).map(s => s[1]), ['Placed', 'Accepted', 'Ready', 'Picked up']);
  assert.equal(orderSteps('pickup').length, 4);
  assert.equal(orderSteps('delivery').length, 5);
  assert.equal(orderSteps('anything').length, 5, 'unknown fulfilment shows the delivery steps');
  assert.equal(orderStep({ fulfilment: 'delivery', status: 'placed' }), 0);
  assert.equal(orderStep({ fulfilment: 'delivery', status: 'out' }), 3);
  assert.equal(orderStep({ fulfilment: 'delivery', status: 'delivered' }), 4);
  assert.equal(orderStep({ fulfilment: 'pickup', status: 'delivered' }), 3);
  assert.equal(orderStep({ fulfilment: 'pickup', status: 'out' }), -1, 'pickup orders never go "out"');
  assert.equal(orderStep({ fulfilment: 'delivery', status: 'cancelled' }), -1);
  assert.equal(orderStep({ fulfilment: 'delivery', status: 'rejected' }), -1);
  assert.equal(orderStep(null), -1);
});

test('status labels and pill tones', () => {
  const { orderStatusLabel, orderTone } = helpers();
  const d = s => orderStatusLabel({ fulfilment: 'delivery', status: s }), p = s => orderStatusLabel({ fulfilment: 'pickup', status: s });
  assert.deepEqual(['placed', 'accepted', 'ready', 'out', 'delivered', 'cancelled', 'rejected'].map(d), ['Placed', 'Accepted', 'Packed', 'On the way', 'Delivered', 'Cancelled', 'Rejected']);
  assert.deepEqual(['placed', 'accepted', 'ready', 'delivered', 'cancelled', 'rejected'].map(p), ['Placed', 'Accepted', 'Ready for pickup', 'Picked up', 'Cancelled', 'Rejected']);
  assert.equal(d('weird'), 'Order');
  assert.equal(orderStatusLabel(undefined), 'Order');
  assert.equal(orderTone('delivered'), 'ok');
  assert.equal(orderTone('cancelled'), 'bad');
  assert.equal(orderTone('rejected'), 'bad');
  for (const s of ['placed', 'accepted', 'ready', 'out', '', undefined]) assert.equal(orderTone(s), '', String(s));
});

test('seller buttons: the server action names become friendly labels, by fulfilment', () => {
  const { sellerActionLabel } = helpers();
  assert.equal(sellerActionLabel('accept', 'delivery'), 'Accept');
  assert.equal(sellerActionLabel('ready', 'delivery'), 'Mark packed');
  assert.equal(sellerActionLabel('ready', 'pickup'), 'Ready for pickup');
  assert.equal(sellerActionLabel('out', 'delivery'), 'Out for delivery');
  assert.equal(sellerActionLabel('delivered', 'delivery'), 'Delivered');
  assert.equal(sellerActionLabel('delivered', 'pickup'), 'Picked up');
  assert.equal(sellerActionLabel('reject', 'pickup'), 'Reject');
  assert.equal(sellerActionLabel('paid', 'delivery'), 'Mark paid');
  for (const bad of ['refund', '', 'constructor', '__proto__', 'toString', null, undefined]) assert.equal(sellerActionLabel(bad, 'delivery'), '', String(bad));
});

test('items summary: "2× Atta, 1× Milk", cut with an ellipsis when long', () => {
  const { itemsSummary } = helpers();
  assert.equal(itemsSummary([{ name: 'Aashirvaad Atta', qty: 2 }, { name: 'Amul Milk', qty: 1 }]), '2× Aashirvaad Atta, 1× Amul Milk');
  assert.equal(itemsSummary([{ name: 'Atta', qty: 2 }, null, { name: '', qty: 1 }, { name: 'Milk', qty: 0 }, { name: 'Ghee', qty: '3' }, 'x']), '2× Atta, 3× Ghee');
  assert.equal(itemsSummary([]), '');
  assert.equal(itemsSummary(null), '');
  const long = itemsSummary([{ name: 'Aashirvaad Atta', qty: 2 }, { name: 'Amul Butter 500 g', qty: 1 }, { name: 'Tata Salt', qty: 1 }, { name: 'Parle-G', qty: 6 }]);
  assert.equal(long.length <= 60, true);
  assert.equal(long.endsWith('…'), true);
  assert.equal(long.startsWith('2× Aashirvaad Atta, 1× Amul'), true);
  assert.equal(itemsSummary([{ name: 'Aashirvaad Atta', qty: 2 }, { name: 'Amul Butter', qty: 1 }], 20), '2× Aashirvaad Atta,…');
});

test('time ago: minutes, hours, yesterday, days', () => {
  const { orderAgo } = helpers();
  const now = 1_800_000_000_000;
  assert.equal(orderAgo(now, now), 'just now');
  assert.equal(orderAgo(now - 30 * 1000, now), 'just now');
  assert.equal(orderAgo(now - 5 * 60000, now), '5 min ago');
  assert.equal(orderAgo(now - 59 * 60000, now), '59 min ago');
  assert.equal(orderAgo(now - 60 * 60000, now), '1 h ago');
  assert.equal(orderAgo(now - 23 * 3600000, now), '23 h ago');
  assert.equal(orderAgo(now - 24 * 3600000, now), 'Yesterday');
  assert.equal(orderAgo(now - 47 * 3600000, now), 'Yesterday');
  assert.equal(orderAgo(now - 3 * 86400000, now), '3 days ago');
  assert.equal(orderAgo(now + 60000, now), 'just now', 'a clock a little ahead is not "in the future"');
  for (const bad of [0, -1, null, undefined, 'x', NaN]) assert.equal(orderAgo(bad, now), '', String(bad));
});

test('payment pill and the seller timeline', () => {
  const { payLabel, orderTimeline } = helpers();
  assert.equal(payLabel({ method: 'cash', state: 'unpaid' }), 'Cash · unpaid');
  assert.equal(payLabel({ method: 'upi', state: 'paid' }), 'UPI · paid');
  assert.equal(payLabel(null), 'Cash · unpaid');
  const o = { fulfilment: 'delivery', status: 'delivered', createdAt: 100, acceptedAt: 200, readyAt: 300, outAt: 400, deliveredAt: 500, closedAt: 500, payment: { state: 'paid', paidAt: 450 } };
  assert.deepEqual(plain(orderTimeline(o)), [{ label: 'Placed', at: 100 }, { label: 'Accepted', at: 200 }, { label: 'Packed', at: 300 }, { label: 'Out for delivery', at: 400 }, { label: 'Payment received', at: 450 }, { label: 'Delivered', at: 500 }]);
  const p = { fulfilment: 'pickup', status: 'rejected', createdAt: 100, acceptedAt: null, readyAt: null, outAt: null, deliveredAt: null, closedAt: 150, payment: { state: 'unpaid' } };
  assert.deepEqual(plain(orderTimeline(p)), [{ label: 'Placed', at: 100 }, { label: 'Rejected', at: 150 }]);
  assert.deepEqual(plain(orderTimeline({ fulfilment: 'pickup', status: 'cancelled', createdAt: 10, readyAt: 20, closedAt: 30 })), [{ label: 'Placed', at: 10 }, { label: 'Ready for pickup', at: 20 }, { label: 'Cancelled by the customer', at: 30 }]);
  assert.deepEqual(plain(orderTimeline(null)), []);
});

test('placing an order sends the subtotal the customer saw, so a price change is refused instead of charged', () => {
  const { emptyCart, cartSet, placeBody } = helpers();
  const cart = cartSet(emptyCart(), sharma, atta, 2).cart;
  assert.equal(placeBody(cart, { fulfilment: 'pickup' }, { ok: true, subtotal: 490 }).expectSubtotal, 490);
  for (const q of [null, { ok: false, subtotal: 490 }, { ok: true, subtotal: '490' }, { ok: true, subtotal: 0 }, { ok: true, subtotal: 4.5 }])
    assert.equal('expectSubtotal' in placeBody(cart, { fulfilment: 'pickup' }, q), false);
  assert.equal(placeBody(cart, { fulfilment: 'pickup' }, { ok: true, subtotal: 490 }).shop, 'shop1');
});
