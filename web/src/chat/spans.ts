// Step spans read from an agent's own record (work.tsx), kept in memory and persisted by
// device/chats.ts alongside each channel's copy so a page reload draws tool icons and step lists
// straight from cache without waiting for the network. Kept apart from work.tsx so device/chats.ts
// never pulls UI or Markdown into its chunk.
import { api } from "../api/client";
import type { Block } from "../api/types.gen";
import { diffOf, folded, inputOf, type Step } from "./fold";

const lineOf = (b: { at: string }) => parseInt(b.at);

/** Lines from..to of a session's record as read so far: the blocks, where to read on from,
 *  whether it has all of it, and whether the blocks are brief summaries (collapsed rendering only;
 *  full details are fetched on demand when opened/hovered). */
export type Span = { blocks: Block[]; next: number; to?: number; whole: boolean; brief?: boolean; coming?: Promise<Span>; want?: number };

/** Serialized minimal span kept in this device's cache (device/chats.ts). */
export type KeptSpan = { session: string; from: number; to?: number; next: number; whole: boolean; brief?: boolean; blocks: Block[] };

const spans = new Map<string, Span>();
const spanSubs = new Set<() => void>();
const savedSubs = new Set<() => void>();
let spanVer = 0;

const told = () => {
  spanVer++;
  for (const f of spanSubs) f();
};
const notifySaved = () => {
  for (const f of savedSubs) f();
};

export const spanSub = (f: () => void) => (spanSubs.add(f), () => void spanSubs.delete(f));
export const onSpans = (f: () => void) => (savedSubs.add(f), () => void savedSubs.delete(f));
export const spanKey = (session: string, from: number) => `${session} ${from}`;
export const spanBlocks = (session: string, from: number): Block[] | undefined => spans.get(spanKey(session, from))?.blocks;
export const spanWhole = (session: string, from: number, to?: number) => {
  const sp = spans.get(spanKey(session, from));
  return !!sp?.whole && (to === undefined || sp.to === to);
};
export const spanBrief = (session: string, from: number) => !!spans.get(spanKey(session, from))?.brief;
export const spansVersion = () => spanVer;

// Read only summaries as the work grows. A concurrent update may raise
// the tool count or supply the final end while a page is in flight.
export function readSteps(session: string, from: number, to?: number, want?: number): Promise<Span> {
  const k = spanKey(session, from);
  let sp = spans.get(k);
  if (!sp) spans.set(k, (sp = { blocks: [], next: from, whole: false }));
  const it = sp;
  if (to !== undefined && to !== it.to) {
    it.to = to;
    it.whole = it.next >= to;
    if (it.whole) it.blocks = it.blocks.filter((b) => lineOf(b) < to);
  }
  if (want !== undefined) it.want = Math.max(want, it.want ?? 0);
  if (it.coming) return it.coming;
  const done = () => it.whole || (it.to === undefined && it.want !== undefined && stepsOf(it.blocks, false).length >= it.want);
  if (done()) return Promise.resolve(it);
  let changed = false;
  it.coming = (async () => {
    do {
      const at = it.next;
      const toAtStart = it.to;
      const wasWhole = it.whole;
      const p = await api.messages(session, { after: at, brief: true }, { priority: "low" } as RequestInit);
      if (p.end <= at) {
        // Turn finished while this poll was in flight: read once more with the final boundary known.
        if (toAtStart === undefined && it.to !== undefined && it.to > p.end) continue;
        // While a turn is still running (toAtStart === undefined), p.end <= at only means the record
        // has not flushed its next block yet — never seal the span whole prematurely.
        if (toAtStart !== undefined && !it.whole) {
          it.whole = true;
          changed = true;
          told();
        }
        break;
      }
      const got = p.blocks.filter((b) => lineOf(b) >= at && (it.to === undefined || lineOf(b) < it.to));
      it.next = p.end;
      it.whole = it.to !== undefined && it.next >= it.to;
      if (got.length || (!wasWhole && it.whole)) {
        if (got.length) {
          it.blocks = [...it.blocks, ...got];
          it.brief ||= !!p.brief;
        }
        changed = true;
        told();
      }
    } while (!done());
    return it;
  })().finally(() => {
    it.coming = undefined;
    if (changed) notifySaved();
  });
  return it.coming;
}

const clip = (s: string, n: number) => (s.length <= n ? s : s.slice(0, n));

/** Strips a tool call's JSON input to the minimal fields required to render a collapsed work row. */
function briefInputClient(b: Block): string | undefined {
  if (!b.input) return b.input;
  const i = inputOf(b.input);
  const out: Record<string, unknown> = {};
  const copy = (limit: number, ...keys: string[]) => {
    for (const k of keys) {
      const v = i[k];
      if (typeof v === "string" && v) out[k] = clip(v, limit);
    }
  };
  copy(240, "file_path", "notebook_path", "path");
  copy(400, "command", "cmd");
  if (i.run_in_background === true) out.run_in_background = true;
  copy(200, "pattern", "query", "url");
  copy(160, "description", "prompt", "subject", "plan");
  if (Array.isArray(i.todos)) out.todos = new Array<number>(i.todos.length).fill(0);
  if (Array.isArray(i.changes)) {
    const paths = i.changes.flatMap((c: { path?: unknown }) => (typeof c?.path === "string" && c.path ? [{ path: clip(c.path, 240) }] : []));
    if (paths.length) out.changes = paths;
  }
  const d = diffOf(b);
  if (d) out._diff = d;
  if (!Object.keys(out).length) {
    const first = Object.entries(i).find(([, v]) => typeof v === "string" && v);
    if (first) out[first[0]] = clip(first[1] as string, 160);
  }
  return JSON.stringify(out);
}

function briefThinkingClient(text: string): string {
  const clean = text.replace(/\s+/g, " ").trim();
  if (!clean) return "…";
  const r = [...clean];
  return r.length > 160 ? `${r.slice(0, 159).join("")}…` : clean;
}

/** Minimal rendering copy of blocks for device cache (no full tool outputs, file bodies or long thinking prose). */
export function briefBlocks(blocks: readonly Block[]): Block[] {
  const results = new Map(blocks.flatMap((b) => (b.kind === "result" && b.id ? [[b.id, b] as const] : [])));
  const out: Block[] = [];
  for (const b of blocks) {
    if (b.kind === "thinking") {
      if (b.text?.trim()) out.push({ at: b.at, kind: "thinking", ...(b.time ? { time: b.time } : {}), text: briefThinkingClient(b.text) });
      continue;
    }
    // A compaction in it is kept, small: the line says it with its steps (work.tsx).
    if (b.kind === "system" && b.event === "compact") {
      out.push({ at: b.at, kind: "system", event: b.event, ...(b.time ? { time: b.time } : {}), ...(b.compact ? { compact: b.compact } : {}) });
      continue;
    }
    if (b.kind !== "tool") continue;
    const r = b.result ?? (b.id ? results.get(b.id) : undefined);
    out.push({
      at: b.at,
      kind: "tool",
      ...(b.id ? { id: b.id } : {}),
      ...(b.name ? { name: b.name } : {}),
      ...(b.time ? { time: b.time } : {}),
      ...(b.input ? { input: briefInputClient(b) } : {}),
      ...(r ? { result: { at: r.at, ...(r.time ? { time: r.time } : {}), text: "", ...(r.error ? { error: true } : {}), ...(r.images?.length ? { images: r.images } : {}) } } : {}),
    });
  }
  return out;
}

/** Seeds brief spans delivered by /first into memory without overwriting fuller spans already loaded. */
export function seedSpans(items: readonly { session: string; from?: number; to?: number; brief?: boolean; blocks: Block[] }[] | undefined): boolean {
  if (!items?.length) return false;
  let changed = false;
  for (const item of items) {
    if (!item.session || typeof item.from !== "number") continue;
    const ended = typeof item.to === "number" && item.to > item.from;
    if (!item.blocks.length && !ended) continue;
    const k = spanKey(item.session, item.from);
    const cur = spans.get(k);
    const isBrief = item.brief ?? false;
    // The first screen can fill in a result (including its pictures) without
    // adding a step. Keep a complete span over an unfinished one.
    if (cur && (!cur.brief || cur.blocks.length > item.blocks.length || (cur.whole && !ended))) continue;
    if (cur && cur.whole && ended && !cur.blocks.length && !item.blocks.length) continue;
    const last = item.blocks.at(-1);
    const next = Math.max(ended ? item.to! : 0, last ? lineOf(last) + 1 : item.from);
    spans.set(k, {
      blocks: item.blocks,
      next,
      ...(ended ? { to: item.to } : {}),
      whole: ended,
      brief: isBrief,
    });
    changed = true;
  }
  if (changed) {
    told();
    notifySaved();
  }
  return changed;
}

/** The calls of a span read so far, in order; running: its last calls may still be. */
export function stepsOf(blocks: Block[], running: boolean): Step[] {
  return folded(blocks, running).flatMap((b) => (b.kind === "fold" ? b.steps.filter((s) => s.kind === "tool") : b.kind === "running" ? [b.tool as Step] : []));
}

/** The steps of a span read so far with its thinking, as far as its limit-th call (all, with none). */
export function allStepsOf(blocks: Block[], running: boolean, limit?: number): Step[] {
  const all = folded(blocks, running).flatMap((b) => (b.kind === "fold" ? b.steps : b.kind === "running" ? [b.tool as Step] : []));
  if (limit === undefined) return all;
  let calls = 0;
  const out: Step[] = [];
  for (const s of all) {
    if (s.kind === "tool" && ++calls > limit) break;
    out.push(s);
  }
  return out;
}

type SpanRef = { author: { kind: string; session?: string; node?: string }; work?: { from: number; steps?: number }; src?: { session: string; from?: number } };

/** Collects minimal brief spans referenced by a channel's messages, for device/chats.ts to persist. */
export function collectSpans(msgs: readonly SpanRef[]): KeptSpan[] {
  const seen = new Set<string>();
  const out: KeptSpan[] = [];
  for (const m of msgs) {
    const qualify = (s: string | undefined) => (s && m.author.kind === "agent" && m.author.node ? `${m.author.node}/${s}` : s);
    const refs: { session: string; from: number; hasWorkSteps: boolean }[] = [];
    if (m.work) {
      const s = qualify(m.author.kind === "agent" ? m.author.session : m.src?.session);
      if (s) refs.push({ session: s, from: m.work.from, hasWorkSteps: (m.work.steps ?? 0) > 0 });
    }
    if (m.src?.from !== undefined) {
      const s = qualify(m.src.session);
      if (s) refs.push({ session: s, from: m.src.from, hasWorkSteps: false });
    }
    for (const { session, from, hasWorkSteps } of refs) {
      const k = spanKey(session, from);
      if (seen.has(k)) continue;
      seen.add(k);
      const sp = spans.get(k);
      if (!sp) continue;
      const blocks = briefBlocks(sp.blocks);
      const ended = sp.whole && sp.to !== undefined && sp.to > from;
      if (!blocks.length && (!ended || hasWorkSteps)) continue;
      out.push({ session, from, ...(sp.to !== undefined ? { to: sp.to } : {}), next: sp.next, whole: sp.whole, brief: true, blocks });
    }
  }
  return out;
}

/** Restores cached brief spans from device/chats.ts into memory without overwriting fuller spans. */
export function restoreSpans(kept: readonly KeptSpan[] | undefined): boolean {
  if (!kept?.length) return false;
  let changed = false;
  for (const c of kept) {
    const ended = (c.whole || (typeof c.to === "number" && c.next >= c.to)) && typeof c.to === "number" && c.to > c.from;
    if (!c.session || typeof c.from !== "number" || !Array.isArray(c.blocks) || (!c.blocks.length && !ended)) continue;
    const k = spanKey(c.session, c.from);
    const cur = spans.get(k);
    const isBrief = c.brief ?? false;
    if (cur && ((!cur.brief && cur.blocks.length > 0) || cur.blocks.length > c.blocks.length || cur.whole)) continue;
    spans.set(k, { blocks: c.blocks, next: c.next, ...(c.to !== undefined ? { to: c.to } : {}), whole: c.whole || (c.to !== undefined && c.next >= c.to), brief: isBrief });
    changed = true;
  }
  if (changed) told();
  return changed;
}

/** Clears the in-memory span cache (tests). */
export function resetSpans() {
  spans.clear();
  told();
}
