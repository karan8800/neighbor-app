'use strict';
// Help → Chat with support (web/index.html) and the care desk page (web/crm.html), run against the real helper code.
const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const read = f => fs.readFileSync(path.join(__dirname, '../web', f), 'utf8');
function block(html, from, to, names) {
  const start = html.indexOf(from);
  const end = html.indexOf(to, start);
  assert.ok(start >= 0 && end > start, 'helpers are a separately testable block: ' + from);
  const ctx = vm.createContext({});
  vm.runInContext(html.slice(start, end) + `;this.out={${names.join(',')}};`, ctx);
  return ctx.out;
}
const sup = () => block(read('index.html'), '// ---------- support helpers ----------', '// ---------- end support helpers ----------',
  ['SUPPORT_TOPICS', 'SUPPORT_STATUS', 'supportTopic', 'supportActive', 'supportStartsNew', 'supportSubtitle', 'supportCallState', 'supportBody', 'supportFromHash', 'cleanSupport']);
const crm = () => block(read('crm.html'), '// ---------- crm helpers ----------', '// ---------- end crm helpers ----------',
  ['CRM_VIEWS', 'crmEsc', 'crmTicketFromHash', 'crmInr', 'crmTopic', 'crmStatus', 'crmCallPending', 'crmSince', 'crmAgo', 'crmEventText', 'crmError', 'crmPriority', 'crmIsSenior', 'crmMaskContact']);

test('customer status labels and subtitle', () => {
  const h = sup();
  assert.equal(h.supportSubtitle(null), 'We usually reply within a few hours');
  assert.equal(h.supportSubtitle({ id: 'T-100001', status: 'open' }), "Ticket T-100001 · We'll reply soon");
  assert.equal(h.supportSubtitle({ id: 'T-100001', status: 'waiting' }), 'Ticket T-100001 · We replied');
  assert.equal(h.supportSubtitle({ id: 'T-100001', status: 'resolved' }), 'Ticket T-100001 · Resolved');
});
test('topics: six choices, unknown falls back to other, sent only when a ticket starts', () => {
  const h = sup();
  assert.deepEqual(Array.from(h.SUPPORT_TOPICS, ([v]) => v), ['payment', 'order', 'ride', 'account', 'safety', 'other']);
  assert.equal(h.SUPPORT_TOPICS.find(([v]) => v === 'other')[1], 'Something else');
  assert.equal(h.supportTopic('ride'), 'ride');
  for (const bad of ['', 'x', null, undefined, '<b>']) assert.equal(h.supportTopic(bad), 'other');
  assert.equal(h.supportStartsNew(null), true);
  assert.equal(h.supportStartsNew({ status: 'resolved' }), true);
  assert.equal(h.supportStartsNew({ status: 'open' }), false);
  assert.equal(h.supportStartsNew({ status: 'waiting' }), false);
  assert.deepEqual({ ...h.supportBody('  hi  ', true, 'payment') }, { body: 'hi', topic: 'payment' });
  assert.deepEqual({ ...h.supportBody('hi', false, 'payment') }, { body: 'hi' });
  assert.equal(h.supportBody('a'.repeat(1500), false).body.length, 1000);
});
test('Request a call shows only on an active ticket, without a pending call, with a phone', () => {
  const { supportCallState: c } = sup();
  assert.equal(c(null, '+919800000000'), '');
  assert.equal(c({ status: 'resolved', callRequested: false }, '+919800000000'), '');
  assert.equal(c({ status: 'open', callRequested: false }, '+919800000000'), 'button');
  assert.equal(c({ status: 'waiting', callRequested: false }, '+919800000000'), 'button');
  assert.equal(c({ status: 'open', callRequested: false }, ''), '', 'no phone (Google-only account)');
  assert.equal(c({ status: 'open', callRequested: false }, undefined), '');
  assert.equal(c({ status: 'open', callRequested: true }, '+919800000000'), 'requested');
  assert.equal(c({ status: 'open', callRequested: true }, ''), 'requested');
});
test('#support deep link is exact', () => {
  const { supportFromHash } = sup();
  assert.equal(supportFromHash('#support'), true);
  for (const bad of ['', '#support=1', '#Support', '#p=p_abc', null]) assert.equal(supportFromHash(bad), false);
});
test('cleanSupport keeps line breaks and drops unexpected data', () => {
  const { cleanSupport } = sup();
  assert.deepEqual(JSON.parse(JSON.stringify(cleanSupport({ ticket: null, messages: [] }))), { ticket: null, messages: [] });
  const r = cleanSupport({ ticket: { id: 'T-100002', status: 'weird', topic: 'zzz', callRequested: 'yes' },
    messages: [{ id: 1, fromAgent: true, body: 'Line 1\nLine 2\u0007', at: 5, name: 'Asha · NeighborDoor Care' }, { id: 2, body: '   ' }, null, 'x'] });
  assert.equal(r.ticket.status, 'open'); assert.equal(r.ticket.topic, 'other'); assert.equal(r.ticket.callRequested, false);
  assert.equal(r.messages.length, 1);
  assert.equal(r.messages[0].body, 'Line 1\nLine 2 ');
  assert.equal(r.messages[0].name, 'Asha · NeighborDoor Care');
  assert.equal(cleanSupport({ ticket: { id: '<x>', status: 'open' } }).ticket, null, 'bad ticket id');
});

test('care desk page is standalone, private and loads nothing from outside', () => {
  const html = read('crm.html');
  assert.match(html, /<title>NeighborDoor Care desk<\/title>/);
  assert.match(html, /<meta name="robots" content="noindex">/);
  assert.ok(!/<(script|link|img|iframe)[^>]+(src|href)=["']?(https?:)?\/\//i.test(html), 'no external resources');
  assert.ok(!/@import|url\(\s*["']?(https?:)?\/\//i.test(html), 'no external CSS');
  assert.match(html, /credentials: "same-origin"/);
  assert.match(html, /"X-Requested-With": "neighbor"/);
});
test('care desk ticket links and queue tabs', () => {
  const h = crm();
  assert.equal(h.crmTicketFromHash('#T-100001'), 'T-100001');
  for (const bad of ['', '#', '#T-', '#T-12a', '#t-100001', '#T-100001&x', '#T-1234567890123', null]) assert.equal(h.crmTicketFromHash(bad), null, String(bad));
  assert.deepEqual(Array.from(h.CRM_VIEWS, v => v[1]), ['Open', 'Escalated', 'Calls', 'Mine', 'Waiting', 'Resolved', 'All']);
});
test('care desk formatting helpers', () => {
  const h = crm(), now = 1_000_000_000_000;
  assert.equal(h.crmAgo(0, now), '');
  assert.equal(h.crmAgo(now - 30e3, now), 'just now');
  assert.equal(h.crmAgo(now - 5 * 60e3, now), '5 min');
  assert.equal(h.crmAgo(now - 3 * 3600e3, now), '3 h');
  assert.equal(h.crmAgo(now - 2 * 86400e3, now), '2 d');
  assert.equal(h.crmAgo(now + 60e3, now), 'just now', 'clock skew');
  assert.equal(h.crmInr(1234), '₹1,234');
  assert.equal(h.crmInr(null), '₹0');
  assert.equal(h.crmEsc('<a href="x">\'&'), '&lt;a href=&quot;x&quot;&gt;&#39;&amp;');
  assert.equal(h.crmTopic('nope'), 'Something else');
  assert.equal(h.crmStatus('waiting'), 'Waiting for customer');
  assert.equal(h.crmSince({ lastCustomerAt: 7, createdAt: 3 }), 7);
  assert.equal(h.crmSince({ lastCustomerAt: null, createdAt: 3 }), 3);
});
test('care desk call state and history lines', () => {
  const h = crm();
  assert.equal(h.crmCallPending({ callRequestedAt: 1, callDoneAt: null }), true);
  assert.equal(h.crmCallPending({ callRequestedAt: 1, callDoneAt: 2 }), false);
  assert.equal(h.crmCallPending({ callRequestedAt: null }), false);
  assert.equal(h.crmCallPending(null), false);
  assert.equal(h.crmEventText({ from: '', to: 'open', call: '', by: 'Customer' }), 'Ticket opened · by Customer');
  assert.equal(h.crmEventText({ from: 'open', to: 'waiting', call: '', by: 'Asha' }), 'Open → Waiting for customer · by Asha');
  assert.equal(h.crmEventText({ from: 'open', to: 'open', call: 'requested', by: 'Customer' }), 'Customer asked for a call · by Customer');
  assert.equal(h.crmEventText({ from: 'open', to: 'open', call: 'done', by: 'Asha' }), 'Call done · by Asha');
  assert.equal(h.crmEventText({ from: 'open', to: 'open', call: '', assignee: 'Asha', by: 'Ravi' }), 'Assigned to Asha · by Ravi');
  assert.equal(h.crmEventText({ from: 'open', to: 'open', call: '', assignee: '', by: 'Ravi' }), 'Unassigned · by Ravi');
});
test('care desk shows the server error message, with safe fallbacks', () => {
  const { crmError } = crm();
  const e = crmError(409, { error: { code: 'resolved', message: 'This ticket is resolved.' } });
  assert.equal(e.code, 'resolved'); assert.equal(e.message, 'This ticket is resolved.'); assert.equal(e.status, 409);
  assert.equal(crmError(423, null).code, 'admin_locked');
  assert.equal(crmError(401, null).code, 'unauthorized');
  assert.equal(crmError(403, {}).code, 'forbidden');
  assert.match(crmError(0, null).message, /connection/);
  assert.match(crmError(500, null).message, /connection/);
});

test('care desk priority, escalation and senior rules', () => {
  const h = crm();
  assert.equal(h.crmPriority('urgent'), 'Urgent');
  assert.equal(h.crmPriority('weird'), 'Normal');
  assert.equal(h.crmIsSenior({ permissions: ['support_desk', 'support_senior'] }), true);
  assert.equal(h.crmIsSenior({ permissions: ['support_desk'] }), false);
  assert.equal(h.crmIsSenior(null), false);
  assert.equal(h.crmEventText({ from: 'open', to: 'open', call: '', escalated: true, by: 'Asha' }), 'Escalated to a senior · by Asha');
  assert.equal(h.crmEventText({ from: 'open', to: 'open', call: '', escalated: false, by: 'Karan' }), 'Escalation cleared · by Karan');
  assert.equal(h.crmEventText({ from: 'open', to: 'open', call: '', priority: 'high', by: 'Asha' }), 'Priority set to High · by Asha');
  assert.equal(h.crmEventText({ from: '', to: 'open', call: '', priority: 'urgent', by: 'Customer' }), 'Ticket opened · by Customer');
});

test('no-access screen masks the signed-in contact', () => {
  const h = crm();
  assert.equal(h.crmMaskContact('+917827724227', ''), '+91 •••• 4227');
  assert.equal(h.crmMaskContact('', 'krishna@gmail.com'), 'k•••@gmail.com');
  assert.equal(h.crmMaskContact('', ''), '');
  assert.ok(!h.crmMaskContact('+917827724227', '').includes('78277'));
});
