// The search (⌘K, Ctrl+K, or the search key over the list): type to go to a conversation by its
// name, its folder or what was said last, or to a message by its words. Nothing typed, nothing
// shown (kumo, 2026-12-06: the box opens empty, no list of all of them); the archive is found
// too, last and faint. In the list's place, under its head, the page beside it as it is (the
// user, 2026-11-06); a press outside the list or Esc closes it. Loaded only once it first opens.
// Written again (kumo, 2026-12-05): nothing found is drawn its own way. A conversation is the
// list's own row (sidebar.tsx SessionRow: its face, its name, who spoke last, its lamp, its
// menu); one a connected host app holds that the list has not yet (DSH Desktop: asked for as the
// typing rests, adopted and opened as it is picked) is the list's Row, its agent's mark on a disc
// where a conversation has its face, its name by the same rule (ui.tsx titleOf). One pick over
// all of it, the keys' and the pointer's.
// The words said (kumo, 2026-12-06): every message of every channel the login sees, a person's,
// an agent's as it went and its last, what an agent's recall finds (POST internal/recall, all;
// one query over the index), asked for as the typing rests, the one asked before let go; a page
// at a time, the next as the list is scrolled to its end. Each its conversation's row, the
// message under the name in place of the last said, the words found marked; pressed, the
// conversation opened at it (chat/channel/seek.ts). Rows that stay glide to their new places as
// the typing changes what is found (motion.ts useMoves), those gone fade where they stood
// (moves.ts useLeaving), the last hits standing till the next are in.
import { keepPreviousData } from "@tanstack/react-query";
import { MessageSquare, Search } from "lucide-react";
import { useCallback, useEffect, useMemo, useRef, useState, type CSSProperties, type KeyboardEvent as ReactKeyboardEvent, type MutableRefObject, type ReactNode } from "react";
import { api } from "./api/client";
import { useQuery } from "./api/query";
import type { ExternalSession, RecallHit, Session } from "./api/types.gen";
import { seek } from "./chat/channel/seek";
import { useHostAccess } from "./data";
import { t } from "./i18n";
import { Disc } from "./itemrow";
import { useJumpWindow, type Item } from "./jump-window";
import { openChat } from "./route";
import { byIdOf, useList } from "./store";
import { errText, toast } from "./toast";
import { Row, SessionRow } from "./sidebar";
import { flat, flatRecent, type Tree } from "./tree";
import { sidebarMode } from "./sidebarmode";
import { cn, Logo, MENU_LABEL, tilde, titleOf, untitled } from "./ui";
import { useOver } from "./keepover";

/** The sessions for what was typed: names that start with it, then names or folders that have it,
 *  then those whose last words do; archived last. Nothing typed: none. */
export function jumpList(all: Session[], order: Session[], typed: string): Session[] {
  const q = typed.trim().toLowerCase();
  if (!q) return [];
  const live = [...order, ...all.filter((s) => !s.archived && !order.includes(s))];
  const rank = (s: Session) => {
    const name = titleOf(s).toLowerCase();
    if (name.startsWith(q)) return 0;
    if (name.includes(q) || s.cwd.toLowerCase().includes(q)) return 1;
    if ((s.last?.text ?? "").toLowerCase().includes(q)) return 2;
    return 3;
  };
  const ranked = (xs: Session[]) => [0, 1, 2].flatMap((k) => xs.filter((s) => rank(s) === k));
  return [...ranked(live), ...ranked(all.filter((s) => s.archived))];
}

/** How long the typing rests before the server is asked, ms; how many host apps' sessions, and
 *  how many messages a page. */
const REST = 150;
const MOST = 30;
export const PAGE = 30;

/** What was typed, once it has rested: the server is asked then, not at each key. Emptied, at
 *  once. */
export function useRested(typed: string) {
  const q = typed.trim();
  // What stands in it as it is first drawn has rested.
  const [rested, setRested] = useState(q);
  useEffect(() => {
    if (!q) return setRested("");
    const id = setTimeout(() => setRested(q), REST);
    return () => clearTimeout(id);
  }, [q]);
  return q ? rested : "";
}

/** The words of q, as the found ones are marked: letters and digits, a run of CJK whole. */
export const wordsOf = (q: string) => q.toLowerCase().split(/[^\p{L}\p{N}]+/u).filter(Boolean);

/** text, the words of q in it marked; className: how, in words as dark as the rest. */
export function Marked({ text, q, className = "font-medium text-ink-2" }: { text: string; q: string; className?: string }) {
  const ws = wordsOf(q);
  if (!ws.length) return text;
  const re = new RegExp(ws.map((w) => w.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")).join("|"), "giu");
  const out: ReactNode[] = [];
  let at = 0;
  for (const m of text.matchAll(re)) {
    out.push(
      text.slice(at, m.index),
      <b key={m.index} className={className}>
        {m[0]}
      </b>,
    );
    at = m.index + m[0].length;
  }
  out.push(text.slice(at));
  return out;
}

/** The messages that have q (POST internal/recall, all), the latest first: the first page asked
 *  as q changes (the one asked before let go: its signal), the hits of the last q standing till
 *  this one's are in; the next pages by next. end: no more to ask; settled: this q's answer in. */
export function useSaid(q: string) {
  const first = useQuery({
    queryKey: ["recall", q],
    queryFn: ({ signal }) => api.recall(q, PAGE, 0, signal),
    enabled: q !== "",
    staleTime: 10_000,
    // The last words' hits till these are in (not those of before the box was emptied: below).
    placeholderData: keepPreviousData,
    // Asked for by what is typed in the box: its place there is the list's own.
    meta: { inside: true },
  });
  const [more, setMore] = useState<{ q: string; hits: RecallHit[]; end: boolean }>({ q: "", hits: [], end: false });
  const out = useRef<AbortController | null>(null);
  useEffect(
    () => () => {
      out.current?.abort();
      out.current = null;
    },
    [q],
  );
  const old = first.isPlaceholderData;
  // Emptied since hits were last shown: none stand in for these.
  const emptied = useRef(true);
  if (!q) emptied.current = true;
  else if (!old && first.data) emptied.current = false;
  const got = q && !(old && emptied.current) ? first.data : undefined;
  const mine = !old && more.q === q ? more : undefined;
  const hits = useMemo(() => [...(got ?? []), ...(mine?.hits ?? [])].filter((h) => h.kind === "message"), [got, mine]);
  const end = !q || old || (got?.length ?? 0) < PAGE || !!mine?.end;
  const last = hits.at(-1)?.key ?? 0;
  const next = useCallback(() => {
    if (end || out.current || !last) return;
    const ac = new AbortController();
    out.current = ac;
    void api
      .recall(q, PAGE, last, ac.signal)
      .then(
        (page) => setMore((m) => ({ q, hits: [...(m.q === q ? m.hits : []), ...page], end: page.length < PAGE })),
        () => {},
      )
      .finally(() => void (out.current === ac && (out.current = null)));
  }, [q, end, last]);
  return { hits, end, next, settled: q !== "" && !old && first.isFetched && !first.isFetching };
}

/** A row's id among those to pick from: a conversation's, one not yet listed, a message found. */
const optionOf = (id: string) => `jump-${id}`;
const unsyncedOf = (id: string) => `jump-ext-${id}`;
const hitOf = (h: RecallHit) => `jump-m-${h.channel}-${h.seq}`;

/** A conversation a host app holds that the list has not yet: the list's row, its agent's mark
 *  where a listed one has its face, its name as any conversation's (none given: 新会话, faint),
 *  where it is under it. busy: being adopted. */
function Unsynced({ s, picked, busy, onPick }: { s: ExternalSession; picked: boolean; busy: boolean; onPick: () => void }) {
  return (
    <Row
      depth={0}
      flip={`jump-ext:${s.id}`}
      option={unsyncedOf(s.id)}
      selected={picked}
      onClick={onPick}
      faded={busy}
      face
      icon={
        <Disc>
          <Logo agent={s.agent} size={20} />
        </Disc>
      }
      label={<span className={cn("truncate", untitled(s) && "text-ink-3")}>{titleOf(s)}</span>}
      end={<span className="text-xs text-ink-3">{busy ? t("jump.adopting") : t("jump.adopt")}</span>}
      sub={["Iridium", s.cwd ? tilde(s.cwd) : ""].filter(Boolean).join(" ")}
    />
  );
}

/** A message found: its conversation's row (s; none listed here: a row of its name), who said it
 *  and its words round what was found under the name, its time. */
function Hit({ h, s, q, picked, onPick, chatCode }: { h: RecallHit; s?: Session; q: string; picked: boolean; onPick: (h: RecallHit) => void; chatCode: () => void }) {
  const said = useMemo(
    () => ({
      line: (
        <>
          {h.who ? `${h.who}: ` : ""}
          <Marked text={h.head} q={q} />
        </>
      ),
      at: h.at,
    }),
    [h, q],
  );
  const pick = useCallback(() => onPick(h), [onPick, h]);
  if (s) return <SessionRow s={s} depth={0} flip={`jump-m:${h.channel}:${h.seq}`} option={hitOf(h)} selected={picked} onSelect={pick} chatCode={chatCode} said={said} />;
  return (
    <Row
      depth={0}
      flip={`jump-m:${h.channel}:${h.seq}`}
      option={hitOf(h)}
      selected={picked}
      onClick={pick}
      face
      icon={
        <Disc>
          <MessageSquare size={18} />
        </Disc>
      }
      label={<span className="truncate">{h.name || t("session.new")}</span>}
      sub={said.line}
    />
  );
}

export type JumpBridge = {
  keyDown: (e: ReactKeyboardEvent<HTMLInputElement>) => void;
  submit: () => void;
  count: number;
  activeId?: string;
};

/** tree: the sidebar's order (none: the list's own). */
export function Jump({
  close,
  tree,
  open,
  chatCode,
  phone,
  query,
  onQuery,
  bridgeRef,
}: {
  close: () => void;
  tree?: Tree;
  open: string | null;
  chatCode: () => void;
  phone?: boolean;
  query?: string;
  onQuery?: (v: string) => void;
  bridgeRef?: MutableRefObject<JumpBridge | null>;
}) {
  const all = useList();
  const [ownTyped, setOwnTyped] = useOver("jump", "");
  const typed = query ?? ownTyped;
  const setTyped = (v: string) => (onQuery ? onQuery(v) : setOwnTyped(v));
  const [pick, setPick] = useState(0);
  const [adopting, setAdopting] = useState("");
  const asked = useRested(typed);
  const typedNow = typed.trim();

  // Sessions not listed yet, to adopt: a non-guest's (docs/access.md "成员"). Driven by what is typed
  // inside the box (popdata.test.ts meta.inside).
  const full = useHostAccess();
  const extQ = useQuery({
    queryKey: ["external-sessions", asked],
    queryFn: ({ signal }) => api.searchExternal(asked, MOST, signal),
    enabled: asked.length > 0 && full,
    staleTime: 15_000,
    meta: { inside: true },
  });
  const said = useSaid(asked);

  const recent = sidebarMode.use() === "recent";
  const order = useMemo(() => (tree ? (recent ? flatRecent(tree) : flat(tree)) : []), [tree, recent]);
  const list = useMemo(() => jumpList((all ?? []).filter((s) => !tree?.unlisted.has(s.id)), order, typed), [all, tree, order, typed, t("session.new")]);
  const byId = useMemo(() => byIdOf(all ?? []), [all]);
  const ext = useMemo(() => (asked ? (extQ.data ?? []).filter((s) => !byId.has(s.id)) : []), [asked, extQ.data, byId]);

  // The same each draw: a row is drawn again only as it changes (sidebar.tsx SessionRow), not at
  // each key typed.
  const now = useRef({ close, open, adopting });
  now.current = { close, open, adopting };
  const go = useCallback((id: string) => {
    now.current.close();
    if (id !== now.current.open) openChat(id);
  }, []);
  // A message: its conversation, at it.
  const goSaid = useCallback(
    (h: RecallHit) => {
      if (!h.channel) return;
      seek(h.channel, h.seq ?? 0);
      go(h.channel);
    },
    [go],
  );
  const adopt = async (s: ExternalSession) => {
    if (now.current.adopting) return;
    setAdopting(s.id);
    try {
      await api.adoptExternal(s);
      go(s.id);
    } catch (e) {
      toast(t("err.adopt"), { error: true, description: errText(e) });
    } finally {
      setAdopting("");
    }
  };

  // Nothing found: said once every answer for what is typed is in, not while it is still asked.
  const none = typedNow !== "" && asked === typedNow && !list.length && !ext.length && !said.hits.length && said.settled && !extQ.isFetching;
  const items = useMemo<Item[]>(() => [
    ...list.map((s, i): Item => ({ key: optionOf(s.id), is: "session", at: i, s })),
    ...(ext.length ? [{ key: "label:ext", is: "label", text: `${t("jump.unsynced")} DSH Desktop` } as const] : []),
    ...ext.map((s, j): Item => ({ key: unsyncedOf(s.id), is: "ext", at: list.length + j, s })),
    ...(said.hits.length && (list.length || ext.length) ? [{ key: "label:said", is: "label", text: t("jump.said") } as const] : []),
    ...said.hits.map((h, k): Item => ({ key: hitOf(h), is: "hit", at: list.length + ext.length + k, h })),
    ...(none ? [{ key: "none", is: "none" } as const] : []),
  ], [list, ext, said.hits, none, t("jump.unsynced"), t("jump.said")]);
  const results = useJumpWindow(items, pick);
  const { box, count, picked, sel } = results;
  const prevTyped = useRef(typed);
  if (prevTyped.current !== typed) {
    prevTyped.current = typed;
    if (pick !== 0) setPick(0);
    results.reset();
  }

  // The next page of messages as the end of the list comes near.
  const end = useRef<HTMLDivElement>(null);
  const next = said.next;
  useEffect(() => {
    const el = end.current;
    if (!el || said.end || typeof IntersectionObserver === "undefined") return;
    const io = new IntersectionObserver((es) => void (es.some((e) => e.isIntersecting) && next()), { root: box.current, rootMargin: "0px 0px 240px 0px" });
    io.observe(el);
    return () => io.disconnect();
  }, [said.end, said.hits.length, next]);

  // A press anywhere outside the list it stands in closes it; not one on the search key, which
  // puts it away itself (on a phone that key is in the sheet's head, outside the list).
  const root = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const box = root.current?.closest("aside") ?? root.current;
    const down = (e: PointerEvent) => {
      const el = e.target as Element | null;
      if (el?.closest?.("[data-search-key], [data-dock-search]") || box?.contains(el)) return;
      now.current.close();
    };
    document.addEventListener("pointerdown", down, true);
    return () => document.removeEventListener("pointerdown", down, true);
  }, []);

  const draw = (x: Item, leaving: boolean): ReactNode => {
    switch (x.is) {
      case "session":
        return (
          <SessionRow s={x.s} depth={0} flip={`jump:${x.s.id}`} option={x.key} selected={!leaving && x.at === sel} onSelect={go} chatCode={chatCode} kidsAt={!!tree?.kids.get(x.s.id)?.length || !!tree?.runs.get(x.s.id)?.length} />
        );
      case "ext":
        return <Unsynced s={x.s} picked={!leaving && x.at === sel} busy={adopting === x.s.id} onPick={() => void adopt(x.s)} />;
      case "hit":
        return <Hit h={x.h} s={byId.get(x.h.channel ?? "")} q={asked} picked={!leaving && x.at === sel} onPick={goSaid} chatCode={chatCode} />;
      case "label":
        return (
          <div role="none" data-flip={x.key} className={MENU_LABEL}>
            {x.text}
          </div>
        );
      case "none":
        return (
          <p data-flip="none" className="g-fade m-0 px-2 py-2 text-sm text-ink-3">
            {t("jump.none")}
          </p>
        );
    }
  };

  const submitPicked = () => {
    if (picked?.is === "session") go(picked.s.id);
    else if (picked?.is === "ext") void adopt(picked.s);
    else if (picked?.is === "hit") goSaid(picked.h);
  };

  const handleKeyDown = (e: ReactKeyboardEvent<HTMLInputElement>) => {
    if (e.nativeEvent.isComposing || e.keyCode === 229) return;
    const by = { ArrowDown: 1, ArrowUp: -1 }[e.key];
    if (by && count) {
      const i = (sel + by + count) % count;
      setPick(i);
      results.reveal(i);
    } else if (e.key === "Enter") {
      submitPicked();
    } else if (e.key === "Escape") {
      e.stopPropagation();
      close();
    } else if (e.key !== "Tab") return;
    e.preventDefault();
  };

  if (bridgeRef) {
    bridgeRef.current = { keyDown: handleKeyDown, submit: submitPicked, count, activeId: picked?.key };
  }

  const dockOwned = !!phone && !!onQuery;
  const searchBox = (
    <label className={cn("g-picked flex h-9 shrink-0 items-center gap-2 rounded-md px-2.5 pointer-coarse:h-10", phone ? "rounded-lg" : "mx-2")} style={{ "--i": 0 } as CSSProperties}>
      <Search size={15} className="shrink-0 text-ink-3" />
      <input
        autoFocus
        role="combobox"
        aria-expanded={count > 0}
        aria-controls="jump-list"
        aria-activedescendant={picked?.key}
        aria-label={t("nav.search")}
        data-keep="jump"
        value={typed}
        onChange={(e) => {
          setTyped(e.target.value);
          setPick(0);
          results.reset();
        }}
        onKeyDown={handleKeyDown}
        className="no-ring h-full min-w-0 flex-1 bg-transparent text-base pointer-coarse:text-md"
      />
    </label>
  );

  return (
    <div ref={root} role="search" onMouseDown={(e) => e.target instanceof HTMLInputElement || e.preventDefault()} className="flex min-h-0 flex-1 flex-col text-ink">
      {!phone && searchBox}
      {/* Empty till something is typed: nothing drawn under the box, nothing asked. */}
      <div ref={box} id="jump-list" role="listbox" aria-label={t("nav.search")} className={cn("no-bar relative min-h-0 flex-1 overflow-y-auto px-2 [overflow-anchor:none]", phone ? "sheet-foot pt-1" : "mt-1.5 pb-3")}>
        <div role="none" className="relative" style={{ minHeight: results.height }}>
          {results.rows.map(({ item: x, leaving }) => {
            const option = "at" in x;
            return (
              <div
                key={x.key}
                role="none"
                aria-hidden={leaving || undefined}
                inert={leaving || undefined}
                className={cn(x.is !== "none" && "absolute inset-x-0", leaving && "g-depart")}
                style={{ top: x.top }}
              >
                <div
                  role="none"
                  ref={leaving ? undefined : results.measure(x)}
                  className={option ? "h-12.5 pointer-coarse:h-14.25 [&>[role=option]]:h-full" : undefined}
                  onPointerMove={option ? () => x.at === sel || setPick(x.at) : undefined}
                >
                  {draw(x, leaving)}
                </div>
              </div>
            );
          })}
        </div>
        {!said.end && <div ref={end} aria-hidden className="h-px" />}
      </div>
      {phone && !dockOwned && <div className="shrink-0 border-t border-edge px-2 py-2">{searchBox}</div>}
    </div>
  );
}
