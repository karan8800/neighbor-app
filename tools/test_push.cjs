const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const html = fs.readFileSync(path.join(__dirname, '../web/index.html'), 'utf8');
const flush = () => new Promise(resolve => setImmediate(resolve));
function fixture() {
  const f = { identity: 'user-a:1', wanted: true, permission: 'granted', cleanup: false, requests: [], timers: [], states: [], removals: 0 };
  const ctx = vm.createContext({});
  const from = html.indexOf('function createPushCoordinator('), to = html.indexOf('function pushState()', from);
  vm.runInContext(html.slice(from, to), ctx);
  f.c = ctx.createPushCoordinator({
    identity: () => f.identity, wanted: () => f.wanted, supported: () => true, permission: () => f.permission,
    cleanupNeeded: () => f.cleanup,
    register: current => new Promise((resolve, reject) => f.requests.push({ current, resolve, reject })),
    unregister: async current => { f.removals++; if (f.removeError) throw Error('network'); if (current()) f.cleanup = false; },
    changed: state => f.states.push(state),
    schedule: (fn, ms) => { const t = { fn, ms }; f.timers.push(t); return t; },
    cancel: t => { t.cancelled = true; }
  });
  return f;
}
test('permission and user preference alone do not report successful registration', () => {
  const from = html.indexOf('function pushState()'), to = html.indexOf('async function pushReg()', from);
  const ctx = vm.createContext({ PUSH: { ok: true }, Notification: { permission: 'granted' }, pushWanted: () => true });
  vm.runInContext(html.slice(from, to), ctx);
  assert.notEqual(ctx.pushState(), 'on');
});
test('On follows server ACK, and a failed registration retries without another feed event', async () => {
  const f = fixture(); const first = f.c.sync();
  assert.equal(f.c.state, 'starting');
  f.requests[0].reject(Error('offline')); await first;
  assert.equal(f.c.state, 'retrying'); assert.equal(f.timers[0].ms, 2000);
  f.timers[0].fn(); f.requests[1].resolve(true); await flush();
  assert.equal(f.c.state, 'on');
  await f.c.sync(); assert.equal(f.requests.length, 2);
});
test('turning off during registration serializes unsubscribe and never reports late On', async () => {
  const f = fixture(); const first = f.c.sync();
  f.wanted = false; f.cleanup = true; const off = f.c.sync();
  assert.equal(f.requests[0].current(), false);
  f.requests[0].resolve(true); await Promise.all([first, off]);
  assert.equal(f.removals, 1); assert.equal(f.c.state, 'off'); assert.ok(!f.states.includes('on'));
});
test('account changes cannot accept an old registration result', async () => {
  const f = fixture(); const first = f.c.sync();
  f.identity = 'user-b:2'; const next = f.c.sync();
  f.requests[0].resolve(true); await flush();
  assert.equal(f.requests.length, 2); assert.equal(f.c.state, 'starting');
  f.requests[1].resolve(true); await Promise.all([first, next]); assert.equal(f.c.state, 'on');
});
test('logout invalidates registration and cancels pending retries', async () => {
  const f = fixture(); const first = f.c.sync(); f.identity = ''; f.c.reset();
  f.requests[0].resolve(true); await first; assert.equal(f.c.state, 'off');
  assert.ok(!f.states.includes('on'));
});
test('failed unsubscribe stays stopping and retries; denied permission never registers', async () => {
  const f = fixture(); f.wanted = false; f.cleanup = true; f.removeError = true;
  await f.c.sync(); assert.equal(f.c.state, 'stopping'); assert.equal(f.cleanup, true);
  f.removeError = false; f.timers[0].fn(); await flush(); assert.equal(f.c.state, 'off');
  f.wanted = true; f.permission = 'denied'; await f.c.sync(); assert.equal(f.c.state, 'blocked'); assert.equal(f.requests.length, 0);
});
test('service worker displays chat push even with a foreground tab and requests feed recovery', async () => {
  const listeners = {}, visible = [], messages = [];
  const self = {
    addEventListener: (name, fn) => { listeners[name] = fn; },
    clients: { matchAll: async () => [{ focused: true, visibilityState: 'visible', postMessage: data => messages.push(data) }] },
    registration: { showNotification: async (title, options) => visible.push({ title, options }) }
  };
  vm.runInNewContext(fs.readFileSync(path.join(__dirname, '../web/sw.js'), 'utf8'), { self });
  let pending;
  listeners.push({ data: { json: () => ({ title: 'New message', body: 'Hello', kind: 'chat', tag: 'chat-1', data: { recipient: 'user-a' } }) }, waitUntil: p => { pending = p; } });
  await pending;
  assert.equal(visible.length, 1); assert.equal(visible[0].options.renotify, false);
  assert.equal(messages[0].type, 'neighbor-push');
});
