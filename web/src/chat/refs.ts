// Two readings of what a chat shows, pure for tests: who a message of the user's is from (plan
// "消息来源"), and the files a reply names (plan "网页": `![](路径)`, `[名](路径)` and absolute paths
// in inline code).
import { codeFences, codeParts } from "./codeparts";
import { type Agent, type Device, type Session, SourceIridium, TypeBot } from "../api/types.gen";
import { cutAt, joinPlace, splitPlace } from "../places";
import { titleOf } from "../ui";
import { isBotID, personPattern } from "../who";
import { LINK } from "./gallery-lib";

/** A user block's source as the page draws it (QQ-like: a face, a name, a badge on the face):
 *  your words (typed here, on another panel, or in a terminal: that terminal's name, avatar and
 *  device), a letter (from another session's ir: its agent and session; from a plugin or peer), or
 *  Iridium's own line. system: a relay of Iridium's (docs/node.md "系统"), its mark under its tag,
 *  no device. */
/** node (you, letter): the node one of another Iridium's is on (node.ts nodeOf), its badge on the face. */
export type Source =
  | { kind: "you"; name: string; avatar?: string; pattern?: string; device: Device; system?: boolean; node?: string; color?: string }
  | { kind: "letter"; name: string; avatar?: string; pattern?: string; color?: string; channel: boolean; type?: string; agent?: Agent; session?: string; workflow?: boolean; where?: string; node?: string }
  | { kind: "iridium" };

/** What sourceOf needs to know of who sent a message: an app (host: the node's row, this Iridium),
 *  a person of this node (web), or a Bot (type; color: App.color, drawn over its name). */
export type Who = { id: string; name: string; avatar?: string; device?: Device; host?: boolean; web?: boolean; type?: string; color?: string };

/** Your words from terminal x. */
export const yours = (x: Who): Extract<Source, { kind: "you" }> => {
  const pattern = personPattern(x.id);
  return { kind: "you", name: x.name, avatar: x.avatar, device: x.device ?? "computer", ...(pattern ? { pattern } : {}), ...(x.color ? { color: x.color } : {}) };
};
/** A relay of Iridium's under name: its mark, no device. */
const relay = (name: string): Extract<Source, { kind: "you" }> => ({ kind: "you", name, device: "none", system: true });

/** Who wrote a message: from, the tag Iridium wrote it with, and terminal, the sending terminal's ID
 *  (Block.from, fromTerminal). me: the one looking. An agent's ir from another session is tagged
 *  "ir:<session>"; Iridium's own (SourceIridium) has its relays tagged (Iridium, "@<agent>"), its
 *  own line none; a block with no tag was typed in the agent's own terminal, on the machine: this
 *  computer's (its row: no one's, docs/node.md "本机") — except in a subagent, where it is its
 *  parent's prompt (of: the session shown, whose workspace a sender's name leaves out). */
export function sourceOf(from: string | undefined, terminal: string | undefined, me: Who, terminals: Who[], sessions: Session[], workspaces: { id: number; name: string }[] = [], of?: Pick<Session, "subagent" | "parent" | "workflow" | "workspace">): Source {
  const here = of ? (of.workspace ?? 0) : undefined; // 0: 未归类 (the field left out)
  // Iridium's own: its line, or a relay under its tag. Before 0.2.115 its line was "Iridium" twice.
  if (terminal === SourceIridium) return from ? relay(from) : { kind: "iridium" };
  if (from === "Iridium" && terminal === "Iridium") return { kind: "iridium" };
  // A subagent's prompt is written by the session that started it (an Agent tool call, a workflow).
  if (!from && of?.subagent) {
    const p = of.parent ? sessions.find((s) => s.id === of.parent) : undefined;
    const wf = of.workflow ? { workflow: true } : {};
    const name = p ? senderName(p, workspaces, here) : (of.parent?.slice(0, 8) ?? "");
    const named = of.workflow?.name ? (name ? `${name} · ${of.workflow.name}` : of.workflow.name) : name;
    return { kind: "letter", name: named, channel: false, ...(p ? { agent: p.agent, session: p.id, where: p.cwd } : of.parent ? { session: of.parent } : {}), ...wf };
  }
  // Another session's ir: that session, its face, a key to go there.
  const id = from && /^(?:ir|session):(.+)$/.exec(from)?.[1];
  if (id) {
    const s = sessions.find((s) => s.id === id || s.id.startsWith(id));
    if (!s) return { kind: "letter", name: id.slice(0, 8), channel: false };
    return { kind: "letter", name: senderName(s, workspaces, here), channel: false, ...(s.agent ? { agent: s.agent } : {}), session: s.id, where: s.cwd };
  }
  // The machine's own: this computer's (its row, its name and face; no one's); not known (a
  // guest's page), Iridium's mark.
  const host = terminals.find((x) => x.host);
  const machine = () => (host ? yours(host) : relay("Iridium"));
  if (!from) return machine();
  if (me.id && (terminal ?? "") === me.id) return yours(me);
  // Old rows: the host's terminal "local", its relays tagged Iridium or "@<agent>".
  if (terminal === "local") return from === "Iridium" || from.startsWith("@") ? relay(from) : machine();
  // By ID; by name only without one (a name is unique only in its scope: this node's people first).
  const named = terminals.filter((x) => x.name.toLowerCase() === from.toLowerCase());
  const e = terminal ? terminals.find((x) => x.id === terminal) : (named.find((x) => x.web) ?? named.find((x) => x.host) ?? named[0]);
  if (me.id && e?.id === me.id) return yours(me);
  // The node's row (this machine's ir): the machine's; another login, its words.
  if (e?.host) return machine();
  if (e?.web) return yours(e);
  if (!e && (from === "Iridium" || from === "主机" || from === "本机")) return machine();
  // A Bot, here or another Iridium's: under its robot. A plugin writes "[name·sender]": the plugin's avatar, the whole tag as the name.
  const pattern = personPattern(e?.id ?? terminal);
  const type = e?.type ?? (terminal && isBotID(terminal) ? TypeBot : undefined);
  return { kind: "letter", name: from, avatar: e?.avatar, channel: true, ...(type ? { type } : {}), ...(pattern ? { pattern } : {}), ...(e?.color ? { color: e.color } : {}) };
}

/** src with the device its words were sent from (a browser's passkey's), when it is a person's
 *  and that is known: the badge on the face is that device, not the one the login is on now. */
export const withDevice = (src: Source, device?: Device): Source => (device && src.kind === "you" && !src.system ? { ...src, device } : src);

/** A session as the sender of a letter, as the sidebar calls it (the user, 2026-11-06): its given
 *  name, else the opening of its first message, else 新会话. Not its agent: its face is the
 *  agent's logo. Its workspace only when it is not here, the workspace of the chat shown (none
 *  known: none added): "Run the holder's tests · KDJ". */
export function senderName(s: Pick<Session, "id" | "name" | "title" | "cwd" | "workspace">, workspaces: { id: number; name: string }[] = [], here?: number): string {
  const name = titleOf(s);
  if (here === undefined || (s.workspace ?? 0) === (here ?? 0)) return name;
  const where = (s.workspace && workspaces.find((w) => w.id === s.workspace)?.name) || s.cwd.split(/[/\\]/).filter(Boolean).pop();
  return where ? `${name} · ${where}` : name;
}

/** The type a session's or a channel's row is dragged with (sidebar.tsx), its id the data: another
 *  Iridium's channel's its ID here, "<node>/<id>". */
export const SESSION_DRAG = "application/x-iridium-session";
/** The event a session's row dragged by a finger is let go with where it is not a row's drop
 *  (reorder.ts touchDrag): on the element under the finger, bubbling, its id the detail. Taken
 *  (the chat named it in its composer), it is cancelled: the phone's sheet then goes down. */
export const SESSION_DROP = "ir-session-drop";
/** The type a group's or a folder's row is dragged with (sidebar.tsx): {path, name} as JSON, path
 *  the page's ("<machine>:<path>" at another machine, '/'-separated). */
export const PLACE_DRAG = "application/x-iridium-place";
/** The type a managed process container card is dragged with (procs.tsx): {id, name} as JSON. */
export const PROC_DRAG = "application/x-iridium-proc";
/** Custom event dispatched onto the active chat pane to hand a process to the composer without mouse DnD. */
export const PROC_DROP = "ir-proc-drop";

/** The shortest start of id, at least 8 characters, no other of ids shares: what ir takes for a
 *  session (internal/cli short). */
export function shortId(id: string, ids: string[]): string {
  for (let n = 8; n < id.length; n++) if (!ids.some((o) => o !== id && o.startsWith(id.slice(0, n)))) return id.slice(0, n);
  return id;
}

/** A session's or a channel's id as a link names it: this Iridium's (its id, or the start of one), or
 *  another Iridium's channel by its ID here, "<node>/<id>" (node.ts isFar). */
const LINK_SID = String.raw`(?:[0-9A-Za-z_.-]{1,64}\/)?[0-9A-Za-z_-]{4,64}`;
const SESSION_URL = new RegExp(String.raw`^ir:session\/(${LINK_SID})$`);
const PROC_URL = /^ir:proc\/([0-9A-Za-z_.:-]{1,128})$/;
const SID_ONLY = new RegExp(`^${LINK_SID}$`);

/** A session, a place, or a managed process named in words (docs/channels.md "元素", 2026-11-12): a link
 *  of Iridium's in the words where it was put, the same written by you and by an agent. */
export type Mention =
  | { kind: "session"; title: string; id: string; agent?: string; text: string }
  | { kind: "place"; name: string; at: string; machine?: string; node?: string; path: string; text: string }
  | { kind: "proc"; name: string; id: string; text: string };

const REF = /\[([^[\]\n]{0,200})\]\((?:<(ir:(?:session|folder|proc)\/[^<>\n]+)>|(ir:(?:session|folder|proc)\/[^\s()<>]+))\)/g;

/** What an ir:session/…, ir:folder/… or ir:proc/… link names, its words label; none if it is not one. */
export function refOf(url: string, label: string, text = ""): Mention | undefined {
  const sid = SESSION_URL.exec(url)?.[1];
  if (sid) return { kind: "session", title: label, id: sid, text };
  const pid = PROC_URL.exec(url)?.[1];
  if (pid) return { kind: "proc", name: label || pid, id: pid, text };
  const where = /^ir:folder\/(.+)$/.exec(url)?.[1];
  const place = where ? splitPlace(where) : null;
  const at = place?.path ? cutAt(place.name) : null;
  if (!place || !at) return undefined;
  return { kind: "place", name: label, at: place.name.trim(), ...(at.computer && { machine: at.computer }), ...(at.node && { node: at.node }), path: place.path, text };
}

/** A message's text cut at the sessions and places it names: plain runs and mentions, in order. */
export function mentions(text: string): (string | Mention)[] {
  if (!text.includes("](")) return text ? [text] : [];
  const out: (string | Mention)[] = [];
  let at = 0;
  for (const m of text.matchAll(REF)) {
    const r = refOf(m[2] ?? m[3]!, m[1]!, m[0]);
    if (!r) continue;
    if (m.index > at) out.push(text.slice(at, m.index));
    out.push(r);
    at = m.index + m[0].length;
  }
  if (at < text.length) out.push(text.slice(at));
  return out;
}

/** A name as a link's words: on one line, no square brackets (as their full-width kin), at most 200. */
function sayable(name: string): string {
  return [...name.replaceAll("[", "［").replaceAll("]", "］").replace(/\s+/g, " ").trim()].slice(0, 200).join("");
}

/** How words name session id (its shortest start ir takes), titled title. */
export const sessionLink = (title: string, id: string) => `[${sayable(title)}](ir:session/${id})`;

/** How words name managed process id (handed to a channel for AI takeover/inspection). */
export const procLink = (name: string, id: string) => `[${sayable(name) || id}](ir:proc/${id})`;

/** A managed process reference extracted from a standalone line in a message. */
export type ProcRefItem = { id: string; name: string };

const STANDALONE_PROC_LINE = /^\[([^[\]\n]{0,200})\]\((?:<(ir:proc\/([0-9A-Za-z_.:-]{1,128}))>|(ir:proc\/([0-9A-Za-z_.:-]{1,128})))\)$/;
const FENCE_OPEN = /^\s{0,3}(`{3,}|~{3,})/;

/** Split standalone `[name](ir:proc/<id>)` lines out of message text so user handover messages
 *  render them as container cards under the bubble instead of raw inline links. Inline mentions
 *  inside prose and lines inside fenced code blocks stay untouched (matching backend ProcRefIDs). */
export function splitProcs(text: string): { words: string; procs: ProcRefItem[] } {
  if (!text.includes("ir:proc/")) return { words: text, procs: [] };
  const lines = text.split("\n");
  const keep: string[] = [];
  const procs: ProcRefItem[] = [];
  const seen = new Set<string>();
  let fenceChar = "";
  let fenceLen = 0;
  for (const line of lines) {
    if (fenceChar) {
      keep.push(line);
      const t = line.trim();
      if (t.length >= fenceLen && [...t].every((c) => c === fenceChar)) {
        fenceChar = "";
        fenceLen = 0;
      }
      continue;
    }
    const fm = FENCE_OPEN.exec(line);
    if (fm) {
      fenceChar = fm[1]![0]!;
      fenceLen = fm[1]!.length;
      keep.push(line);
      continue;
    }
    const m = STANDALONE_PROC_LINE.exec(line.trim());
    if (m) {
      const id = m[3] ?? m[5] ?? "";
      if (id && !seen.has(id)) {
        seen.add(id);
        procs.push({ id, name: m[1] || id });
      }
      continue;
    }
    keep.push(line);
  }
  if (!procs.length) return { words: text, procs: [] };
  return { words: keep.join("\n").trim(), procs };
}

/** How words name a place: by its prefix (at: "<computer>@<node>", atNode) and its path as that
 *  computer writes it. */
export function placeLink(name: string, path: string, at: string): string {
  const url = `ir:folder/${joinPlace(at, path).replace(/[<>\n]/g, "")}`;
  return `[${sayable(name) || "/"}](${/[\s()]/.test(url) ? `<${url}>` : url})`;
}

const ATTR = /([\w:-]+)\s*=\s*(?:"([^"]*)"|'([^']*)')/g;
const unescape = (v: string) => v.replace(/&(lt|gt|quot|apos|amp);/g, (_, e: string) => ({ lt: "<", gt: ">", quot: '"', apos: "'", amp: "&" })[e]!);
const attrs = (s: string) => Object.fromEntries([...s.matchAll(ATTR)].map((m) => [m[1]!, unescape(m[2] ?? m[3] ?? "")]));
const SATORI = /<(img|image|video|audio|file)\b([^<>]*?)\/?>(?:<\/\1>)?|<sharp\b([^<>]*?)(?:\/>|>([^<>]*)<\/sharp>)|<a\b([^<>]*?)>([^<>]*)<\/a>/g;

/** Satori's elements Markdown has its own way for, or none (the user, 2026-11-13: either may be
 *  written, Iridium reads both): <at> as "@name" (Markdown has no at; <at type="all"/>
 *  @全体成员, <at role="agent"/> @全体Agent, an agent's by nick), <img src> (any src) a picture,
 *  <a href> a link, <b> <strong> <i> <em> <s> <del> <code> <br/> and <quote> (with words) as
 *  Markdown writes them, <quote id/> (what a message answers, shown apart) and <u> <spl> left
 *  as their words. In code they stay as written. */
const MORE = /<at\b([^<>]*?)(?:\/>|>([^<>]*)<\/at>)|<img\b([^<>]*?)\/?>(?:<\/img>)?|<a\b([^<>]*?)>([^<>]*)<\/a>|<(b|strong|i|em|s|del|code|u|ins|spl)>([^<>]*)<\/\6>|<br\s*\/?>|<quote\b[^<>]*\/>|<quote>([^<>]*)<\/quote>/g;
const WRAP: Record<string, string> = { b: "**", strong: "**", i: "*", em: "*", s: "~~", del: "~~", code: "`" };

function moreSatori(part: string, nick?: (id: string) => string | undefined, formatAt?: (label: string) => string): string {
  return part.replace(MORE, (all, at?: string, atWords?: string, img?: string, aa?: string, ak?: string, tag?: string, inner?: string, quote?: string) => {
    if (at !== undefined) {
      const a = attrs(at);
      const label = a.type === "all" ? "全体成员" : a.role === "agent" ? "全体Agent" : (a.id && nick?.(a.id)) || a.name || unescape(atWords ?? "") || a.id || "";
      return label && formatAt ? formatAt(label) : `@${label}`;
    }
    if (img !== undefined) {
      const a = attrs(img);
      return a.src ? `![${(a.title ?? a.alt ?? "").replace(/[[\]\n]/g, " ")}](${/[\s()]/.test(a.src) ? `<${a.src}>` : a.src})` : all;
    }
    if (aa !== undefined) {
      const href = attrs(aa).href ?? "";
      const words = unescape(ak ?? "").replace(/[[\]\n]/g, " ");
      return href ? `[${words || href}](${/[\s()]/.test(href) ? `<${href}>` : href})` : words;
    }
    if (tag !== undefined) return `${WRAP[tag] ?? ""}${unescape(inner ?? "")}${WRAP[tag] ?? ""}`;
    if (all.startsWith("<br")) return "\n";
    if (quote !== undefined) return unescape(quote).split("\n").map((l) => `> ${l}`).join("\n") + "\n";
    return ""; // <quote id/>
  });
}

/** A reply's Satori elements of Iridium's as the Markdown they stand for (the system prompt lets an
 *  agent write either): <img src="ir:id"/> (image, video, audio) a picture's link, <file
 *  src="ir:id" title/> a file's, <sharp id name/> a session's or a channel's (another Iridium's by
 *  "<node>/<id>"), <a href="ir:…"> the link; then
 *  the rest Markdown has a way for (moreSatori). Any in code stay as written. nick: a member's
 *  nick by the ID an <at id/> names it by (whole: an agent's "<node>/agent:<session>", a
 *  person's "<node>/<login>": who.ts), none for one not known. */
export function fromSatori(text: string, nick?: (id: string) => string | undefined, formatAt?: (label: string) => string): string {
  if (!text.includes("<")) return text;
  return codeParts(text)
    .map((part, i) =>
      i % 2
        ? part
        : part.replace(SATORI, (all, file?: string, fa?: string, sa?: string, sk?: string, aa?: string, ak?: string) => {
            if (file) {
              const a = attrs(fa ?? "");
              const id = LINK.exec(a.src ?? "")?.[1];
              if (!id) return all;
              const words = (a.title ?? a.alt ?? "").replace(/[[\]\n]/g, " ");
              return file === "file" ? `[${words}](ir:${id})` : `![${words}](ir:${id})`;
            }
            if (sa !== undefined) {
              const a = attrs(sa);
              return a.id && SID_ONLY.test(a.id) ? sessionLink(a.name || unescape(sk ?? "") || a.id, a.id) : all;
            }
            const href = attrs(aa ?? "").href ?? "";
            if (!/^ir:/.test(href)) return all;
            const words = unescape(ak ?? "").replace(/[[\]\n]/g, " ");
            return /[\s()]/.test(href) ? `[${words}](<${href}>)` : `[${words}](${href})`;
          }),
    )
    .map((part, i) => (i % 2 ? part : moreSatori(part, nick, formatAt)))
    .join("");
}

/** A place named in words, as the composer sends it: at, its prefix as written; its path as that
 *  computer writes it. */
export type PlaceNamed = { at: string; path: string; name: string };

/** The places text names, each once, in order (the chat's 在哪干活). */
export function placesIn(text: string): PlaceNamed[] {
  const out: PlaceNamed[] = [];
  for (const p of mentions(text)) {
    if (typeof p === "string" || p.kind !== "place") continue;
    if (!out.some((o) => o.at.toLowerCase() === p.at.toLowerCase() && o.path === p.path)) out.push({ at: p.at, path: p.path, name: p.name });
  }
  return out;
}

/** u is a path, not an address. */
export const LOCAL = (u: string) => !/^[a-z][a-z0-9+.-]*:/i.test(u) || u.startsWith("file:");
const FILE_LINE = /^[ \t]*\[(文件|附件)\] `([^`\n]+)`[ \t]*$/gm;

/** A message's text as the page shows it beside its files (docs/api.md "认文件"): each line
 *  [文件] `path` (and [附件] `path` in what you sent) that gave a file the server found, by its
 *  absolute path in paths, left out, the file showing as itself; a picture of a local path, which
 *  the page cannot load, as that path in code. Fenced code stays as it is. */
export function withoutFiles(text: string, paths: ReadonlySet<string>, home?: string): string {
  const out = codeFences(text).map((part, i) => {
    if (i % 2) return part;
    let p = part.replace(FILE_LINE, (all, _word: string, raw: string) => {
      const x = raw.trim();
      return paths.has(x.startsWith("~/") && home ? home + x.slice(1) : x) ? "" : all;
    });
    p = p.replace(/!\[([^\]]*)\]\(<?([^)\s>]+)>?\)/g, (all, _alt: string, path: string) => (LOCAL(path) ? `\`${path.replace(/^file:\/\//, "")}\`` : all));
    return p;
  });
  return out.join("").replace(/\n{3,}/g, "\n\n").trim();
}

/** The files a queued message has (lines [附件] `path`, attach.go) and its words without them. */
export function attachedOf(text: string): { paths: string[]; words: string } {
  const paths = [...text.matchAll(FILE_LINE)].filter((m) => m[1] === "附件").map((m) => m[2]!.trim());
  return { paths, words: paths.length ? withoutFiles(text, new Set(paths)) : text };
}

/** A session's id, or its start (8 characters at least, as ir prints it), standing alone in text:
 *  not inside a path, a word or a longer hash. */
export const SID = /(?<![\w/.-])[0-9a-f]{8}(?:-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}|[0-9a-f]{0,24})(?![\w/-]|\.\w)/g;

/** text cut where it names a session of list by its id or the start of one: the parts that do as
 *  {id, s}. A start more than one session has, or none, is text. */
export function sessionIds<S extends { id: string }>(text: string, list: readonly S[]): (string | { id: string; s: S })[] {
  const out: (string | { id: string; s: S })[] = [];
  let last = 0;
  for (const m of text.matchAll(new RegExp(SID))) { // a copy: matchAll starts at the pattern's lastIndex
    const s = sessionOf(m[0], list);
    if (!s) continue;
    if (m.index > last) out.push(text.slice(last, m.index));
    out.push({ id: m[0], s });
    last = m.index + m[0].length;
  }
  if (last < text.length) out.push(text.slice(last));
  return out;
}

/** The one session of list whose id starts with id, if just one. */
export function sessionOf<S extends { id: string }>(id: string, list: readonly S[]): S | undefined {
  let found: S | undefined;
  for (const s of list) {
    if (!s.id.startsWith(id)) continue;
    if (found) return undefined;
    found = s;
  }
  return found;
}

const NAME_LINE = /^[ \t]*\[标题\].*(?:\n|$)/gm;

/** A reply without its title lines (plan "会话标题"): a line [标题] text the agent ends a reply
 *  with names the session, it is not said. Fenced code stays as it is. */
export function withoutNameLines(text: string): string {
  if (!text.includes("[标题]")) return text;
  return codeFences(text)
    .map((part, i) => (i % 2 ? part : part.replace(NAME_LINE, "")))
    .join("")
    .trimEnd();
}

/** A draft as it is shown (chat/markdown.tsx Draft): without its title lines, as it will be once
 *  whole, so the chat does not shrink by a line as it lands; while words still come (live), a
 *  last line that may yet become one ("[", "[标"…) is held back too. */
export function draftWords(text: string, live: boolean): string {
  let out = withoutNameLines(text);
  if (!live) return out;
  const at = out.lastIndexOf("\n") + 1;
  const last = out.slice(at).trimStart();
  const fenced = (out.match(/^ {0,3}```/gm)?.length ?? 0) % 2 === 1;
  if (last && "[标题]".startsWith(last) && !fenced) out = out.slice(0, at).trimEnd();
  return out;
}

/** The @word the caret ends, to name a member or a session by (the composer's lists): where its
 *  mark is and what follows it; none after what an address or a path has in it. */
export function atWord(text: string, caret: number, mark: "@" | "&" = "@"): { from: number; q: string } | null {
  // "你好@" opens it as "你好 @" does (kumo, 2026-11-16), and "Todo@" too (kumo, 2026-11-27);
  // "x.y@" and "a/@" do not. A name picked gets a space before it (insertNick), as the server's @
  // wants. & stays shut inside a Latin word ("A&B").
  const m = (mark === "@" ? /(?:^|[^_.\-@/])@([^\s@]*)$/ : /(?:^|[^A-Za-z0-9_.\-&/])&([^\s&]*)$/).exec(text.slice(0, caret));
  return m ? { from: caret - m[1]!.length - 1, q: m[1]! } : null;
}

/** The sessions @q may name, at most n: not here, not a subagent, not archived; titles that start
 *  with it first, then titles, folders, agents and ids that have it; the newest first in each. */
export function atSessions(list: Session[], q: string, here: string, n = 8): Session[] {
  const w = q.toLowerCase();
  const rank = (s: Session) => {
    const title = titleOf(s).toLowerCase();
    if (!w || title.startsWith(w)) return 0;
    if (title.includes(w)) return 1;
    if (s.cwd.toLowerCase().includes(w) || s.agent.includes(w) || s.id.startsWith(w)) return 2;
    return 3;
  };
  return list
    .filter((s) => s.id !== here && !s.subagent && !s.archived)
    .map((s) => [rank(s), s] as const)
    .filter(([r]) => r < 3)
    .sort((a, b) => a[0] - b[0] || b[1].updatedAt - a[1].updatedAt)
    .slice(0, n)
    .map(([, s]) => s);
}
