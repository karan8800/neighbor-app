// NeighborDoor service worker: shows push notifications (new messages, offers, deal updates,
// announcements) and opens the right chat when one is tapped. Nothing is cached here.
"use strict";

self.addEventListener("install", () => self.skipWaiting());
self.addEventListener("activate", e => e.waitUntil(self.clients.claim()));

const text = (v, max) => (typeof v === "string" ? v : "").slice(0, max);

self.addEventListener("push", e => {
  let d = {};
  try { d = e.data ? e.data.json() : {}; } catch { d = {}; }
  const title = text(d.title, 80) || "NeighborDoor";
  const body = text(d.body, 300);
  const data = d.data && typeof d.data === "object" ? d.data : {};
  const kind = text(d.kind, 10);
  e.waitUntil((async () => {
    const wins = await self.clients.matchAll({ type: "window", includeUncontrolled: true });
    const front = wins.find(w => w.focused && w.visibilityState === "visible");
    if (front && kind !== "news") {
      // the site is open in front of the person: it already updates live, no pop-up needed
      front.postMessage({ type: "neighbor-push", push: { title, body, kind, data } });
      return;
    }
    await self.registration.showNotification(title, {
      body, data, lang: "en",
      tag: text(d.tag, 120) || undefined, renotify: !!d.tag,
      icon: "/icon-192.png", badge: "/badge-96.png"
    });
  })());
});

self.addEventListener("notificationclick", e => {
  e.notification.close();
  const data = e.notification.data || {};
  e.waitUntil((async () => {
    const wins = await self.clients.matchAll({ type: "window", includeUncontrolled: true });
    const w = wins.find(c => new URL(c.url).origin === self.location.origin);
    if (w) {
      try { await w.focus(); } catch {}
      w.postMessage({ type: "neighbor-open", data });
      return;
    }
    await self.clients.openWindow("/?open=" + encodeURIComponent(JSON.stringify(data)));
  })());
});
