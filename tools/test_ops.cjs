'use strict';
// The staff food desk page (web/ops.html), run against the real helper code.
const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const html = fs.readFileSync(path.join(__dirname, '../web/ops.html'), 'utf8');
const NAMES = ['OPS_TABS', 'OPS_STATUS', 'OPS_FLAGS', 'OPS_ACTIONS', 'opsEsc', 'opsInr', 'opsPaise', 'opsStatus', 'opsStatusTone', 'opsFlag', 'opsRole', 'opsCan', 'opsTabs',
  'opsOrderFromHash', 'opsAgo', 'opsTime', 'opsRefundPlan', 'opsError', 'opsVideoLink', 'opsSeconds', 'opsReelSourceBadge', 'opsPayoutToast', 'OPS_REEL_VIEWS', 'OPS_REEL_ACTIONS',
  'OPS_REST_STATUS', 'opsRestMoves', 'opsLatLng', 'opsRestaurantBody', 'opsWho',
  'OPS_BANNER_BADGES', 'OPS_BANNER_ACTIONS', 'OPS_BANNER_STATUS', 'opsUploadId', 'opsBannerPhoto', 'opsBannerUrlOk', 'opsBannerCtr', 'opsBannerBody'];
function helpers() {
  const from = '// ---------- ops helpers ----------', to = '// ---------- end ops helpers ----------';
  const start = html.indexOf(from), end = html.indexOf(to, start);
  assert.ok(start >= 0 && end > start, 'helpers are a separately testable block');
  const ctx = vm.createContext({ URL });
  vm.runInContext(html.slice(start, end) + `;this.out={${NAMES.join(',')}};`, ctx);
  return ctx.out;
}

test('food desk page is standalone, private and loads nothing from outside', () => {
  assert.match(html, /<title>NeighborDoor Food desk<\/title>/);
  assert.match(html, /<meta name="robots" content="noindex">/);
  assert.ok(!/<(script|link|img|iframe)[^>]+(src|href)=["']?(https?:)?\/\//i.test(html), 'no external resources');
  const style = (html.match(/<style>([\s\S]*?)<\/style>/i) || ['', ''])[1];
  assert.ok(!/@import|url\(/i.test(style), 'no CSS that loads anything');
  assert.ok(!/<iframe|<link/i.test(html), 'the page policy allows no frames or linked files');
  for (const tag of html.match(/<img\b[^>]*>/gi) || []) {
    assert.match(tag, /\bsrc="\$\{(img|opsBannerPhoto\(id\))\}"/, 'only validated same-origin banner images: ' + tag);
  }
  assert.match(html, /credentials: "same-origin"/);
  assert.match(html, /"X-Requested-With": "neighbor"/);
  assert.ok(!/localStorage|sessionStorage|document\.cookie/.test(html), 'nothing about customers is kept in the browser');
});
test('text from the server is escaped before it goes on the page', () => {
  const h = helpers();
  assert.equal(h.opsEsc(`<img src=x onerror="a('b')">&`), '&lt;img src=x onerror=&quot;a(&#39;b&#39;)&quot;&gt;&amp;');
  assert.equal(h.opsEsc(null), '');
  assert.equal(h.opsEsc(0), '0');
});
test('rupees: paise in, rupees typed by staff back to paise', () => {
  const h = helpers();
  assert.equal(h.opsInr(24143), '₹241.43');
  assert.equal(h.opsInr(30000), '₹300');
  assert.equal(h.opsInr(12345678), '₹1,23,456.78');
  assert.equal(h.opsInr(-5050), '−₹50.50');
  assert.equal(h.opsInr(undefined), '₹0');
  assert.equal(h.opsPaise('250'), 25000);
  assert.equal(h.opsPaise(' ₹ 250.5 '), 25050);
  assert.equal(h.opsPaise('0.07'), 7);
  for (const bad of ['', 'abc', '-5', '1.234', '1e3', '12,000', '99999999', null]) assert.equal(h.opsPaise(bad), 0, String(bad));
});
test('every order status and flag the server sends has plain words', () => {
  const h = helpers();
  for (const s of ['pending_payment', 'placed', 'accepted', 'ready', 'picked_up', 'arrived', 'delivered', 'expired', 'rejected', 'missed', 'cancelled', 'not_found', 'refused', 'failed']) {
    assert.ok(h.OPS_STATUS[s], s);
    assert.ok(!h.opsStatus(s).includes('_'), s);
  }
  for (const f of ['no_rider', 'late', 'code_locked', 'review', 'refund_failed']) assert.ok(h.OPS_FLAGS[f], f);
  for (const a of ['note', 'reviewed', 'cancel', 'fail', 'reassign', 'unlock', 'refund']) assert.ok(h.OPS_ACTIONS[a], a);
  assert.equal(h.opsStatus('brand_new'), 'brand new', 'an unknown status still reads as words');
  assert.equal(h.opsStatusTone('brand_new'), '');
  assert.equal(h.opsFlag('odd_one'), 'odd one');
  assert.equal(h.opsRole('support_lead'), 'Support lead');
  assert.equal(h.opsRole('nobody'), 'Staff');
});
test('tabs follow the permissions the server gave', () => {
  const h = helpers(), ids = me => Array.from(h.opsTabs(me), t => t[0]);
  assert.deepEqual(ids(null), []);
  assert.deepEqual(ids({ permissions: [] }), []);
  assert.deepEqual(ids({ permissions: ['view_orders'] }), ['overview', 'orders', 'refunds', 'riders', 'kitchens']);
  assert.deepEqual(ids({ permissions: ['view_orders', 'refund_orders'] }), ['overview', 'orders', 'approvals', 'refunds', 'riders', 'kitchens']);
  assert.deepEqual(ids({ permissions: ['view_orders', 'refund_orders', 'manage_staff'] }), ['overview', 'orders', 'approvals', 'refunds', 'riders', 'kitchens', 'team']);
  assert.equal(h.opsCan({ permissions: 'view_orders' }, 'view_orders'), false, 'permissions must be a list');
});
test('order links accept only an order id', () => {
  const h = helpers();
  assert.equal(h.opsOrderFromHash('#order=o_abcdefgh234567'), 'o_abcdefgh234567');
  for (const bad of ['', '#', '#order=', '#order=o_', '#order=O_ABCDEFGH', '#order=o_abc/../x', '#order=o_abcdefgh&x=1', '#order=<script>', null]) assert.equal(h.opsOrderFromHash(bad), null, String(bad));
});
test('how long ago', () => {
  const h = helpers(), now = Date.parse('2027-01-10T12:00:00Z');
  assert.equal(h.opsAgo('', now), '');
  assert.equal(h.opsAgo('not a time', now), '');
  assert.equal(h.opsAgo('2027-01-10T11:59:40Z', now), 'just now');
  assert.equal(h.opsAgo('2027-01-10T11:48:00Z', now), '12 min ago');
  assert.equal(h.opsAgo('2027-01-10T09:00:00Z', now), '3 h ago');
  assert.equal(h.opsAgo('2027-01-07T12:00:00Z', now), '3 d ago');
  assert.equal(h.opsAgo('2027-01-10T12:05:00Z', now), 'just now', 'a clock that is a little ahead');
  assert.equal(h.opsTime(null), '');
});
test('refund form: refund now, ask a second person, or say why not', () => {
  const h = helpers(), order = { refundablePaise: 80000, refundLimitPaise: 30000 };
  assert.equal(h.opsRefundPlan(0, order).ok, false);
  assert.equal(h.opsRefundPlan(-100, order).ok, false);
  assert.deepEqual({ ...h.opsRefundPlan(30000, order) }, { ok: true, approval: false });
  assert.deepEqual({ ...h.opsRefundPlan(30001, order) }, { ok: true, approval: true });
  assert.deepEqual({ ...h.opsRefundPlan(80000, order) }, { ok: true, approval: true });
  const over = h.opsRefundPlan(80001, order);
  assert.equal(over.ok, false);
  assert.match(over.why, /₹800/);
  assert.equal(h.opsRefundPlan(100, null).ok, false, 'no order, nothing to refund');
});
test('errors keep the server words and never show raw data', () => {
  const h = helpers();
  assert.deepEqual({ ...h.opsError(409, { error: { code: 'approval_waiting', message: 'A refund request is already waiting for this order.' } }) },
    { status: 409, code: 'approval_waiting', message: 'A refund request is already waiting for this order.' });
  assert.equal(h.opsError(423, null).code, 'admin_locked');
  assert.equal(h.opsError(401, {}).code, 'unauthorized');
  assert.equal(h.opsError(403, null).code, 'forbidden');
  assert.match(h.opsError(0, null).message, /Couldn't reach the server/);
  assert.match(h.opsError(502, 'Bad gateway').message, /Couldn't reach the server/);
  assert.equal(h.opsError(400, { error: { code: 'x', message: { a: 1 } } }).message, "That didn't go through. Please try again.");
});
test('reels: the tab needs its permission and a video link is only ever a plain web address', () => {
  const h = helpers(), ids = me => Array.from(h.opsTabs(me), t => t[0]);
  assert.deepEqual(ids({ permissions: ['manage_reels'] }), ['reels']);
  assert.ok(!ids({ permissions: ['view_orders', 'refund_orders', 'manage_staff'] }).includes('reels'));
  const good = 'https://abc.r2.cloudflarestorage.com/neighbordoor-reels/reels/u_1/v_2.mp4?X-Amz-Signature=ab12';
  assert.equal(h.opsVideoLink(good), good);
  assert.equal(h.opsVideoLink('http://127.0.0.1:9000/b/k.mp4?x=1'), 'http://127.0.0.1:9000/b/k.mp4?x=1');
  for (const bad of ['', null, 'javascript:alert(1)', 'data:text/html,<script>1</script>', 'http://evil.example/v.mp4', 'https://a.example/v.mp4" onclick="x', 'https://a.example/<b>', '//a.example/v.mp4'])
    assert.equal(h.opsVideoLink(bad), '', String(bad));
  assert.equal(h.opsSeconds(21000), '21 s');
  assert.equal(h.opsSeconds(undefined), '1 s');
  assert.deepEqual(Array.from(h.OPS_REEL_VIEWS, v => v[0]), ['review', 'live', 'rejected', 'removed']);
  assert.deepEqual(Object.keys(h.OPS_REEL_ACTIONS), ['approve', 'reject', 'remove']);
  assert.deepEqual(Array.from(h.opsReelSourceBadge({ verifiedOrder: true, source: 'customer' })), ['Verified order', 'good']);
  assert.deepEqual(Array.from(h.opsReelSourceBadge({ verifiedOrder: false, source: 'restaurant' })), ['Kitchen promo', 'info']);
  assert.equal(h.opsReelSourceBadge({ verifiedOrder: false, source: 'customer' }), null);
  assert.equal(h.opsPayoutToast({ ordersMarked: 1, commissionsUnlocked: 1, unlockedPaise: 2500 }), 'Marked 1 delivered order paid · unlocked 1 creator commission (₹25)');
  assert.equal(h.opsPayoutToast({ ordersMarked: 3, commissionsUnlocked: 2, unlockedPaise: 4550 }), 'Marked 3 delivered orders paid · unlocked 2 creator commissions (₹45.50)');
  assert.match(html, /data-act="rest-payout"/);
  assert.match(html, /\/admin\/food\/restaurants\/\$\{id\}\/payout/);
  assert.match(html, /target="_blank" rel="noopener noreferrer"/, 'the video tab cannot reach back into the desk');
});
test('restaurants: the tab needs its permission and each status offers only the moves the server allows', () => {
  const h = helpers(), ids = me => Array.from(h.opsTabs(me), t => t[0]);
  assert.deepEqual(ids({ permissions: ['manage_restaurants'] }), ['restaurants']);
  assert.ok(!ids({ permissions: ['view_orders', 'refund_orders', 'manage_staff'] }).includes('restaurants'));
  const moves = s => Array.from(h.opsRestMoves(s), m => m[0]);
  assert.deepEqual(moves('draft'), ['inspect', 'closed'], 'a kitchen nobody visited cannot go live');
  assert.deepEqual(moves('inspected'), ['live', 'closed']);
  assert.deepEqual(moves('live'), ['paused', 'suspended']);
  assert.deepEqual(moves('paused'), ['live', 'suspended']);
  assert.deepEqual(moves('suspended'), ['live', 'closed']);
  assert.deepEqual(moves('closed'), []);
  assert.deepEqual(moves('odd'), []);
  for (const s of ['draft', 'inspected', 'live', 'paused', 'suspended', 'closed']) assert.ok(h.OPS_REST_STATUS[s], s);
});
test('restaurants: the location is a place in India copied from Google Maps', () => {
  const h = helpers();
  assert.deepEqual({ ...h.opsLatLng('28.6280, 77.3649') }, { lat: 28.628, lng: 77.3649 });
  assert.deepEqual({ ...h.opsLatLng(' 28.6280 77.3649 ') }, { lat: 28.628, lng: 77.3649 });
  for (const bad of ['', 'Noida', '77.3649, 28.6280', '0, 0', '28.6', '28.6, 77.3, 5', null]) assert.equal(h.opsLatLng(bad), null, String(bad));
});
test('restaurants: the Add form becomes the body the server wants', () => {
  const h = helpers();
  const form = { name: ' Hello Pizza Cafe ', address: 'Shop 4, Sector 62, Noida', location: '28.6280, 77.3649', owner: '+91 98765 43210', phone: '', commission: '15', fssai: '', gstin: '', minOrder: '99', prep: '' };
  assert.deepEqual(JSON.parse(JSON.stringify(h.opsRestaurantBody(form).body)),
    { name: 'Hello Pizza Cafe', address: 'Shop 4, Sector 62, Noida', lat: 28.628, lng: 77.3649, commissionBps: 1500, ownerPhone: '+919876543210', minOrderPaise: 9900 });
  const google = h.opsRestaurantBody({ ...form, owner: 'chef@gmail.com', phone: '98765 43210', commission: '12.5', prep: '25' }).body;
  assert.equal(google.ownerEmail, 'chef@gmail.com');
  assert.equal(google.ownerPhone, undefined);
  assert.equal(google.phone, '9876543210');
  assert.equal(google.commissionBps, 1250);
  assert.equal(google.prepMinutes, 25);
  for (const bad of [{ name: '' }, { address: 'x' }, { location: 'Noida' }, { commission: '' }, { commission: '18' }, { commission: 'abc' }, { owner: '' }, { owner: 'chef@gmail.com', phone: '' }, { minOrder: 'abc' }, { prep: '2' }, { prep: '20.5' }, { bestFor: 'x'.repeat(51) }])
    assert.ok(h.opsRestaurantBody({ ...form, ...bad }).error, JSON.stringify(bad));
  assert.equal(h.opsRestaurantBody({ ...form, bestFor: '  Pizza & Rolls  ' }).body.bestFor, 'Pizza & Rolls');
  assert.equal(h.opsRestaurantBody({ ...form, bestFor: '   ' }).body.bestFor, undefined);
});
test('restaurant team: a person is named by mobile number or Google email', () => {
  const h = helpers();
  assert.deepEqual({ ...h.opsWho(' +91 98765 43210 ') }, { phone: '+919876543210' });
  assert.deepEqual({ ...h.opsWho('9876543210') }, { phone: '9876543210' });
  assert.deepEqual({ ...h.opsWho('Chef.Sharma@gmail.com') }, { email: 'Chef.Sharma@gmail.com' });
  for (const bad of ['', 'chef', '12345', '1234567890', 'a@b', 'a b@c.com', null]) assert.equal(h.opsWho(bad), null, String(bad));
});
test('banners: tab needs manage_settings, photos stay same-origin, external links require https and disclosure', () => {
  const h = helpers(), ids = me => Array.from(h.opsTabs(me), t => t[0]);
  assert.deepEqual(ids({ permissions: ['manage_settings'] }), ['banners']);
  assert.ok(!ids({ permissions: ['view_orders', 'manage_restaurants', 'manage_reels'] }).includes('banners'));
  const img = 'abcdefghijklmnopqrstuvwxyz234567';
  assert.equal(h.opsUploadId(img), img);
  assert.equal(h.opsUploadId('../secret'), '');
  assert.equal(h.opsBannerPhoto(img), '/v1/uploads/' + img);
  assert.equal(h.opsBannerPhoto('https://evil.example/x.png'), '');
  assert.equal(h.opsBannerUrlOk('https://www.flipkart.com/iphone?affid=abc'), true);
  for (const bad of ['', 'http://flipkart.com', 'javascript:alert(1)', 'https://user:pass@flipkart.com', 'https://flipkart.com/a b', 'https://a.com/' + 'x'.repeat(500)]) {
    assert.equal(h.opsBannerUrlOk(bad), false, bad);
  }
  assert.equal(h.opsBannerCtr(0, 0), '0%');
  assert.equal(h.opsBannerCtr(1000, 42), '4.2%');
  assert.ok(h.OPS_BANNER_BADGES.some(b => b[0] === 'affiliate'));
  assert.ok(h.OPS_BANNER_ACTIONS.some(a => a[0] === 'url'));
  for (const s of ['live', 'scheduled', 'ended', 'off']) assert.ok(h.OPS_BANNER_STATUS[s], s);

  const okUrl = h.opsBannerBody({
    title: 'iPhone 17 Launch', subtitle: 'Check latest price', imageId: img,
    badge: 'affiliate', actionType: 'url', actionTarget: 'https://www.flipkart.com/iphone',
    sponsorName: 'Flipkart Affiliate', fee: '2500', priority: '10',
    location: '28.6280, 77.3649', radiusKm: '5', startsOn: '2026-12-25', endsOn: '2026-12-25', enabled: true,
  });
  assert.equal(okUrl.error, undefined);
  assert.equal(okUrl.body.feePaise, 250000);
  assert.equal(okUrl.body.radiusM, 5000);
  assert.equal(okUrl.body.priority, 10);
  assert.equal(okUrl.body.startsAt, '2026-12-25T00:00:00+05:30');
  assert.equal(okUrl.body.endsAt, '2026-12-25T23:59:59+05:30');

  const clear = h.opsBannerBody({
    isEdit: true, title: 'Deals Banner', imageId: img, badge: 'featured', actionType: 'deals',
    location: '', fee: '0', priority: '0',
  });
  assert.equal(clear.body.clearArea, true);
  assert.equal(clear.body.actionTarget, '');
  assert.equal(clear.body.feePaise, 0);

  for (const bad of [
    { title: 'a' },
    { imageId: 'bad' },
    { actionType: 'url', actionTarget: 'http://flipkart.com', badge: 'affiliate' },
    { actionType: 'url', actionTarget: 'https://flipkart.com', badge: 'none' },
    { actionType: 'restaurant', actionTarget: '../bad' },
    { actionType: 'dish', actionTarget: 'not-id' },
    { priority: '1001' },
    { fee: 'abc' },
    { location: 'Noida' },
    { location: '28.6280, 77.3649', radiusKm: '0.1' },
    { startsOn: '2026-12-26', endsOn: '2026-12-25' },
  ]) {
    assert.ok(h.opsBannerBody({ title: 'Valid Title', imageId: img, badge: 'featured', actionType: 'deals', priority: '0', ...bad }).error, JSON.stringify(bad));
  }
});
