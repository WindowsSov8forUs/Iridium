// fold.mjs <deploy dir>: a line's steps and a long message opened and shut (docs/动画.md 展开、收起), by the picture
// itself: what folds told by its colour, what is beside it painted blue, each frame the browser drew read back. Both in
// one place: words over words. White between them, more or less than there is at rest: they come apart. The page's own
// numbers say nothing of either: what the page cuts and what the browser moves by itself are together, or not, on the
// screen alone. Says so of each press and exits 1 where either is over a pixel or two. Against a test daemon
// (scripts/test-deploy.sh up <dir>); DIST=<a build of web/> swaps the page alone; SLOW=4 holds the CPU back; BUSY=40
// holds the page so many ms, again and again; OUT=<dir> keeps the frames.
import { mkdirSync, writeFileSync } from "node:fs";
import puppeteer from "puppeteer-core";
import { baseOf, chrome, login, swap } from "./serve.mjs";

const dir = process.argv[2], { SLOW = 1, BUSY = 0, OUT } = process.env;
const BASE = baseOf(dir), { cookie, jar } = await login(BASE), wait = (ms) => new Promise((r) => setTimeout(r, ms));
const H = { "content-type": "application/json", "x-requested-with": "XMLHttpRequest", origin: BASE, cookie };
const get = async (path) => (await fetch(`${BASE}/v1/${path}`, { headers: H })).json();
const me = await get("internal/me");
Object.assign(H, { "satori-platform": me.app, "satori-user-id": me.login });
const call = async (path, body) => {
  const r = await fetch(`${BASE}/v1/${path}`, { method: "POST", headers: H, body: JSON.stringify(body) });
  if (!r.ok) throw new Error(`${path}: ${r.status} ${await r.text()}`);
  return r.json();
};

// A turn as the fake agent plays it: words, 12 steps, words, 90 steps, words; then a long message of one's own.
const words = (n) => Array.from({ length: n }, (_, i) => `Part ${i + 1}: what goes in, what comes out, and what is said where it fails; the old data is gone through once more.`).join("\n\n");
const say = (n) => [{ wait: 300 }, { say: words(n), cps: 6000 }, { wait: 300 }];
const steps = (n) => Array.from({ length: n }, (_, i) => ({ call: "Read", input: { file_path: `/w/of${n}/${i}.ts` }, result: "x", ms: 4 }));
const work = `${dir}/work/folds-${process.pid}`, node = (await get("internal/nodes")).find((n) => n.kind === "self").name;
mkdirSync(work, { recursive: true });
writeFileSync(`${work}/turn.json`, JSON.stringify([say(9), steps(12), say(1), steps(90), say(9)].flat()));
const ch = (await call("channel.create", { _data: { agent: "claude", cwd: `/@ir/host@${node}${work}`, text: `${work}/turn.json SCRIPT` } })).id;
const idle = async () => { for (let rest = 0; rest < 10; await wait(150)) rest = (await get(`internal/channels/${ch}/members`)).members.some((m) => m.session && !["idle", "waiting"].includes(m.status)) ? 0 : rest + 1; };
await idle();
await call("message.create", { channel_id: ch, content: words(30) });
await idle();

const browser = await puppeteer.launch({ executablePath: chrome(), headless: "shell", args: ["--no-sandbox", "--hide-scrollbars", "--disable-features=LocalNetworkAccessChecks"] });
await browser.setCookie(...jar);
const page = await browser.newPage(), read = await browser.newPage(), W = 981;
await page.bringToFront();
await page.setViewport({ width: W, height: 720 });
await swap(page, BASE, me.app);
await page.goto(`${BASE}/?lang=en#/s/${ch}`, { waitUntil: "load" });
await page.waitForSelector("main [role=log] [data-seq]");
await wait(2500);
await page.addStyleTag({ content: ".step-reveal > div > div > * { background: rgb(255 0 0 / .5) !important } [role=log] [data-parts] > :not([data-parts], .step-reveal, :has([data-bubble-bg]), [data-bubble-bg], :has(> [data-bubble-bg]) *) { background: rgb(0 0 255 / .5) !important } [role=log] :has(> [data-bubble-bg]) * { background-color: transparent } [role=log] [data-bubble-bg] { background-color: rgb(238 238 238) } [role=log] :has(> [data-bubble-bg]) button[aria-expanded] { background: rgb(0 255 0 / .5) !important; width: 100% }" });
await page.evaluate((busy) => {
  window.pane = document.querySelector("main [role=log]");
  const line = (n) => [...pane.querySelectorAll("button[aria-expanded]")].find((b) => b.querySelector(".lucide-chevron-right") && b.parentElement.innerText.includes("×" + n));
  const said = () => [...pane.querySelectorAll("[data-seq]")].find((m) => m.querySelector("[data-bubble-bg]") && m.innerText.includes("Part 1:"));
  /** What is pressed or looked for: the line whose steps are n, the key at their foot; the message, its ground, its key. */
  window.find = {
    line, steps: (n) => line(n).parentElement.nextElementSibling, foot: (n) => find.steps(n).querySelector("[data-collapse]"),
    said, ground: () => said().querySelector("[data-bubble-bg]"), key: () => [...said().querySelectorAll("button[aria-expanded]")].find((b) => b.querySelector(".lucide-ellipsis")),
  };
  if (busy) setInterval(() => { for (const t = performance.now(); performance.now() - t < busy; ); }, busy * 1.6);
}, +BUSY);
const cdp = await page.createCDPSession(), frames = [];
cdp.on("Page.screencastFrame", (f) => (frames.push(f.data), cdp.send("Page.screencastFrameAck", { sessionId: f.sessionId }).catch(() => {})));
if (+SLOW > 1) await cdp.send("Emulation.setCPUThrottlingRate", { rate: +SLOW });

const box = await page.evaluate(() => { const r = pane.getBoundingClientRect(); return { x: r.left + r.width / 2, top: r.top, end: r.bottom - parseFloat(getComputedStyle(pane).paddingBottom) }; });
const where = (what, n) => page.evaluate((what, n) => { const r = find[what](n)?.getBoundingClientRect(); return r && { x: r.left + 20, y: r.top + Math.min(r.height / 2, 12), right: r.right }; }, what, n);
/** Scrolled by the wheel till it stands at (0 the pane's top, 1 over the composer), or the end is come to. */
const bring = async (what, n, at) => {
  await page.mouse.move(box.x, (box.top + box.end) / 2);
  for (let i = 0, was = NaN; i < 80; i++) {
    const y = (await where(what, n))?.y ?? -2000, by = Math.round(y - box.top - (box.end - box.top) * at);
    if (Math.abs(by) < 3 || y === was) break;
    was = y;
    await page.mouse.wheel({ deltaY: Math.max(-1500, Math.min(1500, by)) });
    await wait(120);
  }
  await wait(900);
};
/** A frame's colours down the page at x: r what folds, k its key in a bubble, b what is beside it, x both. */
const column = (data, x) => read.evaluate(async (data, x, W, top, end) => {
  const img = await createImageBitmap(await (await fetch("data:image/png;base64," + data)).blob()), g = new OffscreenCanvas(1, img.height).getContext("2d"), k = img.width / W;
  g.drawImage(img, -Math.round(x * k), 0);
  const px = g.getImageData(0, 0, 1, img.height).data;
  let s = "";
  for (let y = Math.ceil(top); y < end; y++) { const [r, gr, b] = px.subarray(Math.round(y * k) * 4); s += gr > 200 && r < 170 && b < 170 ? "k" : gr < 100 && r > 90 && b > 90 ? "x" : (r > 200 && b < 170) || (r > 234 && r < 242 && b > 234 && b < 242) ? "r" : b > 200 && r < 170 ? "b" : " "; }
  return s;
}, data, x, W, box.top, box.end);
let bad = 0;
const press = async (name, x, act) => {
  frames.length = 0;
  await cdp.send("Page.startScreencast", { format: "png", everyNthFrame: 1 });
  await wait(150);
  await act();
  await wait(700 * Math.max(1, SLOW / 2));
  await cdp.send("Page.stopScreencast");
  const drawn = [], shots = frames.splice(0);
  // One line of both is two edges that share a pixel.
  for (const f of shots) { const s = (await column(f, x)).replace(/(?<!x)x(?!x)/g, "b"); if (s !== drawn.at(-1)) drawn.push(s); }
  if (OUT) (mkdirSync(OUT, { recursive: true }), shots.forEach((f, i) => writeFileSync(`${OUT}/${name.replaceAll(/\W+/g, "-")}-${String(i).padStart(3, "0")}.png`, f, "base64")));
  const over = Math.max(0, ...drawn.flatMap((s) => s.match(/x+/g) ?? []).map((x) => x.length));
  // From what folds to what is next over it and under it, where both are seen, and from its key to its foot: the same in
  // every frame.
  const keyed = drawn.some((s) => s.includes("k")), foot = /[rx]( *)b(?!.*[rx])/;
  const apart = [drawn.flatMap((s) => s.match(/b( *)[rx]/)?.[1].length ?? []), drawn.flatMap((s) => s.match(foot)?.[1].length ?? []), keyed ? drawn.flatMap((s) => (foot.test(s) ? (s.includes("k") ? s.lastIndexOf("r") - s.lastIndexOf("k") : NaN) : [])) : []];
  const wrong = over > 1 || apart.some((g) => g.length && !(Math.max(...g) - Math.min(...g) <= 2)), told = apart.map((g) => (g.length ? `${Math.min(...g)}–${Math.max(...g)}` : "-"));
  bad += wrong;
  console.log(`${wrong ? "BAD " : "ok  "} ${name}: ${drawn.length} frames, words over words ${over} px, apart ${told[0]} over it, ${told[1]} under it${keyed ? `, its key ${told[2]} from its foot` : ""}`);
};
const click = (what, n) => async () => { const { x, y } = await where(what, n); await page.mouse.click(x, y); };
/** Pressed wherever it is by then, times times, midway each time but the last. */
const again = (what, n, times) => async () => { for (let i = 0; i < times; i++) (await page.evaluate((what, n) => find[what](n).click(), what, n), await wait(50)); };

for (const [n, at, side] of [[12, 0.3, "down"], [12, 0.97, "up"], [90, 0.3, "down"], [90, 0.97, "up"]]) {
  const of = (what) => `${n} steps, ${side}, ${what}`;
  await bring("line", n, at);
  const x = (await where("steps", n)).right - 120;
  await press(of("opened"), x, click("line", n));
  await press(of("shut"), x, again("line", n, 1));
  await bring("line", n, at);
  await press(of("pressed 5 times"), x, again("line", n, 5));
  await bring("foot", n, 0.7);
  await press(of("shut from its foot"), x, click("foot", n));
}
// Folded first by its menu.
await bring("said", 0, 0.1);
const { x, y, right } = await where("ground", 0);
await page.mouse.click(x, y + 20, { button: "right" });
await wait(500);
await press("a long message, shut by its menu", right - 20, () => page.evaluate(() => [...document.querySelectorAll("[role=menuitem]")].find((m) => m.innerText.trim() === "Fold").click()));
await press("a long message, opened", right - 20, click("key", 0));
await press("a long message, shut", right - 20, again("key", 0, 1));
await press("a long message, pressed 5 times", right - 20, again("key", 0, 5));
await bring("key", 0, 0.7);
await press("a long message, shut from its foot", right - 20, click("key", 0));
await browser.close();
process.exit(bad ? 1 : 0);
