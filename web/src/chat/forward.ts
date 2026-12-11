// Merged forwards in what is said (Satori's <message forward>, docs/channels.md "元素"): a channel
// keeps one as written; the page draws it as a card (forwardcard.tsx), pure here for tests. Each message of it: who said it, its words, and the
// forwards inside it, opened level by level.
import { parse, type El } from "../satori";
import type { Msg } from "./channel/lib";
import { agentID, scriptID } from "../who";

/** A file of a forwarded message: a file of the message the forward is in (its ref among that
 *  message's files; docs/channels.md "合并转发"), its name, what it is drawn as (the element's
 *  type); link: the file link its words show it by (ir:<link>). of: as it is sent, the session it
 *  is a file of now, for the server to copy it from. */
export type FwdFile = { ref: string; name: string; type: "img" | "video" | "audio" | "file"; link?: string; of?: string };
export type FwdMsg = { id: string; who: string; user: string; text: string; forwards: Fwd[]; files?: FwdFile[] };
export type Fwd = { msgs: FwdMsg[] };

const OPEN = /<message\b[^<>]*?\sforward\b[^<>]*>/g;
const TAG = /<(\/?)message\b[^<>]*?(\/?)>/g;

/** Where the <message> opened before from closes, past its </message>; -1 if it does not. */
function endOf(text: string, from: number): number {
  let depth = 1;
  TAG.lastIndex = from;
  for (let m = TAG.exec(text); m; m = TAG.exec(text)) {
    if (m[1]) depth--;
    else if (!m[2]) depth++;
    if (depth === 0) return m.index + m[0].length;
  }
  return -1;
}

/** Whether text's position at is in Markdown code (a fenced block, an inline span). */
function inCode(text: string, at: number): boolean {
  const head = text.slice(0, at);
  let fenced = false;
  for (const line of head.split("\n")) if (/^\s*(```|~~~)/.test(line)) fenced = !fenced;
  if (fenced) return true;
  return (head.slice(head.lastIndexOf("\n") + 1).match(/`/g)?.length ?? 0) % 2 === 1;
}

/** What one element of a forwarded message says as words: text as it is, an <at> as @name, a
 *  line break, a picture or file by its title; the rest by its children. */
function wordsOf(els: El[]): string {
  let out = "";
  for (const e of els) {
    if (e.type === "text") out += e.text ?? "";
    else if (e.type === "br") out += "\n";
    else if (e.type === "at") out += `@${(typeof e.attrs.name === "string" && e.attrs.name) || (e.attrs.type === "all" ? "全体成员" : e.attrs.role === "agent" ? "全体Agent" : typeof e.attrs.id === "string" ? e.attrs.id : "")}`;
    else if (FILES.includes(e.type)) out += typeof e.attrs.ref === "string" ? "" : `[${(typeof e.attrs.title === "string" && e.attrs.title) || e.type}]`;
    else if (e.type === "p") out += (out && !out.endsWith("\n") ? "\n" : "") + wordsOf(e.children) + "\n";
    else if (e.type !== "author" && !(e.type === "message" && e.attrs.forward !== undefined) && !e.type.includes(":")) out += wordsOf(e.children);
  }
  return out;
}

const FILES = ["img", "image", "video", "audio", "file"];

/** The files a forwarded message carries: its file elements with a ref (the rest are words). */
function filesOf(els: El[]): FwdFile[] {
  const str = (v: string | true | undefined) => (typeof v === "string" ? v : "");
  return els
    .filter((e) => FILES.includes(e.type) && str(e.attrs.ref))
    .map((e) => ({ ref: str(e.attrs.ref), name: str(e.attrs.title) || e.type, type: e.type === "image" ? "img" : (e.type as FwdFile["type"]), ...(str(e.attrs.link) ? { link: str(e.attrs.link) } : {}), ...(str(e.attrs.of) ? { of: str(e.attrs.of) } : {}) }));
}

/** A <message forward> element as the page reads it. */
function fwdOf(e: El): Fwd {
  const msgs: FwdMsg[] = [];
  for (const m of e.children) {
    if (m.type !== "message") continue;
    const au = m.children.find((c) => c.type === "author");
    const str = (v: string | true | undefined) => (typeof v === "string" ? v : "");
    const who = str(au?.attrs.name) || str(au?.attrs.nick) || str(au?.attrs.id);
    const text = wordsOf(m.children).trim();
    const forwards = m.children.filter((c) => c.type === "message" && c.attrs.forward !== undefined).map(fwdOf);
    const files = filesOf(m.children);
    if (!who && !text && !forwards.length && !files.length) continue;
    msgs.push({ id: str(m.attrs.id), who, user: str(au?.attrs.id), text, forwards, ...(files.length ? { files } : {}) });
  }
  return { msgs };
}

/** Words with the forwards written in them (outside code) taken out: what is left, and the
 *  forwards in order. */
export function splitForwards(text: string): { words: string; forwards: Fwd[] } {
  if (!text.includes("forward")) return { words: text, forwards: [] };
  const forwards: Fwd[] = [];
  let words = "";
  let at = 0;
  OPEN.lastIndex = 0;
  for (let m = OPEN.exec(text); m; m = OPEN.exec(text)) {
    const end = endOf(text, m.index + m[0].length);
    if (end < 0 || inCode(text, m.index)) continue;
    const el = parse(text.slice(m.index, end)).find((e) => e.type === "message");
    if (!el) continue;
    forwards.push(fwdOf(el));
    words += text.slice(at, m.index);
    at = end;
    OPEN.lastIndex = end;
  }
  if (!forwards.length) return { words: text, forwards };
  return { words: (words + text.slice(at)).replace(/\n{3,}/g, "\n\n").trim(), forwards };
}

/** How many messages a forward holds, those inside its messages' forwards not counted. */
export const forwardCount = (f: Fwd) => f.msgs.length;

/** A forward as plain lines (copied, quoted): who said each, its words; one inside set in. */
export function forwardPlain(f: Fwd, indent = ""): string {
  const out: string[] = [];
  for (const m of f.msgs) {
    const said = [m.text, ...(m.files ?? []).map((x) => `[${x.name}]`)].filter(Boolean).join("\n");
    const lines = said ? said.split("\n") : [];
    out.push(`${indent}${m.who || "?"}: ${lines[0] ?? ""}`.trimEnd());
    for (const l of lines.slice(1)) out.push(`${indent}  ${l}`);
    for (const g of m.forwards) out.push(forwardPlain(g, `${indent}  `));
  }
  return out.join("\n");
}

/** Words and the forwards taken out of them, as plain text (copied). */
export const withForwards = (text: string, fs: readonly Fwd[] = []) => [text, ...fs.map((f) => forwardPlain(f))].filter(Boolean).join("\n\n");

const split = new WeakMap<object, { words: string; forwards: Fwd[] }>();
/** A message's words and the forwards in them (splitForwards), kept per message: drawn often. */
export function msgWords(m: { text: string }): { words: string; forwards: Fwd[] } {
  let w = split.get(m);
  if (!w) split.set(m, (w = splitForwards(m.text)));
  return w;
}

const esc = (s: string) => s.replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;").replace(/"/g, "&quot;");

/** Messages picked to forward elsewhere as one merged forward (Satori's <message forward>, the
 *  form a channel keeps and the page draws as its card; kumo, 2026-12-01: 多选转发): each a
 *  <message id> with its <author> and its words; a forward inside one kept inside it. */
export function forwardContent(msgs: readonly FwdMsg[]): string {
  const file = (f: FwdFile): string => `<${f.type} ref="${esc(f.ref)}"${f.of ? ` of="${esc(f.of)}"` : ""} title="${esc(f.name)}"${f.link ? ` link="${esc(f.link)}"` : ""}/>`;
  const one = (m: FwdMsg): string => `<message id="${esc(m.id)}"><author id="${esc(m.user)}" name="${esc(m.who)}"/>${esc(m.text)}${(m.files ?? []).map(file).join("")}${m.forwards.map(fwd).join("")}</message>`;
  const fwd = (f: Fwd): string => `<message forward>${f.msgs.map(one).join("")}</message>`;
  return fwd({ msgs: [...msgs] });
}

/** The refs of the files the messages of forwards carry, those of the forwards inside too. */
export function fwdFileRefs(fs: readonly Fwd[], into = new Set<string>()): Set<string> {
  for (const f of fs)
    for (const m of f.msgs) {
      for (const x of m.files ?? []) into.add(x.ref);
      fwdFileRefs(m.forwards, into);
    }
  return into;
}

/** Whose each file of a message is, by its ref: the session in its internal: URL, as message.list
 *  writes a message's files (content: the message's, raw). */
export function fileOwners(content: string): Map<string, string> {
  const out = new Map<string, string>();
  for (const m of content.matchAll(/\ssrc="internal:[^"/]+\/[^"/]+\/files\/([^"/]+)\/([^"/]+)"/g)) out.set(m[2]!, m[1]!);
  return out;
}

/** forwards with each file's session (of) set from owners, those inside too. */
const owned = (fs: readonly Fwd[], owners: Map<string, string>): Fwd[] =>
  fs.map((f) => ({ msgs: f.msgs.map((m) => ({ ...m, forwards: owned(m.forwards, owners), ...(m.files ? { files: m.files.map((x) => ({ ...x, ...(owners.get(x.ref) ? { of: owners.get(x.ref)! } : {}) })) } : {}) })) }));

const typeOf = (kind: string): FwdFile["type"] => (kind === "image" ? "img" : kind === "video" || kind === "audio" ? kind : "file");

/** A channel's message as a message of a forward: its number, who said it (who: as the page names
 *  them; else its author's nick or name), its words, the forwards in it. owners (fileOwners of
 *  its content): its files go with it, each by its ref and session, the forwards' inside it too;
 *  without, its files are their names in its words ([name]: a preview's). */
export function fwdMsgOf(m: Msg, who?: string, owners?: Map<string, string>): FwdMsg {
  const a = m.author;
  const w = msgWords(m);
  const name = who ?? (a.kind === "agent" ? a.nick || a.name : a.kind === "person" || a.kind === "script" ? a.name : "");
  const user = a.kind === "agent" ? agentID(a) : a.kind === "person" ? a.id : a.kind === "script" ? scriptID(a.name) : "";
  // Its own: not those its forwards' messages carry (they are its files too).
  const inside = fwdFileRefs(w.forwards);
  const own = m.files.filter((f) => !inside.has(f.ref));
  const carried = owners ? own.filter((f) => owners.has(f.ref)) : [];
  const named = own.filter((f) => !carried.includes(f));
  const files: FwdFile[] = carried.map((f) => ({ ref: f.ref, name: f.name, type: typeOf(f.kind), of: owners!.get(f.ref)!, ...(f.path.startsWith("ir:") ? { link: f.path.slice(3) } : {}) }));
  return { id: String(m.n), who: name, user, text: [w.words, ...named.map((f) => `[${f.name}]`)].filter(Boolean).join("\n"), forwards: owners ? owned(w.forwards, owners) : w.forwards, ...(files.length ? { files } : {}) };
}
