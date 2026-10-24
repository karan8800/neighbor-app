// Run with: node tools/test_order_retry.cjs
// Exercise the website's real order journal and payment rendering without a DOM.
const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const { webcrypto } = require('node:crypto');
const html = fs.readFileSync(path.join(__dirname, '../web/index.html'), 'utf8');
const from = html.indexOf('// ---------- pending food orders ----------');
const to = html.indexOf('// ---------- Food page:', from);
assert.ok(from >= 0 && to > from, 'the website must keep a persistent food-order journal');
const fail = code => Object.assign(new Error(code), { code });
class Storage {
  data = new Map();
  get length() { return this.data.size; }
  key(i) { return [...this.data.keys()][i] ?? null; }
  getItem(k) { return this.data.get(k) ?? null; }
  setItem(k, v) { this.data.set(k, v); }
  removeItem(k) { this.data.delete(k); }
}
// FIFO exclusive locks shared by independently constructed journals (browser tabs).
class Locks {
  queues = new Map();
  request(name, action) {
    const previous = this.queues.get(name) || Promise.resolve();
    const next = previous.then(action);
    this.queues.set(name, next.catch(() => {}));
    return next;
  }
}
const storage = new Storage();
const ctx = vm.createContext({ fail, localStorage: storage, crypto: webcrypto });
vm.runInContext(html.slice(from, to) + '\nglobalThis.makeJournal = createOrderJournal;', ctx);
const make = (s = new Storage(), locks = new Locks(), random = webcrypto) => ctx.makeJournal(() => s, random, () => locks);
const body = () => ({ items: [{ i: 0, qty: 2 }], mode: 'delivery', drop: { landmark: 'Gate 4' }, note: 'Less spicy' });
const summary = { title: 'Lunch', cook: 'Maya', items: '2 × Rice', total: 100 };
const result = { id: 'order_123', total: 100 };
const plain = value => JSON.parse(JSON.stringify(value));

test('ambiguous retries and reopening preserve the original key, items, address and note', async () => {
  const s = new Storage(), j = make(s), input = body();
  const saved = await j.save('buyer_a', 'dish_a', input, summary);
  assert.match(saved.body.requestId, /^[a-f0-9]{32}$/);
  input.items[0].qty = 9;
  input.drop.landmark = 'Different gate';
  const sent = [];
  await assert.rejects(j.send('buyer_a', 'dish_a', async b => { sent.push(plain(b)); throw fail('unavailable'); }), { code: 'unavailable' });
  const reopened = make(s);
  const pending = await reopened.save('buyer_a', 'dish_a', body(), summary);
  assert.equal(pending.body.requestId, saved.body.requestId);
  const response = await reopened.send('buyer_a', 'dish_a', async b => { sent.push(plain(b)); return result; });
  assert.deepEqual(sent[0], sent[1]);
  assert.equal(sent[1].items[0].qty, 2);
  assert.equal(sent[1].drop.landmark, 'Gate 4');
  assert.deepEqual(plain(response), result);
  assert.equal(reopened.read('buyer_a', 'dish_a'), null);
  assert.notEqual((await reopened.save('buyer_a', 'dish_a', body(), summary)).body.requestId, saved.body.requestId);
});

test('the website automatic retry sends the same persisted request after a lost response', async () => {
  const j = make(), input = body(), sent = [];
  await j.save('buyer_a', 'dish_a', input, summary);
  const retryContext = vm.createContext({ sleep: async () => {}, j, S: {}, console });
  vm.runInContext(html.slice(html.indexOf('async function safe('), html.indexOf('async function busy(')), retryContext);
  retryContext.post = async b => {
    assert.ok(j.read('buyer_a', 'dish_a'), 'request must be on disk before every POST');
    sent.push(plain(b));
    if (sent.length === 1) {
      input.note = 'changed while waiting';
      throw fail('unavailable');
    }
    return result;
  };
  const response = await vm.runInContext('safe(() => j.send("buyer_a", "dish_a", post), "order")', retryContext);
  assert.deepEqual(plain(response), result);
  assert.equal(sent.length, 2);
  assert.deepEqual(sent[0], sent[1]);
});

test('journals are scoped to buyer and listing, and can be listed without an available dish', async () => {
  const j = make();
  await j.save('buyer_a', 'dish_a', body(), summary);
  assert.equal(j.read('buyer_b', 'dish_a'), null);
  assert.equal(j.read('buyer_a', 'dish_b'), null);
  assert.equal(j.list('buyer_a')[0].pid, 'dish_a');
  assert.equal(j.list('buyer_b').length, 0);
});

test('storage failure prevents sending and malformed storage is never silently replaced', async () => {
  const s = new Storage(), j = make(s);
  s.setItem = () => { throw new Error('quota'); };
  await assert.rejects(j.save('buyer_a', 'dish_a', body(), summary), { code: 'order_storage' });
  const bad = new Storage(), corrupt = make(bad);
  bad.setItem('neighbor:food-order:buyer_a:dish_a', '{bad json');
  await assert.rejects(corrupt.save('buyer_a', 'dish_a', body(), summary), { code: 'order_storage' });
});

test('uncertain responses, server failures, auth failures and payload conflicts retain the journal', async () => {
  for (const response of [{}, { id: 'order_123' }, { total: 100 }, { id: 'order_123', total: null }]) {
    const j = make(); await j.save('buyer_a', 'dish_a', body(), summary);
    await assert.rejects(j.send('buyer_a', 'dish_a', async () => response), { code: 'unavailable' });
    assert.ok(j.read('buyer_a', 'dish_a'));
  }
  for (const [status, code] of [[500, 'unavailable'], [401, 'unauthorized'], [403, 'forbidden'], [409, 'request_conflict'], [429, 'rate']]) {
    const j = make(); await j.save('buyer_a', 'dish_a', body(), summary);
    await assert.rejects(j.send('buyer_a', 'dish_a', async () => { throw Object.assign(fail(code), { status }); }));
    assert.ok(j.read('buyer_a', 'dish_a'), `${status}/${code} must preserve the request`);
  }
});

test('definitive non-commit responses allow the buyer to edit and submit a new request', async () => {
  for (const status of [400, 404, 409, 410, 422]) {
    const j = make(), before = await j.save('buyer_a', 'dish_a', body(), summary);
    await assert.rejects(j.send('buyer_a', 'dish_a', async () => { throw Object.assign(fail('soldout'), { status }); }));
    assert.equal(j.read('buyer_a', 'dish_a'), null);
    assert.notEqual((await j.save('buyer_a', 'dish_a', body(), summary)).body.requestId, before.body.requestId);
  }
});

test('the journal is cleared before refresh and a refresh failure cannot repeat the order', async () => {
  const j = make(); await j.save('buyer_a', 'dish_a', body(), summary);
  await j.send('buyer_a', 'dish_a', async () => result);
  assert.equal(j.read('buyer_a', 'dish_a'), null);
  let posts = 0;
  await assert.rejects(j.send('buyer_a', 'dish_a', async () => { posts++; return result; }));
  assert.equal(posts, 0);
});

test('a cleanup failure retains the successful request for a safe replay', async () => {
  const s = new Storage(), j = make(s), original = await j.save('buyer_a', 'dish_a', body(), summary);
  const remove = s.removeItem;
  s.removeItem = () => { throw new Error('storage unavailable'); };
  await assert.rejects(j.send('buyer_a', 'dish_a', async () => result), { code: 'order_storage' });
  assert.equal(j.read('buyer_a', 'dish_a').body.requestId, original.body.requestId);
  s.removeItem = remove;
  await j.send('buyer_a', 'dish_a', async b => { assert.equal(b.requestId, original.body.requestId); return result; });
  assert.equal(j.read('buyer_a', 'dish_a'), null);
});

test('concurrent tabs share one saved request and a delayed old success cannot erase a new request', { timeout: 1000 }, async () => {
  const s = new Storage(), locks = new Locks();
  let ids = 0;
  const random = { getRandomValues(bytes) { ids++; return bytes.fill(ids); } };
  const first = make(s, locks, random), second = make(s, locks, random);
  let releaseLock;
  const held = locks.request('neighbor:food-order:buyer_a:dish_a', () => new Promise(resolve => { releaseLock = resolve; }));
  await Promise.resolve();
  const input = body();
  const saves = [first.save('buyer_a', 'dish_a', input, summary), second.save('buyer_a', 'dish_a', { ...body(), note: 'Another tab' }, summary)];
  input.items[0].qty = 9;
  assert.equal(s.length, 0, 'both tabs must wait before reading or writing the journal');
  releaseLock();
  await held;
  const [a, b] = await Promise.all(saves);
  assert.deepEqual(plain(a), plain(b));
  assert.equal(a.body.items[0].qty, 2, 'the draft is captured before waiting for the lock');
  assert.equal(ids, 1, 'only the tab that creates the journal can allocate a request ID');

  const posted = [], replies = [];
  let bothPostedResolve;
  const bothPosted = new Promise(resolve => { bothPostedResolve = resolve; });
  const post = request => {
    posted.push(plain(request));
    if (posted.length === 2) bothPostedResolve();
    return new Promise(resolve => replies.push(resolve));
  };
  const early = first.send('buyer_a', 'dish_a', post);
  const late = second.send('buyer_a', 'dish_a', post);
  // Wait for both snapshots to finish, with their HTTP responses still outstanding.
  await bothPosted;
  await locks.request('neighbor:food-order:buyer_a:dish_a', () => {});
  assert.equal(posted.length, 2, 'a tab must release its lock before awaiting HTTP');
  assert.deepEqual(posted[0], posted[1]);
  replies[0](result);
  await early;
  const next = await first.save('buyer_a', 'dish_a', body(), summary);
  assert.notEqual(next.body.requestId, a.body.requestId);
  replies[1](result);
  await late;
  assert.equal(first.read('buyer_a', 'dish_a').body.requestId, next.body.requestId);
  await assert.rejects(second.send('buyer_a', 'dish_a', post, a.body.requestId), { code: 'order_missing' });
  assert.equal(posted.length, 2, 'an old pending sheet must not post a newer draft');
  assert.equal(first.read('buyer_a', 'dish_a').body.requestId, next.body.requestId);
});

test('missing or failed browser synchronization fails closed before saving or posting', async () => {
  for (const locks of [null, {}, { request() { return Promise.reject(new Error('blocked')); } }]) {
    const s = new Storage(), j = make(s, locks);
    let posts = 0;
    await assert.rejects(j.save('buyer_a', 'dish_a', body(), summary), error => error.code === 'order_storage' && /update your browser/.test(error.serverMessage));
    assert.equal(s.length, 0);
    await assert.rejects(j.send('buyer_a', 'dish_a', async () => { posts++; return result; }), { code: 'order_storage' });
    assert.equal(posts, 0);
  }
});

test('bike payment panels keep the ride active while other payments still complete orders', () => {
  const code = html.slice(html.indexOf('function payHTML(p) {'), html.indexOf('function renderQR(', html.indexOf('function payHTML(p) {')));
  const S = { me: { id: 'buyer' }, canWrite: true, people: new Map([['seller', { payOnline: true }]]), cfg: { online: true } };
  const context = vm.createContext({ S, esc: String, inDeal: () => true, payerOf: () => 'buyer', payeeOf: () => 'seller', nameOf: () => 'Maya', inr: n => `₹${n}`, upiOf: () => 'maya@upi', forWhat: () => 'ride' });
  vm.runInContext(code, context);
  for (const who of ['buyer', 'seller']) for (const state of [undefined, 'paid', 'confirmed']) {
    S.me.id = who;
    context.p = { id: 'ride', kind: 'bike', price: 100, status: 'accepted', pay: state ? { state, amount: 100, method: 'cash' } : null };
    const rendered = vm.runInContext('payHTML(p)', context);
    assert.doesNotMatch(rendered, /Order completed|Complete order|order completes|order is complete/i);
    assert.match(rendered, /Mark done/);
  }
  context.p = { id: 'ride', kind: 'bike', price: 100, status: 'done', pay: { state: 'confirmed', amount: 100, method: 'cash' } };
  assert.match(vm.runInContext('payHTML(p)', context), /Ride completed/);
  assert.doesNotMatch(vm.runInContext('payHTML(p)', context), /ride stays booked/);
  context.p = { id: 'food', kind: 'food', price: 100, status: 'done', pay: { state: 'confirmed', amount: 100, method: 'cash' } };
  assert.match(vm.runInContext('payHTML(p)', context), /Order completed/);
});
