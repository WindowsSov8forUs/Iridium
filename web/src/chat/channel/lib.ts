// A channel of several agents (docs/channels.md), what the page reads of it, pure for tests: its
// messages as the log gives them (Satori's message.list: only what was said; rows.ts puts them in
// order and under their speakers); the @nick that calls an agent, found in words as the server finds it
// (internal/deliver Mentions) and put into the composer; the agents listed under a channel's row;
// a channel's lamp.
import type { Asked, AskAnswer, ChannelMessage, ReplyButton, WaitNote } from "../../api/client";
import { type Agent, type ChannelAgent, type ChannelMember, type Device, type FileRef, type Queued as QueuedInput, type Session, type Status, SystemID, type Trigger, type Ask } from "../../api/types.gen";
import { blockOf } from "../../satori";
import { fencedAt, inlineCodeSpans, type InlineCodeSpan } from "../codeparts";
import { seeMath } from "../mathload";
import { onOf, recvOf } from "./scripts";
import { agentID, appPrefix, isAgent, loginID, pairOf, who } from "../../who";
import { agentName, lampOf, sessionStatusText, statusText } from "../../ui";
import { useCarriedPick, type LiveLamps } from "../../store";
import { isFar, nodeOf } from "../../node";

/** Who said a message, or did what an event tells of (who.ts): an agent of the channel (its
 *  session, the nick it is called by, what it ran as), a person (their tag), a script of the
 *  channel's IR (its name), or no one (an event a timer or Iridium itself made; Iridium is no
 *  member: docs/channels.md "事件"). node: one of another Iridium's (docs/link.md), an agent's
 *  session there (no route here takes it), its face as that Iridium gave it (avatar, none: its
 *  kind's logo, agent); a person's too, as their Iridium gave it (avatar: docs/link.md "谁"). */
export type Author = { kind: "agent"; session: string; nick: string; name: string; node?: string; runningNode?: string; avatar?: string; agent?: Agent } | { kind: "person"; id: string; name: string; device?: Device; node?: string; avatar?: string } | { kind: "script"; name: string } | { kind: "none" };

/** A message of a channel: n, its number there. kind: as its event said it (user, progress, reply,
 *  ask, error, event: something that happened, drawn as a line by its kind, never by its author);
 *  the log itself does not say. */
/** Where an agent's message is from in its own record (docs/channels.md "指向"): said straight
 *  out, the block; with ir, the lines from (where it was called) to to (where it spoke). */
export type Src = { session: string; block?: string; from?: number; to?: number };

/** input: a person's message, the input it was sent as (a session's record has it by that id);
 *  an agent's sent with ir, the same. A merged forward in its text is drawn apart (forward.ts
 *  msgWords). writing: an agent's, still being written (docs/前端设计规范.md "对话里谁在哪": told as it begins and as
 *  it grows); work: what the agent did after it (<iridium:work>); a message of kind "work" is
 *  that alone, no words. did: what it did before it, as older messages say (<iridium:activity>).
 *  far: a person's (an app's login's) that is an agent's words of another Iridium, written here
 *  live (docs/link.md): it may be writing and carry work as an agent's own, and is drawn so. */
export type Msg = { n: number; text: string; files: FileRef[]; time?: number; author: Author; kind?: string; did?: Did; work?: Work; writing?: boolean; event?: ChEvent; src?: Src; quote?: number; choice?: number; input?: string; ask?: Ask; card?: string; answer?: AskAnswer; asked?: Asked; edited?: number; far?: boolean; askFor?: string; wait?: WaitNote; buttons?: ReplyButton[] };

/** What an agent did after a message of its turn (<iridium:work>, internal/satori/live.go
 *  workElement): steps, its calls so far; running, while it goes on; tool, the latest call's name;
 *  at, when the first began (ms); ms, how long it all took, once done; from, to: the lines of the
 *  agent's own record it spans (to: none while it runs); thinking, it thinks now, since then (ms),
 *  and thought, the start of its last paragraph, if it tells any. */
export type Work = { steps: number; running: boolean; tool?: string; tools?: string; at?: number; ms?: number; from: number; to?: number; agents?: number; thinking?: number; thought?: string };

/** Something that happened to a channel, an event of it (internal/channel Event), its doer the
 *  message's author:
 *  join, leave (nick), rename (from, nick), on (nick, on: its subscriptions now), recv (before
 *  2026-11-23: nick, recv: its receive set; before 2026-11-17 "all" or "at"), script (name, what: add, remove, enabled, disabled or the fields changed;
 *  from: its old name), people (added, removed: member
 *  strings; everyone), undelivered (seq, nick; reason "peer_old" or "here_old": its Iridium and this
 *  one refused each other as of their versions), stopped (seq), silent (seq, nick: called for it,
 *  it said nothing in the channel; reason: why, its turn ending in an error), profile (a card
 *  changed: member's, by nick, or the channel's own with no member; what: the fields, "name",
 *  "nick", "persona", "avatar"; older lines "intro", "background" too, not drawn). by: who did it, by
 *  name, in lines before 0.2.118 alone (the host's as Iridium, however it was kept: 主机 before
 *  2026-11-15); now the message's author. */
export type ChEvent = { type: string; member?: string; nick?: string; name?: string; from?: string; recv?: string[] | string; on?: Trigger[]; approvers?: string[]; added?: string[]; removed?: string[]; everyone?: boolean; seq?: number; count?: number; reason?: string; resets?: number; tier?: string; limit?: number; by?: string; what?: string[] };

/** A piece of an event's line: words, an agent by its nick, who did it (by name), people by their
 *  member strings, a receive set (named as the page names its entries). */
export type EventPart = string | { nick: string } | { by: string } | { people: string[] } | { recv: string[] } | { on: Trigger[] } | { approvers: string[] };

/** What a script's line says, by what was done to it (ChEvent what; renamed: from is set). */
export type ScriptDone = "add" | "remove" | "enabled" | "disabled" | "changed" | "renamed";

/** The line's words by event (i18n: channel.event.*), their slots in braces: {nick} {from}
 *  {recv} {people} {seq} {reason} {by} {script} {old}; reasons: the server's usual reasons (余额不足…) in them. */
export type EventWords = Record<"join" | "leave" | "rename" | "recv" | "on" | "wake" | "approvers" | "everyone" | "added" | "removed" | "undelivered" | "undeliveredWhy" | "stopped" | "silent" | "silentWhy" | "silentStopped" | "by" | "sep", string> & {
  /** One joined, said with who brought it in ({by}). */
  joinBy?: string;
  /** Quota exhaustion / Master quota limit stop with or without a reset timestamp ({time}). */
  silentQuota?: string;
  silentQuotaAt?: string;
  silentQuotaGrace?: string;
  silentQuotaGraceAt?: string;
  silentQuotaLimit?: string;
  silentQuotaLimitAt?: string;
  silentQuotaLimitTier?: string;
  silentQuotaLimitTierAt?: string;
  tiers?: Record<string, string>;
  resetTime?: (ms: number) => string;
  /** One left by itself, rather than removed by another. */
  leaveSelf?: string;
  /** A script added, removed, turned on or off, changed, renamed: each with who did it in its words. */
  script?: Record<ScriptDone, string>;
  reasons?: Record<string, string>;
  /** The words of a registered cause (faults.ts), for {reason} of one undelivered. */
  cause?: (code: string) => string | undefined;
  /** A card changed: a member's, the channel's; each with who did it in its words, and without. */
  profile?: string;
  profileChannel?: string;
  profileNoBy?: string;
  profileChannelNoBy?: string;
  /** The fields of a card by name ({what}), and what stands between them. */
  what?: Record<string, string>;
  whatSep?: string;
};

/** Who did event e, by name: by (its message's author's), else what a line before 0.2.118 said
 *  (the host's as Iridium); "" no one. */
export const eventBy = (e: ChEvent, by?: string) => by || (e.by === "主机" || e.by === "本机" ? "Iridium" : (e.by ?? ""));

/** Compare names only for older events that lack a full member or actor ID. */
export const eventSelf = (e: ChEvent, by?: string, byID?: string) =>
  (e.type === "rename" || e.type === "join" || e.type === "leave" || e.type === "wake" || e.type === "on" || e.type === "recv") &&
  (e.member && byID ? byID === e.member : !!e.nick && !!by && by === e.nick);

/** An event as the pieces of its line, in the page's words; none for one not known (its message's
 *  own text is shown then). by: who did it (its message's author), by name; byID: its full ID. */
export function eventParts(e: ChEvent, w: EventWords, by?: string, byID?: string): EventPart[] | undefined {
  const who = eventBy(e, by);
  const self = eventSelf(e, who, byID);
  const fill = (tpl: string): EventPart[] =>
    tpl
      .split(/(\{[a-z]+\})/)
      .filter(Boolean)
      .map((x): EventPart => {
        switch (x) {
          case "{nick}":
            return { nick: e.nick ?? "" };
          case "{from}":
            return `@${e.from ?? ""}`;
          case "{recv}":
            return { recv: recvOf(e.recv) };
          case "{on}":
            return { on: onOf(e.on) };
          case "{approvers}":
            return { approvers: e.approvers ?? [] };
          case "{script}":
            return e.name ?? "";
          case "{old}":
            return e.from ?? "";
          case "{seq}":
            return String(e.seq ?? "");
          case "{by}":
            return who ? { by: who } : "";
          case "{reason}":
            return w.reasons?.[e.reason ?? ""] ?? e.reason ?? "";
          case "{time}":
            return e.resets && w.resetTime ? w.resetTime(e.resets) : "";
          case "{tier}":
            return w.tiers?.[e.tier ?? ""] ?? e.tier ?? "";
          case "{limit}":
            return e.limit !== undefined ? String(e.limit) : "";
          case "{added}":
            return { people: e.added ?? [] };
          case "{removed}":
            return { people: e.removed ?? [] };
          case "{what}":
            return (e.what ?? []).map((x) => w.what?.[x] ?? x).join(w.whatSep ?? ", ");
        }
        return x;
      });
  let out: EventPart[];
  switch (e.type) {
    case "join":
      // Who brought it in, where known and not itself (kumo, 2026-12-07: "kumo 邀请 Sora、Luna 加入";
      // #919: an agent joining itself says "{nick} 已加入").
      out = fill(who && !self && w.joinBy ? w.joinBy : w.join);
      break;
    case "leave":
      // One leaving by itself says "{nick} 已退出", not "{nick} 已移出" (kumo #919).
      out = fill(self && w.leaveSelf ? w.leaveSelf : w.leave);
      break;
    case "rename":
    case "recv":
    case "on":
    case "wake":
    case "approvers":
    case "stopped":
      out = fill(w[e.type]);
      break;
    case "undelivered": {
      const why = e.reason && w.cause?.(e.reason);
      out = fill(why ? w.undeliveredWhy.replace("{reason}", why) : w.undelivered);
      break;
    }
    case "silent": {
      if (e.reason === "stopped") {
        out = fill(w.silentStopped);
      } else if (e.reason === "额度用完") {
        const time = e.resets && w.resetTime ? w.resetTime(e.resets) : "";
        out = fill(time && w.silentQuotaAt ? w.silentQuotaAt : (w.silentQuota ?? w.silentWhy));
      } else if (e.reason === "quota_grace") {
        const time = e.resets && w.resetTime ? w.resetTime(e.resets) : "";
        out = fill(time && w.silentQuotaGraceAt ? w.silentQuotaGraceAt : (w.silentQuotaGrace ?? w.silentWhy));
      } else if (e.reason === "quota_limit") {
        const time = e.resets && w.resetTime ? w.resetTime(e.resets) : "";
        const hasDetail = !!e.tier && e.limit !== undefined;
        const tpl = hasDetail
          ? (time && w.silentQuotaLimitTierAt ? w.silentQuotaLimitTierAt : (w.silentQuotaLimitTier ?? w.silentQuotaLimit))
          : (time && w.silentQuotaLimitAt ? w.silentQuotaLimitAt : w.silentQuotaLimit);
        out = fill(tpl ?? w.silentWhy);
      } else {
        out = fill(e.reason ? w.silentWhy : w.silent);
      }
      break;
    }
    case "people": {
      const bits = [e.everyone ? fill(w.everyone) : [], e.added?.length ? fill(w.added) : [], e.removed?.length ? fill(w.removed) : []].filter((b) => b.length);
      if (!bits.length) return undefined;
      out = bits.flatMap((b, i) => (i ? [w.sep, ...b] : b));
      break;
    }
    case "script": {
      const tpl = w.script?.[scriptDone(e)];
      if (!tpl || !e.name) return undefined;
      out = fill(tpl);
      break;
    }
    case "profile": {
      // Fields cards no longer have (an intro, a background: kumo, 2026-11-25) left out of an
      // older line; one of nothing else, not drawn.
      if (w.what) e = { ...e, what: (e.what ?? []).filter((x) => x in w.what!) };
      // Who did it is in the line's own words, not after it.
      const tpl = e.member ? (who ? w.profile : w.profileNoBy) : who ? w.profileChannel : w.profileChannelNoBy;
      if (!tpl || !e.what?.length) return undefined;
      out = fill(tpl);
      break;
    }
    default:
      return undefined;
  }
  // Who did it, after the line: not where it is the one the line is of (an agent that renamed
  // itself, joined or left by itself: "@Nagi 改名为 @Nagi（Nagi）", kumo, 2026-12-07).
  if (who && !self && e.type !== "profile" && e.type !== "script" && e.reason !== "stopped" && !(e.type === "join" && w.joinBy)) out.push(...fill(w.by));
  // Words side by side are one piece; none by whom, no space before the rest.
  const one = out.reduce<EventPart[]>((all, p) => (typeof p === "string" && typeof all.at(-1) === "string" ? [...all.slice(0, -1), (all.at(-1) as string) + p] : [...all, p]), []);
  if (typeof one[0] === "string") one[0] = one[0].trimStart();
  return one.filter((p) => p !== "");
}

/** What a script's line says was done to it: renamed (its old name given) before the rest. */
function scriptDone(e: ChEvent): ScriptDone {
  const what = e.what ?? [];
  if (e.from) return "renamed";
  for (const k of ["add", "remove", "enabled", "disabled"] as const) if (what.includes(k)) return k;
  return "changed";
}

/** A person's or Bot's entry by name, by its ID (who.ts): all of a node's people ("<node>/*") the
 *  node's name, a login its own; not known, as written. apps, logins: as the apps list has them. */
export function personName(member: string, apps: { id: string; name: string; type?: string; web?: boolean; host?: boolean }[], logins: { app: string; id: string; name: string }[]): string {
  if (member.endsWith("/*")) return apps.find((a) => `${appPrefix(a)}/*` === member)?.name ?? member;
  return logins.find((l) => loginID(l) === member)?.name ?? member;
}

/** What an agent did before it said a message (docs/channels.md "活动"): its tool calls counted,
 *  the programs its commands began with (cmds, "go 4, git 2"), the files it changed. */
export type Did = { bash: number; failed: number; cmds: string; read: number; web: number; agents: number; other: number; files: number; add: number; del: number; paths: { path: string; add: number; del: number }[] };

const ATTR = /([a-z]+)="([^"]*)"/g;
const unesc = (s: string) => s.replace(/&quot;/g, '"').replace(/&lt;/g, "<").replace(/&gt;/g, ">").replace(/&amp;/g, "&");

/** The <iridium:activity> of a message's content, if it has one. */
export function didOf(content: string): Did | undefined {
  const at = content.lastIndexOf("<iridium:activity");
  if (at < 0) return undefined;
  const rest = content.slice(at);
  const head = rest.slice(0, rest.indexOf(">") + 1);
  const a: Record<string, string> = {};
  for (const m of head.matchAll(ATTR)) a[m[1]!] = unesc(m[2]!);
  const num = (k: string) => Number(a[k] ?? 0) || 0;
  const paths = [...rest.matchAll(/<iridium:file ([^>]*)\/>/g)].map((f) => {
    const fa: Record<string, string> = {};
    for (const m of f[1]!.matchAll(ATTR)) fa[m[1]!] = unesc(m[2]!);
    return { path: fa.path ?? "", add: Number(fa.add ?? 0) || 0, del: Number(fa.del ?? 0) || 0 };
  });
  return { bash: num("bash"), failed: num("failed"), cmds: a.cmds ?? "", read: num("read"), web: num("search") + num("fetch"), agents: num("agents"), other: num("other"), files: num("files"), add: num("add"), del: num("del"), paths };
}

/** The <iridium:work> of a message's content, if it has one. */
export function workIn(content: string): Work | undefined {
  const all = [...content.matchAll(/<iridium:work\b[^>]*>/g)];
  const head = all.at(-1)?.[0];
  if (!head) return undefined;
  const a: Record<string, string> = {};
  for (const m of head.matchAll(ATTR)) a[m[1]!] = unesc(m[2]!);
  const num = (k: string) => Number(a[k] ?? 0) || 0;
  return { steps: num("steps"), running: a.running === "true", from: num("from"), ...(a.tool ? { tool: a.tool } : {}), ...(a.tools ? { tools: a.tools } : {}), ...(num("at") ? { at: num("at") } : {}), ...(num("ms") ? { ms: num("ms") } : {}), ...(num("agents") ? { agents: num("agents") } : {}), ...(num("to") ? { to: num("to") } : {}), ...(num("thinking") ? { thinking: num("thinking"), ...(a.thought ? { thought: a.thought } : {}) } : {}) };
}

/** Whether a Satori user id is Iridium's own (SystemID): no channel's author is. */
export const isSystem = (id: string) => id === SystemID;

/** Whether m is an event of its channel (kind event): drawn as a line in
 *  the middle by its kind, whoever did it. */
export const isEvent = (m: Pick<Msg, "kind">) => m.kind === "event";

/** m of the log as the page draws it; none for one without a number. math: its math is drawn there. */
export function msgOf(m: ChannelMessage, math = true): Msg | undefined {
  const n = Number(m.id);
  if (!Number.isInteger(n) || n <= 0) return undefined;
  const b = blockOf({ id: m.id, content: m.content, created_at: m.created_at });
  // The math renderer fetched as math comes, before its row is drawn (mathload.ts).
  if (math && b.text) seeMath(b.text);
  const u = m.user;
  // Who it is (who.ts, by its ID), of this Iridium or of another: an agent of another is one as
  // this one's are.
  const w = u?.id ? who(u) : undefined;
  // A bound pair's login of either node: the one person, by the login here, the name and face it chose.
  const pair = u?.id ? pairOf(u.id) : undefined;
  const script = m._data?.script || (w?.kind === "script" ? w.script : undefined);
  // An event: by its kind; its author who did it, none for no one.
  const kind = m._data?.kind;
  // An agent's words carried here as a login's before 0.2.108 (_data.far) are drawn as they were.
  const author: Author = script
    ? { kind: "script", name: script }
    : u && w?.kind === "agent" && !m._data?.far
      ? { kind: "agent", session: w.session!, nick: m.member?.nick || u.name || "", name: u._data?.runs ?? (w.node ? "" : (u.name ?? "")), ...(u.avatar ? { avatar: u.avatar } : {}), ...(u._data?.node && u._data.node !== w.node ? { runningNode: u._data.node } : {}), ...(w.node ? { node: w.node, ...(u._data?.agent ? { agent: u._data.agent as Agent } : {}) } : {}) }
      : !u || !w || w.kind === "system"
        ? { kind: "none" }
        : pair
          ? { kind: "person", id: pair.here, name: pair.name, ...(m._data?.device ? { device: m._data.device } : {}), ...(pair.avatar ? { avatar: pair.avatar } : {}) }
          : { kind: "person", id: u.id, name: u.name ?? "", ...(m._data?.device ? { device: m._data.device } : {}), ...(w.node ? { node: w.node, ...(u.avatar ? { avatar: u.avatar } : {}) } : {}) };
  // The message it answers or the quick-reply option it picked: Satori's <quote id/> or <choice of/> at its start.
  const c = /^<choice (?:of|id)="(\d+)"(?:\s+by="[^"]*")?\s*\/>/.exec(m.content);
  const choice = c ? Number(c[1]) : m._data?.choice || undefined;
  const q = choice ? null : /^<quote id="(\d+)"\s*\/>/.exec(m.content);
  const quote = q ? Number(q[1]) : !choice ? m._data?.quote || undefined : undefined;
  const did = author.kind === "agent" ? didOf(m.content) : undefined;
  const far = author.kind === "person" && !!m._data?.far;
  // Where it is from in its agent's record: this Iridium's agents' alone (a node's is there).
  const local = author.kind === "agent" && !author.node;
  const work = author.kind === "agent" || far ? workIn(m.content) : undefined;
  return { n, text: b.text ?? "", files: b.files ?? [], author, ...(quote ? { quote } : {}), ...(choice ? { choice } : {}), ...(m.created_at ? { time: m.created_at } : {}), ...(kind ? { kind } : {}), ...(m._data?.input ? { input: m._data.input } : {}), ...(m._data?.ask ? { ask: m._data.ask as Ask } : {}), ...(m._data?.card ? { card: m._data.card } : {}), ...(m._data?.answer ? { answer: m._data.answer } : {}), ...(m._data?.asked ? { asked: m._data.asked } : {}), ...(did ? { did } : {}), ...(work ? { work } : {}), ...(m._data?.writing ? { writing: true } : {}), ...(far ? { far: true } : {}), ...(far && m._data?.for ? { askFor: m._data.for } : {}), ...(m._data?.edited ? { edited: m._data.edited } : {}), ...(m._data?.wait ? { wait: m._data.wait } : {}), ...(m._data?.buttons?.length ? { buttons: m._data.buttons } : {}), ...(m._data?.event && typeof m._data.event === "object" ? { event: m._data.event as ChEvent } : {}), ...(local && m._data?.session ? { src: { session: m._data.session, ...(m._data.block ? { block: m._data.block } : {}), ...(typeof m._data.from === "number" ? { from: m._data.from } : {}), ...(m._data.to ? { to: m._data.to } : {}) } } : {}) };
}

const NICK_RUNE = /[\p{L}\p{N}_-]/u;
const NICK = /^[\p{L}\p{N}_-]+$/u;

/** A nick: letters, digits, "_" and "-", at most 32 of them (internal/deliver ValidNick). */
export const validNick = (n: string) => NICK.test(n) && [...n].length <= 32;

/** A template or appearance label (internal/server/cards.go validLabel): free text, one line, at most 32
 *  characters, no control characters; may be empty. */
export const validLabel = (s: string) => [...s].length <= 32 && !/[\p{Cc}\u2028\u2029]/u.test(s);

/** The names that call more than one in a channel (internal/deliver AllMembers, AllAgents). */
export const ALL_MEMBERS = "全体成员";
export const ALL_AGENTS = "全体Agent";

/** Where words name one of nicks (an agent's nick, a person's or an app's name, the names of
 *  all): "@name" standing by itself (not inside a word, an address or a longer name), outside
 *  code (a fenced block, an inline span) and quoted lines; case does not matter. An agent's nick
 *  as the server routes by (internal/deliver Mentions), each place it is said; a person's name
 *  may have what a nick may not (a space, a dot): the longest that fits is the one named. */
export function nickSpans(text: string, nicks: string[]): { from: number; to: number; nick: string }[] {
  if (!nicks.length || !text.includes("@")) return [];
  const names = [...new Set(nicks.filter(Boolean))].map((n) => [n.toLowerCase(), n] as const).sort((a, b) => b[0].length - a[0].length);
  const out: { from: number; to: number; nick: string }[] = [];
  const fenced = fencedAt(text);
  let at = 0;
  for (const line of text.split("\n")) {
    const start = at;
    at += line.length + 1;
    const t = line.trim();
    if (fenced(start) || t.startsWith(">")) continue;
    const low = line.toLowerCase();
    const codes = inlineCodeSpans(line);
    for (let i = 0; i < line.length; i++) {
      if (line[i] !== "@" || inInlineCode(codes, i)) continue;
      const before = [...line.slice(Math.max(0, i - 2), i)].at(-1);
      if (before !== undefined && (NICK_RUNE.test(before) || before === "@" || before === "/" || before === ".")) continue;
      const hit = names.find(([w]) => {
        if (!low.startsWith(w, i + 1)) return false;
        const after = [...line.slice(i + 1 + w.length, i + 3 + w.length)][0];
        return after === undefined || !NICK_RUNE.test(after);
      });
      if (!hit) continue;
      out.push({ from: start + i, to: start + i + 1 + hit[0].length, nick: hit[1] });
      i += hit[0].length;
    }
  }
  return out;
}

const inInlineCode = (codes: readonly InlineCodeSpan[], at: number) => codes.some((c) => at >= c.from && at < c.to);
const CODE_SEQ_EDGE = /^[ \t]*$/;
const CODE_SEQ_SEP = /^(?:[ \t]+|[ \t]*(?:\/|\+|&|,|，|、|-|–|—|~|～|\.\.|和|与|及)[ \t]*)$/;

/** Recognizes a single "#n" message number at index i on line (1 <= n, no leading 0), enforcing
 *  character boundaries, joined ranges after the previous message number (last: "/", "-", ".."),
 *  and URL / Markdown link text exclusions. Shared by refSpans and inline-code sequence spans. */
function seqAt(line: string, i: number, last: number): { to: number; seq: number } | undefined {
  if (line[i] !== "#") return undefined;
  const digits = /^[1-9]\d*/.exec(line.slice(i + 1));
  if (!digits) return undefined;
  const to = i + 1 + digits[0].length;
  const after = line[to];
  if (after !== undefined && (/[\p{L}\p{N}_]/u.test(after) || (after === "." && /\d/.test(line[to + 1] ?? "")))) return undefined;
  const before = line[i - 1];
  // "/", "-", ".." immediately between two message numbers ("#130/#147", "#1471-#1502", "#10..#20").
  const joined = last >= 0 && /^(?:\/|-|\.\.)$/.test(line.slice(last, i));
  if (before !== undefined && !joined && /[\p{L}\p{N}_#&/:=?.\-]/u.test(before)) return undefined;
  const token = line.slice(0, i).split(/\s/).at(-1) ?? "";
  if (/:\/\/|^www\./i.test(token)) return undefined;
  const head = line.slice(0, i);
  if ((head.match(/\[/g)?.length ?? 0) > (head.match(/\]/g)?.length ?? 0)) return undefined;
  return { to, seq: Number(digits[0]) };
}

/** Recognizes message-reference spans inside a single-line inline code span when its entire content
 *  consists solely of "#n" tokens (via seqAt) separated by whitespace/delimiters. */
function codeSeqSpans(code: string, end: number): { from: number; to: number; seq: number }[] {
  if (!(end > 0) || !code.includes("#") || code.includes("\n")) return [];
  const raw: { from: number; to: number; seq: number }[] = [];
  let last = -1;
  for (let i = 0; i < code.length; i++) {
    const hit = seqAt(code, i, last);
    if (!hit) continue;
    raw.push({ from: i, to: hit.to, seq: hit.seq });
    last = hit.to;
    i = hit.to - 1;
  }
  if (!raw.length) return [];
  if (!CODE_SEQ_EDGE.test(code.slice(0, raw[0]!.from))) return [];
  if (!CODE_SEQ_EDGE.test(code.slice(raw.at(-1)!.to))) return [];
  for (let k = 1; k < raw.length; k++) {
    if (!CODE_SEQ_SEP.test(code.slice(raw[k - 1]!.to, raw[k]!.from))) return [];
  }
  return raw.filter((h) => h.seq <= end);
}

/** Splits an inline code span that exclusively wraps message numbers (e.g. "#123", "#97 / #100",
 *  "#1471–#1502") into plain separators and in-range sequence numbers (1 <= n <= end). */
export function codeSeqParts(code: string, end: number): (string | { seq: number })[] | null {
  const spans = codeSeqSpans(code, end);
  if (!spans.length) return null;
  const parts: (string | { seq: number })[] = [];
  let at = 0;
  for (const s of spans) {
    if (s.from > at) parts.push(code.slice(at, s.from));
    parts.push({ seq: s.seq });
    at = s.to;
  }
  if (at < code.length) parts.push(code.slice(at));
  return parts;
}

/** Where words name a message of the channel by its number (kumo, 2026-11-26: "#462" goes to
 *  it): "#n" standing by itself, 1 <= n <= end, no leading 0. Not in code (a fenced block, an
 *  inline span unless inlineCode is set), an address (a token with "://" or "www."), a Markdown link's words, an HTML
 *  entity (&#123;), a colour or a unit (#333a, #12px: a letter or digit after it), a heading
 *  ("# 123": a space after #), nor a pull request's (owner/repo#123: a letter before it). A bare
 *  "#n" is always a message's, after "PR" too (kumo, 2026-12-01: a PR is written owner/repo#123
 *  or as its address, prSpans; the agents are told so). */
export function refSpans(text: string, end: number, inlineCode = false): { from: number; to: number; seq: number }[] {
  if (!(end > 0) || !text.includes("#")) return [];
  const out: { from: number; to: number; seq: number }[] = [];
  const fenced = fencedAt(text);
  let at = 0;
  for (const line of text.split("\n")) {
    const start = at;
    at += line.length + 1;
    if (fenced(start)) continue;
    const codes = inlineCodeSpans(line);
    // Where the last one taken ended (line-relative).
    let last = -1;
    for (let i = 0; i < line.length; i++) {
      if (line[i] !== "#" || inInlineCode(codes, i)) continue;
      const hit = seqAt(line, i, last);
      if (!hit) continue;
      last = hit.to;
      if (hit.seq <= end) out.push({ from: start + i, to: start + hit.to, seq: hit.seq });
      i = hit.to - 1;
    }
    if (inlineCode) {
      for (const c of codes) {
        for (const h of codeSeqSpans(line.slice(c.innerFrom, c.innerTo), end)) {
          out.push({ from: start + c.innerFrom + h.from, to: start + c.innerFrom + h.to, seq: h.seq });
        }
      }
    }
  }
  return out;
}

/** Where words name a GitHub pull request as owner/repo#123 (pull.tsx): not in code, an address
 *  or a Markdown link's words, the name standing by itself. */
export function prSpans(text: string): { from: number; to: number; owner: string; repo: string; n: number }[] {
  if (!text.includes("#")) return [];
  const out: { from: number; to: number; owner: string; repo: string; n: number }[] = [];
  const fenced = fencedAt(text);
  let at = 0;
  for (const line of text.split("\n")) {
    const start = at;
    at += line.length + 1;
    if (fenced(start)) continue;
    const codes = inlineCodeSpans(line);
    for (const m of line.matchAll(/([A-Za-z0-9](?:[A-Za-z0-9-]{0,38}))\/([A-Za-z0-9_.-]{1,100})#([1-9]\d*)(?![\p{L}\p{N}_])/gu)) {
      const i = m.index!;
      if (m[2] === "." || m[2] === ".." || /\.git$/i.test(m[2]!)) continue;
      const head = line.slice(0, i);
      if (i > 0 && /[\p{L}\p{N}_./:@#-]/u.test(line[i - 1]!)) continue;
      if (inInlineCode(codes, i)) continue;
      if ((head.match(/\[/g)?.length ?? 0) > (head.match(/\]/g)?.length ?? 0)) continue;
      out.push({ from: start + i, to: start + i + m[0].length, owner: m[1]!, repo: m[2]!, n: Number(m[3]) });
    }
  }
  return out;
}

/** The address a message number's link in Markdown has (chat/markdown.tsx draws it: SeqLink). */
export const seqURL = (n: number) => `ir:seq/${n}`;
export const seqOfURL = (url: unknown) => {
  const m = typeof url === "string" ? /^ir:seq\/([1-9]\d*)$/.exec(url) : null;
  return m ? Number(m[1]) : undefined;
};

/** Words cut at the nicks they call: plain runs and nicks, in order. */
export function nickParts(text: string, nicks: string[], end = 0): (string | { nick: string } | { seq: number })[] {
  const out: (string | { nick: string } | { seq: number })[] = [];
  let at = 0;
  const spans = [...nickSpans(text, nicks), ...refSpans(text, end, true)].sort((a, b) => a.from - b.from);
  for (const s of spans) {
    if (s.from < at) continue;
    if (s.from > at) out.push(text.slice(at, s.from));
    out.push("nick" in s ? { nick: s.nick } : { seq: s.seq });
    at = s.to;
  }
  if (at < text.length) out.push(text.slice(at));
  return out;
}

/** The address a nick's link in Markdown has (chat/markdown.tsx draws it: NickLink). */
export const nickURL = (nick: string) => `ir:member/${encodeURIComponent(nick).replaceAll("(", "%28").replaceAll(")", "%29")}`;
export const nickOfURL = (url: unknown) => {
  const m = typeof url === "string" ? /^ir:member\/([^/\s]+)$/.exec(url) : null;
  try {
    return m ? decodeURIComponent(m[1]!) : undefined;
  } catch {
    return undefined;
  }
};

/** A mention as a Markdown link. NickLink reads the original name from the URL. */
export const nickMarkdown = (nick: string) => `[@${nick.replace(/[\[\]\r\n]/g, " ").replaceAll("\\", "\\\\")}](${nickURL(nick)})`;

/** Link plain nicknames where enabled, message numbers and pull requests in Markdown. */
export function linkNicks(text: string, nicks: string[], end = 0): string {
  let out = "";
  let at = 0;
  const spans = [...nickSpans(text, nicks), ...refSpans(text, end), ...prSpans(text)].sort((a, b) => a.from - b.from);
  for (const s of spans) {
    if (s.from < at) continue;
    const words = text.slice(s.from, s.to);
    out +=
      text.slice(at, s.from) +
      ("nick" in s ? nickMarkdown(s.nick) : "seq" in s ? `[#${s.seq}](${seqURL(s.seq)})` : `[${words}](https://github.com/${s.owner}/${s.repo}/pull/${s.n})`);
    at = s.to;
  }
  return out + text.slice(at);
}

/** words put into text over [a, b) (the caret, a selection, an @word being typed): one space
 *  before them unless at a line's start or after one, one after them (a space already there is
 *  that one); the caret after it. The one way a mention goes into the composer: picked from the
 *  @ list, a card's 提及, a quote's @, a session or a place named. */
export function insertWords(text: string, a: number, b: number, words: string): { text: string; caret: number } {
  const head = text.slice(0, a);
  const before = head + (head && !/\s$/.test(head) ? " " : "");
  return { text: `${before}${words} ${text.slice(b).replace(/^ /, "")}`, caret: before.length + words.length + 1 };
}

/** The words that call a member by what calls it (docs/channels.md "称呼"): "@" and it (an
 *  agent's nick, its name where no other agent of the channel goes by it, a person's name); an
 *  agent called by its ID ("<node>/agent:<session>", whole: no nick, a name another has too) as
 *  Satori's <at id="<node>/agent:…"/>. */
export const atWords = (call: string) => (isAgent(call) ? `<at id="${call}"/>` : `@${call}`);

/** What calls a member: an agent's call (its name in the channel, ChannelMember.nick; one with
 *  none, its ID "<node>/agent:<session>"), else what it is shown as. */
export const callOf = (r: Pick<AgentRow, "nick" | "call">) => r.call || r.nick;

/** What @ may name in the composer's box (boxed.ts Name), one a line, an id and what it is shown
 *  as split by a tab: each agent by its id, shown as it is shown now (one called by its id while it
 *  had no name shows the name it has chosen since), and by its nick where it has one; each person
 *  by name. A node's channel's agents are among people (person.tsx usePeople). */
export function atNamesKey(agents: readonly Pick<AgentRow, "member" | "nick" | "call" | "name">[], people: readonly Pick<AgentRow, "member" | "nick" | "call" | "name">[]): string {
  const out: string[] = [];
  for (const a of [...agents, ...people]) {
    if (isAgent(a.member)) out.push(`${a.member}\t${a.nick || a.name}`);
    const call = callOf(a);
    if (call && !isAgent(call)) out.push(call);
  }
  return out.join("\n");
}

/** The words that call nick (atWords) put into text over [a, b), as insertWords. */
export const insertNick = (text: string, a: number, b: number, nick: string) => insertWords(text, a, b, atWords(nick));

/** Whether text begins with what calls name (atWords), as a name standing by itself (case does
 *  not matter). */
export const startsAt = (text: string, name: string) =>
  isAgent(name) ? text.trimStart().startsWith(atWords(name)) : nickSpans(text.trimStart(), [name]).some((s) => s.from === 0);

/** Words for a line of their own: Markdown's marks (bold, code, heads, lists, quotes) dropped, one line. */
export const plain = (text: string) => text.replace(/^\s{0,3}(#{1,6}|>|[-*+]|\d+\.)\s+/gm, "").replace(/\*\*|__|`/g, "").replace(/\s+/g, " ").trim();

/** What a quote of m calls at the composer's start (kumo, 2026-11-21: as QQ does): an agent by
 *  what calls it in the channel (callOf, its row of agents), a person or an app by its name;
 *  none for one's own words (mine), a script's, Iridium's. */
export function quoteAt(m: Pick<Msg, "author">, mine: boolean, agents: Pick<AgentRow, "member" | "nick" | "call">[] = []): string | undefined {
  const a = m.author;
  if (a.kind === "agent") {
    const row = agents.find((x) => x.member === agentID(a));
    return (row ? callOf(row) : a.nick) || undefined;
  }
  if (a.kind === "person" && !mine) return a.name || undefined;
  return undefined;
}

/** A member as the @ list and the words that name it show it: an agent (nick: what it is shown
 *  as, its name in the channel else its model's; call: what calls it there, callOf); or
 *  (person) a login or an app, its name as nick, its app (or 应用) as name, its avatar. node: the
 *  node it is on (node.ts nodeOf), none for this Iridium's. */
export type AgentRow = { session: string; member: string; agent: Agent; agentName?: string; nick: string; call?: string; name: string; status: Status; on: Trigger[]; approvers?: string[]; avatar?: string; person?: boolean; node?: string; local?: boolean; via?: string; ownership?: import("../../api/types.gen").Ownership };

const bareChannel = (full?: string) => (!full ? "" : full.includes("/") ? full.slice(full.indexOf("/") + 1) : full);

/** Display projection of the server's ownership summary for RemoveAsk. */
export function removeAskView(own: import("../../api/types.gen").Ownership | undefined, channel: string) {
  const ch = bareChannel(channel);
  const otherVisible = own?.runsIn?.filter((r) => bareChannel(r.channel) !== ch) ?? [];
  const otherHidden = own?.otherChannelsCount ?? 0;
  return {
    otherVisible,
    otherHidden,
    canArchive: !!own?.canArchive,
    mustArchive: !!own?.mustArchive,
    rev: own?.rev,
  };
}

/** A channel's agent as every place that lists it draws it (the page's agents and header, the
 *  members' list): one row, one light. m: its member row. Before it arrives
 *  the channel's list row supplies the picture, node and lamp. Its kind and node as it runs
 *  (live, else row) first, then as the member says; its lamp as it runs (ui.tsx lampOf: elsewhere
 *  and waiting there, amber), the member's status only when neither is known. */
export function agentRow(session: string, m: ChannelMember | undefined, live?: Lit, row?: Lit, seed?: Partial<ChannelAgent>): AgentRow {
  const of = live ?? row;
  const agent = (of?.agent || m?.agent || seed?.agent || "claude") as Agent;
  const node = nodeOf(m) || nodeOf(of) || seed?.node;
  const avatar = m ? m.avatar : seed?.avatar;
  const member = m?.member ?? agentID({ session, node });
  const on = m ? onOf(m.on) : seed?.wakeFrom?.length ? [{ message: { from: seed.wakeFrom } }] : [];
  return { session, member, agent, agentName: m?.agentName, nick: m?.shown || m?.nick || seed?.nick || "", call: m ? m.nick || member : undefined, name: m?.name ?? agentName(agent), status: of ? lampOf(of) : (m?.status ?? seed?.status ?? "idle"), on, ...(avatar ? { avatar } : {}), ...(m?.approvers?.length ? { approvers: m.approvers } : {}), ...(node ? { node } : {}), ...(m?.ownership ? { ownership: m.ownership } : {}), local: true };
}
/** What agentRow reads of a session's state or list row. */
type Lit = { agent?: string; status: Status; needs?: string; node?: string | null };

/** An agent among a node's channel's members (api.ts farMembers: its ID says its session and its
 *  node, who.ts) as a row: what it goes by there, its face as its node gave it; its lamp as its
 *  state says (st: carried by where its record is, who.ts recordOf), else idle. */
export function farAgentRow(m: ChannelMember, st: Lit | undefined, via: string | undefined): AgentRow {
  const session = who(m.member).session ?? "";
  return { session, member: m.member, agent: (m.agent ?? "") as Agent, agentName: m.agentName, nick: m.shown || m.nick || m.name || m.member, call: m.nick || m.member, name: "", status: st ? lampOf(st) : "idle", on: m.on ?? [], ...(m.approvers?.length ? { approvers: m.approvers } : {}), ...(m.avatar ? { avatar: m.avatar } : {}), ...(m.node ? { node: m.node } : {}), ...(via ? { via } : {}), ...(m.ownership ? { ownership: m.ownership } : {}) };
}

/** Whose card a member string opens: a person's or a Bot's, itself (its ID); a node's people's
 *  ("<node>/*"), the node's. */
export const userOf = (member: string) => (member.endsWith("/*") ? member.slice(0, -2) : member);

/** The agents an @q may call: nicks that start with it first, then nicks and names that have it. */
export function matchAgents<T extends { nick: string; name: string }>(rows: T[], q: string): T[] {
  const w = q.toLowerCase();
  const rank = (r: T) => (!w || r.nick.toLowerCase().startsWith(w) ? 0 : r.nick.toLowerCase().includes(w) ? 1 : r.name.toLowerCase().includes(w) ? 2 : 3);
  return rows
    .map((r) => [rank(r), r] as const)
    .filter(([n]) => n < 3)
    .sort((a, b) => a[0] - b[0])
    .map(([, r]) => r);
}

/** Whether a session is a channel of several agents. */
export const isMulti = (s?: Pick<Session, "agents">) => (s?.agents?.length ?? 0) > 1;

/** One ask in a channel's queue (docs/channels.md "提问"): whose, and when the page first saw it. */
export type Queued<T> = { session: string; ask: T; at: number };

/** The asks of a channel's agents as one queue, oldest first (kumo, 2026-11-15). An ask has no
 *  time of its own: the first time the page sees it (seen, by card, kept across draws; those gone
 *  are dropped from it), in the agents' order for those seen at once. */
export function askQueue<T extends { requestId: string; card: { id: string } }>(per: { session: string; asks: T[] }[], seen: Map<string, number>, now = Date.now()): Queued<T>[] {
  const out: Queued<T>[] = [];
  const here = new Set<string>();
  for (const p of per)
    for (const a of p.asks) {
      const key = a.card.id;
      here.add(key);
      if (!seen.has(key)) seen.set(key, now);
      out.push({ session: p.session, ask: a, at: seen.get(key)! });
    }
  for (const k of [...seen.keys()]) if (!here.has(k)) seen.delete(k);
  return out.sort((a, b) => a.at - b.at);
}

const WORKING = new Set<Status>(["running", "compacting", "starting"]);

/** Whether a member's work is for channel: its turn took no call (began itself), or took that
 *  channel's. An agent at work for another channel lights only that one (kumo, 2026-12-07). */
export const worksFor = (m: { workChannel?: string }, channel: string) => !m.workChannel || m.workChannel === channel;

/** Match ChannelAgent.ShowSession for watched members. An idle state also supersedes
 *  a late list, so the lamp goes out as soon as the turn ends. */
export function memberLamps(channel: string, agents: ChannelAgent[], live?: LiveLamps): Status[] {
  return agents.flatMap((a) => {
    const st = live?.get(a.session);
    if (!st) return a.status ? [a.status] : [];
    return !st.offline && worksFor(st, channel) ? [lampOf(st)] : [];
  });
}

/** Amber while one waits on you, else green while one works, else the channel's own lamp. */
export function channelLamp(own: Status, members: Status[]): Status {
  if (members.includes("waiting")) return "waiting";
  if (WORKING.has(own)) return own;
  return members.some((s) => WORKING.has(s)) ? "running" : own;
}

/** Live status lamp and matching label for a session/channel row, shared by sidebar rows and the chat top bar. */
export function useRowLamp(
  s: Pick<Session, "id" | "status" | "needs" | "needsFor" | "needsMore" | "channel" | "background" | "agents"> | undefined,
  { live: watchLive = false, asked = false, kidsAt = false, viewer }: { live?: boolean; asked?: boolean; kidsAt?: boolean; viewer?: string } = {},
): { status: Status; told: string } {
  const far = !!s && isFar(s.id);
  const ags = s?.agents;
  const ownLamp: Status = s ? lampOf(s, viewer) : "idle";
  const base = useCarriedPick<LiveLamps, Status>(s && watchLive && !far && ags?.length ? "liveLamps" : null, (live) => {
    if (!s) return "idle";
    const lamps = memberLamps(s.id, ags ?? [], live);
    if (kidsAt) lamps.push("running");
    return channelLamp(ownLamp, lamps);
  });
  if (!s) return { status: "idle", told: "" };
  const status = asked && !WORKING.has(base) ? "waiting" : base;
  const told = status !== base ? statusText("waiting") : base !== ownLamp ? statusText(base) : sessionStatusText(s, viewer);
  return { status, told };
}

/** The states the stream is asked for besides the channel's own: its other agents' sessions
 *  first, then their contexts, as far as it has room (stream.ts keysFor). */
export const watchExtra = (channel: string, sessions: string[]) => {
  const rest = sessions.filter((s) => s !== channel);
  return [...rest.map((s) => `session:${s}`), ...rest.map((s) => `context:${s}`)];
};

/** What an agent was given of a channel, as its own record has it (docs/inputs.md;
 *  internal/ctx/assemble Calling): <iridium> (Iridium's words, when it had some), then
 *  <channel id name> with its messages, oldest first, the one that called it last. Of that last
 *  one: its number (0: a reaction, which has none), its words read back (a mention as @name,
 *  escapes undone), who said it, the message it answers (quote), and that one's words where they
 *  were given too (quoted); channel: the channel it was called in. Given before 0.2.112: "#n:
 *  words" and a <channel-context> block. null: not such a message. */
export type GivenTurn = { seq: number; words: string; who?: string; quote?: number; quoted?: string; channel?: { id: string; name: string } };

const GIVEN_MSG = /<message(?: id="(\d+)")?><author name="([^"]*)"(?:\s+platform="[^"]*")?\/>([\s\S]*?)<\/message>/g;
const CHANNEL_OPEN = /<channel id="([^"]*)"(?: name="([^"]*)")?[^>]*>/g;

/** A message's words as an agent was given them, read back (assemble.Plain): a quote's mark gone,
 *  a mention as @name, other marks gone, escapes undone. */
export function givenWords(body: string): string {
  const s = body
    .replace(/<at name="([^"]*)"\/>/g, (_, n: string) => `@${unesc(n)}`)
    .replace(/<at type="all"\/>/g, "@全体成员")
    .replace(/<at role="agent"\/>/g, "@全体Agent")
    .replace(/<[^<>]*>/g, "");
  return unesc(s).trim();
}

/** Iridium's words to an agent on itself (<iridium>: what changed, what to do, events) as lines:
 *  the block's marks gone, a change by its reason. Other text as it is. */
export function iridiumLines(text: string): string {
  if (!text.trimStart().startsWith("<iridium>")) return text;
  return text
    .replace(/<changed reason="([^"]*)">/g, (_, r: string) => `${unesc(r)}\n`)
    .replace(/<\/?(?:iridium|changed|todo)>/g, "")
    .split("\n")
    .map((l) => l.trim())
    .filter(Boolean)
    .join("\n");
}

export function givenTurn(text: string): GivenTurn | null {
  const head = text.trimStart();
  if (head.startsWith("<iridium>") || head.startsWith("<channel ")) {
    const ms = [...text.matchAll(GIVEN_MSG)];
    const last = ms.at(-1);
    if (!last) return null;
    const ch = [...text.slice(0, last.index).matchAll(CHANNEL_OPEN)].at(-1);
    const q = /^<quote id="(\d+)"\/>/.exec(last[3]!);
    const quote = q ? Number(q[1]) : undefined;
    const quoted = quote ? ms.find((m) => m[1] === String(quote)) : undefined;
    return {
      seq: last[1] ? Number(last[1]) : 0,
      words: givenWords(last[3]!),
      who: unesc(last[2]!),
      ...(quote ? { quote } : {}),
      ...(quoted ? { quoted: givenWords(quoted[3]!) } : {}),
      ...(ch ? { channel: { id: unesc(ch[1]!), name: unesc(ch[2] ?? "") } } : {}),
    };
  }
  // Before 0.2.112. A reaction given is one too: "#n [who reacted 👍 to: …]".
  const m = /^#(\d+)(?:: | (?=\[))([\s\S]*?)\n\n<channel-context>\n([\s\S]*)$/.exec(text);
  if (!m) return null;
  const c = /^You are \S+, called in the channel "([\s\S]*?)"(?: \(([0-9a-zA-Z_-]+)\))?, which people/.exec(m[3]!);
  return { seq: Number(m[1]), words: m[2]!, ...(c ? { channel: { id: c[2] ?? "", name: c[1]! } } : {}) };
}

/** Resolve a member mentioned by nick (and optional <at id/> member ID) among a channel's agents and people. */
export function findMember(agents: readonly AgentRow[] | undefined, people: readonly AgentRow[] | undefined, nick: string, member?: string): AgentRow | undefined {
  const byMember = (x: AgentRow) => {
    if (!member) return false;
    if (x.member === member) return true;
    const parsed = who(member);
    return parsed.kind === "agent" && !!parsed.session && x.session === parsed.session && (!parsed.node || !x.node || parsed.node === x.node);
  };
  const w = nick.toLowerCase();
  return (
    (member && (agents?.find(byMember) ?? people?.find(byMember))) ||
    agents?.find((x) => x.nick.toLowerCase() === w) ||
    people?.find((x) => x.nick.toLowerCase() === w)
  );
}

/** The numbers of channel ch's messages still waiting in its agents' queues (none of those it was
 *  given to has taken it yet: api.Queued's channel, seq), as one string, the same for the same: a
 *  command said there (seq none) is no message of it. */
export const waitingSeqs = (ch: string, queues: (readonly QueuedInput[] | undefined)[]) =>
  [...new Set(queues.flatMap((q) => (q ?? []).flatMap((x) => (x.channel === ch && x.seq ? [x.seq] : []))))].sort((a, b) => a - b).join(",");
