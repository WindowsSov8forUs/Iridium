// Gate pages (login, join, 添加设备, 续期). UI only: the server makes every check.
'use strict';

// The theme saved by the web app wins over the system's; runs before the first paint.
try {
  const t = localStorage.getItem('theme');
  if (t === 'light' || t === 'dark') document.documentElement.dataset.theme = t;
} catch { /* storage unavailable */ }

const ZH = /^zh\b/i.test(navigator.language || '');
const S = {
  wait: ['正在检查', 'Checking'],
  signIn: ['用通行密钥登录', 'Sign in with a passkey'],
  addTitle: ['用已登录的设备添加', 'Add from a signed-in device'],
  addHint: ['在已登录设备的「添加设备」中输入', 'Enter it in Add a device on a signed-in one'],
  codeTitle: ['新设备上显示的代码', 'The code the new device shows'],
  devCodePh: ['代码', 'Code'],
  next: ['继续', 'Continue'],
  noCode: ['没有这个代码，或已过期', 'No such code, or it has expired'],
  backHome: ['回到 Iridium', 'Back to Iridium'],
  setup: ['还没有登录：在运行它的那个账号里签发链接', 'No login yet: issue a link in the account that runs it'],
  namePh: ['名字', 'Name'],
  enter: ['进入', 'Enter'],
  addTo: ['以 {name} 登录', 'Sign in as {name}'],
  addsNote: ['只登录这台设备', 'Signs in this device only'],
  badLink: ['链接无效或已过期', 'This link is invalid or expired'],
  name_taken: ['已被占用', 'Already taken'],
  name_reserved: ['这个名字保留给系统', 'Reserved name'],
  name_invalid: ['只能用文字、数字、空格和 - _ .', 'Letters, digits, spaces and - _ . only'],
  name_too_long: ['最多 12 个字', '12 characters at most'],
  offline: ['连不上，请检查网络', "Can't connect. Check the network."],
  tooMany: ['尝试太多次，请稍后再试', 'Too many attempts. Try again later.'],
  failed: ['出错了，请再试一次', 'Something went wrong. Try again.'],
  loginFailed: ['这个通行密钥不认识', 'This passkey is not recognized'],
  expired: ['已超时，请再试一次', 'Timed out. Try again.'],
  noSupport: ['这个浏览器不支持通行密钥', 'This browser does not support passkeys'],
  refused: ['这台设备拒绝了，换个浏览器试试', 'This device refused. Try another browser.'],
  noStore: ['这台设备没有可用的通行密钥存储', 'No passkey storage on this device'],
  cancelled: ['已取消，或超时', 'Cancelled, or timed out'],
  provider: ['系统通行密钥服务出错', 'The system passkey service failed'],
  browser: ['浏览器拒绝了', 'The browser refused'],
  renewWho: ['{name} 在这台设备上的登录已过期', "{name}'s login on this device has expired"],
  renewHint: ['身份验证器中的 6 位代码', 'The 6-digit code from the authenticator'],
  codePh: ['6 位代码', '6-digit code'],
  renewBtn: ['续期', 'Renew'],
  otherWay: ['其他方式', 'Other ways'],
  back: ['返回', 'Back'],
  badCode: ['代码不对', 'Wrong code'],
  renewLocked: ['续期已锁定，1 小时后再试', 'Renewal locked. Try again in an hour.'],
  cliAsk: ['「{name}」上的 ir 命令行请求以你的身份登录 {server}', 'ir at a terminal on "{name}" asks to sign in to {server} as you'],
  appAsk: ['「{name}」上的 Iridium 应用请求以你的身份登录 {server}', 'The Iridium app on "{name}" asks to sign in to {server} as you'],
  deviceAsk: ['新设备请求登录 {server}', 'A new device asks to sign in to {server}'],
  appCheck: ['核对对方显示的代码', 'Check it against the code it shows'],
  addedDevice: ['这台设备由其他设备添加，不能再添加设备', 'This device was added by another and cannot add one'],
  allow: ['允许', 'Allow'],
  deny: ['拒绝', 'Deny'],
  appAllowed: ['已登录', 'Signed in'],
  appBack: ['回到 Iridium 应用', 'Back to the Iridium app'],
  deviceAllowed: ['已添加', 'Added'],
  appDenied: ['已拒绝', 'Denied'],
  appExpired: ['请求无效或已过期', 'This request is invalid or expired'],
};
const t = (k) => (S[k] || [k, k])[ZH ? 0 : 1];

const $ = (id) => document.getElementById(id);
const TOKEN_KEY = 'ir-join';
const APP_KEY = 'ir-join-app';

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
  const ok = n.startsWith('/') && !n.startsWith('//') && !/[\\\x00-\x1f\x7f]/.test(n) && !/^\/_ir(\/|\?|$)/.test(n) ? n : '/';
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
// "ir-device", store "key", record "self": {id, key}); the web app (web/src/devicekey.ts) reads
// the same record. Its public half goes with the login; the next cookie is had by signing.

function idb() {
  return new Promise((resolve, reject) => {
    const r = indexedDB.open('ir-device', 1);
    r.onupgradeneeded = () => r.result.createObjectStore('key');
    r.onsuccess = () => resolve(r.result);
    r.onerror = () => reject(r.error);
  });
}

async function keyGet(name = 'self') {
  try {
    const db = await idb();
    return await new Promise((resolve, reject) => {
      const q = db.transaction('key').objectStore('key').get(name);
      q.onsuccess = () => resolve(q.result || null);
      q.onerror = () => reject(q.error);
    });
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
  if (k && id) await keyPut({ id, key: k.pair.privateKey }).catch(() => {});
}

/** Signs a challenge with this device's key: the next cookie, or (code) 续期. */
async function proof(rec, code) {
  const c = await api('/_ir/api/device/challenge', { device: rec.id });
  if (c.status !== 200) return c;
  const msg = new TextEncoder().encode(`iridium-device-proof\n${location.origin}\n${rec.id}\n${c.data.nonce}`);
  const sig = await crypto.subtle.sign({ name: 'ECDSA', hash: 'SHA-256' }, rec.key, msg);
  return api('/_ir/api/device/renew', { device: rec.id, nonce: c.data.nonce, signature: bufToB64u(sig), code: code || undefined });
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
  for (const v of ['wait', 'login', 'renew', 'join', 'app', 'code', 'bad', 'done']) $('v-' + v).hidden = v !== name;
  status('');
}

function status(msg, isError = false) {
  $('status').textContent = msg;
  $('status').classList.toggle('error', isError);
}

function requestError(r) {
  return r.status === 429 ? t('tooMany') : t('failed');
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
  const buttons = [...document.querySelectorAll('button')];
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

async function login(then = () => location.replace(nextUrl())) {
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
  const v = await api('/_ir/api/join/enter', { token, name: add ? undefined : $('name').value, key: k ? k.pub : undefined });
  if (v.status === 200) {
    await keyNamed(k, v.data.device);
    try { sessionStorage.removeItem(TOKEN_KEY); sessionStorage.removeItem(APP_KEY); } catch { /* ignore */ }
    location.replace(appId ? '/_ir/app?id=' + encodeURIComponent(appId) : '/');
  } else if (v.status === 403) badLink();
  else if (v.status === 409 && v.data.nameError) nameNote(v.data.nameError);
  else status(requestError(v), true);
}

async function initJoin() {
  // The token is in the fragment, which never reaches the server. Take it out of the
  // address bar (and history); keep it for this tab in case the page reloads.
  token = location.hash.slice(1);
  const q = new URLSearchParams(location.search);
  appId = q.get('app') || '';
  const asked = (q.get('name') || '').trim();
  try {
    if (token) sessionStorage.setItem(TOKEN_KEY, token);
    else token = sessionStorage.getItem(TOKEN_KEY) || '';
    if (appId) sessionStorage.setItem(APP_KEY, appId);
    else appId = sessionStorage.getItem(APP_KEY) || '';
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
  if (add) {
    // Issued for a login there: no name to choose, the login's.
    const adds = $('adds');
    adds.replaceChildren(Object.assign(document.createElement('strong'), { textContent: t('addTo').replace('{name}', r.data.name) }),
      Object.assign(document.createElement('span'), { textContent: t('addsNote') }));
    adds.hidden = false;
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

/** This device's login renewed by its key, if it has one: true when in again. Its login expired
 *  but the authenticator may renew it here: the 续期 view. */
async function renewByKey(then) {
  const rec = await keyGet();
  if (!rec || !rec.id || !rec.key) return false;
  let r;
  try { r = await proof(rec); } catch { return false; }
  if (r.status === 200) {
    await then();
    return true;
  }
  if (r.data.code === 'expired' && (r.data.renew || r.data.locked)) {
    showRenew(rec, r.data, then);
    return true;
  }
  return false;
}

function showRenew(rec, d, then) {
  view('renew');
  $('renew-who').replaceChildren(Object.assign(document.createElement('strong'), { textContent: t('renewWho').replace('{name}', d.name) }),
    Object.assign(document.createElement('span'), { textContent: t('renewHint') }));
  const code = $('code');
  const ok = () => /^\d{6}$/.test(code.value);
  if (d.locked) status(t('renewLocked'), true);
  code.oninput = () => {
    code.value = code.value.replace(/\D/g, '').slice(0, 6);
    $('renew').disabled = !ok();
    status('');
  };
  $('renew-form').onsubmit = (e) => {
    e.preventDefault();
    if (!ok()) return;
    busy($('renew'), async () => {
      const r = await proof(rec, code.value);
      if (r.status === 200) return then();
      code.value = '';
      $('renew').disabled = true;
      if (r.status === 429) status(t('tooMany'), true);
      else if (r.data.locked) status(t('renewLocked'), true);
      else status(t('badCode'), true);
      code.focus();
    });
  };
  $('renew-other').onclick = () => showLogin(window.__irSession || {}, then);
  code.focus();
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

function drawAdd(a) {
  $('add-code').textContent = a.code;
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

function showLogin(s, then) {
  view('login');
  clearTimeout(addTimer);
  $('login').hidden = !s.passkey;
  $('setup').hidden = !s.setup;
  $('pick').hidden = !!s.setup;
  $('add-open').hidden = false;
  $('add').hidden = false;
  showAdd(false);
  $('login').onclick = () => busy($('login'), () => login(then));
  if (!s.setup && !added) askAdd().then((a) => { if (!a.error) (added = a), drawAdd(a); }, () => {});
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
}

async function initLogin() {
  const s = (await api('/_ir/api/session')).data;
  window.__irSession = s;
  const then = () => location.replace(nextUrl());
  if (s.authenticated) return then();
  // Its key first, in the desktop app's window too: only a device that cannot renew logs in anew.
  if (await renewByKey(then)) return;
  if (inApp) return needLogin(); // the app's own page instead
  loginShown = true;
  showLogin(s, then);
}

// --- a device asking (添加设备), or the desktop app, seen on a logged-in one ---

/** The page as it is on a logged-in device: another asks to log in as this login. */
async function initApp() {
  const id = new URLSearchParams(location.search).get('id') || '';
  const s = (await api('/_ir/api/session')).data;
  window.__irSession = s;
  // No id: 添加设备 from the identity page, the new device's code typed here first.
  const then = () => (id ? showApp(id) : showCode());
  if (s.authenticated) return then();
  if (await renewByKey(then)) return;
  view('login');
  showAdd(false);
  $('add').hidden = true; // a passkey alone here: no cell kept for 添加设备
  $('add-open').hidden = true;
  $('login').hidden = false;
  $('login').onclick = () => busy($('login'), () => login(then));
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
  view('app');
  const ask = $('app-ask');
  const what = r.data.app || r.data.cli
    ? t(r.data.cli ? 'cliAsk' : 'appAsk').replace('{server}', location.host).replace('{name}', r.data.name)
    : t('deviceAsk').replace('{server}', location.host);
  const from = [r.data.app || r.data.cli ? '' : r.data.platform, r.data.place ? regionName(r.data.place) : ''].filter(Boolean).join('  ');
  ask.replaceChildren(Object.assign(document.createElement('strong'), { textContent: what }),
    Object.assign(document.createElement('span'), { textContent: from ? `${from}\n${t('appCheck')}` : t('appCheck') }));
  $('app-code').textContent = r.data.code;
  const answer = (allow) => async () => {
    const a = await api('/_ir/api/app/answer', { id, allow });
    if (a.status === 200 && allow) allowed(!!r.data.app);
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
 *  it is in. */
function allowed(app) {
  view('done');
  document.querySelector('#v-done .done-title').textContent = app ? t('appAllowed') : t('deviceAllowed');
  document.querySelector('#v-done .note').textContent = app ? t('appBack') : '';
  $('done-back').hidden = app;
  if (app) setTimeout(() => window.close(), 600);
}

function done(msg) {
  view('bad');
  document.querySelector('#v-bad .note').textContent = msg;
  $('bad-back').hidden = location.pathname !== '/_ir/app'; // the identity page's 添加设备 came here
}

/** The desktop app's web view with its ticket (/_ir/app/finish?ticket=…): its key made, it is in. */
async function initFinish() {
  const ticket = new URLSearchParams(location.search).get('ticket') || '';
  history.replaceState(null, '', location.pathname);
  const k = await newKey();
  const f = await api('/_ir/api/app/finish', { ticket, key: k ? k.pub : undefined });
  if (f.status !== 200) return location.replace('/_ir/login');
  await keyNamed(k, f.data.device);
  location.replace('/');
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

async function init() {
  showFace();
  document.documentElement.lang = ZH ? 'zh-CN' : 'en';
  for (const el of document.querySelectorAll('[data-t]')) el.textContent = t(el.dataset.t);
  for (const el of document.querySelectorAll('[data-tp]')) {
    el.placeholder = t(el.dataset.tp);
    el.setAttribute('aria-label', t(el.dataset.tp));
  }
  document.querySelector('.spinner').setAttribute('aria-label', t('wait'));

  if (location.pathname === '/_ir/login') watchForApp();
  try {
    if (location.pathname === '/_ir/join') await initJoin();
    else if (location.pathname === '/_ir/app/finish') await initFinish();
    else if (location.pathname === '/_ir/app') await initApp();
    else await initLogin();
  } catch {
    view('bad');
    document.querySelector('#v-bad .note').textContent = t('offline');
  }
}

document.addEventListener('DOMContentLoaded', init);
