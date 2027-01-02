// panel.mjs <deploy dir> [--home] [--slow 4]: the phone's bottom panel (src/panel.ts, docs/动画.md) by a finger,
// on a page slowed down, against a test daemon (scripts/test-deploy.sh up <dir>; DIST=<a build of web/> swaps
// the page alone). Pulled out, let go, made taller and shorter by its grip, let go, put away: of each, the
// longest task of the page, what was worked out again, and how far the panel's top, the list in it and the
// fade at its foot jump as it is let go. Says so and exits 1 where a task is over three frames or a jump
// over a pixel. A busy computer's tasks are longer: run it again, or where there is a processor to spare.
import puppeteer from "puppeteer-core";
import { baseOf, chrome, login, swap } from "./serve.mjs";

const args = process.argv.slice(2), home = args.includes("--home"), slow = +(args.includes("--slow") ? args[args.indexOf("--slow") + 1] : 4);
const BASE = baseOf(args[0]), { cookie, jar } = await login(BASE);
const H = { "content-type": "application/json", "x-requested-with": "XMLHttpRequest", origin: BASE, cookie };
const me = await (await fetch(`${BASE}/v1/internal/me`, { headers: H })).json();
Object.assign(H, { "satori-platform": me.app, "satori-user-id": me.login });
const call = async (path, body) => {
  const r = await fetch(`${BASE}/v1/${path}`, { method: "POST", headers: H, body: JSON.stringify(body) });
  if (!r.ok) throw new Error(`${path}: ${r.status} ${await r.text()}`);
  return r.json();
};
const wait = (ms) => new Promise((r) => setTimeout(r, ms)), LIMIT = 50;

// A list longer than the panel: channels by this run's own name, made once.
const guilds = (await call("guild.list", {})).data, had = [];
for (const g of guilds) had.push(...(await call("channel.list", { guild_id: g.id })).data.filter((c) => c.name?.startsWith("panel ")));
while (had.length < 30) had.push(await call("channel.create", { data: { name: `panel ${had.length}` } }));
const ch = had[0].id;

const browser = await puppeteer.launch({ executablePath: chrome(), headless: "shell", args: ["--no-sandbox", "--hide-scrollbars", "--touch-events=enabled", "--disable-features=LocalNetworkAccessChecks"] });
const page = await browser.newPage(), cdp = await page.createCDPSession(), errors = [];
page.on("pageerror", (e) => errors.push(String(e.message ?? e)));
await page.setViewport({ width: 390, height: 844, deviceScaleFactor: 3, isMobile: true, hasTouch: true });
await page.setCookie(...jar);
await swap(page, BASE, me.app);
await page.goto(`${BASE}/?lang=en${home ? "" : `#/s/${ch}`}`, { waitUntil: "load" });
await page.waitForSelector(home ? "[data-home-bar]" : "[data-chat-composer-stack]", { timeout: 20_000 });
await wait(3500);
// Nothing in it (the page cut off from its server): there is nothing to measure.
const rows = await page.evaluate(() => document.querySelectorAll(".phone-sheet [role=treeitem]").length);
if (rows < 20) throw new Error(`the panel lists ${rows} rows`);

/** Where things are, each frame as it is drawn. */
await page.evaluate(() => {
  const S = document.querySelector(".phone-sheet"), list = () => [...S.querySelectorAll("*")].find((e) => e.scrollHeight > e.clientHeight + 40 && /auto|scroll/.test(getComputedStyle(e).overflowY));
  const F = (window.__f = []), ch = new MessageChannel();
  ch.port1.onmessage = () => {
    const top = S.firstElementChild.getBoundingClientRect().top, l = list(), row = l?.firstElementChild?.getBoundingClientRect().top;
    F.push({ t: performance.now(), top, row: row === undefined ? 0 : row - top, veil: document.querySelector(".phone-sheet + .sheet-veil").getBoundingClientRect().bottom - innerHeight });
  };
  const tick = () => (ch.port2.postMessage(0), requestAnimationFrame(tick));
  requestAnimationFrame(tick);
});
const touch = (type, x, y) => cdp.send("Input.dispatchTouchEvent", { type, touchPoints: type === "touchEnd" ? [] : [{ x, y }] });
const mark = (n) => page.evaluate((n) => performance.mark("panel:" + n).startTime, n);
const cuts = [];
/** A finger from y0 to y1 in ms, a move a frame, held a moment, let go; then till it is still. */
async function drag(name, y0, y1, ms = 350) {
  const n = Math.round(ms / 16.7), t0 = performance.now();
  await mark(name);
  await touch("touchStart", 200, y0);
  for (let i = 1; i <= n; i++) {
    const left = t0 + i * 16.7 - performance.now();
    if (left > 0) await wait(left);
    void touch("touchMove", 200, y0 + ((y1 - y0) * i) / n);
  }
  await wait(60);
  cuts.push([name, await mark(`${name}, let go`)]);
  await touch("touchEnd");
  await wait(700);
}
const top = () => page.evaluate(() => document.querySelector(".phone-sheet").firstElementChild.getBoundingClientRect().top);

await cdp.send("Emulation.setCPUThrottlingRate", { rate: slow });
const ev = [];
cdp.on("Tracing.dataCollected", (e) => ev.push(...e.value));
await cdp.send("Tracing.start", { transferMode: "ReportEvents", traceConfig: { includedCategories: ["devtools.timeline", "disabled-by-default-devtools.timeline", "blink.user_timing"] } });
await drag("pulled out", home ? 814 : 804, 400);
let y = (await top()) + 12;
await drag("taller", y, y - 150);
y = (await top()) + 12;
await drag("shorter", y, y + 130);
await mark("put away");
await page.evaluate(() => document.querySelector("[data-mobile-capsule] [data-dock-key=shut]").click());
await wait(700);
await mark("end");
const done = new Promise((r) => cdp.once("Tracing.tracingComplete", r));
await cdp.send("Tracing.end");
await done;

const marks = ev.filter((e) => e.name.startsWith("panel:")).sort((a, b) => a.ts - b.ts), { pid, tid } = marks[0];
let bad = errors.length;
console.log(`${home ? "home page" : "a channel"}, ${slow}x slower`);
for (let i = 0; i < marks.length - 1; i++) {
  const a = marks[i].ts, b = marks[i + 1].ts, on = ev.filter((e) => e.pid === pid && e.tid === tid && e.dur !== undefined && e.ts >= a && e.ts < b);
  const sum = (n) => Math.round(on.filter((e) => e.name === n).reduce((x, e) => x + e.dur, 0) / 1000);
  const longest = Math.max(0, ...on.filter((e) => e.name === "RunTask").map((e) => e.dur / 1000)), styled = on.filter((e) => e.name === "UpdateLayoutTree").reduce((x, e) => x + (e.args.elementCount ?? 0), 0);
  if (longest > LIMIT) bad++;
  console.log(`${marks[i].name.slice(6).padEnd(20)} longest task ${longest.toFixed(0).padStart(4)} ms${longest > LIMIT ? " OVER" : ""}   style ${sum("UpdateLayoutTree")} ms of ${styled} elements, layout ${sum("Layout")}, paint ${sum("Paint")}`);
}
const F = await page.evaluate(() => window.__f);
for (const [name, t] of cuts) {
  const held = F.filter((f) => f.t <= t).at(-1), next = F.filter((f) => f.t > t)[0];
  // The list of a panel pulled out lies as it will; its top is on its way, 6px a frame at most.
  const jump = { top: name === "pulled out" ? 0 : next.top - held.top, list: next.row - held.row, fade: held.veil };
  const over = Object.entries(jump).filter(([k, v]) => Math.abs(v) > (k === "top" ? 6 * Math.max(1, (next.t - held.t) / 16.7) : 1));
  if (over.length) bad++;
  console.log(`${name.padEnd(20)} as it is let go: ${Object.entries(jump).map(([k, v]) => `${k} ${v.toFixed(1)}`).join(", ")} px${over.length ? " OVER" : ""}`);
}
if (errors.length) console.log("errors", errors);
await browser.close();
process.exit(bad ? 1 : 0);
