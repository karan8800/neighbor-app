// Regression tests against the website's actual place-search and coordinate code.
const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const html = fs.readFileSync(path.join(__dirname, '../web/index.html'), 'utf8');
const piece = (start, end) => html.slice(html.indexOf(start), html.indexOf(end, html.indexOf(start)));
class Element {
  value = ''; hidden = true; innerHTML = ''; isConnected = true; listeners = {}; attrs = {};
  setAttribute(k, v) { this.attrs[k] = v; }
  removeAttribute(k) { delete this.attrs[k]; }
  addEventListener(k, f) { this.listeners[k] = f; }
  fire(k, e = {}) { this.listeners[k]?.(e); }
}
const tick = () => new Promise(resolve => setImmediate(resolve));
function combo() {
  const input = new Element(), list = new Element(), timers = new Map(), pending = [];
  let timerId = 0;
  input.id = 'search';
  input.parentElement = { appendChild() {} };
  const ctx = vm.createContext({
    document: { activeElement: input, createElement: () => list },
    setTimeout: fn => { timers.set(++timerId, fn); return timerId; },
    clearTimeout: id => timers.delete(id),
    geoSearch: q => new Promise(resolve => pending.push({ q, resolve })),
    recentPlaces: () => [], rememberPlace() {}, toast() {}, km: () => 0,
    ic: () => '', esc: String, fmtKm: String
  });
  vm.runInContext(piece('const normQ =', 'const GEO_REV') + piece('function attachCombo(', 'const WHEN ='), ctx);
  const controls = ctx.attachCombo(input, { near: () => null, onPick() {} });
  return { input, list, pending, controls,
    type(q) { input.value = q; input.fire('input'); },
    runTimers() { const all = [...timers.values()]; timers.clear(); all.forEach(f => f()); }
  };
}
test('coordinate paste rejects absent, whitespace and non-numeric components', () => {
  const ctx = vm.createContext({ okLat: n => Number.isFinite(n) && Math.abs(n) <= 90, okLng: n => Number.isFinite(n) && Math.abs(n) <= 180 });
  vm.runInContext(piece('function parsePin(', '// ---------- real map'), ctx);
  for (const raw of [',77', '28,', ' , ', '28,Infinity', '91,77', '28,181', '28,77,1', '0x20,77']) assert.equal(ctx.parsePin(raw), null, raw);
  assert.equal(JSON.stringify(ctx.parsePin(' -28.12345, +77.54321 ')), '{"lat":-28.12345,"lng":77.54321}');
  assert.equal(JSON.stringify(ctx.parsePin('0,0')), '{"lat":0,"lng":0}');
});
test('Hindi place names start a search', () => {
  const c = combo(); c.type('दिल्ली'); c.runTimers();
  assert.equal(c.pending[0]?.q, 'दिल्ली');
});
test('editing a query immediately removes older selectable search results', async () => {
  const c = combo(); c.type('Old'); c.runTimers();
  c.pending[0].resolve([{ n: 'Old result', lat: 28, lng: 77 }]); await tick();
  assert.match(c.list.innerHTML, /Old result/);
  c.type('New');
  assert.doesNotMatch(c.list.innerHTML, /Old result/);
});
test('clearing query invalidates its in-flight response', async () => {
  const c = combo(); c.type('Old'); c.runTimers(); c.type('');
  c.pending[0].resolve([{ n: 'Late old result', lat: 28, lng: 77 }]); await tick();
  c.type('New');
  assert.doesNotMatch(c.list.innerHTML, /Late old result/);
});
test('closing or removing a search prevents late responses reopening it', async () => {
  const c = combo(); c.type('Old'); c.runTimers(); c.controls.close();
  c.pending[0].resolve([{ n: 'Late result', lat: 28, lng: 77 }]); await tick();
  assert.equal(c.list.hidden, true);
  c.type('New'); c.runTimers(); c.input.isConnected = false;
  c.pending[1].resolve([{ n: 'Detached result', lat: 28, lng: 77 }]); await tick();
  assert.doesNotMatch(c.list.innerHTML, /Detached result/);
});

// Exercise the production picker closure without requiring a real map provider.
async function picker(options, reverse = async () => null) {
  const elements = new Map(), timers = new Map(), results = [];
  let timerId = 0, dispose;
  const element = id => {
    if (!elements.has(id)) elements.set(id, Object.assign(new Element(), { focus() {} }));
    return elements.get(id);
  };
  const ctx = vm.createContext({
    $: element, haveLoc: () => false, okLat: n => Number.isFinite(n) && Math.abs(n) <= 90,
    okLng: n => Number.isFinite(n) && Math.abs(n) <= 180,
    showSheet(source, cleanup) { dispose = cleanup; element('#ppName').value = /id="ppName"[^>]*value="([^"]*)"/.exec(source)?.[1] || ''; },
    closeSheet() { dispose?.(); }, loadLeaflet: async () => { throw new Error('offline'); },
    attachCombo: () => ({ close() {} }), geoReverse: reverse, toast() {}, esc: String,
    str: (value, limit) => typeof value === 'string' ? value.trim().slice(0, limit) : '',
    ic: () => '', km: () => 0, fmtKm: String,
    setTimeout: fn => { timers.set(++timerId, fn); return timerId; },
    clearTimeout: id => timers.delete(id)
  });
  vm.runInContext(piece('function parsePin(', '// ---------- real map') +
    piece('function pinPicker(', '// Reads the landmark'), ctx);
  ctx.pinPicker(options, value => results.push(value));
  await tick(); // map failure starts the normal reverse-lookup fallback
  return { element, results,
    async runTimers() { const all = [...timers.values()]; timers.clear(); all.forEach(fn => fn()); await tick(); },
    close() { dispose?.(); }
  };
}

test('existing destination name survives initial lookup failure and can be confirmed', async () => {
  const p = await picker({ start: { lat: 28.5, lng: 77.4 }, name: 'Saved station gate', needName: true });
  await p.runTimers();
  assert.equal(p.element('#ppName').value, 'Saved station gate');
  p.element('#ppDone').fire('click');
  assert.equal(p.results[0]?.name, 'Saved station gate');
  assert.equal(p.results[0]?.lat, 28.5);
  assert.equal(p.results[0]?.full, '');
});

test('an automatic reverse-lookup name still clears immediately on a new selection', async () => {
  let result = { n: 'Automatic gate', label: 'Automatic gate' };
  const p = await picker({ start: { lat: 28.5, lng: 77.4 }, name: '   ', needName: true }, async () => result);
  await p.runTimers();
  assert.equal(p.element('#ppName').value, 'Automatic gate');
  result = null;
  const input = p.element('#ppPaste'); input.value = '28.6,77.5'; input.fire('change', { target: input });
  assert.equal(p.element('#ppName').value, '');
  await p.runTimers();
  p.element('#ppDone').fire('click');
  assert.equal(p.results.length, 0);
  p.close();
});
