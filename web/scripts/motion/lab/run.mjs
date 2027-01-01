// run.mjs <deploy dir> [scene ids or prefixes ...]: LANES at once, each on its own channel. -v: every height that changed.
import { writeFileSync } from "node:fs";
import { judge } from "./judge.mjs";
import { lab, sleep } from "./lab.mjs";
import { scenes } from "./scenes.mjs";
const args = process.argv.slice(2), v = args.includes("-v"), [dir, ...want] = args.filter((a) => a !== "-v");
const L = await lab(dir), todo = scenes.filter((x) => !want.length || want.some((w) => x.id === w || (w.length === 1 && x.id.startsWith(w)))), lanes = (process.env.CH ?? "link,procs,table,html").split(","), res = [];
const helpers = (s) => {
  const list = async () => (await s.call("message.list", { channel_id: s.id, limit: 30 })).data;
  return Object.assign(s, {
    lastSeq: async (i = 0) => Number((await list()).at(-1 - i).id),
    lastSaid: async (t) => (await list()).filter((m) => m.content.startsWith(t)).at(-1)?.id,
    topSeq: () => s.page.evaluate(() => { const e = document.querySelector("main [role=log]"), t = e.getBoundingClientRect().top + 60; return +[...e.querySelectorAll("[data-seq]")].find((x) => x.getBoundingClientRect().bottom > t).dataset.seq; }),
    react: (n, emoji) => s.call("reaction.create", { channel_id: s.id, message_id: String(n), emoji }, "peer"),
    unreact: (n, emoji) => s.call("reaction.delete", { channel_id: s.id, message_id: String(n), emoji }, "peer"),
    recall: (n) => s.call("message.delete", { channel_id: s.id, message_id: String(n) }),
    answer: () => s.page.locator("main button", { hasText: /^允许$/ }).last().click({ timeout: 9000 }),
    /** The mouse pressed on the lowest words wholly in view: Playwright's own click scrolls to them. */
    press: async (button) => { const at = await s.page.evaluate(() => { const foot = document.querySelector("[data-chat-composer-stack]").getBoundingClientRect().top, b = [...document.querySelectorAll("main [role=log] [data-said]")].map((e) => e.getBoundingClientRect()).filter((b) => b.height && b.top > 80 && b.top + 20 < foot).at(-1); return [b.left + 24, b.top + 12]; }); await s.page.mouse.click(...at, { button }); },
    /** The question open in the composer answered (QUESTION's: a color, sizes). */
    reply: async () => { const c = s.page.locator("[data-chat-composer-stack]"); for (const t of ["Red", "M"]) (await c.getByText(t, { exact: true }).first().click({ timeout: 4000 }), await sleep(200)); await c.locator("button[aria-label]").filter({ has: s.page.locator("svg.lucide-arrow-up") }).first().click({ timeout: 4000 }); },
  });
};
async function one(x, lane) {
  const k = x.ch ?? lane, s = helpers(await L.open(k, { phone: x.phone, ...(x.size ?? {}) }));
  let out;
  try {
    await s.idle(8000);
    await s.goto();
    if (x.before) (await x.before(s, L), await sleep(700));
    const rec = await s.rec(() => x.run(s, L), { after: x.after ?? 1600 });
    if (process.env.OUT) writeFileSync(`${process.env.OUT}/${x.id}.json`, JSON.stringify(rec));
    if (!rec.F.length) throw new Error("no frame seen");
    out = judge(rec, { mode: x.mode ?? "end" });
    // Scrolled up, the reader is left where they are.
    const left = x.stays && rec.moves.find((m) => m.who === "scroll.leave")?.t, after = left ? rec.F.filter((f) => f.t > left + 100) : [];
    if (left) out.bad = out.bad.filter((b) => b.kind !== "jump" || Math.abs(b.t - (left - rec.F[0].t)) > 100); // the wheel's own
    if (after.some((f) => f.st > after[0].st + 2)) out.bad.push({ kind: "taken back", px: after.at(-1).st - after[0].st, t: 0, what: "" });
    // However far between two looks: at once, it is a jump.
    if (x.allowDown) out.bad = out.bad.filter((b) => b.kind !== "down");
    if (process.env.SHOT) await s.page.screenshot({ path: `${process.env.SHOT}/${x.id}.png` });
  } catch (e) {
    out = { error: String(e.message).split("\n")[0], bad: [] };
  }
  out.errors = s.errors;
  await s.close();
  res.push([x, out]);
  console.log(`${out.error ? "!!" : out.bad.length ? "✗ " : "✓ "} ${x.id} ${x.say} [${k}] ${out.error ?? `${out.frames} frames, longest ${out.longest} ms, blank ${out.blank}`}${out.errors.length ? " PAGE " + out.errors[0] : ""}`);
  const by = {};
  for (const b of out.bad) (by[b.kind] ??= []).push(b);
  for (const [kind, l] of Object.entries(by)) console.log(`     ${kind} ×${l.length}: ${l.sort((a, b) => Math.abs(b.px) - Math.abs(a.px)).slice(0, v ? 12 : 4).map((b) => `${b.px}px @${b.t} ${b.what}`).join(" | ")}`);
  if (v) (console.log("     heights", out.heights?.map((h) => h.join(" ")).slice(0, 80).join(" | ")), console.log("     marks", JSON.stringify(out.marks)), console.log("     moves", out.moves?.map((m) => m.filter((q) => q !== "").join(" ")).slice(0, 120).join(" | ")));
}
// A scene with a channel of its own runs last, alone in it.
const free = todo.filter((x) => !x.ch), own = todo.filter((x) => x.ch);
await Promise.all([...lanes.map(async (lane) => { for (let x; (x = free.shift()); ) await one(x, lane); }), (async () => { for (const x of own.filter((x) => !lanes.includes(x.ch))) await one(x); })()]);
for (const x of own.filter((x) => lanes.includes(x.ch))) await one(x);
console.log(`${res.filter(([, o]) => !o.error && !o.bad.length).length} of ${res.length} clean`);
await L.close();
