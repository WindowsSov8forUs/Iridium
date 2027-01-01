// 聊天记录's window (chatlog.ts; docs/channels.md "聊天记录"): at its top, two lines: what it is
// of and how many with the words looked for, then what it may be narrowed by, kinds and people, each
// a row going sideways. Under them what is left, newest first, by day: a message as who, when, two lines
// of it and what it carries; pictures and videos alone as a wall of them; files, links and changes
// alone as a list of them. One pressed is gone to in the conversation.
import { Dialog } from "@base-ui/react/dialog";
import { Check, FileText, Film, GitCompareArrows, Image as Picture, Link2, Search, X } from "lucide-react";
import { useEffect, useLayoutEffect, useMemo, useRef, useState, useSyncExternalStore, type ReactNode } from "react";
import { api } from "../../api/client";
import { useInfiniteQuery, useQueries } from "../../api/query";
import type { FileRef } from "../../api/types.gen";
import { useMe } from "../../data";
import { FileWindow } from "../../file-window";
import { t, useLang } from "../../i18n";
import { Marked, useRested } from "../../jump";
import { PagedRow } from "../../pagedrow";
import { onMove } from "../../route";
import { useNodeRow } from "../../noderows";
import { useListRow } from "../../store";
import { errText } from "../../toast";
import { agentName, cn, titleOf, usePhone } from "../../ui";
import { agentID, isAgent, pairOf, recordID } from "../../who";
import { size } from "../files";
import { argOf, kindOf, plus, type Diff } from "../fold";
import { quoteText } from "../forwardcard";
import { fromSatori } from "../refs";
import { clock, dayOf, DiffStat } from "../said";
import { spanBlocks, spansVersion, spanSub, stepsOf } from "../spans";
import { changesQ, goLog, HAS, hideLog, IS, logQ, narrow, PAGE, scrolled, useLog, type Has, type Is, type Log, type LogRow, type Narrow, type Who } from "./chatlog";
import { MemberFace } from "./face";
import { useMembers } from "./gate";
import { plain, type Msg } from "./lib";

const stop = (e: { stopPropagation: () => void }) => e.stopPropagation();

/** The window, shut till it is asked for; what it showed kept as it shuts. */
export function ChatLogWindow() {
  const log = useLog();
  const last = useRef(log);
  if (log?.open) last.current = log;
  useEffect(() => onMove(hideLog), []);
  const at = last.current;
  return (
    <Dialog.Root open={!!log?.open} onOpenChange={(o) => !o && hideLog()}>
      <FileWindow size="s">
        {/* Presses in it are its own: not the page's under it in React's tree. */}
        <div className="contents" onClick={stop} onDoubleClick={stop} onContextMenu={stop} onPointerDown={stop} onMouseDown={stop} onTouchStart={stop}>
          {at && <Body key={`${at.channel} ${at.round}`} log={at} />}
        </div>
      </FileWindow>
    </Dialog.Root>
  );
}

const SEEN: readonly Has[] = ["image", "video"];
const KEY = "g-press flex h-7 shrink-0 items-center gap-1.5 rounded-md px-2 text-sm whitespace-nowrap text-ink-2 outline-none select-none hover:g-picked focus-visible:g-picked aria-pressed:g-picked aria-pressed:text-ink pointer-coarse:h-8.5";
const flip = <T,>(a: T[], x: T) => (a.includes(x) ? a.filter((y) => y !== x) : [...a, x]);
/** 待定 and 已决定 are never both so. */
const flipIs = (a: Is[], x: Is) => flip(x === "wait" ? a.filter((y) => y !== "chosen") : x === "chosen" ? a.filter((y) => y !== "wait") : a, x);

function whoOf(m: Msg): Who | undefined {
  const a = m.author;
  if (a.kind === "agent") return { id: agentID(a), name: a.nick || a.name || (a.agent ? agentName(a.agent) : ""), ...(a.avatar ? { avatar: a.avatar } : {}), ...(a.agent ? { agent: a.agent } : {}), ...(a.node ? { node: a.node } : {}) };
  if (a.kind === "person") return { id: a.id, name: a.name, ...(a.avatar ? { avatar: a.avatar } : {}), ...(a.node ? { node: a.node } : {}) };
  return undefined;
}

function Body({ log }: { log: Log }) {
  useLang();
  const { channel, round, n } = log;
  const phone = usePhone();
  const far = useNodeRow(channel), s = useListRow(channel) ?? far;
  const me = useMe().data;
  const members = useMembers(channel);
  const [typed, setTyped] = useState(n.q);
  const q = useRested(typed);
  useEffect(() => void (q !== n.q && narrow({ q })), [q]);
  const asked = useInfiniteQuery(logQ(channel, round, n));
  const { data, error, isPlaceholderData: old } = asked;
  const rows = useMemo(() => data?.pages.flatMap((p) => p.rows) ?? [], [data]);
  const count = data?.pages[0]?.count;
  // What is drawn goes by what the rows were asked for, not by what was just picked.
  const drawn = useRef(n);
  if (!old && data) drawn.current = n;
  const by = drawn.current;

  // The agents of the channel, I, then the others who said something in it.
  for (const r of rows) {
    const w = whoOf(r.m);
    if (w && !log.who.has(w.id)) log.who.set(w.id, w);
  }
  const people: (Who & { runs?: string })[] = (members?.members ?? []).flatMap((m) => (m.agent ? [{ id: m.member, name: m.nick || m.shown || m.name || agentName(m.agent), agent: m.agent, runs: [m.model, m.effort].filter(Boolean).join(" "), ...(m.avatar ? { avatar: m.avatar } : {}), ...(m.node ? { node: m.node } : {}) }] : []));
  const mine = me?.id ? pairOf(me.id)?.here ?? me.id : undefined;
  if (mine && me) people.push({ id: mine, name: me.name });
  for (const w of log.who.values()) if (!people.some((p) => p.id === w.id)) people.push(w);
  const named = new Map(people.map((p) => [p.id, p]));

  const box = useRef<HTMLDivElement>(null);
  // Back where it was left; narrowed anew, from its top.
  const first = useRef(true);
  useLayoutEffect(() => {
    if (old || !box.current) return;
    box.current.scrollTop = first.current ? log.top : 0;
    first.current = false;
  }, [by]);
  const more = () => asked.hasNextPage && !asked.isFetchingNextPage && !asked.isError && void asked.fetchNextPage();
  // A page that does not fill it: the one after it.
  useEffect(() => {
    const el = box.current;
    if (el && el.scrollHeight < el.clientHeight + 400) more();
  });

  return (
    <div data-chatlog="" className="flex min-h-0 flex-1 flex-col">
      <header className={cn("flex shrink-0 items-center gap-2 px-3", phone ? "h-11" : "h-12 pointer-coarse:h-13")}>
        <Dialog.Title className="m-0 flex max-w-[48%] min-w-0 items-baseline gap-2 px-1 text-sm font-medium text-ink-2">
          <span className="truncate">{s ? titleOf(s) : t("log.title")}</span>
          {count !== undefined && <span className="shrink-0 text-xs font-normal text-ink-3 tabular-nums">{t("log.count", { n: count })}</span>}
        </Dialog.Title>
        <label className="g-field flex h-8 min-w-0 flex-1 items-center gap-2 rounded-md px-2.5 text-ink-3 pointer-coarse:h-9">
          <Search size={15} aria-hidden className="shrink-0" />
          <input type="text" value={typed} onChange={(e) => setTyped(e.target.value)} aria-label={t("log.search")} autoCapitalize="none" autoCorrect="off" spellCheck={false} className="no-ring min-w-0 flex-1 bg-transparent text-base text-ink outline-none" />
          {typed && (
            <button type="button" aria-label={t("log.clear")} onClick={() => setTyped("")} className="g-press -mr-1 grid size-6 shrink-0 place-items-center rounded-sm text-ink-3 hover:text-ink">
              <X size={14} />
            </button>
          )}
        </label>
      </header>
      <PagedRow className="mx-1.5 min-w-0 shrink-0" row="gap-1 px-1.5 py-1" labels={{ back: t("row.back"), on: t("row.on") }}>
        <button type="button" aria-pressed={!n.has.length && !n.is.length} onClick={() => narrow({ has: [], is: [] })} className={KEY}>
          {t("log.all")}
        </button>
        {HAS.map((h) => (
          <button key={h} type="button" aria-pressed={n.has.includes(h)} onClick={() => narrow({ has: flip(n.has, h) })} className={KEY}>
            {t(`log.has.${h}`)}
          </button>
        ))}
        {IS.map((i) => (
          <button key={i} type="button" aria-pressed={n.is.includes(i)} onClick={() => narrow({ is: flipIs(n.is, i) })} className={KEY}>
            {t(`log.is.${i}`)}
          </button>
        ))}
      </PagedRow>
      <PagedRow className="mx-1.5 min-w-0 shrink-0" row="gap-1 px-1.5 py-1" labels={{ back: t("row.back"), on: t("row.on") }}>
        {people.map((p) => (
          <button key={p.id} type="button" aria-pressed={n.by.includes(p.id)} onClick={() => narrow({ by: flip(n.by, p.id) })} className={cn(KEY, "pl-1.5")}>
            <WhoFace w={p} size={18} />
            <span>{p.name}</span>
            {!phone && p.runs && <span className="text-xs text-ink-3">{p.runs}</span>}
          </button>
        ))}
      </PagedRow>
      <div
        ref={box}
        onScroll={(e) => {
          const el = e.currentTarget;
          scrolled(el.scrollTop);
          if (el.scrollHeight - el.scrollTop - el.clientHeight < 900) more();
        }}
        className={cn("win-reach win-foot no-bar min-h-0 flex-1 overflow-y-auto overscroll-contain px-2 pb-3 transition-opacity duration-(--dur-1)", old && "opacity-60")}
      >
        {error ? <p className="m-0 py-20 text-center text-sm text-ink-3">{errText(error)}</p> : data && !rows.length ? <p className="g-fade m-0 py-20 text-center text-sm text-ink-3">{t("log.none")}</p> : <Rows log={log} by={by} rows={rows} pages={data?.pages.map((_, i) => (i ? (data.pageParams[i] as number) : undefined)) ?? []} named={named} />}
      </div>
    </div>
  );
}

/** One no longer of the channel: its face by its session, its kind not told (said.tsx Face, the same). */
const WhoFace = ({ w, size }: { w: Who; size: number }) => <MemberFace member={w.id} name={w.name} agent={w.agent ?? (isAgent(w.id) ? "claude" : undefined)} node={w.node} avatar={w.avatar} size={size} />;

/** What was looked for, on a highlighter's stroke. */
const Lit = (p: { text: string; q: string }) => <Marked {...p} className="rounded-[3px] bg-[oklch(0.86_0.13_85/0.5)] font-normal" />;

type Named = Map<string, Who>;
type Change = { name: string; diff?: Diff };
type Item = { key: string; icon: typeof Link2; name: string; extra?: ReactNode };

/** What is left, by day. */
function Rows({ log, by, rows, pages, named }: { log: Log; by: Narrow; rows: LogRow[]; pages: (number | undefined)[]; named: Named }) {
  const { channel, round } = log;
  const changes = by.has.includes("change");
  const read = useQueries({ queries: changes ? pages.map((before) => changesQ(channel, round, by, before)) : [] });
  useSyncExternalStore(spanSub, spansVersion);
  // Its files not told yet, a page waits: its rows would change as they come.
  const held = read.findIndex((x) => x.isPending);
  if (held >= 0) rows = rows.slice(0, pages.slice(0, held).length * PAGE);
  const wall = by.has.length > 0 && by.has.every((h) => SEEN.includes(h));
  const list = by.has.length > 0 && by.has.every((h) => !SEEN.includes(h));
  const days: { day: string; rows: LogRow[] }[] = [];
  for (const r of rows) {
    const day = dayOf(r.m.time) || t("log.today"), d = days.at(-1);
    d?.day === day ? d.rows.push(r) : days.push({ day, rows: [r] });
  }
  return days.map((d) => (
    <section key={d.day}>
      <h3 className="m-0 px-2 pt-2 pb-1 text-xs font-normal text-ink-3">{d.day}</h3>
      {wall ? (
        <div className="grid grid-cols-4 gap-1 px-2">
          {d.rows.flatMap(({ m }) => m.files.filter((f) => by.has.includes(f.kind as Has)).map((f) => <Still key={`${m.n} ${f.ref}`} channel={channel} f={f} label={`${nameIn(m, named)} · ${clock(m.time)}`} onClick={() => goLog(m.n)} className="aspect-square" side={320} />))}
        </div>
      ) : list ? (
        d.rows.flatMap((r) => {
          const { m } = r, items = itemsOf(m, by.has);
          // Its work's record is not the one looking's to read, or gone: the message itself.
          if (!items.length) return [<Said key={m.n} channel={channel} r={r} by={by} named={named} />];
          return items.map((i) => (
            <Row key={`${m.n} ${i.key}`} n={m.n} lead={<span className="g-tag grid size-8 shrink-0 place-items-center rounded-md text-ink-2"><i.icon size={15} /></span>}>
              <span className="flex min-w-0 items-baseline gap-2 text-sm text-ink">
                <span className="truncate"><Lit text={i.name} q={by.q} /></span>
                {i.extra}
              </span>
              <span className="block truncate text-xs text-ink-3">{[nameIn(m, named), clock(m.time)].filter(Boolean).join(" · ")}</span>
            </Row>
          ));
        })
      ) : (
        d.rows.map((r) => <Said key={r.m.n} channel={channel} r={r} by={by} named={named} />)
      )}
    </section>
  ));
}

const nameIn = (m: Msg, named: Named) => {
  const w = whoOf(m);
  return w ? named.get(w.id)?.name || w.name : m.author.kind === "script" ? m.author.name : "Iridium";
};

function Row({ n, lead, children }: { n: number; lead: ReactNode; children: ReactNode }) {
  return (
    <button type="button" onClick={() => goLog(n)} className="flex w-full items-start gap-2.5 rounded-lg px-2 py-2 text-left outline-none hover:g-picked-in focus-visible:g-picked-in">
      {lead}
      <span className="block min-w-0 flex-1">{children}</span>
    </button>
  );
}

/** A message: who, when, its words on two lines, what it carries. */
function Said({ channel, r: { m, chosen }, by, named }: { channel: string; r: LogRow; by: Narrow; named: Named }) {
  const w = whoOf(m), one = w && { ...w, ...named.get(w.id) };
  const words = plain(bare(fromSatori(quoteText(m), (id) => named.get(id)?.name)));
  const stills = m.files.filter((f) => SEEN.includes(f.kind as Has));
  const items = itemsOf(m, by.has.length ? by.has : ["file"]);
  const wait = by.is.includes("wait") && m.wait?.text;
  return (
    <Row n={m.n} lead={one ? <WhoFace w={one} size={32} /> : <span className="size-8 shrink-0" />}>
      <span className="flex min-w-0 items-baseline gap-2 text-xs">
        <span className="min-w-0 flex-1 truncate font-medium text-ink-2">{nameIn(m, named)}</span>
        <span className="shrink-0 text-ink-3 tabular-nums">{clock(m.time)}</span>
      </span>
      {words && <span className="mt-0.5 line-clamp-2 text-sm leading-snug [overflow-wrap:anywhere] text-ink"><Lit text={round(words, by.q)} q={by.q} /></span>}
      {stills.length > 0 && (
        <span className="mt-1.5 flex gap-1">
          {stills.slice(0, 4).map((f, i) => (
            <span key={f.ref} className="relative block size-14">
              <Still channel={channel} f={f} className="size-full" side={160} />
              {i === 3 && stills.length > 4 && <span className="absolute inset-0 grid place-items-center rounded-sm bg-[oklch(0_0_0/0.45)] text-sm text-[oklch(1_0_0)]">+{stills.length - 4}</span>}
            </span>
          ))}
        </span>
      )}
      {items.slice(0, 3).map((i) => (
        <span key={i.key} className="mt-1 flex min-w-0 items-center gap-1.5 text-xs text-ink-3">
          <i.icon size={12} className="shrink-0" />
          <span className="truncate"><Lit text={i.name} q={by.q} /></span>
          {i.extra}
        </span>
      ))}
      {items.length > 3 && <span className="mt-1 block text-xs text-ink-3">{t("log.moreItems", { n: items.length - 3 })}</span>}
      {wait && <span className="mt-1 block truncate text-xs text-ink-3">{plain(wait)}</span>}
      {chosen && (
        <span className="mt-1 flex min-w-0 items-center gap-1 text-xs text-ink-3">
          <Check size={12} className="shrink-0" />
          <span className="truncate">{chosen}</span>
        </span>
      )}
    </Row>
  );
}

/** Words with pictures' and links' addresses and blocks of code left out: two lines are for what is said. */
const bare = (s: string) => s.replace(/```[\s\S]*?(```|$)/g, " ").replace(/!\[[^\]]*\]\([^)\s]*\)/g, " ").replace(/\[([^\]]*)\]\([^)\s]*\)/g, "$1");
/** Long words from a little before the first place of what was looked for. */
function round(words: string, q: string) {
  const at = q ? words.toLowerCase().indexOf(q.toLowerCase().split(/\s+/)[0]!) : -1;
  return at > 40 ? `…${words.slice(at - 20)}` : words;
}

/** A picture, or a video's frame; with none, what it is. */
function Still({ channel, f, label, className, side, onClick }: { channel: string; f: FileRef; label?: string; className?: string; side: number; onClick?: () => void }) {
  const [lost, setLost] = useState(false);
  const video = f.kind === "video";
  const src = f.thumb ? api.thumbURL(channel, f.ref, side, f.mtime) : video ? undefined : api.fileURL(channel, f.ref, false, f.mtime);
  const C = onClick ? "button" : "span";
  const Kind = video ? Film : Picture;
  return (
    <C {...(onClick ? { type: "button" as const, onClick } : {})} title={label ?? f.name} aria-label={label ? `${f.name} · ${label}` : f.name} className={cn("g-tag relative block overflow-hidden rounded-sm", onClick && "g-press", className)}>
      {src && !lost ? <img src={src} alt="" loading="lazy" decoding="async" draggable={false} onError={() => setLost(true)} className="size-full object-cover" /> : <span className="grid size-full place-items-center text-ink-3"><Kind size={18} /></span>}
      {video && src && !lost && <span className="absolute right-1 bottom-1 grid size-5 place-items-center rounded-full bg-[oklch(0_0_0/0.45)] text-[oklch(1_0_0)]"><Film size={11} /></span>}
    </C>
  );
}

const LINK = /https?:\/\/[^\s<>"'`)\]）】，。]+/g;
const read = (u: string) => {
  const s = u.replace(/^https?:\/\//, "").replace(/\/$/, "");
  try {
    return decodeURI(s);
  } catch {
    return s;
  }
};

/** What a message carries of has, each its own line. */
function itemsOf(m: Msg, has: readonly Has[]): Item[] {
  return [
    ...(has.includes("file") ? m.files.filter((f) => !SEEN.includes(f.kind as Has)).map((f): Item => ({ key: f.ref, icon: FileText, name: f.name, extra: <span className="shrink-0 text-xs text-ink-3">{size(f.size)}</span> })) : []),
    ...(has.includes("link") ? [...new Set(m.text.match(LINK) ?? [])].map((u): Item => ({ key: u, icon: Link2, name: read(u) })) : []),
    ...(has.includes("change") ? changesOf(m).map((c): Item => ({ key: c.name, icon: GitCompareArrows, name: c.name, ...(c.diff ? { extra: <DiffStat d={c.diff} /> } : {}) })) : []),
  ];
}

/** The files m's work changed (changesQ), each once, its lines added up. */
function changesOf(m: Msg): Change[] {
  const a = m.author;
  if (a.kind !== "agent") return [];
  const session = recordID(m.src?.session ?? a.session, a.node);
  const out = new Map<string, Change>();
  for (const from of new Set([m.src?.from, m.work?.from])) {
    const blocks = from === undefined ? undefined : spanBlocks(session, from);
    for (const s of blocks ? stepsOf(blocks, false) : []) {
      if (kindOf(s.name) !== "edit" || s.result?.error) continue;
      const { arg, diff } = argOf(s);
      for (const path of arg.split(" ").filter(Boolean)) {
        const name = path.split("/").slice(-2).join("/"), was = out.get(name);
        out.set(name, { name, ...(was?.diff || diff ? { diff: was?.diff && diff ? plus(was.diff, diff) : (was?.diff ?? diff) } : {}) });
      }
    }
  }
  return [...out.values()];
}
