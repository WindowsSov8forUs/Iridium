// The page's worker: the device's own cache of pictures (docs/web.md "本机缓存"). Web Push's
// handlers are gone (kumo, 2026-11-26). Registered by every page that can (https, or localhost;
// src/device/boot.ts).

// ---- the pictures kept on this device ----
//
// The faces, a session's pictures and the thumbnails of its files are answered from the cache
// first; one not there is fetched and kept (a 200 that may be stored, whole: no Range). Each kept
// is written down in the database with its kind, size and when it was last used; the page sweeps
// by those (src/device/store.ts, which has the same database and names). Explicit logout posts
// {type: "clear"}; a transient 401 from an expired short-lived device cookie asks an open client
// to renew its cookie and retries once without wiping the cache.

const IMAGES = "ir-images-1";
const DB = "ir-device";
// 2: its stores made where the login page had made the database first (its device key was kept
// in it till 2026-12-08, the only store then; now in "ir-key").
const DB_VERSION = 2;
const STORES = ["entries", "conf", "chats"];
// Inline original images (e.g. GIFs, unthumbed pictures) past this size stay in HTTP streaming alone.
const MAX_INLINE_IMAGE_BYTES = 32 * 1024 * 1024;

/** The kind of picture a path is ("face", "image", "file-image"), or null: not kept. */
function category(path, search) {
  if (
    /^\/v1\/internal\/(channels|people|roles|guilds|agents)\/[^/]+\/(avatar|background)$/.test(path) ||
    /^\/v1\/internal\/nodes\/[^/]+\/avatar$/.test(path) ||
    /^\/_ir\/avatar\/[^/]+$/.test(path) ||
    /^\/v1\/internal\/apps\/[^/]+\/logins\/[^/]+\/avatar$/.test(path) ||
    path === "/v1/internal/face"
  )
    return "face";
  if (/^\/v1\/internal\/sessions\/[^/]+\/(image|files\/[^/]+\/thumb)$/.test(path)) return "image";
  if (/^\/v1\/internal\/sessions\/[^/]+\/files\/[^/]+$/.test(path) && !/(?:^|[?&])(download(?:=|&|$)|preview=)/.test(search || "")) return "file-image";
  return null;
}

self.addEventListener("install", () => self.skipWaiting());
self.addEventListener("activate", (e) => e.waitUntil(self.clients.claim()));

self.addEventListener("fetch", (e) => {
  const r = e.request;
  if (r.method !== "GET" || r.headers.has("range")) return;
  const url = new URL(r.url);
  if (url.origin !== location.origin) return;
  const cat = category(url.pathname, url.search);
  if (!cat) return;
  e.respondWith(serve(e, r, url.pathname + url.search, cat));
});

self.addEventListener("message", (e) => {
  if (e.data && e.data.type === "clear") e.waitUntil(clearAll());
});

let renewing = null;
/** Asks an open client window to renew the short-lived device-key cookie when an image hits 401. */
function renewViaClient() {
  return (renewing ??= (async () => {
    try {
      const clients = await self.clients.matchAll({ type: "window", includeUncontrolled: true });
      const client = clients[0];
      if (!client || typeof MessageChannel === "undefined") return false;
      return await new Promise((resolve) => {
        const ch = new MessageChannel();
        const timer = setTimeout(() => resolve(false), 3000);
        ch.port1.onmessage = (ev) => {
          clearTimeout(timer);
          resolve(!!(ev.data && ev.data.ok));
        };
        client.postMessage({ type: "renew" }, [ch.port2]);
      });
    } catch (_) {
      return false;
    } finally {
      renewing = null;
    }
  })());
}

async function serve(e, r, key, cat) {
  const c = await caches.open(IMAGES).catch(() => null);
  const hit = c && (await c.match(key).catch(() => undefined));
  if (hit) {
    e.waitUntil(touch(key));
    return hit;
  }
  let res = await fetch(r);
  if (res.status === 401) {
    if (await renewViaClient()) res = await fetch(r);
    if (res.status === 401) return res;
  }
  const isImageFile = cat !== "file-image" || /^image\//i.test(res.headers.get("content-type") || "");
  if (c && isImageFile && res.status === 200 && res.type === "basic" && !/no-store/i.test(res.headers.get("cache-control") || "")) {
    if (cat === "file-image" && Number(res.headers.get("content-length")) > MAX_INLINE_IMAGE_BYTES) return res;
    e.waitUntil(keep(c, key, res.clone(), cat === "file-image" ? "image" : cat, cat === "file-image"));
  }
  return res;
}

let opened = null;
/** The database, made as the page makes it. */
function db() {
  return (opened ??= new Promise((resolve, reject) => {
    const q = indexedDB.open(DB, DB_VERSION);
    q.onupgradeneeded = () => {
      for (const s of STORES) if (!q.result.objectStoreNames.contains(s)) q.result.createObjectStore(s, { keyPath: "key" });
    };
    q.onsuccess = () => {
      q.result.onversionchange = () => (q.result.close(), (opened = null));
      resolve(q.result);
    };
    q.onerror = () => reject(q.error);
  }).catch((err) => ((opened = null), Promise.reject(err))));
}
const done = (t) => new Promise((resolve, reject) => ((t.oncomplete = () => resolve()), (t.onerror = t.onabort = () => reject(t.error))));

// The length can be absent or refer to compressed bytes. Stop reading the
// cache branch as soon as it exceeds the limit without waiting for the page.
async function inlineBlob(res) {
  if (!res.body) return null;
  const reader = res.body.getReader();
  const parts = [];
  let size = 0;
  for (;;) {
    const { done, value } = await reader.read();
    if (done) return new Blob(parts);
    size += value.byteLength;
    if (size > MAX_INLINE_IMAGE_BYTES) {
      void reader.cancel().catch(() => {});
      return null;
    }
    parts.push(value);
  }
}

async function keep(c, key, res, cat, capSize) {
  try {
    const body = capSize ? await inlineBlob(res) : await res.blob();
    if (!body) return;
    await c.put(key, new Response(body, { status: 200, headers: res.headers }));
    const t = (await db()).transaction("entries", "readwrite");
    t.objectStore("entries").put({ key, cat, size: body.size, used: Date.now() });
    await done(t);
  } catch (_) {}
}

// The uses written down together, a second after the first of them.
const used = new Set();
let flushing = null;
function touch(key) {
  used.add(key);
  return (flushing ??= new Promise((resolve) => setTimeout(resolve, 1000)).then(async () => {
    const keys = [...used];
    used.clear();
    flushing = null;
    try {
      const t = (await db()).transaction("entries", "readwrite");
      const s = t.objectStore("entries");
      const now = Date.now();
      for (const k of keys) {
        const q = s.get(k);
        q.onsuccess = () => q.result && s.put({ ...q.result, used: now });
      }
      await done(t);
    } catch (_) {}
  }));
}

/** Everything kept on this device let go: the pictures, the chats, what was written of them. */
async function clearAll() {
  try {
    await caches.delete(IMAGES);
  } catch (_) {}
  try {
    const t = (await db()).transaction(["entries", "chats"], "readwrite");
    t.objectStore("entries").clear();
    t.objectStore("chats").clear();
    await done(t);
  } catch (_) {}
}
