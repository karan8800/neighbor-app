'use strict';
// The restaurant's own page (web/partner.html), run against the real helper code.
const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const html = fs.readFileSync(path.join(__dirname, '../web/partner.html'), 'utf8');
const NAMES = ['P_TABS', 'P_STATUS', 'P_RIDER', 'P_REJECT_REASONS', 'P_REEL_STATUS', 'P_REEL_MAX_BYTES', 'pReelStatus', 'pReelSource', 'pReelSeconds', 'pReelBytes', 'pReelPerfHint', 'pReelFileError', 'pMp4MvhdMs', 'pEsc', 'pInr', 'pPaise', 'pStatus', 'pStatusTone', 'pRider', 'pUploadId', 'pPhoto', 'pDay', 'pRange',
  'pRangeError', 'pTime', 'pDate', 'pLeft', 'pActions', 'pDishError', 'pPhoneError', 'pPinError', 'pNewIds', 'pError', 'pAccount'];
function helpers() {
  const from = '// ---------- partner helpers ----------', to = '// ---------- end partner helpers ----------';
  const start = html.indexOf(from), end = html.indexOf(to, start);
  assert.ok(start >= 0 && end > start, 'helpers are a separately testable block');
  const ctx = vm.createContext({});
  vm.runInContext(html.slice(start, end) + `;this.out={${NAMES.join(',')}};`, ctx);
  return ctx.out;
}
const IST = (y, m, d, h = 12) => Date.UTC(y, m - 1, d, h) - 19800000; // a clock time in India

test('partner page is standalone, private and loads nothing from outside', () => {
  assert.match(html, /<title>NeighborDoor Partner<\/title>/);
  assert.match(html, /<meta name="robots" content="noindex">/);
  assert.ok(!/<(script|link|img|iframe)[^>]+(src|href)=["']?(https?:)?\/\//i.test(html), 'no external resources');
  assert.ok(!/@import|url\(/i.test(html), 'no CSS that loads anything');
  assert.ok(!/<iframe|<link/i.test(html), 'no frames or linked files');
  assert.match(html, /credentials: "same-origin"/);
  assert.match(html, /"X-Requested-With": "neighbor"/);
  assert.ok(!/localStorage|sessionStorage|document\.cookie/.test(html), 'nothing is kept in the browser');
  assert.ok(!/\beval\(|new Function/.test(html));
});
test('the menu of the page is the Owner\'s wireframe', () => {
  const h = helpers();
  assert.deepEqual(Array.from(h.P_TABS, t => t[1]), ['Home', 'Order History', 'Earnings', 'Menu', 'Profile', 'Reels Promotion', 'Help Centre']);
  assert.match(html, />Logout</);
  assert.match(html, /Live Order/);
});
test('text from the server is escaped before it goes on the page', () => {
  const h = helpers();
  assert.equal(h.pEsc(`<img src=x onerror="a('b')">&`), '&lt;img src=x onerror=&quot;a(&#39;b&#39;)&quot;&gt;&amp;');
  assert.equal(h.pEsc(null), '');
  assert.equal(h.pEsc(0), '0');
});
test('a picture address is made only from a real upload id', () => {
  const h = helpers();
  const id = 'abcdefghijklmnopqrstuvwxyz234567';
  assert.equal(h.pPhoto(id), '/v1/uploads/' + id);
  for (const bad of ['', null, 'x" onerror="alert(1)', '../admin', 'https://evil.example/a.png', id + '?k=1', id.toUpperCase()]) assert.equal(h.pPhoto(bad), '', String(bad));
});
test('rupees: paise in, rupees typed by the restaurant back to paise', () => {
  const h = helpers();
  assert.equal(h.pInr(15109), '₹151.09');
  assert.equal(h.pInr(18900), '₹189');
  assert.equal(h.pInr(12345600), '₹1,23,456');
  assert.equal(h.pInr(-5050), '-₹50.50');
  assert.equal(h.pInr(undefined), '₹0');
  assert.equal(h.pPaise('189'), 18900);
  assert.equal(h.pPaise(' ₹ 1,200.5 '), 120050);
  for (const bad of ['', 'abc', '-5', '1.234', '1e3', '9999999', null]) assert.equal(h.pPaise(bad), null, String(bad));
});
test('every order and rider status the server sends has plain words', () => {
  const h = helpers();
  for (const s of ['placed', 'accepted', 'ready', 'picked_up', 'arrived', 'delivered', 'rejected', 'missed', 'cancelled', 'not_found', 'refused', 'failed']) {
    assert.ok(h.P_STATUS[s], s);
    assert.ok(!h.pStatus(s).includes('_'), s);
  }
  assert.equal(h.pStatus('brand_new'), 'Unknown');
  assert.equal(h.pStatusTone('delivered'), 'good');
  assert.equal(h.pStatusTone('placed'), 'bad');
  assert.equal(h.pStatusTone('accepted'), 'warn');
  for (const s of ['searching', 'assigned', 'at_restaurant', 'picked_up', 'at_door']) assert.ok(h.P_RIDER[s], s);
  assert.equal(h.pRider(null), 'No rider yet');
  assert.equal(h.pRider({ status: 'assigned', rider: 'Ravi' }), 'Rider is coming · Ravi');
});
test('what the kitchen can do with an order', () => {
  const h = helpers();
  const acts = o => Array.from(h.pActions(o));
  assert.deepEqual(acts({ status: 'placed' }), ['accept', 'unavailable', 'reject']);
  assert.deepEqual(acts({ status: 'placed', holdUntil: '2026-12-22T10:00:00Z' }), ['wait'], 'while the customer chooses nothing can be done');
  assert.deepEqual(acts({ status: 'accepted', extendedMin: 0 }), ['ready', 'extend', 'cancel']);
  assert.deepEqual(acts({ status: 'accepted', extendedMin: 5 }), ['ready', 'cancel'], 'more time only once');
  assert.deepEqual(acts({ status: 'ready' }), ['pickup', 'cancel']);
  for (const s of ['picked_up', 'arrived', 'delivered', 'cancelled']) assert.deepEqual(acts({ status: s }), [], s);
  assert.deepEqual(acts(null), []);
});
test('days are counted in India', () => {
  const h = helpers();
  assert.equal(h.pDay(IST(2026, 12, 22, 0)), '2026-12-22', 'just after midnight in India is already the new day');
  assert.equal(h.pDay(IST(2026, 12, 22, 23)), '2026-12-22');
  const now = IST(2026, 12, 22);
  assert.deepEqual({ ...h.pRange('today', now) }, { from: '2026-12-22', to: '2026-12-22' });
  assert.deepEqual({ ...h.pRange('yesterday', now) }, { from: '2026-12-21', to: '2026-12-21' });
  assert.deepEqual({ ...h.pRange('week', now) }, { from: '2026-12-16', to: '2026-12-22' });
  assert.deepEqual({ ...h.pRange('month', now) }, { from: '2026-12-01', to: '2026-12-22' });
  assert.deepEqual({ ...h.pRange('week', IST(2027, 1, 2)) }, { from: '2026-12-27', to: '2027-01-02' });
  assert.equal(h.pRangeError('2026-12-01', '2026-12-22'), '');
  assert.ok(h.pRangeError('2026-12-22', '2026-12-01'));
  assert.ok(h.pRangeError('', '2026-12-01'));
  assert.equal(h.pRangeError('2026-10-01', '2026-12-31'), '', '92 days is the longest report');
  assert.ok(h.pRangeError('2026-09-30', '2026-12-31'));
});
test('the countdown on a new order', () => {
  const h = helpers();
  const now = Date.parse('2026-12-22T10:00:00Z');
  assert.equal(h.pLeft('2026-12-22T10:04:05Z', now), '4:05');
  assert.equal(h.pLeft('2026-12-22T09:59:00Z', now), '0:00');
  assert.equal(h.pLeft(null, now), '');
});
test('a dish is checked before it is sent', () => {
  const h = helpers();
  const good = { categoryId: 'c1', name: 'Paneer Butter Masala', pricePaise: 18900, portion: '300 g · serves 1', photos: [] };
  assert.equal(h.pDishError(good), '');
  assert.ok(h.pDishError({ ...good, categoryId: '' }));
  assert.ok(h.pDishError({ ...good, name: '  ' }));
  assert.ok(h.pDishError({ ...good, pricePaise: null }));
  assert.ok(h.pDishError({ ...good, pricePaise: 50 }));
  assert.ok(h.pDishError({ ...good, pricePaise: 5000001 }));
  assert.ok(h.pDishError({ ...good, portion: '' }));
  assert.ok(h.pDishError({ ...good, photos: [1, 2, 3, 4, 5, 6, 7] }));
});
test('login fields', () => {
  const h = helpers();
  assert.equal(h.pPhoneError('9876500061'), '');
  assert.equal(h.pPhoneError('+91 98765 00061'), '');
  for (const bad of ['', '12345', '1234567890', '98765000611']) assert.ok(h.pPhoneError(bad), bad);
  assert.equal(h.pPinError('4826'), '');
  for (const bad of ['', '123', '123456789', 'abcd']) assert.ok(h.pPinError(bad), bad);
});
test('only an order not seen before rings as new', () => {
  const h = helpers();
  assert.deepEqual(Array.from(h.pNewIds(['a'], [{ id: 'a' }, { id: 'b' }])), ['b']);
  assert.deepEqual(Array.from(h.pNewIds([], null)), []);
});
test('errors: the server\'s own words, or a friendly line', () => {
  const h = helpers();
  assert.equal(h.pError(409, { error: { code: 'otp_wrong', message: 'That code is not right.' } }).message, 'That code is not right.');
  assert.equal(h.pError(401, null).code, 'unauthorized');
  assert.match(h.pError(0, null).message, /connection/);
  assert.match(h.pError(400, {}).message, /try again/);
});
test('login: a way in when no SMS code comes', () => {
  assert.match(html, /<a href="\/">Log in on the NeighborDoor website<\/a>/);
  assert.match(html, /r\.devAdmin/, 'a team number is told its code is not sent by SMS');
});
test('the page says who is logged in without showing the whole number', () => {
  const h = helpers();
  assert.equal(h.pAccount({ nick: 'Karan', phone: '+919818682211', email: 'k@gmail.com' }), 'Karan · +91 98••••2211');
  assert.equal(h.pAccount({ nick: '', email: 'chef.sharma@gmail.com' }), 'c•••@gmail.com');
  assert.equal(h.pAccount(null), 'an account without a name');
  assert.match(html, /You are logged in as/);
});
test('reels upload helpers validate MP4 files, duration boxes, statuses, and storage upload headers', () => {
  const h = helpers();
  assert.deepEqual(Array.from(h.pReelStatus('review')), ['In review', 'warn']);
  assert.deepEqual(Array.from(h.pReelStatus('live')), ['Live', 'good']);
  assert.deepEqual(Array.from(h.pReelStatus('rejected')), ['Rejected', 'bad']);
  assert.deepEqual(Array.from(h.pReelStatus('uploading')), ['Uploading', 'warn']);
  assert.deepEqual(Array.from(h.pReelSource('restaurant')), ['Kitchen promo', 'info']);
  assert.deepEqual(Array.from(h.pReelSource('customer')), ['Verified order', 'good']);
  assert.equal(h.pReelSeconds(18400), '18 s');
  assert.equal(h.pReelBytes(512 * 1024), '512 KB');
  assert.equal(h.pReelBytes(12.5 * 1024 * 1024), '12.5 MB');
  assert.equal(h.pReelPerfHint(4 * 1024 * 1024, true), '');
  assert.match(h.pReelPerfHint(15 * 1024 * 1024, true), /15\.0 MB/);
  assert.match(h.pReelPerfHint(4 * 1024 * 1024, false), /index is at the end/);
  assert.match(h.pReelPerfHint(18 * 1024 * 1024, false), /720p H\.264/);

  assert.ok(h.pReelFileError(null));
  assert.ok(h.pReelFileError({ type: 'video/quicktime', name: 'clip.mov', size: 1024 }));
  assert.ok(h.pReelFileError({ type: 'video/mp4', name: 'empty.mp4', size: 0 }));
  assert.ok(h.pReelFileError({ type: 'video/mp4', name: 'huge.mp4', size: h.P_REEL_MAX_BYTES + 1 }));
  assert.equal(h.pReelFileError({ type: '', name: 'clip.MP4', size: 2048 }), '');
  assert.ok(h.pReelFileError({ type: 'video/mp4', name: 'short.mp4', size: 2048 }, 2000));
  assert.ok(h.pReelFileError({ type: 'video/mp4', name: 'long.mp4', size: 2048 }, 31000));
  assert.equal(h.pReelFileError({ type: 'video/mp4', name: 'good.mp4', size: 2048 }, 30000), '');

  const mvhdV0 = new Uint8Array(36);
  const dv0 = new DataView(mvhdV0.buffer);
  dv0.setUint32(0, 36);
  mvhdV0.set([0x6d, 0x76, 0x68, 0x64], 4); // "mvhd"
  dv0.setUint8(8, 0); // version 0
  dv0.setUint32(20, 1000); // timescale
  dv0.setUint32(24, 18500); // duration
  assert.equal(h.pMp4MvhdMs(mvhdV0), 18500);

  const mvhdV1 = new Uint8Array(48);
  const dv1 = new DataView(mvhdV1.buffer);
  dv1.setUint32(0, 48);
  mvhdV1.set([0x6d, 0x76, 0x68, 0x64], 4);
  dv1.setUint8(8, 1); // version 1
  dv1.setUint32(28, 600); // timescale
  dv1.setUint32(36, 12000); // low 32 bits of duration = 20 s
  assert.equal(h.pMp4MvhdMs(mvhdV1), 20000);
  assert.equal(h.pMp4MvhdMs(new Uint8Array(12)), null);

  assert.match(html, /xhr\.setRequestHeader\("Content-Type"/);
  assert.ok(!/xhr\.setRequestHeader\("Content-Length"/i.test(html), 'browser forbids setting Content-Length');
  assert.ok(!/xhr\.setRequestHeader\("X-Requested-With"/i.test(html), 'do not send app header to R2 presigned PUT');
  assert.ok(!/Posting from this page is coming soon/.test(html));
});
