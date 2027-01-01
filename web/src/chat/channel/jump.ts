// A quote pressed goes to the message it answers (kumo, 2026-11-21): scrolled to the middle of the
// chat and lit a moment; one the page has not got yet brought first (the log around it, or the
// pages before, as the page reads them).
import { flushSync } from "react-dom";
import { api, type ChannelMessage, type ChannelPage } from "../../api/client";
import { motion, reduced } from "../../motion";
import { far, letGo } from "../scroll/engine";
import { drawAllRows } from "./lazyrows";
import type { ChannelLog } from "./log";

type Get = (id: string, q: { around?: number; after?: number; limit?: number }) => Promise<ChannelPage>;

/** Farther back than this before those held, a message gone to is held alone, the page around it
 *  (ChannelLog.hold), not with all between: thousands read and drawn at once froze the page
 *  (StarFreedomX, 2026-12-15); some hundreds, a second of it on a phone (kumo, 2027-01-02). */
export const FAR = 120;
/** How many on each side of a message gone to are brought with it: a screen or two; the rest come
 *  as they are scrolled to. */
export const NEAR = 20;

/** Message n of log and those around it, when it is before those held (Satori's message.list
 *  around), or after them while the newer are left out (ChannelLog.behind), and all between it and
 *  them: what is held stays one stretch; or, farther than FAR, that page alone. Says whether it
 *  brought any. */
export async function around(log: ChannelLog, n: number, get: Get = (id, q) => api.channelMessages(id, q)): Promise<boolean> {
  const first = log.msgs[0]?.n;
  if (first === undefined) return false;
  if (log.behind && n > log.end) return forward(log, n, get);
  if (n >= first || !log.more) return false;
  const since = log.mark();
  const p = await get(log.id, { around: n, limit: NEAR });
  const num = (m: ChannelMessage) => Number(m.id);
  const got = p.data.filter((m) => num(m) < first);
  if (!got.length) return false;
  if (first - num(got.at(-1)!) > FAR) {
    if (log.msgs[0]?.n !== first) return true;
    log.hold(p, since);
    return true;
  }
  // The gap after it, page by page.
  for (let to = num(got.at(-1)!); to < first - 1; ) {
    const q = await get(log.id, { after: to, limit: 500 });
    const more = q.data.filter((m) => num(m) > to && num(m) < first);
    if (!more.length) break;
    got.push(...more);
    to = num(more.at(-1)!);
  }
  if (log.msgs[0]?.n !== first) return true;
  log.take({ data: got, start: num(got[0]!), end: num(got.at(-1)!), more: p.more });
  return true;
}

/** around, for a message after the stretch held: the pages after it up to n and a few past it, or
 *  the page around n alone. */
async function forward(log: ChannelLog, n: number, get: Get): Promise<boolean> {
  const end = log.end;
  if (n - end > FAR) {
    const since = log.mark();
    const p = await get(log.id, { around: n, limit: NEAR });
    if (!p.data.length) return false;
    // Moved meanwhile (scrolled on, gone back to the newest): what is held now stays.
    if (log.behind && log.end === end) log.hold(p, since);
    return true;
  }
  while (log.behind && log.end < n) if (!(await log.ahead(Math.min(FAR, n - log.end + 25)))) break;
  return log.end > end;
}

/** Message n as drawn under root (its data-seq). */
export const seqEl = (root: ParentNode | null | undefined, n: number) => {
  const find = () => root?.querySelector<HTMLElement>(`[data-seq="${n}"]`) ?? null;
  // One in a row not drawn yet (a conversation just come back to, lazyrows.tsx): drawn first.
  return find() ?? (drawAllRows(root) ? find() : null);
};

/** Goes to what find gives in the chat scroller: none yet, more brings more of the log (false:
 *  nothing came), drawn at once (draw), at most tries times. */
export async function goTo(scroller: HTMLElement | null, find: () => HTMLElement | null, more: () => Promise<boolean>, draw: () => void, tries = 1): Promise<void> {
  let el = find();
  for (let i = 0; !el && i < tries; i++) {
    if (!(await more())) break;
    flushSync(draw);
    el = find();
  }
  if (!el || !scroller) return;
  letGo(scroller);
  // More than a screen away, put there at once, as the chat's own far moves are (scroll/engine.ts far):
  // eased from its end, the first step is still at the end and the chat followed it again, back
  // down (StarFreedomX, 2026-12-15: a message pressed to was never gone to).
  const box = el.getBoundingClientRect(), pane = scroller.getBoundingClientRect();
  const away = Math.abs(box.top + box.height / 2 - (pane.top + pane.height / 2));
  el.scrollIntoView({ block: "center", behavior: reduced() || far(away, pane.height) ? "auto" : "smooth" });
  spot(el);
}

/** Where the message pressed to is, a moment, gone by itself (kumo, 2026-11-26: a dark ground as
 *  wide as the row, with a ring, staying more than a second, was too much): a bubble's own ground
 *  a step deeper, an agent's words a faint ground just round them, fading out in under a second. */
function spot(el: HTMLElement) {
  const bubble = el.querySelector<HTMLElement>("[data-bubble-bg]");
  const css = getComputedStyle(document.documentElement);
  const tone = (bubble ? css.getPropertyValue("--fill-2") : css.getPropertyValue("--fill")).trim() || "rgba(127,127,127,.12)";
  const at = { duration: motion.dur(4) * 2, easing: motion.ease("out"), delay: reduced() ? 0 : motion.dur(3) };
  if (bubble) {
    const own = getComputedStyle(bubble).backgroundColor;
    return void bubble.animate([{ backgroundColor: tone }, { backgroundColor: tone, offset: 0.25 }, { backgroundColor: own }], at);
  }
  el.style.borderRadius = "8px";
  el.animate([{ backgroundColor: tone, boxShadow: `0 0 0 4px ${tone}` }, { backgroundColor: tone, boxShadow: `0 0 0 4px ${tone}`, offset: 0.25 }, { backgroundColor: "transparent", boxShadow: "0 0 0 4px transparent" }], at);
}
