// Foreground location regressions against the website's production controller.
const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const html = fs.readFileSync(path.join(__dirname, '../web/index.html'), 'utf8');
const start = html.indexOf('function createNearbyController(');
assert.ok(start >= 0, 'production nearby controller exists');
const source = html.slice(start, html.indexOf('// ---------- nearby browser adapter', start));
test('movement keeps participant jobs while discovery stays nearby', () => {
  const jobs = [
    {id:'active',status:'accepted',helper:'helper',distance:30},
    {id:'recent',status:'done',helper:'helper',recent:true,distance:30},
    {id:'old',status:'done',helper:'helper',distance:30},
    {id:'far-open',status:'open',distance:30},
    {id:'near-open',status:'open',distance:1},
    {id:'other-job',status:'accepted',helper:'other',distance:30},
    {id:'market',kind:'sell',status:'accepted',helper:'helper',distance:30},
    {id:'hidden',status:'accepted',helper:'helper',hidden:true,distance:30},
  ].map(p => ({kind:'food',by:'owner',at:1,...p}));
  const ctx = vm.createContext({S:{me:{id:'helper'},posts:new Map(jobs.map(p=>[p.id,p]))},
    RADIUS:3,isBlocked:()=>false,distTo:p=>p.distance,expired:()=>false,recentDone:p=>!!p.recent});
  vm.runInContext(html.slice(html.indexOf('function visibleOthers('), html.indexOf('function myPosts(')), ctx);
  assert.deepEqual(Array.from(ctx.visibleOthers(), p=>p.id).sort(), ['active','near-open','recent']);
});
const tick = async () => { for (let i = 0; i < 10; i++) await new Promise(resolve => setImmediate(resolve)); };
const deferred = () => { let resolve, reject; const promise = new Promise((a, b) => { resolve = a; reject = b; }); return { promise, resolve, reject }; };
function fixture(extra = {}) {
  let now = 1800000000000, permission = 'granted', visible = true, id = 'alice', context = 'session-a';
  let nearby = { context, revision: 0, mode: 'auto', source: 'saved', area: 'Home', lat: 28, lng: 77, updatedAt: null };
  let serverNearby = { ...nearby };
  const saved = { area: 'Home', lat: 28, lng: 77 }, positions = [], writes = [], statuses = [], watchers = new Map(), timers = new Map();
  let seq = 0, cleared = 0, refreshes = 0, acceptCount = 0;
  const snapshot = () => ({ identity: id, visible, ...nearby, context });
  const dependencies = {
    snapshot, now: () => now, permission: async () => permission,
    position: () => { const p = deferred(); positions.push(p); return p.promise; },
    watch: (success, error) => { watchers.set(++seq, { success, error }); return seq; },
    unwatch: key => { watchers.delete(key); cleared++; },
    schedule: (fn, ms) => { timers.set(++seq, { fn, at: now + ms }); return seq; }, cancel: key => timers.delete(key),
    reverse: async () => ({ label: 'Current town' }),
    send: async body => { writes.push(body); serverNearby = { ...serverNearby, ...body, revision: serverNearby.revision + 1, source: body.lat === undefined ? 'saved' : body.mode === 'manual' ? 'manual' : 'gps', updatedAt: body.observedAt ?? null }; return { id, nearby: serverNearby }; },
    refresh: async () => { refreshes++; return { id, nearby: serverNearby }; },
    accept: me => { acceptCount++; nearby = { ...me.nearby }; },
    changed: state => statuses.push(state), distance: (a, b) => Math.hypot(a.lat - b.lat, a.lng - b.lng) * 111000,
    ...extra
  };
  const ctx = vm.createContext({ Math, Number, Promise });
  vm.runInContext(source, ctx);
  const c = ctx.createNearbyController(dependencies);
  return { c, positions, writes, statuses, watchers, timers, saved, dependencies,
    get nearby() { return nearby; }, get cleared() { return cleared; }, get refreshes() { return refreshes; }, get acceptCount() { return acceptCount; },
    setPermission(value) { permission = value; }, setVisible(value) { visible = value; }, setContext(value) { context = value; nearby = { ...nearby, context, revision: 0 }; }, setId(value) { id = value; },
    setNearby(value) { nearby = { ...nearby, ...value }; }, setServer(value) { serverNearby = { ...serverNearby, ...value }; }, advance(ms) { now += ms; },
    point(lat = 28.1, lng = 77.1, accuracyMeters = 15) { return { lat, lng, accuracyMeters, observedAt: now }; },
    watch(point) { for (const w of [...watchers.values()]) w.success(point); },
    async fireTimers() { const due = [...timers].filter(([, t]) => t.at <= now); for (const [key, t] of due) { timers.delete(key); t.fn(); } await tick(); }
  };
}
test('automatic checks never prompt for denied, unknown or unsupported permission', async () => {
  for (const state of ['denied', 'prompt', 'unsupported', 'unknown']) {
    const f = fixture(); f.setPermission(state); await f.c.sync(); await tick();
    assert.equal(f.positions.length, 0); assert.equal(f.watchers.size, 0); assert.equal(f.writes.length, 0);
  }
});
test('visible start and resume acquire fresh positions; hidden cancels watchers and old sample', async () => {
  const f = fixture(); await f.c.sync(); await tick(); assert.equal(f.positions.length, 1); assert.equal(f.watchers.size, 1);
  f.setVisible(false); await f.c.sync(); assert.equal(f.watchers.size, 0); assert.equal(f.timers.size, 0);
  f.positions[0].resolve(f.point()); await tick(); assert.equal(f.writes.length, 0);
  f.setVisible(true); await f.c.sync(); await tick(); assert.equal(f.positions.length, 2); assert.equal(f.watchers.size, 1);
});
test('movement filters jitter, throttles updates and renews a stationary point after five minutes', async () => {
  const f = fixture(); await f.c.sync(); await tick(); f.positions[0].resolve(f.point()); await tick(); assert.equal(f.writes.length, 1);
  f.advance(61000); f.watch(f.point(28.1001, 77.1)); await tick(); assert.equal(f.writes.length, 1);
  f.watch(f.point(28.11, 77.1)); await tick(); assert.equal(f.writes.length, 2);
  f.watch(f.point(28.12, 77.1)); await tick(); assert.equal(f.writes.length, 2);
  f.advance(301000); f.watch(f.point(28.11, 77.1)); await tick(); assert.equal(f.writes.length, 3);
});
test('movement must exceed combined uncertainty of two 200 metre samples', async () => {
  const f = fixture(); await f.c.sync(); await tick(); f.positions[0].resolve(f.point(28.1, 77.1, 200)); await tick();
  f.advance(61000); f.watch(f.point(28.1027, 77.1, 200)); await tick();
  assert.equal(f.writes.length, 1, '300 metre movement inside 400 metre uncertainty must wait');
  f.watch(f.point(28.10405, 77.1, 200)); await tick();
  assert.equal(f.writes.length, 2, '450 metre movement exceeds combined uncertainty');
});
test('invalid, inaccurate and old positions never reach geocoding or the server', async () => {
  let geocodes = 0; const f = fixture({ reverse: async () => { geocodes++; return null; } }); await f.c.sync();
  for (const point of [f.point(91), f.point(28, 181), f.point(28, 77, 900), { ...f.point(), observedAt: 1 }, f.point(NaN)]) f.watch(point);
  await tick(); assert.equal(f.writes.length, 0); assert.equal(geocodes, 0);
});
test('manual selection invalidates an already running reverse lookup', async () => {
  const reverse = deferred(), f = fixture({ reverse: () => reverse.promise }); await f.c.sync(); await tick();
  f.positions[0].resolve(f.point()); await tick();
  const manual = f.c.manual({ area: 'Work', lat: 28.6, lng: 77.6 });
  reverse.resolve({ label: 'Late GPS town' }); await manual; await tick();
  assert.equal(f.writes.length, 1); assert.equal(f.writes[0].mode, 'manual'); assert.equal(f.nearby.area, 'Work'); assert.equal(f.watchers.size, 0);
});
test('manual selection retries once after a previous GPS commit loses its response', async () => {
  const lost = deferred();
  const f = fixture({ send: async body => {
    f.writes.push(body);
    if (f.writes.length === 1) { f.setServer({ ...body, revision: 1, source: 'gps' }); return lost.promise; }
    if (body.revision === 0) throw Object.assign(new Error('changed'), { code: 'location_changed' });
    return { id: 'alice', nearby: { ...f.nearby, ...body, revision: 2, source: 'manual' } };
  } });
  await f.c.sync(); await tick(); f.positions[0].resolve(f.point()); await tick();
  const result = f.c.manual({ lat: 28.6, lng: 77.6, area: 'Chosen manual area' });
  lost.reject(Object.assign(new Error('response lost'), { code: 'unavailable' }));
  assert.equal(await result, true); await tick();
  assert.equal(f.writes.length, 3); assert.equal(f.writes[2].revision, 1);
  assert.equal(f.nearby.area, 'Chosen manual area'); assert.equal(f.nearby.mode, 'manual');
});
test('same account under a new login context rejects late GPS and late writes', async () => {
  const send = deferred(), f = fixture({ send: body => { f.writes.push(body); return send.promise; } });
  await f.c.sync(); await tick(); f.positions[0].resolve(f.point()); await tick(); assert.equal(f.writes.length, 1);
  f.setContext('new-session'); await f.c.sync(); send.resolve({ id: 'alice', nearby: { ...f.nearby, context: 'session-a', revision: 1, source: 'gps' } }); await tick();
  assert.equal(f.acceptCount, 0); assert.equal(f.nearby.context, 'new-session');
});
test('reverse lookup failure still saves the fresh point with a neutral label', async () => {
  const f = fixture({ reverse: async () => { throw new Error('offline'); } }); await f.c.sync(); await tick(); f.positions[0].resolve(f.point()); await tick();
  assert.equal(f.writes[0].area, 'Current area'); assert.equal(f.writes[0].lat, 28.1);
  assert.deepEqual(f.saved, { area: 'Home', lat: 28, lng: 77 });
});
test('revision conflicts refresh and retry with a new GPS sample, never the old coordinates', async () => {
  let attempts = 0; const f = fixture({ send: async body => { f.writes.push(body); if (++attempts === 1) { f.setServer({ revision: 7 }); throw Object.assign(new Error('changed'), { code: 'location_changed' }); } return { id: 'alice', nearby: { ...f.nearby, ...body, revision: 8, source: 'gps' } }; } });
  await f.c.sync(); await tick(); f.positions[0].resolve(f.point()); await tick(); assert.equal(f.refreshes, 1); assert.equal(f.writes.length, 1);
  f.advance(16000); await f.fireTimers(); assert.ok(f.positions.length >= 2); f.positions.at(-1).resolve(f.point(28.5, 77.5)); await tick();
  assert.equal(f.writes.length, 2); assert.equal(f.writes[1].revision, 7); assert.equal(f.writes[1].lat, 28.5);
});
test('network retry acquires a fresh sample and stops when the page is hidden', async () => {
  const f = fixture({ send: async body => { f.writes.push(body); throw Object.assign(new Error('offline'), { code: 'unavailable' }); } });
  await f.c.sync(); await tick(); f.positions[0].resolve(f.point()); await tick(); f.advance(16000); await f.fireTimers();
  assert.equal(f.writes.length, 1); assert.ok(f.positions.length >= 2);
  f.setVisible(false); await f.c.sync(); await tick(); f.positions.at(-1).resolve(f.point(28.5)); await tick(); assert.equal(f.writes.length, 1); assert.equal(f.timers.size, 0);
});
test('watch callbacks cannot bypass the scheduled network retry cadence', async () => {
  const f = fixture({ send: async body => { f.writes.push(body); throw Object.assign(new Error('offline'), { code: 'unavailable' }); } });
  await f.c.sync(); await tick(); f.positions[0].resolve(f.point()); await tick(); assert.equal(f.writes.length, 1);
  for (let i = 1; i < 10; i++) { f.watch(f.point(28.1 + i / 100)); await tick(); }
  assert.equal(f.writes.length, 1);
});
test('a fresh watcher fix recovers immediately after a transient GPS error', async () => {
  const f = fixture(); await f.c.sync(); await tick(); f.positions[0].resolve(f.point()); await tick();
  f.advance(61000);
  for (const w of f.watchers.values()) w.error({ code: 2 });
  f.watch(f.point(28.4, 77.4)); await tick();
  assert.equal(f.writes.length, 2); assert.equal(f.nearby.lat, 28.4);
});
test('a fresh stationary fix ends the checking status without another upload', async () => {
  const f = fixture(); await f.c.sync(); await tick(); f.positions[0].resolve(f.point()); await tick();
  f.advance(121000); await f.fireTimers(); f.positions.at(-1).resolve(f.point()); await tick();
  assert.equal(f.writes.length, 1); assert.equal(f.statuses.at(-1), 'current');
});
test('manual to automatic resets the previous GPS acknowledgement and reacquires at the same place', async () => {
  const f = fixture(); await f.c.sync(); await tick(); f.positions[0].resolve(f.point()); await tick();
  await f.c.manual({ lat: 28.5, lng: 77.5, area: 'Other area' }); await tick();
  await f.c.setMode('auto'); await tick();
  f.positions.at(-1).resolve(f.point()); await tick();
  assert.equal(f.writes.length, 4); assert.equal(f.writes.at(-1).mode, 'auto'); assert.equal(f.nearby.lat, 28.1);
});
test('explicit current-location action may request permission while automatic mode does not', async () => {
  const f = fixture(); f.setPermission('prompt'); await f.c.sync(); assert.equal(f.positions.length, 0);
  const request = f.c.useCurrent(); await tick(); assert.equal(f.positions.length, 1); f.positions[0].resolve(f.point()); await request; await tick(); assert.equal(f.writes.length, 1);
});
test('a stale feed cannot roll back an acknowledged nearby revision or saved profile', () => {
  const S = { me: { id: 'alice' }, nearby: { context: 'same-login', revision: 9 }, savedProfile: { area: 'Home', lat: 28, lng: 77 } };
  let persisted;
  const ctx = vm.createContext({ S, LS: { set: (_key, value) => { persisted = value; } },
    okId: value => typeof value === 'string', okLat: value => Number.isFinite(value) && Math.abs(value) <= 90,
    okLng: value => Number.isFinite(value) && Math.abs(value) <= 180, str: (value, n) => typeof value === 'string' ? value.slice(0, n) : '', okUpi: () => false });
  vm.runInContext(html.slice(html.indexOf('function acceptMe('), html.indexOf('let feedTimer')), ctx);
  const me = { id: 'alice', nick: 'Alice', area: 'Home', lat: 28, lng: 77, nearby: { context: 'same-login', revision: 10, mode: 'auto', source: 'gps', area: 'Work', lat: 28.5, lng: 77.5 } };
  assert.equal(ctx.acceptMe(me), true); assert.equal(S.me.area, 'Work'); assert.equal(S.savedProfile.area, 'Home'); assert.equal(persisted.area, 'Home');
  assert.equal(ctx.acceptMe({ ...me, area: 'Obsolete home', nearby: { ...me.nearby, revision: 9, area: 'Old GPS' } }), false);
  assert.equal(S.me.area, 'Work'); assert.equal(S.savedProfile.area, 'Home');
  assert.equal(ctx.acceptMe({ ...me, nearby: { ...me.nearby, context: 'old-login', revision: 99 } }), false);
  assert.equal(ctx.acceptMe({ ...me, id: 'bob' }), false);
});
test('a shared-cookie account or session replacement restarts once without server logout', () => {
  for (const replacement of [{ id: 'bob', nearby: { context: 'new-login', revision: 0 } }, { id: 'alice', nearby: { context: 'new-login', revision: 0 } }]) {
    const sourceStart = html.indexOf('let accountRestarting =');
    assert.ok(sourceStart >= 0, 'feed replacement guard exists');
    const S = { mode: 'live', me: { id: 'alice' }, nearby: { context: 'old-login', revision: 9 },
      posts: new Map([['private-order', {}]]), people: new Map([['private-person', {}]]), boards: new Map(), drops: new Map(), chat: {} };
    let reloads = 0, stops = 0, pushStops = 0, closes = 0;
    const ctx = vm.createContext({ S, authGeneration: 1, ws: { close() { closes++; } }, wsStop: false,
      nearbyController: { stop() { stops++; } }, resetPushSession() { pushStops++; }, closeSheet() {},
      clearTimeout() {}, location: { reload() { reloads++; } }, renderShell() {}, $: () => ({ innerHTML: '' }), okId: value => typeof value === 'string' });
    vm.runInContext(html.slice(sourceStart, html.indexOf('async function loadFeed()', sourceStart)), ctx);
    assert.equal(ctx.feedSessionChanged({ id: 'alice', nearby: { context: 'old-login', revision: 8 } }), false, 'stale revision is not a new login');
    assert.equal(ctx.feedSessionChanged(replacement), true);
    ctx.restartForSharedSession(); ctx.restartForSharedSession();
    assert.equal(reloads, 1); assert.equal(stops, 1); assert.equal(pushStops, 1); assert.equal(closes, 1);
    assert.equal(S.me.id, null); assert.equal(S.nearby, null); assert.equal(S.posts.size, 0); assert.equal(S.people.size, 0);
    assert.equal(ctx.authGeneration, 2); assert.equal(S.mode, 'loading');
  }
});
test('private nearby search skips history writes while normal place search preserves them', async () => {
  class Element {
    value = ''; isConnected = true; hidden = true; listeners = {};
    setAttribute() {} removeAttribute() {} addEventListener(type, fn) { this.listeners[type] = fn; }
  }
  for (const rememberSelection of [false, true]) {
    const input = new Element(), list = new Element(), writes = [], picks = [], timers = [];
    input.id = 'place'; input.parentElement = { appendChild() {} };
    const ctx = vm.createContext({ document: { activeElement: input, createElement: () => list },
      setTimeout: fn => { timers.push(fn); return timers.length; }, clearTimeout() {},
      geoSearch: async () => [{ n: 'Private chosen area', lat: 28.4, lng: 77.4 }], recentPlaces: () => [],
      rememberPlace: place => writes.push(place), toast() {}, km: () => 0, geoSession: () => 'sess-test', GEO_SRC: {}, ic: () => '', esc: String, fmtKm: String });
    vm.runInContext(html.slice(html.indexOf('const normQ ='), html.indexOf('const GEO_REV')) +
      html.slice(html.indexOf('function attachCombo('), html.indexOf('const WHEN =')), ctx);
    ctx.attachCombo(input, { near: () => null, showRecent: false, ...(rememberSelection ? {} : { rememberSelection: false }), onPick: place => picks.push(place) });
    input.value = 'Private'; input.listeners.input();
    for (const timer of timers) await timer(); await tick();
    input.listeners.keydown({ key: 'Enter', preventDefault() {} });
    assert.equal(picks.length, 1); assert.equal(writes.length, rememberSelection ? 1 : 0);
  }
});

function transport(fetch) {
  const start = html.indexOf('function createNearbyRequests(');
  assert.ok(start >= 0, 'nearby requests have owned cancellation and deadlines');
  const timers = new Map(); let next = 0;
  const ctx = vm.createContext({ AbortController });
  vm.runInContext(html.slice(start, html.indexOf('// ---------- nearby browser adapter', start)), ctx);
  const requests = ctx.createNearbyRequests({ fetch,
    schedule: (fn, delay) => { timers.set(++next, { fn, delay }); return next; }, cancel: id => timers.delete(id) });
  return { ...requests, timers, expire() { const pending = [...timers.values()]; timers.clear(); for (const t of pending) t.fn(); } };
}
test('a deadline covers a hung response body, then manual intent reconciles an ambiguous committed PUT', async () => {
  const body = deferred(); let serverRevision = 0, f; const calls = [];
  const requests = transport(async (url, options) => {
    calls.push({ url, options });
    const input = options.body ? JSON.parse(options.body) : null;
    const me = (nearby = {}) => ({ id: 'alice', nearby: { ...f.nearby, context: 'session-a', revision: serverRevision, ...nearby } });
    if (options.method === 'GET') return { ok: true, json: async () => me({ mode: 'auto', source: 'gps' }) };
    if (calls.length === 1) { serverRevision = 1; return { ok: true, json: () => body.promise }; }
    if (input.revision !== serverRevision) return { ok: false, status: 409, json: async () => ({ error: { code: 'location_changed' } }) };
    serverRevision++; return { ok: true, json: async () => me({ ...input, revision: serverRevision, source: 'manual' }) };
  });
  f = fixture({ send: input => requests.request('PUT', '/me/nearby', input), refresh: () => requests.request('GET', '/me'), cancelPending: requests.cancel });
  await f.c.sync(); await tick(); f.positions[0].resolve(f.point()); await tick();
  assert.equal(calls.length, 1); assert.equal(requests.timers.size, 1);
  requests.expire(); await tick(); assert.equal(calls[0].options.signal.aborted, true);
  assert.equal(await f.c.manual({ area: 'Manual after timeout', lat: 28.6, lng: 77.6 }), true);
  assert.equal(calls.length, 4); assert.equal(f.nearby.area, 'Manual after timeout');
  body.resolve({ id: 'alice', nearby: { context: 'session-a', revision: 1, mode: 'auto', area: 'Late GPS' } });
  await tick(); assert.equal(f.nearby.area, 'Manual after timeout'); assert.equal(requests.timers.size, 0);
});
test('manual and new-session changes abort a hung reverse request and release the serialized queue', async () => {
  for (const newSession of [false, true]) {
    const held = deferred(), calls = []; let f;
    const requests = transport(async (url, options) => {
      calls.push({ url, options });
      if (url.includes('/geo/')) return held.promise;
      const input = JSON.parse(options.body);
      return { ok: true, json: async () => ({ id: 'alice', nearby: { ...f.nearby, ...input, revision: input.revision + 1, source: 'manual' } }) };
    });
    f = fixture({ reverse: () => requests.request('GET', '/geo/reverse'), send: input => requests.request('PUT', '/me/nearby', input), cancelPending: requests.cancel });
    await f.c.sync(); await tick(); f.positions[0].resolve(f.point()); await tick(); assert.equal(calls.length, 1);
    if (newSession) { f.setContext('new-session'); await f.c.sync(); await tick(); }
    const result = await f.c.manual({ area: 'Selected after cancel', lat: 28.6, lng: 77.6 });
    assert.equal(result, true); assert.equal(calls[0].options.signal.aborted, true);
    assert.equal(f.nearby.area, 'Selected after cancel'); assert.equal(requests.timers.size, 0);
  }
});
test('hiding the page also cancels a manual request with automatic tracking already stopped', async () => {
  const held = deferred(); let signal;
  const requests = transport(async (_url, options) => { signal = options.signal; return { ok: true, json: () => held.promise }; });
  const f = fixture({ send: input => requests.request('PUT', '/me/nearby', input), cancelPending: requests.cancel });
  await f.c.sync(); await tick();
  const result = f.c.manual({ area: 'Manual area', lat: 28.6, lng: 77.6 }); await tick();
  f.setVisible(false); await f.c.sync();
  assert.equal(signal.aborted, true); assert.equal(await result, false); assert.equal(requests.timers.size, 0);
});
test('cancelling conflict refresh cannot report an old retry over a new manual intent', async () => {
  const held = deferred(); const requests = transport(() => held.promise); let f;
  f = fixture({
    send: async body => {
      if (body.mode === 'auto') throw Object.assign(new Error('changed'), { code: 'location_changed' });
      return { id: 'alice', nearby: { ...f.nearby, ...body, revision: 1, source: 'manual' } };
    }, refresh: () => requests.request('GET', '/me'), cancelPending: requests.cancel
  });
  await f.c.sync(); await tick(); f.positions[0].resolve(f.point()); await tick();
  assert.equal(requests.timers.size, 1);
  const marker = f.statuses.length;
  assert.equal(await f.c.manual({ area: 'New manual intent', lat: 28.6, lng: 77.6 }), true);
  assert.equal(f.statuses.slice(marker).includes('retrying'), false); assert.equal(requests.timers.size, 0);
});
