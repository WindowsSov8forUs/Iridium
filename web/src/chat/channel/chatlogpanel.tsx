// 聊天记录's panel (chatlog.ts; docs/channels.md "聊天记录"), dropped from the top bar as the page's
// other panels (kumo, 2027-01-02): the words looked for, then what it may be narrowed by, kinds and
// people, each a row going sideways. Under them what is left, newest first, by day: a message as who,
// when, two lines of it and what it carries; pictures and videos alone as a wall of them; files, links
// and changes alone as a list of them. One pressed is gone to in the conversation behind it. It opens
// at once, a spinner where its rows are to come; rows out of view cost nothing (Row).
import { Popover } from "@base-ui/react/popover";
import { Check, FileText, Film, GitCompareArrows, Image as Picture, Link2, Search, X } from "lucide-react";
import { memo, useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState, useSyncExternalStore, type MouseEvent, type ReactNode, type RefObject } from "react";
import { api } from "../../api/client";
import { useInfiniteQuery, useQueries } from "../../api/query";
import type { FileRef } from "../../api/types.gen";
import { useMe } from "../../data";
import { t, useLang } from "../../i18n";
import { Marked, useRested } from "../../jump";
import { PagedRow } from "../../pagedrow";
import { errText } from "../../toast";
import { agentName, cn, Logo, PopoverPortal, Spinner, usePhone } from "../../ui";
import { agentID, isAgent, pairOf, recordID } from "../../who";
import { size } from "../files";
import { argOf, kindOf, plus, type Diff } from "../fold";
import { quoteText } from "../forwardcard";
import { fromSatori } from "../refs";
import { clock, dayOf, DiffStat } from "../said";
import { spanBlocks, spansVersion, spanSub, stepsOf } from "../spans";
import { changesQ, goLog, HAS, hideLog, IS, leaveLog, logQ, narrow, PAGE, useLog, WHOLE, type Has, type Is, type Log, type LogRow, type Narrow, type Who } from "./chatlog";
import { MemberFace } from "./face";
import { useMembers } from "./gate";
import { plain, type Msg } from "./lib";
import { POPUP } from "./pages";

/** Under the top bar, out of its key, or ⋯ (more) where that is not in it. */
export function LogPanel({ channel, more }: { channel: string; more: RefObject<HTMLElement | null> }) {
  useLang();
  const log = useLog((l) => (l?.channel === channel ? l : null));
  const open = !!log?.open;
  const phone = usePhone();
  useEffect(() => () => leaveLog(channel, true), [channel]);
  const anchor = useMemo(() => ({ getBoundingClientRect: () => (keyOf(channel) ?? more.current ?? document.body).getBoundingClientRect() }), [channel, more]);
  return (
    <Popover.Root
      open={open}
      onOpenChange={(o, why) => {
        // Going on in the conversation behind it by the keyboard or a jump leaves it; its key's own
        // press shuts it.
        if (o || why.reason === "focus-out" || (why.reason === "outside-press" && keyOf(channel)?.contains(why.event.target as Node))) return;
        hideLog();
      }}
    >
      {/* Put away with a way back: kept as it is, back at once. */}
      <PopoverPortal keepMounted={!!log?.away}>
        <Popover.Positioner side="bottom" align="end" sideOffset={6} collisionPadding={8} anchor={anchor} className="z-50">
          <Popover.Popup
            initialFocus={(type) => type === "keyboard"}
            finalFocus={false}
            aria-label={t("log.title")}
            className={cn(POPUP, "flex flex-col overflow-hidden", phone ? "h-[min(72dvh,var(--available-height))] w-[calc(100vw-16px)]" : "h-[min(calc(620px*var(--s)),var(--available-height))] w-[min(calc(560px*var(--s)),calc(100vw-16px))]")}
          >
            {log && <Body log={log} phone={phone} />}
          </Popover.Popup>
        </Popover.Positioner>
      </PopoverPortal>
    </Popover.Root>
  );
}
const keyOf = (channel: string) => document.querySelector<HTMLElement>(`[data-log-key="${CSS.escape(channel)}"]`);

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

const NONE: Shown = { rows: [], pages: [], by: WHOLE };
type Shown = { rows: LogRow[]; pages: (number | undefined)[]; by: Narrow };

/** Whether on has been so for a moment: what comes at once shows no spinner. */
function useLate(on: boolean) {
  const [late, setLate] = useState(false);
  useEffect(() => {
    if (!on) return setLate(false);
    const id = setTimeout(() => setLate(true), 120);
    return () => clearTimeout(id);
  }, [on]);
  return on && late;
}

function Body({ log, phone }: { log: Log; phone: boolean }) {
  const { channel, n } = log;
  const me = useMe().data;
  const members = useMembers(channel);
  const [typed, setTyped] = useState(n.q);
  const q = useRested(typed);
  useEffect(() => void (q !== n.q && narrow({ q })), [q]);
  const done = useCallback(() => setTyped(""), []);
  const asked = useInfiniteQuery(logQ(channel, n));
  const { data, error, isPlaceholderData: old } = asked;
  const count = old ? undefined : data?.pages[0]?.count;
  // What is drawn goes by what the rows were asked for, not by what was just picked.
  const was = useRef(NONE);
  const shown = useMemo<Shown>(() => (data && !old ? { rows: data.pages.flatMap((p) => p.rows), pages: data.pages.map((_, i) => (i ? (data.pageParams[i] as number) : undefined)), by: n } : was.current), [data, old]);
  was.current = shown;
  const wait = useLate(old) || shown === NONE;

  // The agents of the channel and I, then the others who said something in it.
  const mine = me?.id ? pairOf(me.id)?.here ?? me.id : undefined;
  const own = useMemo<Person[]>(
    () => [
      ...(members?.members ?? []).flatMap((m) => (m.agent ? [{ id: m.member, name: m.nick || m.shown || m.name || agentName(m.agent), agent: m.agent, ...runsOf(m), ...(m.avatar ? { avatar: m.avatar } : {}), ...(m.node ? { node: m.node } : {}) }] : [])),
      ...(mine && me ? [{ id: mine, name: me.name }] : []),
    ],
    [members, mine, me?.name],
  );
  const named = useMemo<Named>(() => new Map(own.map((p) => [p.id, p])), [own]);
  const others = useMemo(() => {
    for (const r of shown.rows) {
      const w = whoOf(r.m);
      if (w?.name && !log.who.has(w.id)) log.who.set(w.id, w);
    }
    return log.who.size;
  }, [shown, log.who]);
  const people = useMemo(() => [...own, ...[...log.who.values()].filter((w) => !named.has(w.id))], [own, others, log.who]);

  const box = useRef<HTMLDivElement>(null);
  const at = log.at;
  // Narrowed anew, from its top; come back to, where it was left: at the message pressed.
  useLayoutEffect(() => void (box.current && !at && (box.current.scrollTop = 0)), [shown.by]);
  useLayoutEffect(() => {
    if (log.open && at && phone) return stand(box.current, at);
  }, [log.open]);
  // Near its end, the next page: as it is scrolled, and as what was being asked has come.
  const more = () => {
    const el = box.current;
    if (log.open && el && asked.hasNextPage && !asked.isFetching && !asked.isError && el.scrollHeight - el.scrollTop - el.clientHeight < 1200) void asked.fetchNextPage();
  };
  useEffect(more);
  const stay = !phone;
  const go = useCallback((n: number, k: string, el: Element) => goLog(n, k, el.getBoundingClientRect().top - (box.current?.getBoundingClientRect().top ?? 0), stay), [stay]);

  return (
    <div data-chatlog="" className="flex min-h-0 flex-1 flex-col">
      <label className="g-field mx-2 mt-2 mb-1 flex h-8 shrink-0 items-center gap-2 rounded-md px-2.5 text-ink-3 pointer-coarse:h-9">
        <Search size={15} aria-hidden className="shrink-0" />
        <input type="text" value={typed} onChange={(e) => setTyped(e.target.value)} placeholder={t("log.title")} aria-label={t("log.search")} autoCapitalize="none" autoCorrect="off" spellCheck={false} className="no-ring min-w-0 flex-1 bg-transparent text-base text-ink outline-none placeholder:text-ink-3" />
        {count !== undefined && <span className="shrink-0 text-xs tabular-nums">{t("log.count", { n: count })}</span>}
        {typed && (
          <button type="button" aria-label={t("log.clear")} onClick={() => setTyped("")} className="g-press -mr-1 grid size-6 shrink-0 place-items-center rounded-sm hover:text-ink">
            <X size={14} />
          </button>
        )}
      </label>
      <Kinds has={n.has} is={n.is} />
      <People people={people} by={n.by} typed={typed} done={done} />
      <div
        ref={box}
        onScroll={more}
        className="no-bar relative min-h-0 flex-1 overflow-y-auto overscroll-contain px-1.5 pb-2"
      >
        {error && !data ? (
          <p className="m-0 py-20 text-center text-sm text-ink-3">{errText(error)}</p>
        ) : wait ? (
          <Spinner className="py-20" />
        ) : !shown.rows.length ? (
          <p className="g-fade m-0 py-20 text-center text-sm text-ink-3">{t("log.none")}</p>
        ) : (
          <>
            <Rows channel={channel} shown={shown} named={named} go={go} />
            {asked.isFetchNextPageError ? (
              <button type="button" onClick={() => void asked.fetchNextPage()} className="g-press block w-full rounded-lg py-3.5 text-center text-xs text-ink-3 hover:text-ink">
                {errText(error)}
              </button>
            ) : (
              asked.hasNextPage && !old && <Spinner className="h-12" />
            )}
          </>
        )}
      </div>
    </div>
  );
}

/** The row pressed brought back to where it stood in box: again as those around it take their own
 *  heights (content-visibility). */
function stand(box: HTMLElement | null, at: { k: string; y: number }) {
  let left = 3, id = 0;
  const put = () => {
    const el = box?.querySelector(`[data-k="${CSS.escape(at.k)}"]`);
    if (box && el) box.scrollTop += el.getBoundingClientRect().top - box.getBoundingClientRect().top - at.y;
    if (left--) id = requestAnimationFrame(put);
  };
  put();
  return () => cancelAnimationFrame(id);
}

const ROW = { className: "mx-1 min-w-0 shrink-0", row: "gap-1 px-1.5 py-1" };
const Kinds = memo(function Kinds({ has, is }: { has: Has[]; is: Is[] }) {
  return (
    <PagedRow {...ROW} labels={{ back: t("row.back"), on: t("row.on") }}>
      <button type="button" aria-pressed={!has.length && !is.length} onClick={() => narrow({ has: [], is: [] })} className={KEY}>
        {t("log.all")}
      </button>
      {HAS.map((h) => (
        <button key={h} type="button" aria-pressed={has.includes(h)} onClick={() => narrow({ has: flip(has, h) })} className={KEY}>
          {t(`log.has.${h}`)}
        </button>
      ))}
      {IS.map((i) => (
        <button key={i} type="button" aria-pressed={is.includes(i)} onClick={() => narrow({ is: flipIs(is, i) })} className={KEY}>
          {t(`log.is.${i}`)}
        </button>
      ))}
    </PagedRow>
  );
});

/** runs: what an agent runs as, in words (Opus 5.6 High); model: that without its effort; ids: its
 *  model's own name, which it may be looked for by too. */
type Person = Who & { runs?: string; model?: string; ids?: string };
const runsOf = (m: { name?: string; model?: string; effort?: string }) => {
  const runs = m.name || [m.model, m.effort].filter(Boolean).join(" ");
  return { runs, model: m.effort && runs.toLowerCase().endsWith(` ${m.effort.toLowerCase()}`) ? runs.slice(0, -m.effort.length - 1) : runs, ids: m.model ?? "" };
};
const TWO = "g-press flex h-10 max-w-[calc(184px*var(--s))] shrink-0 items-center gap-2 rounded-md pr-2.5 pl-1.5 text-left outline-none select-none hover:g-picked focus-visible:g-picked aria-pressed:g-picked pointer-coarse:h-11";

/** Who may be picked, each a face with a name over what it runs as. While words are typed that name
 *  some of them or a model, those alone, models first (kumo, 2027-01-02): one pressed is picked,
 *  the words, used up, go (done). Those picked stay to be let go. */
const People = memo(function People({ people, by, typed, done }: { people: Person[]; by: string[]; typed: string; done: () => void }) {
  const words = typed.trim().toLowerCase().split(/\s+/).filter(Boolean);
  const named = (s: string) => words.length > 0 && words.every((w) => s.toLowerCase().includes(w));
  const models = new Map<string, Person[]>();
  for (const p of people) if (p.model && named(`${p.model} ${p.ids}`)) models.set(p.model, [...(models.get(p.model) ?? []), p]);
  const hits = new Set(people.filter((p) => named(`${p.name} ${p.runs ?? ""} ${p.ids ?? ""}`)).map((p) => p.id));
  const found = hits.size > 0;
  const shown = found ? [...people.filter((p) => hits.has(p.id)), ...people.filter((p) => !hits.has(p.id) && by.includes(p.id))] : people;
  return (
    <PagedRow key={found ? "found" : "all"} tall {...ROW} labels={{ back: t("row.back"), on: t("row.on") }}>
      {[...models].map(([model, of]) => {
        const ids = of.map((p) => p.id), on = ids.every((id) => by.includes(id));
        return (
          <button key={`model ${model}`} type="button" aria-pressed={on} onClick={() => (narrow({ by: on ? by.filter((id) => !ids.includes(id)) : [...new Set([...by, ...ids])] }), done())} className={TWO}>
            <span className="grid size-6 shrink-0 place-items-center"><Logo agent={of[0]!.agent!} size={18} /></span>
            <Lines name={model} under={t("log.agents", { n: of.length })} />
          </button>
        );
      })}
      {shown.map((p) => (
        <button key={p.id} type="button" aria-pressed={by.includes(p.id)} onClick={() => (narrow({ by: flip(by, p.id) }), hits.has(p.id) && done())} className={TWO}>
          <WhoFace w={p} size={24} />
          <Lines name={p.name} under={p.runs} />
        </button>
      ))}
    </PagedRow>
  );
});
const Lines = ({ name, under }: { name: string; under?: string }) => (
  <span className="block min-w-0 leading-tight">
    <span className="block truncate text-sm text-ink">{name}</span>
    {under && <span className="block truncate text-xs text-ink-3">{under}</span>}
  </span>
);

/** One no longer of the channel: its face by its session, its kind not told (said.tsx Face, the same). */
const WhoFace = ({ w, size }: { w: Who; size: number }) => <MemberFace member={w.id} name={w.name} agent={w.agent ?? (isAgent(w.id) ? "claude" : undefined)} node={w.node} avatar={w.avatar} size={size} />;

/** What was looked for, on a highlighter's stroke. */
const Lit = (p: { text: string; q: string }) => <Marked {...p} className="rounded-[3px] bg-[oklch(0.86_0.13_85/0.5)] font-normal" />;

type Named = Map<string, Who>;
type Change = { name: string; diff?: Diff };
type Item = { key: string; icon: typeof Link2; name: string; extra?: ReactNode };

type Go = (n: number, k: string, el: Element) => void;

/** What is left, by day. */
const Rows = memo(function Rows({ channel, shown: { rows, pages, by }, named, go }: { channel: string; shown: Shown; named: Named; go: Go }) {
  const changes = by.has.includes("change");
  const read = useQueries({ queries: changes ? pages.map((before) => changesQ(channel, by, before)) : [] });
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
        <div className="grid grid-cols-5 gap-1 px-2 phone:grid-cols-4">
          {d.rows.flatMap(({ m }) => m.files.filter((f) => by.has.includes(f.kind as Has)).map((f) => <Still key={`${m.n} ${f.ref}`} channel={channel} f={f} label={`${nameIn(m, named)} · ${clock(m.time)}`} n={m.n} go={go} className="aspect-square" side={320} />))}
        </div>
      ) : list ? (
        d.rows.flatMap((r) => {
          const { m } = r, items = itemsOf(r, by.has);
          // Its work's record is not the one looking's to read, or gone: the message itself.
          if (!items.length) return [<Said key={m.n} channel={channel} r={r} by={by} named={named} go={go} />];
          return items.map((i) => (
            <Row key={`${m.n} ${i.key}`} k={`${m.n} ${i.key}`} n={m.n} go={go} lead={<span className="g-tag grid size-8 shrink-0 place-items-center rounded-md text-ink-2"><i.icon size={15} /></span>}>
              <span className="flex min-w-0 items-baseline gap-2 text-sm text-ink">
                <span className="truncate"><Lit text={i.name} q={by.q} /></span>
                {i.extra}
              </span>
              <span className="block truncate text-xs text-ink-3">{[nameIn(m, named), clock(m.time)].filter(Boolean).join(" · ")}</span>
            </Row>
          ));
        })
      ) : (
        d.rows.map((r) => <Said key={r.m.n} channel={channel} r={r} by={by} named={named} go={go} />)
      )}
    </section>
  ));
});

const nameIn = (m: Msg, named: Named) => {
  const w = whoOf(m);
  return w ? named.get(w.id)?.name || w.name : m.author.kind === "script" ? m.author.name : "Iridium";
};

/** One of the list: nothing of it is laid out or painted while it is not in view. */
function Row({ n, k = `${n}`, go, lead, children }: { n: number; k?: string; go: Go; lead: ReactNode; children: ReactNode }) {
  const at = useLog((l) => l?.at?.k === k);
  return (
    <button type="button" data-k={k} aria-current={at || undefined} onClick={(e) => go(n, k, e.currentTarget)} className="flex w-full items-start gap-2.5 rounded-lg px-2 py-2 text-left outline-none [contain-intrinsic-size:auto_68px] [content-visibility:auto] hover:g-picked-in focus-visible:g-picked-in aria-[current]:g-picked-in">
      {lead}
      <span className="block min-w-0 flex-1">{children}</span>
    </button>
  );
}

/** A message: who, when, its words on two lines, what it carries. */
const Said = memo(function Said({ channel, r, by, named, go }: { channel: string; r: LogRow; by: Narrow; named: Named; go: Go }) {
  const { m, chosen } = r;
  const w = whoOf(m), one = w && { ...w, ...named.get(w.id) };
  const words = plain(bare(fromSatori(quoteText(m), (id) => named.get(id)?.name)));
  const stills = m.files.filter((f) => SEEN.includes(f.kind as Has));
  const items = itemsOf(r, by.has.length ? by.has : ["file"]);
  const wait = by.is.includes("wait") && m.wait?.text;
  return (
    <Row n={m.n} go={go} lead={one ? <WhoFace w={one} size={32} /> : <span className="size-8 shrink-0" />}>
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
});

/** Words with pictures' and links' addresses and blocks of code left out: two lines are for what is said. */
const bare = (s: string) => s.replace(/```[\s\S]*?(```|$)/g, " ").replace(/!\[[^\]]*\]\([^)\s]*\)/g, " ").replace(/\[([^\]]*)\]\([^)\s]*\)/g, "$1");
/** Long words from a little before the first place of what was looked for. */
function round(words: string, q: string) {
  const at = q ? words.toLowerCase().indexOf(q.toLowerCase().split(/\s+/)[0]!) : -1;
  return at > 40 ? `…${words.slice(at - 20)}` : words;
}

/** A picture, or a video's frame; with none, what it is. */
function Still({ channel, f, label, className, side, n, go }: { channel: string; f: FileRef; label?: string; className?: string; side: number; n?: number; go?: Go }) {
  const [lost, setLost] = useState(false);
  const video = f.kind === "video";
  const src = f.thumb ? api.thumbURL(channel, f.ref, side, f.mtime) : video ? undefined : api.fileURL(channel, f.ref, false, f.mtime);
  const C = go ? "button" : "span";
  const Kind = video ? Film : Picture;
  return (
    <C {...(go ? { type: "button" as const, "data-k": `${n} ${f.ref}`, onClick: (e: MouseEvent) => go(n!, `${n} ${f.ref}`, e.currentTarget as Element) } : {})} title={label ?? f.name} aria-label={label ? `${f.name} · ${label}` : f.name} className={cn("g-tag relative block overflow-hidden rounded-sm", go && "g-press", className)}>
      {src && !lost ? <img src={src} alt="" loading="lazy" decoding="async" draggable={false} onError={() => setLost(true)} className="size-full object-cover" /> : <span className="grid size-full place-items-center text-ink-3"><Kind size={18} /></span>}
      {video && src && !lost && <span className="absolute right-1 bottom-1 grid size-5 place-items-center rounded-full bg-[oklch(0_0_0/0.45)] text-[oklch(1_0_0)]"><Film size={11} /></span>}
    </C>
  );
}

const read = (u: string) => {
  const s = u.replace(/^https?:\/\//, "").replace(/\/$/, "");
  try {
    return decodeURI(s);
  } catch {
    return s;
  }
};

/** What a message carries of has, each its own line. */
function itemsOf({ m, links }: LogRow, has: readonly Has[]): Item[] {
  return [
    ...(has.includes("file") ? m.files.filter((f) => !SEEN.includes(f.kind as Has)).map((f): Item => ({ key: f.ref, icon: FileText, name: f.name, extra: <span className="shrink-0 text-xs text-ink-3">{size(f.size)}</span> })) : []),
    ...(has.includes("link") ? (links ?? []).map((u): Item => ({ key: u, icon: Link2, name: read(u) })) : []),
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
