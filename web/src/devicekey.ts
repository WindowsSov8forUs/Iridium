// This device's key (内置验证器, docs/web.md "设备的钥匙"): the login's cookie lasts minutes; the
// next one is had by signing a challenge with a key made in this browser (ECDSA P-256, not
// extractable, kept in IndexedDB: database "ir-key", store "key", record "self" {id, key}, the
// same the login page keeps, internal/webapp/web/gate.js). Renewed ahead of its end, as the page
// comes back to the front, and once when a request finds it over (api/client.ts): nobody sees a
// login page for it. A device logged in before keys binds one here, its long cookie let go.
// Not "ir-device" (before 2026-12-08): the device cache's (device/store.ts) too, whichever made it
// first had its stores alone and no key was kept where the web app had run. One kept there is
// still read and moved over.

type Rec = { id: string; key: CryptoKey };
type AppCall = (method: string, ...args: unknown[]) => Promise<unknown>;

/** Desktop app bridge call (internal/desktop/bridge.go shim): keeps device keys in native
 *  0600 storage so WKWebView never touches IndexedDB CryptoKey or the macOS Keychain. */
const appCall = (): AppCall | null => {
  const fn = (window as unknown as { _irAppCall?: unknown })._irAppCall;
  return typeof fn === "function" ? (fn as AppCall) : null;
};
type Reply = { ok?: boolean; code?: string; device?: string; until?: number };
type Session = { authenticated?: boolean; local?: boolean; device?: { id: string; bound: boolean; legacy?: boolean; until: number } };

const b64u = (buf: ArrayBuffer) => {
  let s = "";
  for (const c of new Uint8Array(buf)) s += String.fromCharCode(c);
  return btoa(s).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "");
};

export const KEY_DB = "ir-key";

function db(): Promise<IDBDatabase> {
  return new Promise((resolve, reject) => {
    const r = indexedDB.open(KEY_DB, 1);
    r.onupgradeneeded = () => r.result.createObjectStore("key");
    r.onsuccess = () => {
      r.result.onversionchange = () => r.result.close();
      resolve(r.result);
    };
    r.onerror = () => reject(r.error);
  });
}

/** "ir-device" with its "key" store, where a key was kept before; null: none (not made here). */
function legacy(): Promise<IDBDatabase | null> {
  return new Promise((resolve) => {
    let r: IDBOpenDBRequest;
    try {
      r = indexedDB.open("ir-device");
    } catch {
      return resolve(null);
    }
    r.onupgradeneeded = () => r.transaction?.abort(); // not there: not made either
    r.onerror = () => resolve(null);
    r.onblocked = () => resolve(null);
    r.onsuccess = () => {
      if (r.result.objectStoreNames.contains("key")) return resolve(r.result);
      r.result.close();
      resolve(null);
    };
  });
}

async function legacyGet(name: string): Promise<Rec | null> {
  const d = await legacy();
  if (!d) return null;
  try {
    return await new Promise<Rec | null>((resolve, reject) => {
      const q = d.transaction("key").objectStore("key").get(name);
      q.onsuccess = () => resolve((q.result as Rec | undefined) ?? null);
      q.onerror = () => reject(q.error);
    });
  } catch {
    return null;
  } finally {
    d.close();
  }
}

async function get(name = "self"): Promise<Rec | null> {
  try {
    const d = await db();
    const got = await new Promise<Rec | null>((resolve, reject) => {
      const q = d.transaction("key").objectStore("key").get(name);
      q.onsuccess = () => resolve((q.result as Rec | undefined) ?? null);
      q.onerror = () => reject(q.error);
    });
    if (got || name !== "self") return got;
    const old = await legacyGet(name);
    if (old?.id && old.key) await put(old).catch(() => {});
    return old;
  } catch {
    return null;
  }
}

async function put(rec: Rec | null, name = "self") {
  const d = await db();
  await new Promise<void>((resolve, reject) => {
    const tx = d.transaction("key", "readwrite");
    if (rec) tx.objectStore("key").put(rec, name);
    else tx.objectStore("key").delete(name);
    tx.oncomplete = () => resolve();
    tx.onerror = () => reject(tx.error);
  });
}

const post = async (path: string, body: unknown): Promise<{ status: number; data: Reply & { nonce?: string } }> => {
  const r = await fetch(path, { method: "POST", headers: { "content-type": "application/json" }, body: JSON.stringify(body), credentials: "same-origin", cache: "no-store" });
  let data = {};
  try {
    data = await r.json();
  } catch {}
  return { status: r.status, data };
};

/** When the cookie now ends (ms), 0 not known. */
let until = 0;
export type RenewOutcome = "ok" | "transient" | "denied";
let pending: Promise<RenewOutcome> | undefined;
let timer: ReturnType<typeof setTimeout> | undefined;
let retrying: (() => Promise<unknown>) | undefined;
let fails = 0;
let cooldownUntil = 0;
let generation = 0;

function listen() {
  document.addEventListener("visibilitychange", watch);
  window.addEventListener("online", online);
}

function retry(action: () => Promise<unknown>, offline = false) {
  listen();
  clearTimeout(timer);
  retrying = action;
  const delay = [3000, 6000, 12000, 30000][Math.min(fails++, 3)];
  // A 401 after a transport error can be the first sign that the proxy
  // recovered. A busy server still needs the full interval between attempts.
  cooldownUntil = Date.now() + (offline ? 1000 : delay);
  timer = setTimeout(wake, delay);
}

function wake() {
  const action = retrying;
  retrying = undefined;
  clearTimeout(timer);
  if (action) void action();
  else void renewCookieState();
}

function watch() {
  if (document.visibilityState === "visible" && (retrying || (until && until - Date.now() < 5 * 60_000))) wake();
}

function online() {
  fails = 0;
  if (retrying || (until && until - Date.now() < 5 * 60_000)) wake();
}

// The native and WebCrypto stores sign the same single-use challenge.
async function renew(turn: number): Promise<RenewOutcome> {
  const call = appCall();
  const rec = call ? null : await get();
  const id = call ? await call("DeviceKeyGet") : rec?.id;
  if (typeof id !== "string" || !id || (!call && !rec?.key)) return "denied";
  for (let attempt = 0; ; attempt++) {
    const c = await post("/_ir/api/device/challenge", { device: id });
    if (c.status === 400) return "denied";
    const nonce = c.data?.nonce;
    if (c.status !== 200 || !nonce) return "transient";
    let signature;
    if (call) {
      signature = await call("DeviceKeySign", id, nonce);
      if (typeof signature !== "string" || !signature) return "denied";
    } else {
      const msg = new TextEncoder().encode(`iridium-device-proof\n${location.origin}\n${id}\n${nonce}`);
      signature = b64u(await crypto.subtle.sign({ name: "ECDSA", hash: "SHA-256" }, rec!.key, msg));
    }
    if (turn !== generation) return "denied";
    const r = await post("/_ir/api/device/renew", { device: id, nonce, signature });
    if (turn !== generation) return "denied";
    if (r.status === 200 && r.data?.ok) {
      schedule(r.data.until ?? 0);
      return "ok";
    }
    // Challenges live in memory. A server restart can invalidate even a new nonce.
    if (!attempt && r.status === 403 && r.data?.code === "bad_proof") continue;
    return [400, 401, 403].includes(r.status) ? "denied" : "transient";
  }
}

/** Share one request, including its backoff, across the timer and every 401. */
export function renewCookieState(): Promise<RenewOutcome> {
  if (pending) return pending;
  if (retrying === renewCookieState && Date.now() < cooldownUntil) return Promise.resolve("transient");
  const turn = ++generation;
  clearTimeout(timer);
  retrying = undefined;
  pending = renew(turn).catch(() => "offline" as const).then((result) => {
    if (turn !== generation) return "denied";
    pending = undefined;
    if (result === "transient" || result === "offline") {
      retry(renewCookieState, result === "offline");
      return "transient";
    }
    if (result === "denied") schedule(0);
    return result;
  });
  return pending;
}

/** The service worker needs only whether it can repeat its request now. */
export async function renewCookie(): Promise<boolean> {
  return (await renewCookieState()) === "ok";
}

/** The next renewal halfway to the cookie's end. */
function schedule(end: number) {
  until = end;
  cooldownUntil = 0;
  clearTimeout(timer);
  retrying = undefined;
  fails = 0;
  if (end) timer = setTimeout(() => void renewCookieState(), Math.max(10_000, (end - Date.now()) / 2));
}

/** A device from before keys binds one: its cookie the short kind from now. */
async function bind(turn: number) {
  try {
    const call = appCall();
    if (call) {
      const pub = await call("DeviceKeyNew");
      if (typeof pub !== "string" || !pub) return;
      const r = await post("/_ir/api/device/bind", { key: pub });
      if (turn !== generation || r.status !== 200 || !r.data.device) return;
      await call("DeviceKeySave", r.data.device);
      if (turn === generation) schedule(r.data.until ?? 0);
      return;
    }
    const pair = await crypto.subtle.generateKey({ name: "ECDSA", namedCurve: "P-256" }, false, ["sign", "verify"]);
    await put({ id: "", key: pair.privateKey }, "pending");
    if (!(await get("pending"))) return;
    const pub = b64u(await crypto.subtle.exportKey("spki", pair.publicKey));
    const r = await post("/_ir/api/device/bind", { key: pub });
    if (turn !== generation || r.status !== 200 || !r.data.device) return;
    await put({ id: r.data.device, key: pair.privateKey });
    if (turn === generation) schedule(r.data.until ?? 0);
  } catch {
    // No WebCrypto or IndexedDB here: the old cookie goes on as it was.
  }
}

/** Starts keeping this device's cookie fresh, once the page is up. */
export async function keepFresh() {
  listen();
  if (pending) return;
  const turn = ++generation;
  let s: Session;
  try {
    const r = await fetch("/_ir/api/session", { credentials: "same-origin", cache: "no-store" });
    if (turn !== generation) return;
    if (r.status === 429 || r.status >= 500) return retry(keepFresh);
    if (!r.ok) return;
    s = await r.json();
  } catch {
    if (turn === generation) retry(keepFresh);
    return;
  }
  if (turn !== generation) return;
  if (typeof s?.authenticated !== "boolean") return retry(keepFresh);
  if (!s.authenticated || s.local || !s.device) return;
  if (s.device.legacy) return void bind(turn);
  if (s.device.bound) schedule(s.device.until);
}

/** Lets this device's key go, as the login ends here (logged out). */
export async function forgetKey() {
  generation++;
  pending = undefined;
  schedule(0);
  document.removeEventListener("visibilitychange", watch);
  window.removeEventListener("online", online);
  const call = appCall();
  if (call) {
    await call("DeviceKeyForget").catch(() => {});
    return;
  }
  await put(null).catch(() => {});
  const d = await legacy();
  if (!d) return;
  await new Promise<void>((resolve) => {
    const tx = d.transaction("key", "readwrite");
    tx.objectStore("key").delete("self");
    tx.oncomplete = tx.onerror = tx.onabort = () => resolve();
  }).catch(() => {});
  d.close();
}
