// A forward named in a composer's words (kumo, 2026-12-03: 复制转发, fwdclip.ts): one piece there,
// 聊天记录 · N 条, written as a link [label](ir:forward/<channel>/<numbers>), the numbers as runs
// (3-7,9). Pure, for the composer's box (boxed.ts) and tests.

/** Clipboard representations of a copied forward, in paste events and the Async Clipboard API. */
export const FWD_TYPE = "application/x-iridium-forward";
export const FWD_MIME = "web " + FWD_TYPE;

/** Numbers as runs: 3-7,9. */
export function seqsText(seqs: readonly number[]): string {
  const ns = [...new Set(seqs)].sort((a, b) => a - b);
  const out: string[] = [];
  for (let i = 0; i < ns.length; ) {
    let j = i;
    while (j + 1 < ns.length && ns[j + 1] === ns[j]! + 1) j++;
    out.push(j > i ? `${ns[i]}-${ns[j]}` : `${ns[i]}`);
    i = j + 1;
  }
  return out.join(",");
}

/** seqsText read back; none if it is not one (or names more than 2000). */
export function seqsOf(text: string): number[] | null {
  const out: number[] = [];
  for (const part of text.split(",")) {
    const m = /^(\d+)(?:-(\d+))?$/.exec(part);
    if (!m) return null;
    const a = Number(m[1]);
    const b = m[2] ? Number(m[2]) : a;
    if (a < 1 || b < a || out.length + b - a >= 2000) return null;
    for (let n = a; n <= b; n++) out.push(n);
  }
  return out.length ? out : null;
}

/** A forward named in a composer's words: the link as written. */
export type FwdRef = { kind: "forward"; channel: string; seqs: number[]; text: string };

const LINK = /\[([^[\]\n]{0,200})\]\(ir:forward\/([^\s()<>/]+)\/([0-9,-]+)\)/g;
const encChannel = (id: string) => encodeURIComponent(id).replace(/[()!*']/g, (c) => `%${c.charCodeAt(0).toString(16).toUpperCase()}`);

/** How words name a forward: [label](ir:forward/<channel>/<numbers>). */
export const fwdLink = (channel: string, seqs: readonly number[], label = "聊天记录") => `[${label.replace(/[[\]\n]/g, "")}](ir:forward/${encChannel(channel)}/${seqsText(seqs)})`;

/** Words cut at the forwards they name: plain runs and forwards, in order. */
export function fwdRefs(text: string): (string | FwdRef)[] {
  if (!text.includes("ir:forward/")) return text ? [text] : [];
  const out: (string | FwdRef)[] = [];
  let at = 0;
  for (const m of text.matchAll(LINK)) {
    const seqs = seqsOf(m[3]!);
    let channel = "";
    try {
      channel = decodeURIComponent(m[2]!);
    } catch {
      continue;
    }
    if (!seqs || !channel) continue;
    if (m.index > at) out.push(text.slice(at, m.index));
    out.push({ kind: "forward", channel, seqs, text: m[0] });
    at = m.index + m[0].length;
  }
  if (at < text.length) out.push(text.slice(at));
  return out;
}

/** Whether words name a forward. */
export const hasFwd = (text: string) => fwdRefs(text).some((p) => typeof p !== "string");
