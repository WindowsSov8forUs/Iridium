// Gate pages (login, join, 添加设备). UI only: the server makes every check.
'use strict';

// The theme saved by the web app wins over the system's; runs before the first paint.
try {
  const t = localStorage.getItem('theme');
  if (t === 'light' || t === 'dark') document.documentElement.dataset.theme = t;
} catch { /* storage unavailable */ }

const ZH = /^zh\b/i.test(navigator.language || '');
const S = {
  wait: ['正在检查', 'Checking'],
  entering: ['登录中', 'Logging in'],
  title: ['登录 Iridium', 'Sign in to Iridium'],
  signIn: ['用通行密钥登录', 'Sign in with a passkey'],
  addTitle: ['用已登录的设备添加', 'Add from a signed-in device'],
  linkPh: ['邀请链接', 'Invite link'],
  linkGo: ['打开', 'Open'],
  tabLogin: ['登录', 'Sign in'],
  tabAsk: ['申请账号', 'Apply'],
  askPh: ['名字或邀请链接', 'Name or invite link'],
  askGo: ['申请', 'Apply'],
  asking: ['等待批准', 'Waiting for approval'],
  pairCode: ['配对码', 'Pairing code'],
  undo: ['撤回', 'Withdraw'],
  askDenied: ['申请已拒绝', 'Declined'],
  askMany: ['待批准的申请过多', 'Too many requests waiting'],
  notLink: ['不是邀请链接', 'Not an invite link'],
  addHint: ['在已登录的设备上打开 {url} 输入', 'On a signed-in device, open {url} and enter it'],
  codeTitle: ['新设备上显示的代码', 'The code the new device shows'],
  devCodePh: ['代码', 'Code'],
  next: ['继续', 'Continue'],
  noCode: ['没有这个代码，或已过期', 'No such code, or it has expired'],
  backHome: ['回到 Iridium', 'Back to Iridium'],
  setupTitle: ['首次登录', 'First sign-in'],
  setup: ['在运行 Iridium 的终端输入以下命令，获取签发链接', 'Enter this command in the terminal running Iridium to get a sign-in link'],
  setupTerm: ['终端', 'Terminal'],
  copy: ['复制', 'Copy'],
  copied: ['已复制', 'Copied'],
  namePh: ['名字', 'Name'],
  enter: ['进入', 'Enter'],
  addTo: ['以 {name} 登录', 'Sign in as {name}'],
  // A login is this browser's: its key kept here (devicekey.go), so the line says where it stays.
  addsNote: ['登录保存在这个浏览器', 'The login is kept in this browser'],
  badLink: ['链接无效或已过期', 'This link is invalid or expired'],
  name_taken: ['已被占用', 'Already taken'],
  name_reserved: ['这个名字保留给系统', 'Reserved name'],
  name_invalid: ['只能用文字、数字、空格和 - _ .', 'Letters, digits, spaces and - _ . only'],
  name_too_long: ['最多 12 个字', '12 characters at most'],
  name_letter: ['不能是单个字母', 'Not a single letter'],
  offline: ['连不上，请检查网络', "Can't connect. Check the network."],
  tooMany: ['尝试太多次，请稍后再试', 'Too many attempts. Try again later.'],
  noPasskey: ['未绑定通行密钥', 'No passkey bound'],
  badOrigin: ['来源校验未通过', 'Origin check failed'],
  failed: ['出错了，请再试一次', 'Something went wrong. Try again.'],
  loginFailed: ['这个通行密钥不认识', 'This passkey is not recognized'],
  expired: ['已超时，请再试一次', 'Timed out. Try again.'],
  noSupport: ['这个浏览器不支持通行密钥', 'This browser does not support passkeys'],
  refused: ['这台设备拒绝了，换个浏览器试试', 'This device refused. Try another browser.'],
  noStore: ['这台设备没有可用的通行密钥存储', 'No passkey storage on this device'],
  cancelled: ['已取消，或超时', 'Cancelled, or timed out'],
  provider: ['系统通行密钥服务出错', 'The system passkey service failed'],
  browser: ['浏览器拒绝了', 'The browser refused'],
  back: ['返回', 'Back'],
  asks: ['请求登录', 'Asks to sign in'],
  newDevice: ['新设备', 'New device'],
  addedDevice: ['这个浏览器由其他设备添加，不能再添加设备', 'This browser was added by another device and cannot add one'],
  allow: ['允许', 'Allow'],
  deny: ['拒绝', 'Deny'],
  appAllowed: ['已登录', 'Signed in'],
  appBack: ['回到 Iridium 应用', 'Back to the Iridium app'],
  deviceAllowed: ['已添加', 'Added'],
  appOld: ['请先更新 Iridium 应用', 'Update the Iridium app first'],
  appDenied: ['已拒绝', 'Denied'],
  appExpired: ['请求无效或已过期', 'This request is invalid or expired'],
  passkey: ['通行密钥', 'Passkey'],
  bindKey: ['绑定通行密钥', 'Bind passkey'],
  boundKey: ['已绑定通行密钥', 'Passkey bound'],
  bindExists: ['这台设备已绑定通行密钥', 'A passkey is already bound on this device'],
  bindFailed: ['绑定失败', 'Failed to bind passkey'],
};
const t = (k) => (S[k] || [k, k])[ZH ? 0 : 1];

const $ = (id) => document.getElementById(id);
const TOKEN_KEY = 'ir-join';
const APP_KEY = 'ir-join-app';
const IN_APP_KEY = 'ir-join-in-app';

function b64uToBuf(s) {
  const b = atob(s.replace(/-/g, '+').replace(/_/g, '/').padEnd(Math.ceil(s.length / 4) * 4, '='));
  const u = new Uint8Array(b.length);
  for (let i = 0; i < b.length; i++) u[i] = b.charCodeAt(i);
  return u.buffer;
}

function bufToB64u(buf) {
  const u = new Uint8Array(buf);
  let s = '';
  for (let i = 0; i < u.length; i++) s += String.fromCharCode(u[i]);
  return btoa(s).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '');
}

function nextUrl() {
  const n = new URLSearchParams(location.search).get('next') || '/';
  const ok = n.startsWith('/') && !n.startsWith('//') && !/[\\\x00-\x1f\x7f]/.test(n) && (!/^\/_ir(\/|\?|$)/.test(n) || /^\/_ir\/link\?code=[a-f0-9]{32}$/.test(n)) ? n : '/';
  // The page's own place (#/s/…) is not sent to the server: a redirect here keeps it in the hash.
  return location.pathname === '/_ir/login' && location.hash && !ok.includes('#') ? ok + location.hash : ok;
}

async function api(path, body) {
  const r = await fetch(path, {
    method: body === undefined ? 'GET' : 'POST',
    headers: body === undefined ? {} : { 'content-type': 'application/json' },
    body: body === undefined ? undefined : JSON.stringify(body),
    credentials: 'same-origin',
    cache: 'no-store',
  });
  let data = {};
  try { data = await r.json(); } catch { /* empty body */ }
  return { status: r.status, data };
}

// --- this device's key (内置验证器; webapp/devicekey.go) ---
// An ECDSA P-256 pair made here, its private half not extractable, kept in IndexedDB (database
// "ir-key", store "key", record "self": {id, key}); the web app (web/src/devicekey.ts) reads the
// same record. Its public half goes with the login; the next cookie is had by signing.
// Not "ir-device" any more: that is the device cache's too (web/public/sw.js), and whichever made
// it first had its stores alone: where the web app had run, no key could be kept, every login
// there was the browser session's (未绑定), the desktop app's gone at each restart. A key kept
// there before is still read (legacyGet) and moved over.

/** Desktop app bridge call (internal/desktop/bridge.go shim): keeps device keys in native
 *  0600 storage so WKWebView never touches IndexedDB CryptoKey or the macOS Keychain. */
const appCall = () => (typeof window._irAppCall === 'function' ? window._irAppCall : null);

const KEY_DB = 'ir-key';

function idb() {
  return new Promise((resolve, reject) => {
    const r = indexedDB.open(KEY_DB, 1);
    r.onupgradeneeded = () => r.result.createObjectStore('key');
    r.onsuccess = () => {
      r.result.onversionchange = () => r.result.close();
      resolve(r.result);
    };
    r.onerror = () => reject(r.error);
  });
}

/** A key kept in "ir-device" (before 2026-12-08), if that database has the store; none made. */
function legacyGet(name) {
  return new Promise((resolve) => {
    let r;
    try { r = indexedDB.open('ir-device'); } catch { return resolve(null); }
    r.onupgradeneeded = () => r.transaction.abort(); // not there: not made either
    r.onerror = () => resolve(null);
    r.onblocked = () => resolve(null);
    r.onsuccess = () => {
      const db = r.result;
      if (!db.objectStoreNames.contains('key')) { db.close(); return resolve(null); }
      try {
        const q = db.transaction('key').objectStore('key').get(name);
        q.onsuccess = () => { db.close(); resolve(q.result || null); };
        q.onerror = () => { db.close(); resolve(null); };
      } catch { db.close(); resolve(null); }
    };
  });
}

async function keyGet(name = 'self') {
  const call = appCall();
  if (call) {
    if (name !== 'self') return null;
    try {
      const id = await call('DeviceKeyGet');
      return typeof id === 'string' && id ? { id, native: true } : null;
    } catch { return null; }
  }
  try {
    const db = await idb();
    const got = await new Promise((resolve, reject) => {
      const q = db.transaction('key').objectStore('key').get(name);
      q.onsuccess = () => resolve(q.result || null);
      q.onerror = () => reject(q.error);
    });
    if (got || name !== 'self') return got;
    const old = await legacyGet(name);
    if (old && old.id && old.key) await keyPut(old).catch(() => {});
    return old;
  } catch { return null; }
}

async function keyPut(rec, name = 'self') {
  const db = await idb();
  await new Promise((resolve, reject) => {
    const tx = db.transaction('key', 'readwrite');
    tx.objectStore('key').put(rec, name);
    tx.oncomplete = resolve;
    tx.onerror = () => reject(tx.error);
  });
}

/** A new key for this device, kept aside till its login is made (the one before stays till then);
 *  null where it cannot be kept: no WebCrypto, no IndexedDB (a private window that drops it). Then
 *  the login is the browser session's only (未绑定). */
async function newKey() {
  const call = appCall();
  if (call) {
    try {
      const pub = await call('DeviceKeyNew');
      return typeof pub === 'string' && pub ? { native: true, pub } : null;
    } catch { return null; }
  }
  try {
    const pair = await crypto.subtle.generateKey({ name: 'ECDSA', namedCurve: 'P-256' }, false, ['sign', 'verify']);
    await keyPut({ id: '', key: pair.privateKey }, 'pending');
    const got = await keyGet('pending');
    if (!got || !got.key) return null;
    return { pair, pub: bufToB64u(await crypto.subtle.exportKey('spki', pair.publicKey)) };
  } catch { return null; }
}

/** The key made for this login is its device's: named by its ID. */
async function keyNamed(k, id) {
  if (!k || !id) return;
  const call = appCall();
  if (call) {
    if (k.native) await call('DeviceKeySave', id).catch(() => {});
    return;
  }
  await keyPut({ id, key: k.pair.privateKey }).catch(() => {});
}

/** Signs a challenge with this device's key to get the next cookie. */
async function proof(rec) {
  const c = await api('/_ir/api/device/challenge', { device: rec.id });
  if (c.status !== 200) return c;
  if (!c.data?.nonce) throw new Error('missing challenge');
  const call = appCall();
  let signature;
  if (call && rec.native) {
    signature = await call('DeviceKeySign', rec.id, c.data.nonce);
    if (typeof signature !== 'string' || !signature) throw new Error('native sign failed');
  } else {
    const msg = new TextEncoder().encode(`iridium-device-proof\n${location.origin}\n${rec.id}\n${c.data.nonce}`);
    const sig = await crypto.subtle.sign({ name: 'ECDSA', hash: 'SHA-256' }, rec.key, msg);
    signature = bufToB64u(sig);
  }
  return api('/_ir/api/device/renew', { device: rec.id, nonce: c.data.nonce, signature });
}

function encodeCredential(c) {
  const r = c.response;
  const out = {
    id: c.id,
    rawId: bufToB64u(c.rawId),
    type: c.type,
    clientExtensionResults: c.getClientExtensionResults ? c.getClientExtensionResults() : {},
    response: { clientDataJSON: bufToB64u(r.clientDataJSON) },
  };
  if (c.authenticatorAttachment) out.authenticatorAttachment = c.authenticatorAttachment;
  out.response.authenticatorData = bufToB64u(r.authenticatorData);
  out.response.signature = bufToB64u(r.signature);
  if (r.userHandle) out.response.userHandle = bufToB64u(r.userHandle);
  return out;
}

const decodeIds = (list) => (list || []).map((c) => ({ ...c, id: b64uToBuf(c.id) }));

function view(name) {
  for (const v of ['wait', 'login', 'join', 'app', 'code', 'bind', 'bad', 'done']) {
    const el = $('v-' + v);
    if (el) el.hidden = v !== name;
  }
  if ($('tabs')) $('tabs').hidden = true; // showLogin's
  title({ login: 'title', join: 'title', code: 'codeTitle', bind: 'passkey', bad: 'badLink' }[name]);
  status('');
  if (name !== 'wait') formed();
}

/** What the page is for, at the form's top; none where the form says it itself. */
function title(k, text) {
  const el = $('title');
  if (!el) return;
  el.textContent = text || (k ? t(k) : '');
  el.hidden = !el.textContent;
}

function status(msg, isError = false) {
  $('status').textContent = msg;
  $('status').classList.toggle('error', isError);
}

function requestError(r) {
  if (r.status === 429) return t('tooMany');
  if (r.data?.code === 'no_passkey') return t('noPasskey');
  if (r.data?.code === 'bad_origin') return t('badOrigin');
  return t('failed');
}

// A refusal faster than anyone could cancel: the device has no usable passkey provider.
const INSTANT_FAIL_MS = 1500;

function ceremonyError(err, startedAt) {
  const name = (err && err.name) || 'Error';
  if (name === 'InvalidStateError') return t('refused');
  if (name === 'NotAllowedError') return performance.now() - startedAt < INSTANT_FAIL_MS ? t('noStore') : t('cancelled');
  if (name === 'NotReadableError') return t('provider');
  return `${t('browser')} (${name})`;
}

/** Disable the buttons while fn runs and spin the one that started it. */
async function busy(btn, fn) {
  const buttons = [...document.querySelectorAll('.card button')];
  const was = buttons.map((b) => b.disabled);
  for (const b of buttons) b.disabled = true;
  btn.setAttribute('aria-busy', 'true');
  try {
    await fn();
  } catch {
    status(t('offline'), true);
  } finally {
    btn.removeAttribute('aria-busy');
    buttons.forEach((b, i) => { b.disabled = was[i]; });
  }
}

/** In: the tiles in the form's place till the next page is there (kumo, 2026-12-23). */
function enter(url) {
  keep(BEEN_KEY, '1');
  view('wait');
  document.querySelector('.ir-wait')?.setAttribute('aria-label', t('entering'));
  location.replace(url);
}

async function login(then = () => enter(nextUrl())) {
  if (!window.PublicKeyCredential) return status(t('noSupport'), true);
  status('');
  const opt = await api('/_ir/api/login/options', {});
  if (opt.status !== 200) return status(requestError(opt), true);
  const o = opt.data.options;
  o.challenge = b64uToBuf(o.challenge);
  if (o.allowCredentials) o.allowCredentials = decodeIds(o.allowCredentials);
  let cred;
  const startedAt = performance.now();
  try {
    cred = await navigator.credentials.get({ publicKey: o });
  } catch (err) {
    status(ceremonyError(err, startedAt), true);
    return;
  }
  const k = await newKey();
  const v = await api('/_ir/api/login/verify', { flow: opt.data.flow, response: encodeCredential(cred), key: k ? k.pub : undefined });
  if (v.status === 200) {
    await keyNamed(k, v.data.device);
    await then();
  } else status(v.status === 429 ? t('tooMany') : v.data.code === 'flow_expired' ? t('expired') : t('loginFailed'), true);
}

// --- join: an issued link (签发) ---

let token = '';
// The desktop app opens the invite with app=<its login request> and name=<its name> (docs/app.md
// "登录"): the name is filled in, and once in the page goes on to that request.
let appId = '';
// The desktop app's own window opens the link itself (docs/app.md "登录", 2026-12-07): its
// request and secret after the token, #<token>&app=<id>&secret=<secret>; entered with them, the
// device is the app's, and on to the home page.
let appJoin = null;
let checkSeq = 0;
let checkTimer = 0;

function nameNote(code) {
  $('name-note').textContent = code ? t('name_' + code) : '';
  $('name').setAttribute('aria-invalid', code ? 'true' : 'false');
}

async function checkName() {
  const name = $('name').value;
  const seq = ++checkSeq;
  if (!name.trim()) {
    nameNote('');
    $('join').disabled = true;
    return;
  }
  const r = await api('/_ir/api/join/check', { token, name });
  if (seq !== checkSeq) return; // typed again meanwhile
  if (r.status === 403) return badLink();
  if (r.status !== 200) return status(requestError(r), true);
  nameNote(r.data.nameError || '');
  $('join').disabled = !!r.data.nameError;
}

function badLink() {
  try { sessionStorage.removeItem(TOKEN_KEY); } catch { /* ignore */ }
  view('bad');
}

async function join(add) {
  status('');
  const k = await newKey();
  const v = await api('/_ir/api/join/enter', { token, name: add ? undefined : $('name').value, key: k ? k.pub : undefined, app: appJoin || undefined });
  if (v.status === 200) {
    await keyNamed(k, v.data.device);
    try { sessionStorage.removeItem(TOKEN_KEY); sessionStorage.removeItem(APP_KEY); sessionStorage.removeItem(IN_APP_KEY); } catch { /* ignore */ }
    enter(appId && !appJoin ? '/_ir/app?id=' + encodeURIComponent(appId) : '/');
  } else if (v.status === 403 && v.data.code === 'app_expired') status(t('appExpired'), true);
  else if (v.status === 403) badLink();
  else if (v.status === 409 && v.data.nameError) nameNote(v.data.nameError);
  else status(requestError(v), true);
}

async function initBind() {
  const key = location.hash.slice(1);
  history.replaceState(null, '', location.pathname + location.search);
  if (!key) return view('bad');
  view('bind');
  const btn = $('bind-key');
  btn.disabled = true;
  if (!window.PublicKeyCredential) return status(t('noSupport'), true);
  const r = await api('/_ir/api/bind/options', { token: key });
  if (r.status !== 200) return view('bad');
  const o = r.data.options;
  const publicKey = typeof PublicKeyCredential.parseCreationOptionsFromJSON === 'function'
    ? PublicKeyCredential.parseCreationOptionsFromJSON(o)
    : { ...o, challenge: b64uToBuf(o.challenge), user: { ...o.user, id: b64uToBuf(o.user.id) }, excludeCredentials: decodeIds(o.excludeCredentials) };
  btn.disabled = false;
  btn.onclick = () => busy(btn, async () => {
    let cred;
    try {
      cred = await navigator.credentials.create({ publicKey });
    } catch (e) {
      const message = {
        NotAllowedError: 'cancelled', AbortError: 'cancelled',
        InvalidStateError: 'bindExists', NotSupportedError: 'noSupport',
      }[e?.name] || 'bindFailed';
      return status(t(message), true);
    }
    if (!cred) return status(t('cancelled'), true);
    const att = cred.response;
    const response = typeof cred.toJSON === 'function' ? cred.toJSON() : {
      id: cred.id, rawId: bufToB64u(cred.rawId), type: cred.type,
      clientExtensionResults: cred.getClientExtensionResults(),
      response: { attestationObject: bufToB64u(att.attestationObject), clientDataJSON: bufToB64u(att.clientDataJSON), transports: att.getTransports?.() || [] },
    };
    const v = await api('/_ir/api/bind/verify', { flow: r.data.flow, response });
    if (v.status !== 200) {
      view('bad');
      title(v.status === 403 ? 'badLink' : 'bindFailed');
      return;
    }
    view('done');
    title('boundKey');
  });
}

async function initJoin() {
  // The token is in the fragment, which never reaches the server. Take it out of the
  // address bar (and history); keep it for this tab in case the page reloads.
  const hash = location.hash.slice(1);
  const cut = hash.indexOf('&');
  token = cut < 0 ? hash : hash.slice(0, cut);
  if (cut >= 0) {
    const f = new URLSearchParams(hash.slice(cut + 1));
    if (f.get('app') && f.get('secret')) appJoin = { id: f.get('app'), secret: f.get('secret') };
  }
  const q = new URLSearchParams(location.search);
  appId = q.get('app') || '';
  const asked = (q.get('name') || '').trim();
  try {
    if (token) sessionStorage.setItem(TOKEN_KEY, token);
    else token = sessionStorage.getItem(TOKEN_KEY) || '';
    if (appId) sessionStorage.setItem(APP_KEY, appId);
    else appId = sessionStorage.getItem(APP_KEY) || '';
    if (appJoin) sessionStorage.setItem(IN_APP_KEY, JSON.stringify(appJoin));
    else if (hash) sessionStorage.removeItem(IN_APP_KEY);
    else appJoin = JSON.parse(sessionStorage.getItem(IN_APP_KEY) || 'null');
  } catch { /* storage unavailable */ }
  if (location.hash) history.replaceState(null, '', location.pathname);
  if (!token) return badLink();

  const r = await api('/_ir/api/join/check', { token });
  if (r.status === 403) return badLink();
  if (r.status !== 200) {
    view('join');
    return status(requestError(r), true);
  }
  view('join');
  const input = $('name');
  const add = !!r.data.add;
  input.oninput = () => {
    clearTimeout(checkTimer);
    $('join').disabled = true;
    checkTimer = setTimeout(() => checkName().catch(() => status(t('offline'), true)), 250);
  };
  $('join-form').onsubmit = (e) => {
    e.preventDefault();
    if (!$('join').disabled) busy($('join'), () => join(add));
  };
  // Above the key: the login's name when issued for one, and where the login is kept (this
  // browser; not said in the desktop app's own window, whose login is the app's).
  const adds = $('adds');
  const lines = [];
  if (add) title('', t('addTo').replace('{name}', r.data.name));
  if (!appJoin) lines.push(Object.assign(document.createElement('span'), { textContent: t('addsNote') }));
  adds.replaceChildren(...lines);
  adds.hidden = !lines.length;
  if (add) {
    // Issued for a login there: no name to choose, the login's.
    input.hidden = true;
    $('join').disabled = false;
    return;
  }
  if (r.data.name) {
    input.value = r.data.name;
    $('join').disabled = false;
  } else if (asked) {
    // The app's name: checked as one typed is.
    input.value = asked;
    checkName().catch(() => status(t('offline'), true));
  }
  input.focus();
}

// --- logging in ---

/** A temporary failure leaves the login and native device key in place. */
async function renewByKey(then) {
  const rec = await keyGet();
  if (!rec || !rec.id || (!rec.key && !rec.native)) return 'denied';
  let r;
  try {
    r = await proof(rec);
    if (r.status === 403 && r.data?.code === 'bad_proof') r = await proof(rec);
  } catch { return 'transient'; }
  if (r.status === 200 && r.data?.ok) {
    await then();
    return 'ok';
  }
  if (![400, 401, 403].includes(r.status)) return 'transient';
  return 'denied';
}

let addTimer = 0;
/** The 添加设备 request asked ahead, as the login page shows: its code drawn before its key is
 *  pressed, so it comes whole (kumo, 2026-12-02: it came empty, then the code). */
let added = null;
const ADD_KEY = 'ir-add';

/** Asks for a request (or takes the one this tab asked): its id, code and secret, or its error. */
async function askAdd() {
  // The one this tab asked before (its key pressed back and forth, the page reloaded), while it
  // is good: one request, not one each time (kumo, 2026-12-02: 尝试太多次).
  try {
    const k = JSON.parse(sessionStorage.getItem(ADD_KEY) || 'null');
    if (k && Date.now() - k.at < 8 * 60_000) return k;
  } catch { /* storage unavailable */ }
  const secret = bufToB64u(crypto.getRandomValues(new Uint8Array(32)).buffer);
  const verifier = bufToB64u(await crypto.subtle.digest('SHA-256', new TextEncoder().encode(secret)));
  const s = await api('/_ir/api/app/start', { device: true, verifier });
  if (s.status !== 200) return { error: requestError(s) };
  const a = { id: s.data.id, code: s.data.code, secret, at: Date.now() };
  try { sessionStorage.setItem(ADD_KEY, JSON.stringify(a)); } catch { /* storage unavailable */ }
  return a;
}

/** The request is over (denied, lapsed, used): the next one is asked anew. */
function dropAdd() {
  added = null;
  try { sessionStorage.removeItem(ADD_KEY); } catch { /* storage unavailable */ }
}

/** Its code, and where a signed-in device types it: the identity page has no 添加设备 (kumo, 2026-12-07). */
function drawAdd(a) {
  $('add-code').textContent = a.code;
  document.querySelector('#add .note').textContent = t('addHint').replace('{url}', location.host + '/_ir/app');
}

/** One state of the login view's cell: the two ways, or 添加设备. */
function showAdd(on) {
  $('ways').classList.toggle('off', on);
  $('add').classList.toggle('off', !on);
  $('ways').setAttribute('aria-hidden', on);
  $('add').setAttribute('aria-hidden', !on);
}

/** 添加设备: this page asks; a logged-in device allows it; then the page logs in with its key. */
async function startAdd(then) {
  clearTimeout(addTimer);
  // One asked ahead and not near its 10 minutes is used as it is.
  const a = added && Date.now() - added.at < 8 * 60_000 ? added : await askAdd();
  if (!a.error) added = a;
  if (a.error) {
    showAdd(false);
    return status(a.error, true);
  }
  drawAdd(a);
  const poll = async () => {
    if ($('v-login').hidden || $('add').classList.contains('off')) return; // left for another way; the request lapses by itself
    let p;
    try { p = await api('/_ir/api/app/poll', { id: a.id, secret: a.secret }); } catch { addTimer = setTimeout(poll, 4000); return; }
    if (p.status === 404 || p.data.status === 'denied') return dropAdd(), startAdd(then); // over: a new one
    if (p.data.status !== 'allowed') { addTimer = setTimeout(poll, 2000); return; }
    const k = await newKey();
    const f = await api('/_ir/api/app/finish', { ticket: p.data.ticket, key: k ? k.pub : undefined });
    dropAdd();
    if (f.status === 200) {
      await keyNamed(k, f.data.device);
      await then();
    } else startAdd(then);
  };
  addTimer = setTimeout(poll, 2000);
}

/** An invite link as pasted or typed: its join page (another Iridium's too), or null. A bare
 *  token is this Iridium's. */
function inviteUrl(v) {
  v = v.trim();
  if (/^[A-Za-z0-9_-]{20,}$/.test(v)) return location.origin + '/_ir/join#' + v;
  if (v.startsWith('/_ir/join#') && v.length > 10) return location.origin + v;
  let u;
  try { u = new URL(v); } catch { return null; }
  // https, or this page's own origin (a page on http://localhost or http://IP:port).
  if (!(u.protocol === 'https:' || u.origin === location.origin)) return null;
  if (u.pathname !== '/_ir/join' || u.hash.length < 2) return null;
  return u.href;
}

/** The invite link's field: Enter, its key or a paste opens the link's join page. `ask`: what a name
 *  in it does (申请账号); none, it takes links alone. */
function linkField(nextAppId = '', ask = null) {
  const input = $('link');
  // No name has : or / (gate.NormalizeName).
  const named = (v) => !!ask && !!v.trim() && !inviteUrl(v) && !/[/:]/.test(v);
  const drawn = () => {
    const name = named(input.value);
    $('link-go').disabled = !input.value.trim();
    $('link-go').classList.toggle('ask', name);
    $('link-go').setAttribute('aria-label', t(name ? 'askGo' : 'linkGo'));
  };
  const go = (v) => {
    if (named(v)) return ask(v.trim());
    const raw = inviteUrl(v);
    if (!raw) return status(t('notLink'), true), input.setAttribute('aria-invalid', 'true');
    let target = raw;
    if (nextAppId) {
      try {
        const u = new URL(raw);
        if (u.origin === location.origin) {
          u.searchParams.set('app', nextAppId);
          target = u.href;
        }
      } catch { /* keep raw */ }
    }
    location.assign(target);
  };
  input.placeholder = t(ask ? 'askPh' : 'linkPh');
  input.setAttribute('aria-label', input.placeholder);
  input.value = '';
  input.removeAttribute('aria-invalid');
  drawn();
  input.oninput = () => {
    drawn();
    input.removeAttribute('aria-invalid');
    status('');
  };
  input.onpaste = (e) => {
    const v = (e.clipboardData && e.clipboardData.getData('text') || '').trim();
    if (!v || named(v)) return; // a name is not sent by its paste
    e.preventDefault();
    input.value = v;
    drawn();
    go(v);
  };
  $('link-form').onsubmit = (e) => {
    e.preventDefault();
    if (input.value.trim()) go(input.value);
  };
}

// --- applying for a login (申请账号; ask.go) ---
// One application a browser, kept with its secret till it is answered or taken back: the page
// closed and opened again waits on.

const ASK_KEY = 'ir-ask';
/** Set where one has logged in: its page starts at 登录 (web/src/devicekey.ts forgetKey sets it too). */
const BEEN_KEY = 'ir-been';
const keep = (k, v) => {
  try { v === null ? localStorage.removeItem(k) : localStorage.setItem(k, v); } catch { /* storage unavailable */ }
};
const kept = (k) => {
  try { return localStorage.getItem(k); } catch { return null; }
};

/** {id, secret, code, name, at}, or null. */
let asked = null;
let askTimer = 0;
function readAsked() {
  if (asked) return;
  try { asked = JSON.parse(kept(ASK_KEY) || 'null'); } catch { asked = null; }
}
function setAsked(a) {
  asked = a;
  keep(ASK_KEY, a && JSON.stringify(a));
}

/** Applies by name; what is wrong with it is said under the field. */
async function apply(name) {
  status('');
  const secret = bufToB64u(crypto.getRandomValues(new Uint8Array(32)).buffer);
  const verifier = bufToB64u(await crypto.subtle.digest('SHA-256', new TextEncoder().encode(secret)));
  const r = await api('/_ir/api/app/start', { device: true, verifier, ask: { name, way: 'use' } });
  if (r.status === 200) return setAsked({ id: r.data.id, code: r.data.code, secret, name, at: Date.now() }), true;
  if (r.data.nameError) $('link').setAttribute('aria-invalid', 'true');
  status(r.data.nameError ? t('name_' + r.data.nameError) : r.status === 429 ? t('askMany') : requestError(r), true);
  return false;
}

/** The two halves of the login page: 登录 (a passkey, 添加设备) and 申请账号 (a name to apply by or an
 *  invite link; applied, its code till it is answered). `been`: one has logged in here. */
function loginTabs(ways, been, then) {
  const tabs = { login: $('tab-login'), ask: $('tab-ask') };
  let at = asked || !been ? 'ask' : 'login';
  const draw = (name = '') => {
    clearTimeout(askTimer);
    for (const k in tabs) tabs[k].setAttribute('aria-selected', k === at);
    const ask = at === 'ask';
    $('login').hidden = ask || !ways.passkey;
    $('add-open').hidden = $('add').hidden = ask;
    $('link-form').hidden = !ask || !!asked;
    $('asked').hidden = $('ask-undo').hidden = !ask || !asked;
    if (!ask) return;
    if (asked) {
      $('ask-code').textContent = asked.code;
      return void poll();
    }
    linkField('', (v) => busy($('link-go'), async () => { if (await apply(v)) turn(); }));
    if (name) {
      $('link').value = name;
      $('link').oninput();
    }
  };
  const turn = (name) => {
    status('');
    draw(name);
    $('ways').classList.remove('turned');
    void $('ways').offsetWidth;
    $('ways').classList.add('turned');
  };
  /** Asks how it stands, as the desktop app does: every 3 s for ten minutes, then every 30. */
  const poll = async () => {
    clearTimeout(askTimer);
    const a = asked;
    const shown = () => asked === a && at === 'ask' && !$('v-login').hidden;
    if (!a || !shown()) return;
    const again = () => { if (shown()) askTimer = setTimeout(poll, Date.now() - a.at < 10 * 60_000 ? 3000 : 30_000); };
    let p;
    try { p = await api('/_ir/api/app/poll', { id: a.id, secret: a.secret }); } catch { return again(); }
    if (!shown()) return;
    if (p.status === 404) {
      // Over: another tab here had it, and this browser's key logs in; or it is no more.
      setAsked(null);
      return void initLogin();
    }
    if (p.data.status === 'denied') {
      setAsked(null);
      api('/_ir/api/app/close', { id: a.id, secret: a.secret }).catch(() => {});
      turn(a.name);
      return status(t('askDenied'), true);
    }
    if (p.data.status !== 'allowed') return again();
    const k = await newKey();
    let f;
    try { f = await api('/_ir/api/app/finish', { ticket: p.data.ticket, key: k ? k.pub : undefined }); } catch { return again(); }
    if (f.status !== 200) return again();
    setAsked(null);
    await keyNamed(k, f.data.device);
    await then();
  };
  for (const k in tabs)
    tabs[k].onclick = () => {
      if (k === at) return;
      at = k;
      clearTimeout(addTimer);
      showAdd(false);
      turn();
    };
  $('ask-undo').onclick = () => busy($('ask-undo'), async () => {
    const a = asked;
    const r = await api('/_ir/api/app/close', { id: a.id, secret: a.secret });
    if (r.status !== 200 && r.status !== 404) return status(requestError(r), true);
    setAsked(null);
    turn(a.name);
  });
  // A phone's page put away asks nothing: at once as it is back.
  document.onvisibilitychange = () => { if (!document.hidden && asked) void poll(); };
  title('');
  $('tabs').hidden = false;
  draw();
}

let setupCopyTimer;
function bindSetupCopy() {
  const btn = $('setup-copy');
  if (!btn || btn.dataset.bound) return;
  btn.dataset.bound = '1';
  btn.onclick = () => {
    const cmd = ($('setup-cmd')?.textContent || 'ir invite').trim();
    const done = () => {
      const label = $('setup-copy-label');
      if (!label) return;
      label.textContent = t('copied');
      clearTimeout(setupCopyTimer);
      setupCopyTimer = setTimeout(() => { label.textContent = t('copy'); }, 1500);
    };
    if (navigator.clipboard?.writeText) {
      navigator.clipboard.writeText(cmd).then(done, () => done());
      return;
    }
    try {
      const ta = document.createElement('textarea');
      ta.value = cmd;
      ta.setAttribute('readonly', '');
      ta.style.position = 'fixed';
      ta.style.opacity = '0';
      document.body.appendChild(ta);
      ta.select();
      document.execCommand('copy');
      ta.remove();
    } catch { /* clipboard unavailable */ }
    done();
  };
}

function showLogin(s, then, been) {
  view('login');
  clearTimeout(addTimer);
  const canAdd = !!(window.crypto && crypto.subtle);
  const setup = !!s.setup;
  $('setup').hidden = !setup;
  title(setup ? 'setupTitle' : 'title');
  $('pick').hidden = false;
  const passkey = !!s.passkey && !setup && !!window.PublicKeyCredential;
  $('login').hidden = !passkey;
  $('add-open').hidden = !canAdd || setup;
  $('link-form').hidden = false;
  $('add').hidden = !canAdd || setup;
  showAdd(false);
  linkField();
  bindSetupCopy();
  $('login').onclick = () => busy($('login'), () => login(then));
  if (canAdd && !setup && !added) askAdd().then((a) => { if (!a.error) (added = a), drawAdd(a); }, () => {});
  $('add-open').onclick = () => {
    status('');
    if (added) drawAdd(added);
    showAdd(true);
    startAdd(then).catch(() => (showAdd(false), status(t('offline'), true)));
  };
  $('add-back').onclick = () => {
    clearTimeout(addTimer);
    status('');
    showAdd(false);
  };
  if (canAdd && !setup) loginTabs({ passkey }, been, then);
}

// Retry only while the initial login check owns the page. A prompt already
// open for a passkey or an authenticator code must never be replaced.
let retryLogin;
let loginTimer;
let loginFailures = 0;
function retryGate() {
  if (!retryLogin) return;
  const run = retryLogin;
  retryLogin = undefined;
  clearTimeout(loginTimer);
  void run();
}
window.addEventListener('online', () => {
  loginFailures = 0;
  retryGate();
});

async function loginSession(then, retry) {
  let r;
  try { r = await api('/_ir/api/session'); } catch { /* retry below */ }
  if (r?.status === 200 && typeof r.data?.authenticated === 'boolean') {
    window.__irSession = r.data;
    if (r.data.authenticated) {
      await then();
      return;
    }
    const state = await renewByKey(then);
    if (state === 'ok') return;
    if (state === 'denied') return r.data;
  } else if (r && [400, 401, 403].includes(r.status)) {
    return {};
  }
  view('wait');
  retryLogin = retry;
  loginTimer = setTimeout(retryGate, [3000, 6000, 12000, 30000][Math.min(loginFailures++, 3)]);
}

async function initLogin() {
  const then = () => enter(nextUrl());
  const s = await loginSession(then, initLogin);
  if (!s) return;
  if (inApp) return needLogin(); // the app's own page instead
  loginShown = true;
  readAsked();
  const been = !!kept(BEEN_KEY) || !!(await keyGet())?.id;
  showLogin(s, then, been);
}

// --- a device asking (添加设备), or the desktop app, seen on a logged-in one ---

/** The page as it is on a logged-in device: another asks to log in as this login. */
async function initApp() {
  const q = new URLSearchParams(location.search);
  if (q.has('done')) return allowed(true, true); // led back by the app, which has its yes
  const id = q.get('id') || '';
  // With no id the logged-in device is entering another device's code.
  const then = () => (id ? showApp(id) : showCode());
  const s = await loginSession(then, initApp);
  if (!s) return;
  const hasPasskey = !!s.passkey && !s.setup && !!window.PublicKeyCredential;
  view('login');
  showAdd(false);
  $('add').hidden = true; // no 添加设备 here: a device added that way cannot approve (added_device)
  $('add-open').hidden = true;
  if (hasPasskey) {
    $('setup').hidden = true;
    $('link-form').hidden = true;
    $('login').hidden = false;
    $('login').onclick = () => busy($('login'), () => login(then));
    return;
  }
  $('setup').hidden = !s.setup;
  if (s.setup) title('setupTitle');
  $('login').hidden = true;
  $('link-form').hidden = false;
  linkField(id);
  bindSetupCopy();
  if (!s.setup) status(t('noPasskey'));
}

const regionName = (code) => {
  try { return new Intl.DisplayNames([ZH ? 'zh-CN' : 'en'], { type: 'region' }).of(code) || code; } catch { return code; }
};

/** 添加设备 on a logged-in device: the code the new one shows, then what asks (showApp). */
function showCode() {
  view('code');
  const input = $('dev-code');
  const ok = () => input.value.replace(/[^0-9a-z]/gi, '').length === 6;
  input.oninput = () => {
    $('code-go').disabled = !ok();
    status('');
  };
  $('code-form').onsubmit = (e) => {
    e.preventDefault();
    if (!ok()) return;
    busy($('code-go'), async () => {
      const r = await api('/_ir/api/app/code', { code: input.value });
      if (r.status === 200) return showApp(r.data.id);
      if (r.status === 403 && r.data.code === 'added_device') return done(t('addedDevice'));
      status(r.status === 404 ? t('noCode') : requestError(r), true);
      input.select();
    });
  };
  input.focus();
}

async function showApp(id) {
  const r = await api('/_ir/api/app/info', { id });
  if (r.status === 403 && r.data.code === 'added_device') return done(t('addedDevice'));
  if (r.status !== 200 || r.data.answered) return done(t('appExpired'));
  if (r.data.old) return done(t('appOld'));
  view('app');
  const named = r.data.app || r.data.cli;
  // What asks at the top left: its face (a computer, or a phone), its badge, its name; 请求登录 · where.
  $('app-ask').textContent = named ? r.data.name : r.data.platform || t('newDevice');
  $('app-from').textContent = [t('asks'), r.data.place ? regionName(r.data.place) : ''].filter(Boolean).join(' · ');
  const phone = r.data.phone || (!named && /iPhone|iPad|Android/.test(r.data.platform || ''));
  $('ask-computer').toggleAttribute('hidden', phone); // an SVG has no .hidden
  $('ask-phone').toggleAttribute('hidden', !phone);
  $('ask-badge').textContent = r.data.app ? 'Ir' : '>_';
  $('ask-badge').hidden = !named;
  const answer = (allow) => async () => {
    const a = await api('/_ir/api/app/answer', { id, allow });
    // The app's, from another network: this browser takes its yes to the app on this computer,
    // which leads it back here (?done).
    if (a.status === 200 && a.data.to) location.replace(a.data.to);
    else if (a.status === 200 && allow) allowed(!!r.data.app, r.data.phone);
    else if (a.status === 200) done(t('appDenied'));
    else if (a.status === 404 || a.status === 409) done(t('appExpired'));
    else if (a.status === 403 && a.data.code === 'added_device') done(t('addedDevice'));
    else status(requestError(a), true);
  };
  $('app-allow').onclick = () => busy($('app-allow'), answer(true));
  $('app-deny').onclick = () => busy($('app-deny'), answer(false));
}

/** Allowed: the desktop app comes to the front by itself (applogin.go); this tab closes if the
 *  browser lets a page close its tab (kumo, 2026-11-22), else it says so, large. A device added:
 *  it is in. The phone's app, allowed on that phone: its own link leads back to it, taken at once
 *  where the browser lets a page open an app, else pressed. */
function allowed(app, phone) {
  view('done');
  title(app ? 'appAllowed' : 'deviceAllowed');
  const back = $('done-back');
  const link = phone && /Android/.test(navigator.userAgent);
  document.querySelector('#v-done .note').textContent = app && !link ? t('appBack') : '';
  back.hidden = app && !link;
  if (link) {
    back.href = 'iridium://open';
    back.className = 'btn';
    back.textContent = t('appBack');
    location.href = back.href;
    return;
  }
  if (app) setTimeout(() => window.close(), 600);
}

function done(msg) {
  view('bad');
  title('', msg);
  $('bad-back').hidden = location.pathname !== '/_ir/app'; // a signed-in device came here to let one in
}

/** The desktop app's web view with its ticket (/_ir/app/finish?ticket=…): its key made, it is in. */
async function initFinish() {
  const ticket = new URLSearchParams(location.search).get('ticket') || '';
  history.replaceState(null, '', location.pathname);
  const k = await newKey();
  const f = await api('/_ir/api/app/finish', { ticket, key: k ? k.pub : undefined });
  if (f.status !== 200) return location.replace('/_ir/login');
  await keyNamed(k, f.data.device);
  enter('/');
}

/** In the desktop app's window (its bridge there: window._wails) this login page is the app's own
 *  instead: there the passkey is used from the system's browser (applogin.go). The bridge comes
 *  once the page has loaded (wails:runtime-config-ready), or is there already. */
let inApp = false;
let loginShown = false;

function needLogin() {
  view('wait');
  window._wails.invoke('ir:needlogin');
}

function watchForApp() {
  const found = () => {
    const w = window._wails;
    if (inApp || !w || typeof w.invoke !== 'function') return;
    inApp = true;
    if (loginShown) needLogin(); // came after the page had decided
  };
  window.addEventListener('wails:runtime-config-ready', found);
  found();
}

// This Iridium's face, shown once it has come; none set (404), the place stays empty.
function showFace() {
  const f = document.getElementById('face');
  if (!f) return;
  f.addEventListener('load', () => { f.hidden = false; }, { once: true });
  f.addEventListener('error', () => f.remove(), { once: true });
  f.src = '/v1/internal/face';
}

/** The form and the planet are seen together (kumo, 2026-12-23: not the form first and an empty left);
 *  half a second at most, then what there is. */
document.documentElement.classList.add('opening');
let formed;
const form = new Promise((r) => { formed = r; });

/** Come to from another of our pages: that one's last picture stays over this one till it is whole, then fades
 *  (as the app's own: web/public/theme.js). */
let whole = () => { whole = null; };
addEventListener('pagereveal', (e) => {
  if (!e.viewTransition) return;
  const root = document.documentElement;
  root.dataset.arriving = '';
  e.viewTransition.finished.finally(() => { delete root.dataset.arriving; });
  e.viewTransition.ready.then(() => {
    const fade = root.animate({ opacity: [1, 0] }, { duration: 280, easing: 'ease', fill: 'both', pseudoElement: '::view-transition-old(root)' });
    if (!whole) return;
    fade.pause();
    whole = () => fade.play();
  }, () => {});
});

/** The planet beside the form (planet.js), the dots that switch it at the top right; not to be had,
 *  the page is as it is. Done when it is drawn. */
async function showPlanet() {
  const { mount, dots, beside, waiting } = await import('/_ir/planet.js');
  const src = '/_ir/planet-engine.js';
  const url = window.trustedTypes ? window.trustedTypes.createPolicy('ir-planet', { createScriptURL: () => src }).createScriptURL(src) : src;
  const planet = mount(document.body, { layout: (w, h) => beside(w, Math.min(h, innerHeight)), worker: () => new Worker(url, { type: 'module' }), engine: () => import(src) });
  dots($('planets'), planet, ZH);
  waiting(document.querySelector('.spinner'), t('wait'), planet);
  await planet.ready;
}

async function init() {
  showFace();
  Promise.race([Promise.all([showPlanet().catch(() => {}), form]), new Promise((r) => { setTimeout(r, 500); })]).then(() => {
    document.documentElement.classList.remove('opening');
    whole();
  });
  document.documentElement.lang = ZH ? 'zh-CN' : 'en';
  for (const el of document.querySelectorAll('[data-t]')) el.textContent = t(el.dataset.t);
  for (const el of document.querySelectorAll('[data-ta]')) el.setAttribute('aria-label', t(el.dataset.ta));
  for (const el of document.querySelectorAll('[data-tp]')) {
    el.placeholder = t(el.dataset.tp);
    el.setAttribute('aria-label', t(el.dataset.tp));
  }
  document.querySelector('.spinner').setAttribute('aria-label', t('wait'));

  if (location.pathname === '/_ir/login') watchForApp();
  try {
    if (location.pathname === '/_ir/bind') await initBind();
    else if (location.pathname === '/_ir/join') await initJoin();
    else if (location.pathname === '/_ir/app/finish') await initFinish();
    else if (location.pathname === '/_ir/app') await initApp();
    else await initLogin();
  } catch {
    view('bad');
    title('offline');
  }
}

document.addEventListener('DOMContentLoaded', init);
