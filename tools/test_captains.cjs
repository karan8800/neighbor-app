'use strict';
// Captains (delivery partners, PR 1): the pure text/state rules the Start list, the Captain screen and the admin
// card share, run against the website's actual helper code (the "account helpers" block of web/index.html).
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
  vm.runInContext(html.slice(start, end) + ';this.out={CAPTAIN_VEHICLES,captainVehicleLabel,captainStatusText,captainOnlineText,captainCardState,captainAgeText,captainAdminRowText,captainApplyHTML,startCards,accountRows};', ctx);
  return ctx.out;
}
const plain = v => JSON.parse(JSON.stringify(v));
const H = 3600000, NOW = 1_800_000_000_000;

test('vehicles: the four the server accepts, with plain labels; anything else has no label', () => {
  const { CAPTAIN_VEHICLES, captainVehicleLabel } = helpers();
  assert.deepEqual(plain(CAPTAIN_VEHICLES), [['bike', 'Bike'], ['scooter', 'Scooter'], ['cycle', 'Cycle'], ['walk', 'On foot']]);
  assert.equal(captainVehicleLabel('bike'), 'Bike');
  assert.equal(captainVehicleLabel('walk'), 'On foot');
  for (const bad of ['car', 'Bike', '', null, undefined, 0, {}, 'constructor', '__proto__']) assert.equal(captainVehicleLabel(bad), '', String(bad));
});

test('status and online texts are the same words the server, Android and the admin use', () => {
  const { captainStatusText, captainOnlineText } = helpers();
  assert.equal(captainStatusText({ status: 'pending' }), 'Pending');
  assert.equal(captainStatusText({ status: 'approved' }), 'Approved');
  assert.equal(captainStatusText({ status: 'suspended' }), 'Suspended');
  for (const bad of [{ status: 'active' }, {}, null, undefined, 'approved', { status: 'constructor' }]) assert.equal(captainStatusText(bad), '', JSON.stringify(bad));
  assert.equal(captainOnlineText(true), "You're online · getting deliveries near you");
  for (const off of [false, undefined, null, 'true', 1]) assert.equal(captainOnlineText(off), "You're offline", String(off));
});

test('"Deliver & Earn" card state follows GET /v1/me/accounts start: apply, pending, or hidden once a captain (or on an old server)', () => {
  const { captainCardState, startCards } = helpers();
  assert.equal(captainCardState([{ mode: 'captain', available: true, pending: false }]), 'apply');
  assert.equal(captainCardState([{ mode: 'captain', available: false, pending: true }]), 'pending');
  assert.equal(captainCardState([{ mode: 'captain', available: false, pending: false }]), 'hidden', 'already approved or suspended');
  assert.equal(captainCardState([{ mode: 'captain', available: true, pending: true }]), 'pending', 'pending wins when a server says both');
  for (const bad of [[], null, undefined, [{ mode: 'shop', available: true }], [{ mode: 'captain', available: 'yes' }], [null], 'captain', [{ mode: 'captain', soon: true }]])
    assert.equal(captainCardState(bad), 'hidden', JSON.stringify(bad));
  // the card itself: tappable to apply, a disabled "Application pending", or not listed at all
  const apply = plain(startCards([{ mode: 'captain', available: true }], false)).find(c => c.mode === 'captain');
  assert.deepEqual([apply.title, apply.text, apply.enabled, apply.pending, apply.soon], ['Deliver & Earn', 'Deliver orders from nearby shops and earn per drop.', true, false, false]);
  const pending = plain(startCards([{ mode: 'captain', available: false, pending: true }], false)).find(c => c.mode === 'captain');
  assert.deepEqual([pending.title, pending.text, pending.enabled, pending.pending], ['Deliver & Earn', 'Application pending', false, true]);
  assert.equal(plain(startCards([{ mode: 'captain', available: false }], false)).some(c => c.mode === 'captain'), false, 'an approved captain switches from the accounts sheet instead');
  assert.deepEqual(plain(startCards([{ mode: 'shop', available: true }], false)).map(c => c.mode), ['shop', 'kitchen'], 'old servers without a captain offer');
});

test('accounts sheet rows: the captain row carries its number, suspended flag and online flag; pending captains have no row', () => {
  const { accountRows } = helpers();
  const res = { mode: 'customer', accounts: [{ mode: 'customer', name: 'Ravi', ready: true }, { mode: 'captain', name: 'Captain CPT-1001', id: 'CPT-1001', ready: true, status: 'approved', online: true }] };
  const rows = plain(accountRows(res, 'captain'));
  assert.deepEqual(rows.map(r => [r.mode, r.name, r.label, r.current, r.ready, r.suspended, r.online]),
    [['customer', 'Ravi', 'Customer', false, true, false, false], ['captain', 'Captain CPT-1001', 'Captain', true, true, false, true]]);
  const sus = plain(accountRows({ accounts: [{ mode: 'captain', name: 'Captain CPT-1001', ready: false, status: 'suspended', online: false }] }, 'customer'));
  assert.deepEqual(sus.map(r => [r.mode, r.ready, r.suspended, r.online]), [['customer', true, false, false], ['captain', false, true, false]]);
  assert.equal(plain(accountRows({ accounts: [{ mode: 'captain', name: '' }] }, 'customer'))[1].name, 'Captain', 'a missing name still reads sensibly');
});

test('relative age and the admin row text: "Ravi · HSR Layout · Bike · applied 2 h ago"', () => {
  const { captainAgeText, captainAdminRowText } = helpers();
  assert.equal(captainAgeText(NOW - 10000, NOW), 'just now');
  assert.equal(captainAgeText(NOW - 5 * 60000, NOW), '5 min ago');
  assert.equal(captainAgeText(NOW - 2 * H, NOW), '2 h ago');
  assert.equal(captainAgeText(NOW - 24 * H, NOW), '1 day ago');
  assert.equal(captainAgeText(NOW - 72 * H, NOW), '3 days ago');
  assert.equal(captainAgeText(NOW + 60000, NOW), 'just now', 'a clock ahead of the phone never shows a negative age');
  for (const bad of [0, -1, NaN, '', null, undefined, 'yesterday']) assert.equal(captainAgeText(bad, NOW), '', String(bad));
  const c = { id: 'u1', nick: 'Ravi', area: 'HSR Layout', number: '', status: 'pending', vehicle: 'bike', note: 'Evenings only', online: false, strikes: 0, appliedAt: NOW - 2 * H, approvedAt: null, lastSeen: null };
  assert.equal(captainAdminRowText(c, NOW), 'Ravi · HSR Layout · Bike · applied 2 h ago');
  assert.equal(captainAdminRowText({ ...c, area: '', vehicle: 'walk' }, NOW), 'Ravi · On foot · applied 2 h ago');
  assert.equal(captainAdminRowText({ ...c, nick: '  ', vehicle: 'car', appliedAt: null }, NOW), 'New user · HSR Layout');
  assert.equal(captainAdminRowText({ ...c, nick: 'x'.repeat(50) }, NOW).split(' · ')[0].length, 30, 'long names are cut');
  for (const bad of [null, undefined, 'Ravi', 42]) assert.equal(captainAdminRowText(bad, NOW), '', String(bad));
});

test('the apply sheet offers all four vehicles as a radio group, an optional note (200 chars) and an Apply button', () => {
  const { captainApplyHTML } = helpers();
  const h = captainApplyHTML();
  assert.ok(h.includes('Deliver orders from nearby shops and earn per drop.'));
  for (const [v, l] of [['bike', 'Bike'], ['scooter', 'Scooter'], ['cycle', 'Cycle'], ['walk', 'On foot']])
    assert.ok(h.includes(`data-v="${v}" aria-checked="${v === 'bike'}" aria-pressed="${v === 'bike'}">${l}</button>`), v);
  assert.equal((h.match(/role="radio"/g) || []).length, 4);
  assert.equal((h.match(/aria-checked="true"/g) || []).length, 1, 'exactly one vehicle is chosen');
  assert.ok(h.includes('id="capNote" maxlength="200" placeholder="Evenings only, HSR Layout…"'));
  assert.ok(h.includes('data-act="cap-apply-send">Apply</button>'));
  // a remembered vehicle is pre-selected; an unknown one falls back to bike
  assert.ok(captainApplyHTML('walk').includes('data-v="walk" aria-checked="true"'));
  assert.ok(captainApplyHTML('car').includes('data-v="bike" aria-checked="true"'));
  assert.ok(!/<script|onclick=/i.test(h), 'static markup only');
});
