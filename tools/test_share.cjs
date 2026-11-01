'use strict';
// Share button rules and #p= deep-link parsing, run against the website's actual helper code.
const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const html = fs.readFileSync(path.join(__dirname, '../web/index.html'), 'utf8');
function helpers() {
  const start = html.indexOf('// ---------- share helpers ----------');
  const end = html.indexOf('// ---------- end share helpers ----------', start);
  assert.ok(start >= 0 && end > start, 'share helpers are a separately testable block');
  const ctx = vm.createContext({});
  vm.runInContext(html.slice(start, end) + ';this.out={SHARE_POST_ID,sharedPostFromHash,canSharePost,shareFullURL,whatsappShareURL};', ctx);
  return ctx.out;
}
test('#p= links accept only a strict post id', () => {
  const h = helpers();
  assert.equal(h.sharedPostFromHash('#p=p_abcdef1234567890'), 'p_abcdef1234567890');
  for (const bad of ['', '#admin', '#p=', '#p=p_ab', '#p=u_abcdef12', '#p=p_abc<def', '#p=p_abcdef&x=1', '#p=p_abcdef/..', 'p=p_abcdef12', '#p=p_' + 'a'.repeat(33), null, undefined])
    assert.equal(h.sharedPostFromHash(bad), null, String(bad));
});
test('who sees Share matches the server rules', () => {
  const { canSharePost } = helpers(), me = 'u_me';
  const open = (kind, x = {}) => ({ kind, status: 'open', by: 'u_other', ...x });
  assert.equal(canSharePost(open('sell'), me, false), true);
  assert.equal(canSharePost(open('dish'), me, false), true);
  for (const k of ['food', 'rent', 'bike']) {
    assert.equal(canSharePost(open(k), me, false), false, k + ' of someone else');
    assert.equal(canSharePost(open(k, { by: me }), me, false), true, k + ' mine');
  }
  assert.equal(canSharePost(open('food', { by: me, fromDish: 'p_dish12345' }), me, false), false, 'food order from a dish');
  assert.equal(canSharePost(open('bike', { by: me, seg: { i: 0 } }), me, false), false, 'segmented ride leg');
  assert.equal(canSharePost(open('sell', { status: 'accepted' }), me, false), false);
  assert.equal(canSharePost(open('sell', { hidden: true }), me, false), false);
  assert.equal(canSharePost(open('sell'), me, true), false, 'expired');
  assert.equal(canSharePost(open('food', { by: me, status: 'done' }), me, false), false);
  assert.equal(canSharePost(open('food', { by: null }), null, false), false, 'signed-out user owns nothing');
  assert.equal(canSharePost(null, me, false), false);
});
test('only a relative /s/ link from the server becomes a full link', () => {
  const { shareFullURL } = helpers(), o = 'https://neighbor-app.onrender.com';
  assert.equal(shareFullURL('/s/p_abc123', o), o + '/s/p_abc123');
  assert.equal(shareFullURL('/s/t_abc123?k=0123abcdef', o), o + '/s/t_abc123?k=0123abcdef');
  for (const bad of ['https://evil.example/s/p_x', '//evil.example/s/p_abc', '/s/p_abc?k=<x>', '/x/p_abc123', '', null, 42])
    assert.equal(shareFullURL(bad, o), null, String(bad));
});
test('WhatsApp link carries the text and the link on separate lines', () => {
  const { whatsappShareURL } = helpers();
  const u = whatsappShareURL('Cycle · ₹1,200 on NeighborDoor & more', 'https://x.test/s/p_abc123');
  assert.ok(u.startsWith('https://wa.me/?text='));
  assert.equal(decodeURIComponent(u.slice('https://wa.me/?text='.length)), 'Cycle · ₹1,200 on NeighborDoor & more\nhttps://x.test/s/p_abc123');
  assert.ok(!u.slice(20).includes('&'), 'text is fully encoded');
});
