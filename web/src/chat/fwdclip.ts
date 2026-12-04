// A forward copied (kumo, 2026-12-03: 复制转发, docs/channels.md): 复制 in the pick bar puts the
// messages picked on the clipboard as a forward, not as words: the channel and their numbers (and
// a few names and first words), in a format of its own (web application/x-iridium-forward), in a
// mark of the HTML copied (data-iridium-forward) for a browser that writes no such format, and as
// readable lines for anywhere else. Pasted into a composer it is one piece there, 聊天记录 · N 条,
// written in the words as a link (ir:forward/<channel>/<numbers>); sent, the messages are read
// from the server and go as the merged forward 转发 sends (forward.ts forwardContent).
import { api, escapeSatori, type ChannelPage } from "../api/client";
import { msgOf } from "./channel/lib";
import { fileOwners, forwardContent, fwdMsgOf, type FwdMsg } from "./forward";
import { fwdRefs } from "./fwdlink";

/** The clipboard's format of its own (Chrome's web custom formats). */
export const FWD_MIME = "web application/x-iridium-forward";
/** The same as a DataTransfer type, where a browser keeps one. */
export const FWD_TYPE = "application/x-iridium-forward";
/** The mark in the HTML copied. */
const ATTR = "data-iridium-forward";

/** A forward copied: the channel, its messages' numbers in order, the first few as a line each. */
export type FwdClip = { v: 1; channel: string; seqs: number[]; preview: { who: string; text: string }[] };

const b64 = (s: string) => btoa(String.fromCharCode(...new TextEncoder().encode(s)));
const unb64 = (s: string) => new TextDecoder().decode(Uint8Array.from(atob(s), (c) => c.charCodeAt(0)));
const escHTML = (s: string) => s.replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;").replace(/"/g, "&quot;");

/** A message's words on one line, cut at n letters (…). */
export const firstWords = (text: string, n: number) => {
  const one = text.replace(/\s+/g, " ").trim();
  const cs = [...one];
  return cs.length > n ? `${cs.slice(0, n).join("")}…` : one;
};

/** What 复制 puts on the clipboard of messages picked in channel: the forward's own JSON, the HTML
 *  with it marked, and readable lines ("[聊天记录]", then "who: words…" a message). */
export function clipOf(channel: string, msgs: readonly { n: number; who: string; text: string }[]): { json: string; html: string; plain: string } {
  const clip: FwdClip = { v: 1, channel, seqs: msgs.map((m) => m.n), preview: msgs.slice(0, 3).map((m) => ({ who: m.who, text: firstWords(m.text, 40) })) };
  const json = JSON.stringify(clip);
  const lines = ["[聊天记录]", ...msgs.map((m) => `${m.who || "?"}: ${firstWords(m.text, 80)}`.trimEnd())];
  const html = `<div ${ATTR}="${b64(json)}">${lines.map((l) => `<p>${escHTML(l)}</p>`).join("")}</div>`;
  return { json, html, plain: lines.join("\n") };
}

/** A forward read off what was pasted: its own format, else the mark in its HTML; none if it has
 *  neither, or they are not one. */
export function clipFrom(d: { custom?: string; html?: string }): FwdClip | null {
  const read = (json: string): FwdClip | null => {
    try {
      const c = JSON.parse(json) as Partial<FwdClip>;
      if (c.v !== 1 || typeof c.channel !== "string" || !c.channel || !Array.isArray(c.seqs) || !c.seqs.length || !c.seqs.every((n) => Number.isInteger(n) && n > 0)) return null;
      return { v: 1, channel: c.channel, seqs: c.seqs, preview: Array.isArray(c.preview) ? c.preview : [] };
    } catch {
      return null;
    }
  };
  if (d.custom) {
    const c = read(d.custom);
    if (c) return c;
  }
  const m = d.html && new RegExp(`${ATTR}=["']?([A-Za-z0-9+/=]+)`).exec(d.html);
  if (!m) return null;
  try {
    return read(unb64(m[1]!));
  } catch {
    return null;
  }
}

/** Puts a forward on the clipboard (clipOf): with its own format where the browser writes one,
 *  else the HTML and the lines; with no ClipboardItem, through a copy of the page's own. */
export async function writeClip(c: { json: string; html: string; plain: string }): Promise<void> {
  const blob = (s: string, type: string) => new Blob([s], { type });
  const base = { "text/plain": blob(c.plain, "text/plain"), "text/html": blob(c.html, "text/html") };
  if (typeof ClipboardItem !== "undefined" && navigator.clipboard?.write) {
    const own = (ClipboardItem as { supports?: (t: string) => boolean }).supports?.(FWD_MIME) ?? false;
    if (own) {
      try {
        return await navigator.clipboard.write([new ClipboardItem({ ...base, [FWD_MIME]: blob(c.json, FWD_TYPE) })]);
      } catch {
        // Not taken as it is: the HTML and the lines alone, below.
      }
    }
    try {
      return await navigator.clipboard.write([new ClipboardItem(base)]);
    } catch {
      // Below.
    }
  }
  const put = (e: ClipboardEvent) => {
    e.preventDefault();
    e.clipboardData?.setData("text/plain", c.plain);
    e.clipboardData?.setData("text/html", c.html);
    e.clipboardData?.setData(FWD_TYPE, c.json);
  };
  document.addEventListener("copy", put, { once: true });
  const ok = document.execCommand("copy");
  document.removeEventListener("copy", put);
  if (!ok) throw new Error("copy");
}

type Get = (id: string, q: { after?: number; limit?: number }) => Promise<ChannelPage>;

/** The messages of a forward copied, read from the server by their channel and numbers (message.list
 *  after the one before the first, a page at most 500), in order, as a forward's; those gone left
 *  out. */
export async function fetchFwd(channel: string, seqs: readonly number[], get: Get = (id, q) => api.channelMessages(id, q)): Promise<FwdMsg[]> {
  const want = new Set(seqs);
  const hi = Math.max(...seqs);
  const got = new Map<number, FwdMsg>();
  for (let to = Math.min(...seqs) - 1; to < hi; ) {
    const p = await get(channel, { after: to, limit: Math.min(500, hi - to) });
    const more = p.data.filter((m) => Number(m.id) > to && Number(m.id) <= hi);
    if (!more.length) break;
    for (const cm of more) {
      const m = want.has(Number(cm.id)) ? msgOf(cm) : undefined;
      // Its files with it: whose each is, from its content as the server wrote it.
      if (m) got.set(m.n, fwdMsgOf(m, undefined, fileOwners(cm.content)));
    }
    to = Number(more.at(-1)!.id);
  }
  return seqs.flatMap((n) => got.get(n) ?? []);
}

/** Words with the forwards they name, as they are sent: each forward's messages read (fetch) and
 *  written as a merged forward in its place. text: as a channel keeps them (the forward as
 *  written, the rest as typed); content: as Satori's message.create takes them (the rest escaped).
 *  A forward none of whose messages is there any more fails. */
export async function sendForm(words: string, fetch: (channel: string, seqs: readonly number[]) => Promise<FwdMsg[]> = fetchFwd): Promise<{ text: string; content: string }> {
  let text = "";
  let content = "";
  for (const p of fwdRefs(words)) {
    if (typeof p === "string") {
      text += p;
      content += escapeSatori(p);
      continue;
    }
    const msgs = await fetch(p.channel, p.seqs);
    if (!msgs.length) throw new Error("gone");
    const f = forwardContent(msgs);
    text += f;
    content += f;
  }
  return { text, content };
}
