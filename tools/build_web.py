"""One-time conversion used to create web/index.html from the earlier prototype page.

web/index.html is now the source of truth; edit it directly. Kept for reference.
Run: python3 tools/build_web.py <prototype.html> <out.html>
"""
import sys, re

src, out = sys.argv[1], sys.argv[2]
s = open(src, encoding="utf-8").read()


def rep(old, new, count=1):
    global s
    n = s.count(old)
    assert n == count, (n, old[:120])
    s = s.replace(old, new)


def region(start, end, new):
    """replace text from start marker (inclusive) to end marker (exclusive)"""
    global s
    i = s.index(start)
    j = s.index(end, i)
    s = s[:i] + new + s[j:]


# ---------------------------------------------------------------- data layer
region("// ---------- backends ----------", "// ---------- shell ----------", r'''// ---------- server API ----------
// All data comes from the Go server. It decides what each person may see and do; the checks in
// this page only make the screens friendlier.
const API = "/v1";
const pidOf = key => key;
async function http(method, path, body, raw) {
  const opt = { method, credentials: "same-origin", headers: { "X-Requested-With": "neighbor" } };
  if (raw) { opt.body = raw; opt.headers["Content-Type"] = raw.type || "application/octet-stream"; }
  else if (body !== undefined) { opt.body = JSON.stringify(body); opt.headers["Content-Type"] = "application/json"; }
  let res;
  try { res = await fetch(API + path, opt); } catch { throw fail("unavailable"); }
  let data = null;
  try { data = await res.json(); } catch {}
  if (res.ok) return data || {};
  const code = data?.error?.code || (res.status === 401 ? "unauthorized" : res.status === 423 ? "admin_locked" : res.status >= 500 ? "unavailable" : "unknown");
  const e = fail(code); e.status = res.status; e.serverMessage = str(data?.error?.message, 200); throw e;
}
const changed = p => p.then(r => { scheduleFeed(); if (S.view === "admin") scheduleAdmin(); return r; });

let feedTimer = null, feedBusy = false, feedAgain = false;
async function loadFeed() {
  if (feedBusy) { feedAgain = true; return; }
  feedBusy = true;
  try { applyFeed(await http("GET", "/feed")); }
  catch (e) {
    if (e.code === "unauthorized") showLogin();
    else { S.conn = "lost"; renderShell(); }
  } finally {
    feedBusy = false;
    if (feedAgain) { feedAgain = false; setTimeout(loadFeed, 150); }
  }
}
const scheduleFeed = () => { clearTimeout(feedTimer); feedTimer = setTimeout(loadFeed, 250); };
function applyFeed(f) {
  S.conn = "ok";
  const me = f.me || {};
  Object.assign(S.me, { id: okId(me.id) ? me.id : null, nick: str(me.nick, 30), area: str(me.area, 60), lat: okLat(me.lat) ? me.lat : null,
    lng: okLng(me.lng) ? me.lng : null, upi: okUpi(me.upi) ? me.upi : "", phone: str(me.phone, 20) });
  LS.set("me", { nick: S.me.nick, area: S.me.area, lat: S.me.lat, lng: S.me.lng, upi: S.me.upi });
  S.isAdmin = me.isAdmin === true; S.paused = me.paused === true; S.baseCanWrite = true;
  const c = f.config || {}, admins = Array.isArray(f.admins) ? f.admins.filter(okId) : [];
  S.cfg = cleanCfg({ adminName: c.adminName, notice: c.notice, fee: c.fee, adminUpi: c.adminUpi, admins, adminId: admins[0] });
  S.cfg.feeNowServer = numIn(c.feeNow, 0, 20, 0);
  S.people = new Map();
  for (const [id, d] of Object.entries(f.people || {})) {
    const p = okId(id) ? cleanPerson(d) : null;
    if (p) { p.rep = d && typeof d.rep === "object" && d.rep ? d.rep : {}; S.people.set(id, p); }
  }
  const e = f.earnings || {};
  S.earn = { online: numIn(e.online, 0, 1e9, 0), cash: numIn(e.cash, 0, 1e9, 0), fees: numIn(e.fees, 0, 1e9, 0), count: numIn(e.count, 0, 1e9, 0),
    claimed: numIn(e.claimed, 0, 1e9, 0), verified: numIn(e.verified, 0, 1e9, 0) };
  const prev = S.posts, m = new Map();
  S.drops = new Map();
  for (const d of Array.isArray(f.posts) ? f.posts : []) {
    const p = cleanPost(d?.id, d);
    if (!p) continue;
    p.pay = cleanPay(d.pay);
    p.offerCount = Math.round(numIn(d.offerCount, 0, 9999, 0));
    if (d.myDrop) { const dd = cleanDrop(d.myDrop); if (dd) S.drops.set(p.id, dd); }
    m.set(p.id, p);
  }
  S.posts = m;
  applyBlock();
  notifyChanges(prev, m);
  if (S.mode !== "live") { S.mode = "live"; closeLoginIfOpen(); renderView(); connectWS(); if (S.isAdmin) loadPin(); }
  else refresh();
  if (!canDismiss() && !$(".scrim")) openLocSheet(true);
}

// WebSocket: the server says "something changed for you"; the page refetches. Messages arrive inline.
const msgListeners = new Set();
let ws = null, wsTries = 0;
function connectWS() {
  if (ws || !S.me.id) return;
  try { ws = new WebSocket((location.protocol === "https:" ? "wss://" : "ws://") + location.host + API + "/ws"); } catch { ws = null; return; }
  ws.onopen = () => { wsTries = 0; scheduleFeed(); };
  ws.onmessage = e => {
    let ev; try { ev = JSON.parse(e.data); } catch { return; }
    if (ev && ev.type === "message") msgListeners.forEach(fn => { try { fn(ev); } catch {} });
    scheduleFeed();
    if (S.view === "admin") scheduleAdmin();
  };
  ws.onclose = () => { ws = null; if (S.me.id && S.mode === "live") setTimeout(connectWS, Math.min(30000, 1000 * 2 ** wsTries++)); };
}

function createBody(d) {
  const b = { kind: d.kind, title: d.title || "", details: d.details || "", price: d.price };
  if (d.kind === "bike") Object.assign(b, { lat: d.lat, lng: d.lng, area: d.area, toName: d.toName, toLat: d.toLat, toLng: d.toLng, when: d.when });
  if (d.kind === "food") Object.assign(b, { plates: d.plates, until: d.until }, d.drop ? { drop: d.drop } : {});
  if (d.kind === "rent") b.dur = d.dur;
  if (d.kind === "sell") b.cond = d.cond;
  return b;
}
const action = (key, body) => changed(http("POST", `/posts/${encodeURIComponent(key)}/actions`, body));
const api = {
  addPost: (_id, d) => changed(http("POST", "/posts", createBody(d))),
  ownerUpdate(key, patch) {
    if (patch.drop !== undefined) return action(key, { action: "drop", drop: patch.drop || { landmark: "" } });
    const map = { done: "done", closed: "close", open: "reopen" };
    if (map[patch.status]) return action(key, { action: map[patch.status] });
    return Promise.reject(fail("unknown"));
  },
  claim: (key, helper, extra) => action(key, { action: "choose", helper, ...(extra?.drop ? { drop: extra.drop } : {}) }),
  offer: (key, o) => changed(o ? http("PUT", `/posts/${encodeURIComponent(key)}/offer`, { price: o.price, eta: o.eta, note: o.note || "" })
                               : http("DELETE", `/posts/${encodeURIComponent(key)}/offer`)),
  cookUpdate: (key, en) => changed(http("POST", `/posts/${encodeURIComponent(key)}/track`, { stage: en.s, note: en.note || "", eta: en.eta || 0, photo: en.img || "" })),
  payUpdate: (key, patch, role) => changed(http("POST", `/posts/${encodeURIComponent(key)}/pay`,
    role === "payer" ? { role, method: patch.method, ref: patch.ref || "" } : { role, state: patch.state })),
  rate: (key, r) => action(key, { action: "rate", stars: r.stars }),
  async sendMsg(key, hid, _mid, t) {
    const r = await http("POST", `/posts/${encodeURIComponent(key)}/messages`, { with: hid, body: t });
    if (r.message) msgListeners.forEach(fn => { try { fn({ type: "message", post: key, hid, msg: r.message }); } catch {} });
    scheduleFeed();
  },
  subMsgs(key, hid, cb, onErr) {
    let alive = true, list = [];
    const mine = S.posts.get(key)?.by === S.me.id;
    const pull = async () => {
      try {
        const r = await http("GET", `/posts/${encodeURIComponent(key)}/messages` + (mine ? `?with=${encodeURIComponent(hid)}` : ""));
        if (alive) { list = Array.isArray(r.messages) ? r.messages : []; cb(list); }
      } catch (e) { if (alive) onErr?.(e); }
    };
    const onMsg = ev => {
      if (ev.post !== key || ev.hid !== hid || !ev.msg) return;
      if (!list.some(m => m.id === ev.msg.id)) { list = [...list, ev.msg]; cb(list); }
    };
    msgListeners.add(onMsg); pull();
    const t = setInterval(pull, 20000);
    return () => { alive = false; msgListeners.delete(onMsg); clearInterval(t); };
  },
  savePerson: d => http("PATCH", "/me", { nick: d.nick, area: d.area, lat: d.lat, lng: d.lng, upi: d.upi || "" }).then(r => { scheduleFeed(); return r; }),
  async saveDrop(pid, drop) { await action(pid, { action: "drop", drop: drop || { landmark: "" } }); if (drop) S.drops.set(pid, drop); else S.drops.delete(pid); },
  getDrop: async pid => S.drops.get(pid) || null,
  loadDrops: async () => {},
  adminPost: (key, act, extra = {}) => changed(http("POST", `/admin/posts/${encodeURIComponent(key)}`, { action: act, ...extra })),
  adminUser: (uid, act, extra = {}) => changed(http("POST", `/admin/users/${encodeURIComponent(uid)}`, { action: act, ...extra })),
  adminDelete: key => api.adminPost(key, "delete"),
  setCfg: (patch) => changed(http("PUT", "/admin/config", { adminName: patch.adminName, notice: patch.notice, fee: patch.fee, adminUpi: patch.adminUpi }))
};
const ASSETS_API = { upload: blob => http("POST", "/uploads", undefined, blob).then(r => ({ id: r.id })) };

''')

# safe(): show the server's own message, handle login/lock
rep('''      if (code === "revoked") { S.canWrite = false; renderShell(); }''',
    '''      if (code === "unauthorized") { showLogin(); return undefined; }
      if (code === "admin_locked") { PIN.unlocked = false; pinLockSheet(); return undefined; }
      if (code === "revoked") { S.canWrite = false; renderShell(); }''')
rep('''      } else toast(MESSAGES[code] || "That didn't go through. Check your connection and try again.");''',
    '''      } else toast(e?.serverMessage || MESSAGES[code] || "That didn't go through. Check your connection and try again.");''')
rep('''      if (code === "invalid_argument" || code === "transform_error") {''', '''      if (e?.serverMessage && code !== "unavailable") { toast(e.serverMessage); return undefined; }
      if (code === "invalid_argument" || code === "transform_error") {''')

# blocking / earnings / fee from the server
rep('let api = null, lastPostAt = 0, lastMsgAt = 0;', 'let lastPostAt = 0, lastMsgAt = 0;')
rep('''function applyBlock() { S.canWrite = S.baseCanWrite && (S.isAdmin || !isBlocked(S.me.id)); }''',
    '''function applyBlock() { S.canWrite = S.baseCanWrite && (S.isAdmin || !S.paused); }''')
rep('''const feeNow = () => pctAt(Date.now());''', '''const feeNow = () => S.cfg.feeNowServer || 0;''')
rep('''function earningsOf(uid) {''', '''function earningsOf(uid) {
  if (uid === S.me.id && S.earn) { const e = S.earn; return { ...e, due: Math.max(0, e.fees - e.claimed), pendingCheck: Math.max(0, e.claimed - e.verified) }; }''')
rep('''function cookRep(uid, kind = "food") {''', '''function cookRep(uid, kind = "food") {
  const rep = S.people.get(uid)?.rep?.[kind];
  if (rep && typeof rep === "object") return { meals: Math.round(numIn(rep.n, 0, 1e6, 0)), avg: rep.avg == null ? null : numIn(rep.avg, 1, 5, null) };''')

# create: delivery details go with the request
rep('''      const ok = await safe(() => api.addPost(id, d), "create");
      if (ok !== undefined && drop) await safe(() => api.saveDrop(id, drop), "drop");''',
    '''      const ok = await safe(() => api.addPost(id, drop ? { ...d, drop } : d), "create");''')

# photos
rep('''ASSETS.upload(pendingPhoto, { type: "image/jpeg" })''', '''ASSETS_API.upload(pendingPhoto)''')
s = s.replace('${ASSETS ? `<label class="field"><span>PHOTO (OPTIONAL)</span>', '${ASSETS_API ? `<label class="field"><span>PHOTO (OPTIONAL)</span>')
s = s.replace('if (pendingPhoto && ASSETS) {', 'if (pendingPhoto) {')
s = s.replace('src="/_blob/${esc(t.img)}"', 'src="/v1/uploads/${esc(t.img)}"').replace('src="/_blob/${esc(id)}"', 'src="/v1/uploads/${esc(id)}"')

# shell banners
rep('''  else if (S.mode === "local") b = `<div class="banner"><b>Demo mode.</b> The shared neighbor network isn't available in this view, so requests are saved on this device only. Example neighbors are shown.</div>`;''', '')
rep('''  else if (S.mode === "live" && !S.isAdmin && isBlocked(S.me.id)) b =''', '''  else if (S.mode === "live" && !S.isAdmin && S.paused) b =''')
rep('''  if (act === "reconnect") return subscribeAll();''', '''  if (act === "reconnect") { loadFeed(); connectWS(); return; }
  if (act === "logout") return logout();''')

# dues claim goes to the server
rep('''      const before = S.me.duesPaid || 0;
      S.me.duesPaid = before + amt;
      if (await saveMe() === undefined && S.mode === "live") { S.me.duesPaid = before; return; }
      closeSheet(); toast("Thanks! The admin will verify your payment."); refresh();''',
    '''      if (await safe(() => changed(http("POST", "/me/dues", { amount: amt })), "dues") === undefined) return;
      closeSheet(); toast("Thanks! The admin will verify your payment.");''')

# profile save waits for the server; logout button
rep('''function saveMe() {
  const { nick, area, lat, lng, upi, duesPaid } = S.me;
  LS.set("me", { nick, area, lat, lng, upi, duesPaid });
  if (S.mode === "live" && S.canWrite) return safe(() => api.savePerson({ nick, area, lat, lng, upi: upi || "", duesPaid: duesPaid || 0, at: Date.now() }), "person");
  if (S.mode === "local" && !S.posts.size) api?.reseed?.();
}''', '''function saveMe() {
  const { nick, area, lat, lng, upi } = S.me;
  return safe(() => api.savePerson({ nick, area, lat, lng, upi: upi || "" }), "person");
}
async function logout() {
  try { await http("POST", "/auth/logout", {}); } catch {}
  try { localStorage.removeItem("neighbor:me"); } catch {}
  location.reload();
}''')
rep('''    Object.assign(S.me, { nick, area, lat, lng, upi }); saveMe();
    closeSheet(); renderView();''', '''    const before = { ...S.me };
    Object.assign(S.me, { nick, area, lat, lng, upi });
    if (await saveMe() === undefined) { Object.assign(S.me, before); return; }
    closeSheet(); renderView();''')
rep('''  $("#locForm").addEventListener("submit", e => {''', '''  $("#locForm").addEventListener("submit", async e => {''')
rep('''      <button class="btn full" type="submit">${first ? "Get started" : "Save"}</button>
    </form>`);''', '''      <button class="btn full" type="submit">${first ? "Get started" : "Save"}</button>
      ${first ? "" : `<p class="muted" style="font-size:.85rem;text-align:center">Logged in as ${esc(S.me.phone || "")}</p><button type="button" class="btn full ghost" data-act="logout">Log out</button>`}
    </form>`);''')

# ---------------------------------------------------------------- admin
rep('''  <h2>Admin accounts</h2>''', '''  <h2>Admin accounts</h2>''')
region('''    <p class="muted" style="font-size:.85rem">To add another admin account (like your Gmail)''', '''  <h2>Admin PIN</h2>''',
       '''    <p class="muted" style="font-size:.85rem">To make another account an admin, open that person from Neighbors and tap Make admin. Admin phone numbers in the server settings (ADMIN_PHONES) are always admins.</p>
  </div>
''')
s = s.replace('''id === S.me.id ? "(this account)" : id === S.cfg.adminId ? "(page owner)" : "(Editor)"''', '''id === S.me.id ? "(this account)" : "(admin)"''')
s = s.replace('''<span>${id !== S.me.id && id !== S.cfg.adminId ? `<button class="btn sm ghost" data-act="adm-unadmin" data-uid="${esc(id)}">Remove</button>` : ""}</span>''',
              '''<span>${id !== S.me.id ? `<button class="btn sm ghost" data-act="adm-unadmin" data-uid="${esc(id)}">Remove</button>` : ""}</span>''')
s = s.replace('${PIN.doc ? "PIN lock is on" : "PIN lock is off"}', '${PIN.set ? "PIN lock is on" : "PIN lock is off"}')
s = s.replace('<div class="acts">${PIN.doc\n', '<div class="acts">${PIN.set\n')
rep('''        S.me.nick = adminName; saveMe(); toast("Settings saved");''', '''        toast("Settings saved");''')

region("function refreshAdmin() {", "async function adminAction(a) {", r'''let adminTimer = null;
const scheduleAdmin = () => { clearTimeout(adminTimer); adminTimer = setTimeout(loadAdmin, 300); };
const adminPost = key => S.admin?.posts.get(key) || S.posts.get(key);
async function loadAdmin() {
  if (!S.isAdmin || !adminOk()) return;
  try {
    const o = await http("GET", "/admin/overview");
    const posts = new Map();
    for (const d of Array.isArray(o.posts) ? o.posts : []) {
      const p = cleanPost(d?.id, d); if (!p) continue;
      p.pay = cleanPay(d.pay); p.hidden = d.hidden === true; p.offerCount = Math.round(numIn(d.offerCount, 0, 9999, 0));
      posts.set(p.id, p);
    }
    for (const [id, d] of Object.entries(o.people || {})) {
      const c = okId(id) ? cleanPerson(d) : null;
      if (c && !S.people.has(id)) { c.rep = d?.rep || {}; S.people.set(id, c); }
    }
    const num = v => Math.round(numIn(v, 0, 1e9, 0));
    S.admin = { posts, stats: o.stats || {},
      users: (Array.isArray(o.users) ? o.users : []).filter(u => okId(u?.id)).map(u => ({ id: u.id, nick: str(u.nick, 30), area: str(u.area, 60), isAdmin: u.isAdmin === true, paused: u.paused === true, phone: str(u.phone, 20), posts: num(u.posts) })),
      ledger: (Array.isArray(o.ledger) ? o.ledger : []).filter(r => okId(r?.id)).map(r => ({ id: r.id, upi: okUpi(r.upi) ? r.upi : "", online: num(r.online), cash: num(r.cash), fees: num(r.fees), claimed: num(r.claimed), verified: num(r.verified) })) };
    refreshAdmin();
  } catch (e) {
    if (e.code === "admin_locked") { PIN.unlocked = false; pinLockSheet(); }
    else toast(e.serverMessage || "Couldn't load the admin panel. Try again.");
  }
}
function refreshAdmin() {
  if (!$("#admStats")) return;
  const A = S.admin;
  if (!A) { $("#admStats").innerHTML = `<div class="stat"><b>…</b><span>Loading</span></div>`; return; }
  const posts = [...A.posts.values()], st = A.stats;
  const n = k => Math.round(numIn(st[k], 0, 1e9, 0));
  $("#admStats").innerHTML = [["Neighbors", n("users")], ["Open requests", n("open")], ["Confirmed now", n("confirmed")], ["Completed", n("done")], ["Items for sale", n("forSale")], ["Conversations", n("conversations")]]
    .map(([l, v]) => `<div class="stat"><b>${v}</b><span>${l}</span></div>`).join("");

  const byKind = k => posts.filter(p => p.kind === k && p.status !== "closed");
  const max = Math.max(1, ...Object.keys(KINDS).map(k => byKind(k).length));
  $("#admBars").innerHTML = Object.keys(KINDS).map(k => {
    const ps = byKind(k), o = ps.filter(p => p.status === "open").length, a = ps.filter(p => p.status === "accepted").length, d = ps.filter(p => p.status === "done").length;
    const w = x => (x / max * 100).toFixed(1) + "%";
    return `<div class="bar-row" style="--k:${kc(k)}"><span class="bl">${KINDS[k].short}</span>
      <div class="bar" role="img" aria-label="${KINDS[k].short}: ${o} open, ${a} confirmed, ${d} done"><i style="width:${w(o)}"></i><i class="a" style="width:${w(a)}"></i><i class="d" style="width:${w(d)}"></i></div>
      <span class="bn num">${ps.length}</span></div>`;
  }).join("") + `<div class="bar-key"><span><i></i>Open</span><span><i class="a"></i>Confirmed</span><span><i class="d"></i>Done</span></div>`;

  const q = adminUI.q.trim().toLowerCase();
  const rows = posts.filter(p =>
    (adminUI.kind === "all" || p.kind === adminUI.kind) &&
    (adminUI.status === "all" || (adminUI.status === "expired" ? p.status === "open" && expired(p) : p.status === adminUI.status && !(p.status === "open" && expired(p)))) &&
    (!q || [p.title, p.toName, p.area, p.details, nameOf(p.by)].join(" ").toLowerCase().includes(q))
  ).sort((a, b) => b.at - a.at).slice(0, 200);
  const paused = new Set(A.users.filter(u => u.paused).map(u => u.id));
  $("#admPosts").innerHTML = rows.length ? rows.map(p => {
    const pid = esc(p.id), title = p.kind === "bike" ? `${p.area || "Nearby"} → ${p.toName}` : p.title;
    return `<tr style="--k:${kc(p.kind)}"><td><span class="kp">${KINDS[p.kind].short}</span><div class="t1">${esc(title)}</div><div class="t2 num">₹${p.price}</div></td>
      <td><button class="linkish" data-act="adm-user" data-uid="${esc(p.by)}">${esc(nameOf(p.by))}</button>${adminTag(p.by)}${paused.has(p.by) ? ' <span class="pill bad">Paused</span>' : ""}<div class="t2">${esc(p.area)}</div></td>
      <td><span class="pill ${p.status === "accepted" || p.status === "done" ? "ok" : ""}">${statusLabel(p)}</span>${p.helper ? `<div class="t2">with ${esc(nameOf(p.helper))}</div>` : ""}</td>
      <td class="num">${ago(p.at)}</td><td class="act"><button class="btn sm" data-act="adm-manage" data-pid="${pid}">Manage</button></td></tr>`;
  }).join("") : `<tr><td colspan="5" class="muted">No requests match these filters.</td></tr>`;

  const L = A.ledger, sum = k => L.reduce((t, r) => t + r[k], 0), verified = L.reduce((t, r) => t + Math.min(r.verified, r.fees), 0);
  $("#admPayStats").innerHTML = [["Online volume", "₹" + sum("online").toLocaleString("en-IN")], ["Cash volume", "₹" + sum("cash").toLocaleString("en-IN")],
    ["Commission earned", "₹" + sum("fees").toLocaleString("en-IN")], ["Received by you", "₹" + verified.toLocaleString("en-IN")], ["Still owed", "₹" + Math.max(0, sum("fees") - verified).toLocaleString("en-IN")],
    ["Commission now", S.cfg.adminUpi ? feeNow() + "%" : "Off (add UPI)"]].map(([l, v]) => `<div class="stat"><b>${v}</b><span>${l}</span></div>`).join("");
  $("#admPay").innerHTML = L.length ? L.map(r => {
    const toVerify = Math.max(0, Math.min(r.claimed, r.fees) - r.verified);
    return `<tr><td><span class="t1">${esc(nameOf(r.id))}</span>${adminTag(r.id)}<div class="t2">${esc(r.upi || "No UPI ID")}</div></td><td class="num">₹${r.online}</td><td class="num">₹${r.cash}</td><td class="num">₹${r.fees}</td>
      <td class="num">₹${r.verified}${toVerify ? `<div class="t2">says paid ₹${toVerify} more</div>` : ""}</td>
      <td class="act">${toVerify ? `<button class="btn sm" data-act="adm-dues" data-uid="${esc(r.id)}" data-amt="${Math.min(r.claimed, r.fees)}">Confirm ₹${toVerify} received</button>` : ""}</td></tr>`;
  }).join("") : `<tr><td colspan="6" class="muted">No confirmed payments yet.</td></tr>`;

  $("#admPeople").innerHTML = A.users.length ? A.users.map(u => `<tr><td><button class="linkish" data-act="adm-user" data-uid="${esc(u.id)}">${esc(u.isAdmin ? S.cfg.adminName : u.nick || "New user")}</button>${u.isAdmin ? '<span class="pill adm-tag">Admin</span>' : ""}<div class="t2 num">${esc(u.phone)}</div></td>
      <td>${esc(u.area || "Not set")}</td><td class="num">${u.posts}</td>
      <td>${u.paused ? '<span class="pill bad">Paused</span>' : '<span class="pill">Active</span>'}</td>
      <td class="act">${u.isAdmin || u.id === S.me.id ? "" : u.paused ? `<button class="btn sm ghost" data-act="adm-unblock" data-uid="${esc(u.id)}">Unpause</button>` : `<button class="btn sm ghost" data-act="adm-block" data-uid="${esc(u.id)}">Pause</button>`}</td></tr>`).join("")
    : `<tr><td colspan="5" class="muted">No one has joined yet.</td></tr>`;
}
''')

region('''  await busy(a, async () => {
    if (act === "adm-delete")''', '''// ---------- admin: manage one request ----------''', r'''  await busy(a, async () => {
    const done = msg => { if (a.closest(".sheet")) closeSheet(); toast(msg); };
    if (act === "adm-delete") { if (await safe(() => api.adminPost(pid, "delete"), "adm") !== undefined) done("Request deleted"); }
    if (act === "adm-close") { if (await safe(() => api.adminPost(pid, "close"), "adm") !== undefined) done("Request closed"); }
    if (act === "adm-canceldeal") { if (await safe(() => api.adminPost(pid, "cancel"), "adm") !== undefined) done("Deal cancelled. The request is open again."); }
    if (act === "adm-remove" || act === "adm-restore") { if (await safe(() => api.adminPost(pid, act === "adm-remove" ? "hide" : "unhide"), "adm") !== undefined) done(act === "adm-remove" ? "Hidden from neighbors" : "Visible again"); }
    if (act === "adm-unadmin" && okId(uid) && uid !== S.me.id) { if (await safe(() => api.adminUser(uid, "remove_admin"), "adm") !== undefined) { toast("No longer an admin"); renderView(); } }
    if (act === "adm-makeadmin" && okId(uid)) { if (await safe(() => api.adminUser(uid, "make_admin"), "adm") !== undefined) done(`${nameOf(uid)} is now an admin`); }
    if (act === "adm-dues" && okId(uid)) { const amt = Math.round(numIn(a.dataset.amt, 0, 1e7, 0)); if (await safe(() => api.adminUser(uid, "dues_confirm", { amount: amt }), "adm") !== undefined) toast(`Recorded ₹${amt} total from ${nameOf(uid)}`); }
    if ((act === "adm-block" || act === "adm-unblock") && okId(uid) && uid !== S.me.id) {
      if (await safe(() => api.adminUser(uid, act === "adm-block" ? "pause" : "unpause"), "adm") !== undefined) { if (a.closest(".sheet")) adminUserSheet(uid); toast(act === "adm-block" ? `${nameOf(uid)} is paused` : `${nameOf(uid)} can post again`); }
    }
  });
  scheduleAdmin();
}

''')
s = s.replace("function adminPostSheet(key) {\n  const p = S.posts.get(key);", "function adminPostSheet(key) {\n  const p = adminPost(key);")
s = s.replace("function adminEditSheet(key) {\n  const p = S.posts.get(key);", "function adminEditSheet(key) {\n  const p = adminPost(key);")
rep('''      if (await safe(() => api.adminPatch(key, patch), "adm") !== undefined) { closeSheet(); toast("Saved"); }''',
    '''      if (await safe(() => api.adminPost(key, "edit", { title: patch.title || "", details: patch.details }), "adm") !== undefined) { closeSheet(); toast("Saved"); }''')
rep('''  const canCancel = p.status === "accepted" && p.pay?.state !== "confirmed";''', '''  const canCancel = p.status === "accepted" && p.pay?.state !== "confirmed";
  const ownerInfo = S.admin?.users.find(x => x.id === p.by);''')

region("// ---------- admin: one person's full history ----------", "// ---------- admin PIN lock ----------", r'''// ---------- admin: one person's full history ----------
async function adminUserSheet(uid) {
  if (!okId(uid)) return;
  let o;
  try { o = await http("GET", `/admin/users/${encodeURIComponent(uid)}`); }
  catch (e) { if (e.code === "admin_locked") { PIN.unlocked = false; return pinLockSheet(); } return toast(e.serverMessage || MESSAGES.gone); }
  for (const [id, d] of Object.entries(o.people || {})) { const c = okId(id) ? cleanPerson(d) : null; if (c) { c.rep = d?.rep || {}; S.people.set(id, c); } }
  const posts = (Array.isArray(o.posts) ? o.posts : []).map(d => { const p = cleanPost(d?.id, d); if (p) { p.pay = cleanPay(d.pay); p.hidden = d.hidden === true; } return p; }).filter(Boolean);
  const mine = posts.filter(p => p.by === uid).sort((a, b) => b.at - a.at);
  const helped = posts.filter(p => p.helper === uid && (p.status === "accepted" || p.status === "done")).sort((a, b) => b.at - a.at);
  const rated = helped.filter(p => p.rating), avg = rated.length ? rated.reduce((t, p) => t + p.rating.stars, 0) / rated.length : null;
  const ee = o.earnings || {}, num = v => Math.round(numIn(v, 0, 1e9, 0));
  const e = { online: num(ee.online), cash: num(ee.cash), fees: num(ee.fees), verified: num(ee.verified) };
  const u = S.admin?.users.find(x => x.id === uid) || {}, info = S.people.get(uid);
  const isAdm = u.isAdmin || isAdminId(uid), blocked = !!u.paused, self = uid === S.me.id;
  const byKind = Object.keys(KINDS).map(k => `${KINDS[k].short} ${mine.filter(p => p.kind === k).length}`).join(" · ");
  const row = p => `<div><span><b>${KINDS[p.kind].short}</b> ${esc(p.kind === "bike" ? "→ " + p.toName : p.title)}</span><span class="num">${statusLabel(p)} · ₹${p.price}</span></div>`;
  showSheet(`<div class="sh-head">${av(uid)}<div class="mid"><h3>${esc(isAdm ? S.cfg.adminName : (u.nick || info?.nick || "New user"))}${isAdm ? '<span class="pill adm-tag">Admin</span>' : ""}</h3><p>${esc(u.phone || "")} · ${esc(info?.area || u.area || "Area not set")}${blocked ? " · Paused" : ""}</p></div><button class="x" data-act="close-sheet" aria-label="Close">×</button></div>
    <div class="sh-body">
      <div class="stats num"><div><b>${mine.length}</b><span>requests</span></div><div><b>${helped.length}</b><span>times helped</span></div><div><b>${avg ? "★ " + avg.toFixed(1) : "None"}</b><span>rating</span></div></div>
      <dl class="kv">
        <dt>By section</dt><dd class="num">${byKind}</dd>
        <dt>Offers made</dt><dd class="num">${num(o.offers)}</dd>
        <dt>UPI ID</dt><dd>${esc(info?.upi || "Not added")}</dd>
        <dt>Received</dt><dd class="num">₹${e.online} online · ₹${e.cash} cash</dd>
        <dt>Neighbor fee</dt><dd class="num">₹${e.fees} earned for you · ₹${e.verified} received · ₹${Math.max(0, e.fees - e.verified)} owed</dd>
      </dl>
      <h3 style="font-size:1rem">Their requests</h3>
      <div class="hist">${mine.slice(0, 30).map(row).join("") || `<p class="muted">None yet.</p>`}</div>
      <h3 style="font-size:1rem">Deals where they helped</h3>
      <div class="hist">${helped.slice(0, 30).map(row).join("") || `<p class="muted">None yet.</p>`}</div>
      ${self || isAdm ? "" : `${blocked ? `<button class="btn full ghost" data-act="adm-unblock" data-uid="${esc(uid)}">Unpause</button>` : `<button class="btn full ghost" data-act="adm-block" data-uid="${esc(uid)}">Pause</button>`}
        <button class="btn full ghost" data-act="adm-makeadmin" data-uid="${esc(uid)}">Make admin</button>`}
    </div>`);
}

''')

region("// ---------- admin PIN lock ----------", "// ---------- sheets ----------", r'''// ---------- admin PIN lock (checked by the server) ----------
const PIN_IDLE_MIN = 15;
const PIN = { set: false, unlocked: false, loaded: false };
const adminOk = () => S.isAdmin && PIN.loaded && (!PIN.set || PIN.unlocked);
async function loadPin() {
  try { const r = await http("GET", "/admin/pin"); PIN.set = r.pinSet === true; PIN.unlocked = r.unlocked === true; PIN.loaded = true; }
  catch (e) { PIN.loaded = false; if (e.code !== "forbidden") toast("Couldn't check your admin lock. Try again in a moment."); }
}
function lockAdmin(msg) {
  PIN.unlocked = false; http("POST", "/admin/pin/lock", {}).catch(() => {});
  if (S.view === "admin") { closeSheet(); go("home"); }
  if (msg) toast(msg);
}
function pinLockSheet() {
  if (!S.isAdmin) return;
  if (!PIN.loaded) { if (pinLockSheet.busy) return; pinLockSheet.busy = true; loadPin().then(() => { pinLockSheet.busy = false; if (PIN.loaded) go("admin"); }); return; }
  if (adminOk()) return go("admin");
  showSheet(`<div class="sh-head"><span class="ic-sm" style="--k:var(--ink)">${ic("shield")}</span><div class="mid"><h3>Admin panel locked</h3><p>Enter your admin PIN</p></div><button class="x" data-act="close-sheet" aria-label="Close">×</button></div>
    <form class="sh-body" id="pinForm" novalidate>
      <label class="field" id="pinWrap"><span>PIN</span><input id="pinIn" class="pin-in" type="password" inputmode="numeric" autocomplete="off" maxlength="8"></label>
      <label class="field" id="recWrap" hidden><span>RECOVERY CODE</span><input id="recIn" autocomplete="off" autocapitalize="characters" spellcheck="false" maxlength="20" placeholder="ABCD-EFGH-JKLM"></label>
      <button class="btn full" type="submit" id="pinBtn">Unlock</button>
      <button class="btn full ghost" type="button" id="pinForgot">Forgot PIN? Use recovery code</button>
    </form>`);
  let recMode = false;
  $("#pinForgot").addEventListener("click", () => { recMode = !recMode; $("#pinWrap").hidden = recMode; $("#recWrap").hidden = !recMode; $("#pinForgot").textContent = recMode ? "Use my PIN instead" : "Forgot PIN? Use recovery code"; (recMode ? $("#recIn") : $("#pinIn")).focus(); });
  setTimeout(() => $("#pinIn")?.focus(), 50);
  const f = $("#pinForm");
  f.addEventListener("submit", e => {
    e.preventDefault();
    busy($("#pinBtn"), async () => {
      const body = recMode ? { recovery: $("#recIn").value } : { pin: $("#pinIn").value };
      if (!recMode && !/^\d{4,8}$/.test(body.pin)) return toast("The PIN is 4 to 8 digits");
      try { await http("POST", "/admin/pin/unlock", body); }
      catch (err) { if (!recMode) $("#pinIn").value = ""; return toast(err.serverMessage || "That PIN is wrong"); }
      if (recMode) { PIN.set = false; toast("PIN removed. Set a new one in Admin settings."); }
      PIN.unlocked = true; closeSheet(); go("admin");
    });
  });
}
function pinSetSheet(mode) { // set | change | off
  showSheet(`<div class="sh-head"><span class="ic-sm" style="--k:var(--ink)">${ic("shield")}</span><div class="mid"><h3>${mode === "off" ? "Turn off PIN" : mode === "change" ? "Change PIN" : "Set an admin PIN"}</h3><p>4 to 8 digits</p></div><button class="x" data-act="close-sheet" aria-label="Close">×</button></div>
    <form class="sh-body" id="pinSetForm" novalidate>
      ${mode === "off" ? `<label class="field"><span>CURRENT PIN</span><input id="pOld" class="pin-in" type="password" inputmode="numeric" autocomplete="off" maxlength="8"></label>` : ""}
      ${mode !== "off" ? `<label class="field"><span>NEW PIN</span><input id="pNew" class="pin-in" type="password" inputmode="numeric" autocomplete="off" maxlength="8"></label>
        <label class="field"><span>REPEAT NEW PIN</span><input id="pNew2" class="pin-in" type="password" inputmode="numeric" autocomplete="off" maxlength="8"></label>` : ""}
      <button class="btn full" type="submit">${mode === "off" ? "Turn off" : "Save PIN"}</button>
    </form>`);
  const f = $("#pinSetForm");
  f.addEventListener("submit", e => {
    e.preventDefault();
    busy(f.querySelector("button"), async () => {
      if (mode === "off") {
        try { await http("DELETE", "/admin/pin", { pin: $("#pOld").value }); } catch (err) { return toast(err.serverMessage || "Current PIN is wrong"); }
        PIN.set = false; closeSheet(); renderView(); return toast("PIN lock turned off");
      }
      const a1 = $("#pNew").value, a2 = $("#pNew2").value;
      if (!/^\d{4,8}$/.test(a1)) return toast("Use 4 to 8 digits");
      if (a1 !== a2) return toast("The two PINs don't match");
      let r;
      try { r = await http("PUT", "/admin/pin", { pin: a1 }); } catch (err) { return toast(err.serverMessage || "Couldn't save the PIN. Try again."); }
      PIN.set = true; PIN.unlocked = true;
      const code = str(r.recoveryCode, 20);
      showSheet(`<div class="sh-head"><div class="mid"><h3>Save your recovery code</h3><p>Shown only once</p></div></div>
        <div class="sh-body"><p>If you forget your PIN, this code unlocks the admin panel. Write it down or keep it in your password manager.</p>
          <div class="code">${esc(code)}</div><div class="acts" style="justify-content:center">${copyBtn(code)}</div>
          <button class="btn full" data-act="close-sheet">I've saved it</button></div>`);
      renderView();
    });
  });
}

''')
# the admin view loads its data from the server
rep('''  else if (S.view === "admin") { el.innerHTML = adminHTML(); bindAdmin(); }''', '''  else if (S.view === "admin") { el.innerHTML = adminHTML(); bindAdmin(); loadAdmin(); }''')
rep('''    else if (v === "admin") { if (S.isAdmin) refreshAdmin(); }''', '''    else if (v === "admin") { if (S.isAdmin) refreshAdmin(); }''')

# ---------------------------------------------------------------- login + boot
region("// ---------- boot ----------", "boot();\n})();", r'''// ---------- login (phone OTP) ----------
function closeLoginIfOpen() { if ($("#loginForm")) closeSheet(); }
function showLogin() {
  S.mode = "auth"; S.me.id = null; if (ws) { try { ws.close(); } catch {} ws = null; }
  renderShell();
  $("#view").innerHTML = `<section class="hello"><h1>Hello, Neighbor</h1><p>Rides, home food, rentals and secondhand finds from people within ${RADIUS} km. Log in with your phone number to start.</p></section>`;
  showSheet(`<div class="sh-head"><span class="ic-sm" style="--k:var(--accent)">${ic("pin")}</span><div class="mid"><h3>Log in</h3><p>We'll send a 6-digit code by SMS</p></div></div>
    <form class="sh-body" id="loginForm" novalidate>
      <label class="field" id="phWrap"><span>MOBILE NUMBER</span><input id="phIn" type="tel" inputmode="tel" autocomplete="tel" maxlength="14" placeholder="98765 43210"></label>
      <label class="field" id="codeWrap" hidden><span>6-DIGIT CODE</span><input id="codeIn" class="pin-in" inputmode="numeric" autocomplete="one-time-code" maxlength="6"></label>
      <p class="muted" id="loginHint" style="font-size:.85rem"></p>
      <button class="btn full" type="submit" id="loginBtn">Send code</button>
      <button class="btn full ghost" type="button" id="loginBack" hidden>Change number</button>
    </form>`);
  let phone = "", step = "phone";
  const toStep = st => { step = st; $("#phWrap").hidden = st !== "phone"; $("#codeWrap").hidden = st !== "code"; $("#loginBack").hidden = st !== "code"; $("#loginBtn").textContent = st === "phone" ? "Send code" : "Log in"; (st === "phone" ? $("#phIn") : $("#codeIn")).focus(); };
  $("#loginBack").addEventListener("click", () => { $("#loginHint").textContent = ""; toStep("phone"); });
  setTimeout(() => $("#phIn")?.focus(), 50);
  $("#loginForm").addEventListener("submit", e => {
    e.preventDefault();
    busy($("#loginBtn"), async () => {
      try {
        if (step === "phone") {
          const raw = $("#phIn").value.replace(/\D/g, "");
          if (raw.length < 10) return toast("Enter your 10-digit mobile number");
          const r = await http("POST", "/auth/otp", { phone: raw });
          phone = r.phone || raw;
          $("#loginHint").textContent = `Code sent to ${phone}.` + (r.devCode ? ` Test mode code: ${r.devCode}` : "");
          toStep("code");
        } else {
          const code = $("#codeIn").value.replace(/\D/g, "");
          if (code.length !== 6) return toast("Enter the 6-digit code");
          await http("POST", "/auth/verify", { phone, code });
          S.mode = "loading"; closeSheet(); await loadFeed();
        }
      } catch (err) { toast(err.serverMessage || "That didn't go through. Try again."); }
    });
  });
}

// ---------- boot ----------
async function boot() {
  renderShell(); renderView();
  await loadFeed();
  setInterval(() => { if (S.mode === "live" && !document.hidden) loadFeed(); }, 45000);
  document.addEventListener("visibilitychange", () => { if (!document.hidden && S.mode === "live") { loadFeed(); connectWS(); } });
}
''')

# leftovers from the artifact version
for dead in ["canDismiss = () => haveLoc() && !!S.me.nick;"]:
    pass
s = s.replace('const canDismiss = () => haveLoc() && !!S.me.nick;', 'const canDismiss = () => S.mode === "live" && haveLoc() && !!S.me.nick;')
s = s.replace('<script src="https://cdnjs.cloudflare.com/ajax/libs/qrcodejs/1.0.0/qrcode.min.js"></script>', '<script src="https://cdnjs.cloudflare.com/ajax/libs/qrcodejs/1.0.0/qrcode.min.js" defer></script>')
s = s.replace('<meta name="claude:viewport-fit-sides" content="cover">\n', '')

# document skeleton (the artifact host used to add it)
head_end = s.index("</style>") + len("</style>")
head, body = s[:head_end], s[head_end:]
doc = ('<!doctype html>\n<html lang="en">\n<head>\n<meta charset="utf-8">\n'
       '<meta name="viewport" content="width=device-width,initial-scale=1,viewport-fit=cover">\n'
       '<meta name="description" content="Neighbor: rides, home food, rentals and secondhand within 3 km.">\n'
       '<style>:root{color-scheme:light;padding-top:env(safe-area-inset-top,0px);padding-bottom:env(safe-area-inset-bottom,0px)}body{margin:0;font:14px system-ui,sans-serif}img{max-width:100%}[hidden]{display:none!important}</style>\n'
       + head + '\n</head>\n<body>\n' + body + '\n</body>\n</html>\n')
open(out, "w", encoding="utf-8").write(doc)
print("written", out, len(doc))
