// The search (⌘K, Ctrl+K, or the search key over the list): type to go to a conversation by its
// name, its folder or what was said last. Nothing typed: those opened lately in this tab, then the
// rest as the list has them. The archive is found too, last and faint. In the list's place, under
// its head, the page beside it as it is (the user, 2026-11-06); a press outside the list or Esc
// closes it. Loaded only once it first opens.
// Written again (kumo, 2026-12-05): nothing found is drawn its own way. A conversation is the
// list's own row (sidebar.tsx SessionRow: its face, its name, who spoke last, its lamp, its
// menu); one a connected host app holds that the list has not yet (DSH Desktop: asked for as the
// typing rests, adopted and opened as it is picked) is the list's Row, its agent's mark on a disc
// where a conversation has its face, its name by the same rule (ui.tsx titleOf). One pick over
// both, the keys' and the pointer's.
import { Search } from "lucide-react";
import { useCallback, useEffect, useMemo, useRef, useState, type CSSProperties } from "react";
import { api } from "./api/client";
import { useQuery } from "./api/query";
import type { ExternalSession, Session } from "./api/types.gen";
import { useManages } from "./data";
import { t } from "./i18n";
import { Disc } from "./itemrow";
import { openChat, recent } from "./route";
import { useList } from "./store";
import { errText, toast } from "./toast";
import { Row, SessionRow } from "./sidebar";
import { flat, type Tree } from "./tree";
import { cn, Logo, MENU_LABEL, tilde, titleOf, untitled } from "./ui";

/** The sessions for what was typed: names that start with it, then names or folders that have it,
 *  then those whose last words do; archived last. */
export function jumpList(all: Session[], order: Session[], typed: string, open: string | null, lately: string[]): Session[] {
  const q = typed.trim().toLowerCase();
  const live = [...order, ...all.filter((s) => !s.archived && !order.includes(s))];
  if (!q) {
    const rest = live.filter((s) => s.id !== open);
    const seen = lately.flatMap((id) => rest.filter((s) => s.id === id));
    return [...seen, ...rest.filter((s) => !seen.includes(s))];
  }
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

/** How long the typing rests before the host apps are asked, ms, and how many they are asked for. */
const REST = 200;
const MOST = 30;

/** What was typed, once it has rested: the host apps are asked then, not at each key. Emptied,
 *  at once. */
function useRested(typed: string) {
  const q = typed.trim();
  const [rested, setRested] = useState("");
  useEffect(() => {
    if (!q) return setRested("");
    const id = setTimeout(() => setRested(q), REST);
    return () => clearTimeout(id);
  }, [q]);
  return q ? rested : "";
}

/** A row's id among those to pick from: a conversation's, one not yet listed. */
const optionOf = (id: string) => `jump-${id}`;
const unsyncedOf = (id: string) => `jump-ext-${id}`;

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

/** tree: the sidebar's order (none: the list's own). */
export function Jump({ close, tree, open, chatCode }: { close: () => void; tree?: Tree; open: string | null; chatCode: () => void }) {
  const all = useList() ?? [];
  const [typed, setTyped] = useState("");
  const [pick, setPick] = useState(0);
  const [adopting, setAdopting] = useState("");
  const asked = useRested(typed);

  // Sessions not listed yet, to adopt: a non-guest's (docs/api.md "身份"). Driven by what is typed
  // inside the box (popdata.test.ts meta.inside).
  const full = useManages();
  const extQ = useQuery({
    queryKey: ["external-sessions", asked],
    queryFn: ({ signal }) => api.searchExternal(asked, MOST, signal),
    enabled: asked.length > 0 && full,
    staleTime: 15_000,
    meta: { inside: true },
  });

  const list = jumpList(all.filter((s) => !tree?.unlisted.has(s.id)), tree ? flat(tree) : [], typed, open, recent());
  const known = useMemo(() => new Set(all.map((s) => s.id)), [all]);
  const ext = useMemo(() => (asked ? (extQ.data ?? []).filter((s) => !known.has(s.id)) : []), [asked, extQ.data, known]);

  // The same each draw: a row is drawn again only as it changes (sidebar.tsx SessionRow), not at
  // each key typed.
  const now = useRef({ close, open, adopting });
  now.current = { close, open, adopting };
  const go = useCallback((id: string) => {
    now.current.close();
    if (id !== now.current.open) openChat(id);
  }, []);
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

  // One pick over both lists: the conversations, then those not yet listed.
  const hits = [...list.map((s) => ({ id: optionOf(s.id), run: () => go(s.id) })), ...ext.map((s) => ({ id: unsyncedOf(s.id), run: () => void adopt(s) }))];
  const sel = hits.length ? Math.min(pick, hits.length - 1) : -1;
  const picked = hits[sel]?.id;
  // The row picked is kept in sight as the pick changes, not at each draw: the list drawn again
  // (any session's news) pulled a list scrolled by hand back to it.
  useEffect(() => void (picked && document.getElementById(picked)?.scrollIntoView({ block: "nearest" })), [picked]);

  // A press anywhere outside the list it stands in closes it; not one on the search key, which
  // puts it away itself (on a phone that key is in the sheet's head, outside the list).
  const root = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const box = root.current?.closest("aside") ?? root.current;
    const down = (e: PointerEvent) => {
      const el = e.target as Element | null;
      if (el?.closest?.("[data-search-key]") || box?.contains(el)) return;
      now.current.close();
    };
    document.addEventListener("pointerdown", down, true);
    return () => document.removeEventListener("pointerdown", down, true);
  }, []);

  return (
    <div ref={root} role="search" onMouseDown={(e) => e.target instanceof HTMLInputElement || e.preventDefault()} className="g-stagger flex min-h-0 flex-1 flex-col text-ink">
      <label className="g-picked mx-2 flex h-9 shrink-0 items-center gap-2 rounded-md px-2.5 pointer-coarse:h-10" style={{ "--i": 0 } as CSSProperties}>
        <Search size={15} className="shrink-0 text-ink-3" />
        <input
          autoFocus
          role="combobox"
          aria-expanded
          aria-controls="jump-list"
          aria-activedescendant={picked}
          aria-label={t("nav.search")}
          placeholder={t("jump.placeholder")}
          value={typed}
          onChange={(e) => (setTyped(e.target.value), setPick(0))}
          onKeyDown={(e) => {
            if (e.nativeEvent.isComposing || e.keyCode === 229) return;
            const by = { ArrowDown: 1, ArrowUp: -1 }[e.key];
            if (by && hits.length) setPick((sel + by + hits.length) % hits.length);
            else if (e.key === "Enter" && sel >= 0) hits[sel]!.run();
            else if (e.key === "Escape") (e.stopPropagation(), close());
            else if (e.key !== "Tab") return;
            e.preventDefault();
          }}
          className="no-ring h-full min-w-0 flex-1 bg-transparent text-base placeholder:text-ink-3 pointer-coarse:text-md"
        />
      </label>
      <div id="jump-list" role="listbox" aria-label={t("nav.sessions")} className="no-bar mt-1.5 min-h-0 flex-1 overflow-y-auto px-2 pb-3" style={{ "--i": 1 } as CSSProperties}>
        {list.map((s, i) => (
          // The pointer picks the row it is on, as the keys do: one picked row, not two.
          <div key={s.id} role="none" onPointerMove={() => i === sel || setPick(i)}>
            <SessionRow s={s} depth={0} flip={`jump:${s.id}`} option={optionOf(s.id)} selected={i === sel} onSelect={go} chatCode={chatCode} kidsAt={!!tree?.kids.get(s.id)?.length || !!tree?.runs.get(s.id)?.length} />
          </div>
        ))}
        {ext.length > 0 && (
          <div role="none" className={MENU_LABEL}>
            {t("jump.unsynced")} DSH Desktop
          </div>
        )}
        {ext.map((s, j) => (
          <div key={s.id} role="none" onPointerMove={() => list.length + j === sel || setPick(list.length + j)}>
            <Unsynced s={s} picked={list.length + j === sel} busy={adopting === s.id} onPick={() => void adopt(s)} />
          </div>
        ))}
        {!hits.length && !extQ.isFetching && <p className="m-0 px-2 py-2 text-sm text-ink-3">{t("jump.none")}</p>}
      </div>
    </div>
  );
}
