// What an agent was given, verbatim (kumo, 2026-11-26: "原封不动"): its session's injections
// (GET internal/sessions/{id}/injections, the internal interface; Satori's forward in its record
// carries only the messages, satori.ts relays) matched to the blocks of its record by input id:
// drawn as given, a block of text each, in the 上下文 window (said.tsx GivenText), with its size
// (docs/inputs.md "记账").
import type { Block, Injection } from "../api/types.gen";
import type { Shown } from "./fold";

/** A section of a part, as kept: its name ("members", "messages", "rules"…), its characters. */
export type GivenSection = { name: string; chars: number };
/** A part of what was given (iridium, channel, system, message, tool-result): its characters,
 *  tags too, and its sections. */
export type GivenPart = { kind: string; chars: number; sections: GivenSection[] };

/** A record of what was given (internal/ctx/assemble Record): its kind (its first part's), the
 *  text as the agent got it, its characters, and its parts. One kept before 0.2.112 has no sizes
 *  (its parts named fragments): its characters counted here, no parts. */
export type GivenRec = { kind: string; text: string; chars: number; parts: GivenPart[] };

/** One kept injection row with its parsed record. */
export type GivenEntry = { id: number; at: number; channel?: string; input?: string; seq?: number; rec: GivenRec };

/** What a session was given: byInput (latest per input id), system (latest system prompt),
 *  systems (distinct system prompts oldest-first across restarts/updates), extras (non-input
 *  injections such as ir tool receipts and denial replies, oldest-first), and entries (all
 *  input-bearing non-system injections for fallback matching when a driver's transcript lacks
 *  Iridium's input UUID, e.g. pi and dsh). */
export type GivenSet = {
  byInput: Map<string, GivenRec>;
  system?: GivenRec;
  systems: GivenEntry[];
  extras: GivenEntry[];
  entries: GivenEntry[];
};

/** Characters as the server counts them (Go's runes): code points, not UTF-16 units. */
export const charsOf = (s: string) => [...s].length;

const num = (v: unknown) => (typeof v === "number" && Number.isFinite(v) ? v : undefined);

function partsOf(parts: unknown): GivenPart[] {
  if (!Array.isArray(parts)) return [];
  const out: GivenPart[] = [];
  for (const p of parts as { kind?: unknown; chars?: unknown; sections?: unknown }[]) {
    const chars = num(p?.chars);
    if (chars === undefined) return []; // an old record's: a fragment's name and values, no size
    const sections = Array.isArray(p.sections)
      ? (p.sections as { name?: unknown; chars?: unknown }[]).flatMap((s) => {
          const n = num(s?.chars);
          return typeof s?.name === "string" && n !== undefined ? [{ name: s.name, chars: n }] : [];
        })
      : [];
    out.push({ kind: typeof p.kind === "string" ? p.kind : "", chars, sections });
  }
  return out;
}

/** A kept record read, undefined where it has no text. */
export function recOf(record: unknown): GivenRec | undefined {
  const r = record as { kind?: unknown; text?: unknown; chars?: unknown; parts?: unknown } | null;
  if (typeof r?.text !== "string" || !r.text) return undefined;
  return { kind: typeof r.kind === "string" ? r.kind : "", text: r.text, chars: num(r.chars) ?? charsOf(r.text), parts: partsOf(r.parts) };
}

/** The rows of a record's size, opened: each part (iridium, channel…) and its sections
 *  under it; one part alone, its sections. None where there is nothing more than the whole. */
export function sizeRows(rec: GivenRec): { name: string; chars: number; under: boolean }[] {
  const one = rec.parts.length === 1;
  const rows = rec.parts.flatMap((p) => [...(one ? [] : [{ name: p.kind, chars: p.chars, under: false }]), ...p.sections.map((s) => ({ name: s.name, chars: s.chars, under: !one }))]);
  return rows.length > 1 ? rows : [];
}

const byOldest = (a: GivenEntry, b: GivenEntry) => a.at - b.at || a.id - b.id;

/** What a session was given, by the input each was given as; system: its system prompt (the
 *  latest kept: the one its agent runs with now). */
export function givenOf(list: readonly Injection[] | undefined): GivenSet {
  const byInput = new Map<string, GivenRec>();
  const rawSystems: GivenEntry[] = [];
  const extras: GivenEntry[] = [];
  const entries: GivenEntry[] = [];
  let system: GivenRec | undefined;
  // Newest first: the first one for an input is its latest.
  for (const g of list ?? []) {
    const r = recOf(g.record);
    if (!r) continue;
    const entry: GivenEntry = { id: g.id, at: g.at ?? 0, channel: g.channel || undefined, input: g.input || undefined, seq: g.seq || undefined, rec: r };
    if (r.kind === "system") {
      system ??= r;
      rawSystems.push(entry);
    } else if (g.input) {
      if (!byInput.has(g.input)) {
        byInput.set(g.input, r);
        entries.push(entry);
      }
    } else {
      extras.push(entry);
    }
  }
  rawSystems.sort(byOldest);
  // Collapse consecutive identical system prompts from routine restarts; keep every actual change.
  const systems: GivenEntry[] = [];
  for (const s of rawSystems) {
    if (!systems.length || systems.at(-1)!.rec.text !== s.rec.text) systems.push(s);
  }
  extras.sort(byOldest);
  entries.sort(byOldest);
  return { byInput, system, systems, extras, entries };
}

const isGivenBlock = (b: Block) => b.kind === "user" || (b.kind === "system" && b.event === "iridium");
const TAG_PREFIX = /^\[[^\]\n]+\] /;

function textMatches(block: Block, recText: string): boolean {
  const text = block.text ?? "";
  if (!text) return false;
  if (recText === text) return true;
  if (block.from && recText === `[${block.from}] ${text}`) return true;
  if (recText.endsWith(text)) {
    const head = recText.slice(0, recText.length - text.length);
    if (TAG_PREFIX.test(head)) return true;
  }
  return false;
}

/** Matches record blocks to their kept injections by block.at: exact input id first, then text +
 *  nearest-timestamp fallback for drivers whose transcripts lack Iridium's input UUID (pi, dsh). */
export function matchGiven(blocks: readonly Block[], given: GivenSet): Map<string, GivenRec> {
  const out = new Map<string, GivenRec>();
  const used = new Set<string>();
  const unmatched: Block[] = [];
  for (const b of blocks) {
    if (!isGivenBlock(b)) continue;
    if (b.id && given.byInput.has(b.id)) {
      out.set(b.at, given.byInput.get(b.id)!);
      used.add(b.id);
    } else {
      unmatched.push(b);
    }
  }
  if (!unmatched.length || !given.entries.length) return out;
  const pool = given.entries.filter((e) => !e.input || !used.has(e.input));
  for (const b of unmatched) {
    let bestIdx = -1;
    let bestDiff = Infinity;
    for (let i = 0; i < pool.length; i++) {
      const e = pool[i]!;
      if (!textMatches(b, e.rec.text)) continue;
      const diff = b.time && e.at ? Math.abs(e.at - b.time) : i;
      if (diff < bestDiff) {
        bestDiff = diff;
        bestIdx = i;
      }
    }
    if (bestIdx >= 0) {
      out.set(b.at, pool[bestIdx]!.rec);
      pool.splice(bestIdx, 1);
    }
  }
  return out;
}

const rowTime = (row: Shown): number => {
  if (row.kind === "fold") return row.steps[0]?.time ?? 0;
  if (row.kind === "running") return row.tool.time ?? 0;
  return row.time ?? 0;
};

/** Computes where system prompts (initial + mid-session updates) and non-input injections (ir tool
 *  receipts, tool denials) appear in the record timeline. */
export function inlineInjections(
  rows: readonly Shown[],
  given: GivenSet,
  loaded: boolean,
  more: boolean,
): { topSystem?: GivenEntry; beforeRow: Map<string, GivenEntry[]>; afterAll: GivenEntry[] } {
  const beforeRow = new Map<string, GivenEntry[]>();
  const afterAll: GivenEntry[] = [];
  if (!loaded) return { beforeRow, afterAll };
  const topSystem = !more ? given.systems[0] : undefined;
  const firstTimed = rows.map(rowTime).find((tm) => tm > 0) ?? 0;
  const items: GivenEntry[] = [...given.systems.slice(more ? 0 : 1), ...given.extras].sort(byOldest);
  for (const item of items) {
    if (more && firstTimed > 0 && item.at > 0 && item.at < firstTimed) continue;
    let placed = false;
    if (item.at > 0) {
      for (const row of rows) {
        const tm = rowTime(row);
        if (tm > 0 && tm >= item.at) {
          const list = beforeRow.get(row.at) ?? [];
          list.push(item);
          beforeRow.set(row.at, list);
          placed = true;
          break;
        }
      }
    }
    if (!placed) afterAll.push(item);
  }
  return { topSystem, beforeRow, afterAll };
}
