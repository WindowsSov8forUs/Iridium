// Standalone mixed Inbox & Favorites window (/#hub; internal/desktop/hub.go).
// Shows all servers' Inbox (needs, done, running, pending requests) and Favorites in one
// dedicated desktop window, completely decoupled from main-app query/store/i18n bundles.
import { Menu } from "@base-ui/react/menu";
import {
  Bookmark,
  BookmarkMinus,
  Check,
  CheckCheck,
  ChevronRight,
  Copy,
  Inbox,
  ShieldAlert,
} from "lucide-react";
import { useEffect, useState } from "react";
import { stackShadow, stackSlots } from "../facestack";
import { cn, MENU_ITEM, MenuPortal, SureKey, Tip, usePointAnchor } from "../ui";
import { WinKeyPair } from "../winkey";
import { ask, followTheme, onAnswer, whenReady } from "./bridge";
import { useWords, w } from "./words";

type SideLast = { role?: string; nick?: string; text: string };
type SideRow = {
  id: string;
  title: string;
  agent?: string;
  agents?: string[];
  face?: string;
  faces?: string[];
  lamp: string;
  unread?: number;
  quiet?: boolean;
  at?: string;
  asked?: boolean;
  mine?: boolean;
  needs?: string;
  needsNames?: string[];
  updatedAt: number;
  last?: SideLast;
};
type SideData = {
  needs?: SideRow[];
  done?: SideRow[];
  running?: SideRow[];
  favs?: SideRow[];
  asks?: number;
};
export type HubServer = {
  url: string;
  title: string;
  face?: string;
  local?: boolean;
  up: boolean;
  out?: boolean;
  side?: SideData;
};
type HubState = {
  os?: string;
  theme?: string;
  lang?: string;
  tab?: "inbox" | "favorites";
  servers: HubServer[];
};

type HubTab = "inbox" | "favorites";
type RowEntry = { row: SideRow; srv: HubServer };

const BUSY = new Set(["running", "waiting", "starting"]);

function hubAsk(payload: Record<string, unknown>) {
  ask("ir:hub:" + JSON.stringify(payload));
}

function initialTab(): HubTab {
  const h = location.hash.replace(/^#/, "");
  return h === "hub:favorites" ? "favorites" : "inbox";
}

function badgeText(n: number) {
  return n > 99 ? "99+" : String(n);
}

function relativeTime(ms: number, now: number): string {
  if (!ms) return "";
  const sec = Math.max(0, Math.floor((now - ms) / 1000));
  if (sec < 60) return w("刚刚");
  const min = Math.floor(sec / 60);
  if (min < 60) return w("{n} 分钟前", { n: min });
  const hr = Math.floor(min / 60);
  if (hr < 24) return w("{n} 小时前", { n: hr });
  return w("{n} 天前", { n: Math.floor(hr / 24) });
}

function ServerCorner({ srv, size = 14 }: { srv: HubServer; size?: number }) {
  if (srv.face) {
    return (
      <img
        src={srv.face}
        alt=""
        draggable={false}
        className="rounded-full object-cover"
        style={{ width: size, height: size }}
      />
    );
  }
  return (
    <span
      className="grid place-items-center rounded-full bg-fill font-semibold text-ink-2"
      style={{ width: size, height: size, fontSize: Math.max(8, Math.round(size * 0.56)) }}
    >
      {srv.local ? "Ir" : [...(srv.title || "?")][0]?.toUpperCase()}
    </span>
  );
}

function Lamp({ status }: { status: string }) {
  if (status === "waiting") {
    return <span data-s="needs" className="inline-block size-2 shrink-0 rounded-full bg-need" />;
  }
  if (status === "running" || status === "starting") {
    return <span data-s="running" className="inline-block size-2 shrink-0 rounded-full bg-run" />;
  }
  return null;
}

function SectionHead({
  tone,
  label,
  end,
}: {
  tone: string;
  label: string;
  end?: React.ReactNode;
}) {
  return (
    <div className="flex items-center gap-2 px-2.5 pt-3 pb-1 text-xs font-medium text-ink-3">
      <span className={cn("inline-block size-1.5 rounded-full", tone)} />
      <span className="flex-1 truncate">{label}</span>
      {end}
    </div>
  );
}

function HubRow({
  row,
  srv,
  kind,
  now,
  asked,
  onContextMenu,
}: {
  row: SideRow;
  srv: HubServer;
  kind: "inbox" | "favorites";
  now: number;
  asked?: boolean;
  onContextMenu: (e: React.MouseEvent) => void;
}) {
  const unread = row.unread ?? 0;
  const busy = BUSY.has(row.lamp);
  const fresh = unread > 0 && (!row.quiet || !!row.at) && row.lamp === "idle";
  const last = row.last
    ? row.last.role === "user"
      ? row.last.text
      : row.last.nick
        ? `${row.last.nick}: ${row.last.text}`
        : row.last.text
    : "";
  const hubFaces = row.faces?.slice(0, 4);
  const face = row.face ? (
    <img src={row.face} alt="" draggable={false} className="size-9 rounded-face object-cover" />
  ) : hubFaces?.length === 1 ? (
    hubFaces[0] ? (
      <img src={hubFaces[0]} alt="" draggable={false} className="size-9 rounded-face object-cover" />
    ) : (
      <span className="text-sm font-semibold text-ink-2">{[...(row.title || "?")][0]?.toUpperCase()}</span>
    )
  ) : hubFaces?.length ? (
    (() => {
      const slots = stackSlots(hubFaces.length, 36);
      const shadow = stackShadow(36);
      return (
        <span className="relative block size-9 shrink-0">
          {hubFaces.map((f, i) => {
            const slot = slots[i]!;
            return (
              <span
                key={i}
                className="absolute grid place-items-center overflow-hidden rounded-face bg-fill"
                style={{ left: slot.left, top: slot.top, width: slot.size, height: slot.size, boxShadow: shadow }}
              >
                {f ? (
                  <img src={f} alt="" draggable={false} className="size-full object-cover" />
                ) : (
                  <span className="text-[10px] font-semibold text-ink-2">{[...(row.title || "?")][0]?.toUpperCase()}</span>
                )}
              </span>
            );
          })}
        </span>
      );
    })()
  ) : (
    <span className="text-sm font-semibold text-ink-2">{[...(row.title || "?")][0]?.toUpperCase()}</span>
  );

  return (
    <div
      data-hub-row={`${kind}:${srv.url}#${row.id}`}
      onContextMenu={onContextMenu}
      className="group flex min-h-13 items-center gap-1 rounded-lg pr-1.5 hover:g-picked"
    >
      <button
        type="button"
        onClick={() => hubAsk({ op: "open", server: srv.url, id: row.id })}
        className="g-press flex min-w-0 flex-1 items-center gap-3 py-1.5 pl-2 text-left"
      >
        <span className={cn("relative grid size-9 shrink-0 place-items-center rounded-face", (!hubFaces?.length || hubFaces.length === 1) && "g-disc")}>
          {face}
          {unread > 0 && (
            <span
              className={cn(
                "absolute -top-1 -right-1.5 grid h-4 min-w-4 place-items-center rounded-full px-1 text-[10px] leading-none font-semibold tabular-nums",
                row.quiet && !row.at ? "bg-ink-4" : "bg-err",
              )}
              style={{ color: "rgb(255 255 255 / 0.92)", boxShadow: "0 0 0 1.5px var(--paper)" }}
            >
              {badgeText(unread)}
            </span>
          )}
          <span className="absolute -right-1 -bottom-1 grid rounded-full" style={{ boxShadow: "0 0 0 1.5px var(--paper)" }}>
            <ServerCorner srv={srv} size={14} />
          </span>
        </span>
        <span className="flex min-w-0 flex-1 flex-col gap-0.5">
          <span className="flex min-w-0 items-center gap-1.5">
            <span className={cn("min-w-0 flex-1 truncate text-sm", fresh ? "font-semibold text-ink" : "font-medium text-ink")}>
              {row.title || w("未命名")}
            </span>
            {asked ? (
              <Lamp status="waiting" />
            ) : busy ? (
              <Lamp status={row.lamp} />
            ) : row.updatedAt > 0 ? (
              <span className={cn("shrink-0 text-xs whitespace-nowrap tabular-nums", fresh ? "font-medium text-ink" : "text-ink-4")}>
                {relativeTime(row.updatedAt, now)}
              </span>
            ) : null}
          </span>
          <span className="truncate text-xs text-ink-3">
            {row.needs ? (
              asked ? (
                <span className="text-need">{row.needs}</span>
              ) : (
                <span>{row.needsNames?.length ? w("需要 {who}：{text}", { who: row.needsNames.join("、"), text: row.needs }) : row.needs}</span>
              )
            ) : (
              last || srv.title
            )}
          </span>
        </span>
      </button>
      {kind === "favorites" && (
        <span className="opacity-0 transition-opacity duration-(--dur-1) group-hover:opacity-100 focus-within:opacity-100">
          <SureKey
            label={w("取消收藏")}
            sure={w("确认移除")}
            run={() => hubAsk({ op: "drop", server: srv.url, id: row.id })}
            className="size-7"
          >
            <BookmarkMinus size={14} />
          </SureKey>
        </span>
      )}
    </div>
  );
}

export function Hub() {
  useWords();
  const [st, setSt] = useState<HubState>({ servers: [] });
  const [tab, setTab] = useState<HubTab>(initialTab);
  const [filter, setFilter] = useState<string>(""); // "" = all servers
  const [full, setFull] = useState(false);
  const [now, setNow] = useState(() => Date.now());
  const [menuAt, setMenuAt] = useState<{ entry: RowEntry; kind: HubTab; x: number; y: number } | null>(null);
  const anchor = usePointAnchor(menuAt ? { x: menuAt.x, y: menuAt.y } : null);

  useEffect(() => {
    const t = setInterval(() => setNow(Date.now()), 30_000);
    return () => clearInterval(t);
  }, []);

  useEffect(() => {
    const stop = onAnswer((d) => {
      followTheme(d);
      if (typeof d.max === "boolean") setFull(d.max);
      if (d.tab === "inbox" || d.tab === "favorites") setTab(d.tab);
      if (Array.isArray(d.servers)) {
        setSt((prev) => ({
          ...prev,
          os: typeof d.os === "string" ? d.os : prev.os,
          theme: typeof d.theme === "string" ? d.theme : prev.theme,
          lang: typeof d.lang === "string" ? d.lang : prev.lang,
          servers: d.servers as HubServer[],
        }));
      }
    });
    whenReady(() => hubAsk({ op: "hello" }));
    return stop;
  }, []);

  const servers = st.servers.filter((s) => !s.out);
  const activeServers = filter && servers.some((s) => s.url === filter) ? servers.filter((s) => s.url === filter) : servers;

  const collect = (part: "needs" | "done" | "running"): RowEntry[] =>
    activeServers
      .flatMap((srv) => (srv.side?.[part] ?? []).map((row) => ({ row, srv })))
      .sort((a, b) => b.row.updatedAt - a.row.updatedAt);

  const isMyNeed = (r: SideRow) => !!(r.asked || r.mine || r.at === "me");
  const allNeeds = collect("needs");
  const needs = allNeeds.filter((e) => isMyNeed(e.row));
  const otherNeeds = allNeeds.filter((e) => !isMyNeed(e.row));
  const asks = activeServers.filter((srv) => (srv.side?.asks ?? 0) > 0);
  const done = collect("done");
  const running = collect("running");
  const favEntries: RowEntry[] = activeServers.flatMap((srv) =>
    (srv.side?.favs ?? []).map((row) => ({ row, srv })),
  );

  // Totals across all servers for the tab badges.
  const allTodo = servers.reduce((n, s) => n + (s.side?.asks ?? 0) + (s.side?.needs?.filter(isMyNeed).length ?? 0), 0);
  const allDoneUnread = servers.reduce((n, s) => n + (s.side?.done?.filter((r) => (r.unread ?? 0) > 0).length ?? 0), 0);
  const allFavs = servers.reduce((n, s) => n + (s.side?.favs?.length ?? 0), 0);
  const unreadDone = done.filter((e) => (e.row.unread ?? 0) > 0);

  const openMenu = (entry: RowEntry, kind: HubTab) => (e: React.MouseEvent) => {
    e.preventDefault();
    setMenuAt({ entry, kind, x: e.clientX, y: e.clientY });
  };

  return (
    <div className="flex h-full flex-col bg-paper text-ink select-none [&_*:focus-visible]:outline-none">
      <header
        data-app-drag
        className="flex h-12 shrink-0 items-center gap-2 border-b border-edge bg-paper pr-2 pl-3"
      >
        <div role="tablist" aria-label={w("收件箱与收藏")} className="flex items-center gap-1">
          <button
            type="button"
            role="tab"
            aria-selected={tab === "inbox"}
            onClick={() => setTab("inbox")}
            className={cn(
              "g-press flex h-8 items-center gap-1.5 rounded-md px-2.5 text-sm font-medium transition-colors",
              tab === "inbox" ? "g-picked text-ink" : "text-ink-3 hover:text-ink",
            )}
          >
            <Inbox size={15} />
            <span>{w("待办")}</span>
            {(allTodo > 0 || allDoneUnread > 0) && (
              <span
                className={cn(
                  "grid h-4 min-w-4 place-items-center rounded-full px-1 text-[10px] leading-none font-semibold tabular-nums",
                  allTodo > 0 ? "bg-need text-white" : "bg-ink-2 text-on-ink",
                )}
              >
                {badgeText(allTodo || allDoneUnread)}
              </span>
            )}
          </button>
          <button
            type="button"
            role="tab"
            aria-selected={tab === "favorites"}
            onClick={() => setTab("favorites")}
            className={cn(
              "g-press flex h-8 items-center gap-1.5 rounded-md px-2.5 text-sm font-medium transition-colors",
              tab === "favorites" ? "g-picked text-ink" : "text-ink-3 hover:text-ink",
            )}
          >
            <Bookmark size={15} />
            <span>{w("收藏")}</span>
            {allFavs > 0 && <span className="text-xs text-ink-3 tabular-nums">{allFavs}</span>}
          </button>
        </div>
        <span className="flex-1" />
        <WinKeyPair
          mac={st.os === "darwin"}
          full={full}
          ask={(v) => ask("ir:win:" + v)}
          labels={{
            min: w("最小化"),
            max: w("最大化"),
            restore: w("还原"),
            full: w("全屏"),
            unfull: w("退出全屏"),
            close: w("关闭"),
          }}
        />
      </header>

      {servers.length > 1 && (
        <div className="no-bar flex shrink-0 items-center gap-1 overflow-x-auto border-b border-edge px-3 py-2">
          <button
            type="button"
            onClick={() => setFilter("")}
            className={cn(
              "g-press flex h-7 shrink-0 items-center rounded-full px-2.5 text-xs font-medium transition-colors",
              filter === "" ? "g-picked text-ink" : "text-ink-3 hover:text-ink",
            )}
          >
            {w("全部")}
          </button>
          {servers.map((srv) => {
            const srvTodo = (srv.side?.asks ?? 0) + (srv.side?.needs?.filter(isMyNeed).length ?? 0);
            const active = filter === srv.url;
            return (
              <button
                key={srv.url}
                type="button"
                onClick={() => setFilter(active ? "" : srv.url)}
                className={cn(
                  "g-press flex h-7 shrink-0 items-center gap-1.5 rounded-full px-2 text-xs font-medium transition-colors",
                  active ? "g-picked text-ink" : "text-ink-3 hover:text-ink",
                )}
              >
                <ServerCorner srv={srv} size={15} />
                <span className="max-w-28 truncate">{srv.title}</span>
                {srvTodo > 0 && <span className="size-1.5 rounded-full bg-need" />}
              </button>
            );
          })}
        </div>
      )}

      <main className="no-bar min-h-0 flex-1 overflow-y-auto px-2 pb-4">
        {tab === "inbox" ? (
          needs.length === 0 && otherNeeds.length === 0 && asks.length === 0 && done.length === 0 && running.length === 0 ? (
            <p className="m-0 py-14 text-center text-sm text-ink-4">{w("暂无待办")}</p>
          ) : (
            <div role="tree" aria-label={w("待办")} className="flex flex-col">
              {(needs.length > 0 || asks.length > 0) && <SectionHead tone="bg-need" label={w("需要你")} />}
              {needs.map((e) => (
                <HubRow
                  key={`need:${e.srv.url}#${e.row.id}`}
                  row={e.row}
                  srv={e.srv}
                  kind="inbox"
                  now={now}
                  asked={!!e.row.asked}
                  onContextMenu={openMenu(e, "inbox")}
                />
              ))}
              {asks.map((srv) => (
                <button
                  key={`asks:${srv.url}`}
                  type="button"
                  onClick={() => hubAsk({ op: "requests", server: srv.url })}
                  className="g-press flex min-h-12 items-center gap-3 rounded-lg px-2 py-1.5 text-left hover:g-picked"
                >
                  <span className="relative grid size-9 shrink-0 place-items-center rounded-full bg-[color-mix(in_oklch,var(--need)_14%,transparent)] text-need">
                    <ShieldAlert size={17} />
                    <span className="absolute -right-1 -bottom-1 grid rounded-full" style={{ boxShadow: "0 0 0 1.5px var(--paper)" }}>
                      <ServerCorner srv={srv} size={14} />
                    </span>
                  </span>
                  <span className="flex min-w-0 flex-1 flex-col">
                    <span className="truncate text-sm font-medium">{srv.title}</span>
                    <span className="truncate text-xs text-ink-3">{w("{n} 条请求", { n: srv.side?.asks ?? 0 })}</span>
                  </span>
                  <Lamp status="waiting" />
                </button>
              ))}

              {otherNeeds.length > 0 && <SectionHead tone="bg-ink-4" label={w("需要他人")} />}
              {otherNeeds.map((e) => (
                <HubRow
                  key={`need-other:${e.srv.url}#${e.row.id}`}
                  row={e.row}
                  srv={e.srv}
                  kind="inbox"
                  now={now}
                  asked={false}
                  onContextMenu={openMenu(e, "inbox")}
                />
              ))}

              {done.length > 0 && (
                <SectionHead
                  tone="bg-ink-4"
                  label={w("已完成")}
                  end={
                    unreadDone.length > 0 ? (
                      <Tip label={w("全部标为已读")}>
                        <button
                          type="button"
                          aria-label={w("全部标为已读")}
                          onClick={() =>
                            hubAsk({
                              op: "read-all",
                              items: unreadDone.map((e) => ({ server: e.srv.url, id: e.row.id })),
                            })
                          }
                          className="g-press -my-1 grid size-6 place-items-center rounded-md text-ink-3 hover:text-ink"
                        >
                          <CheckCheck size={15} />
                        </button>
                      </Tip>
                    ) : undefined
                  }
                />
              )}
              {done.map((e) => (
                <HubRow
                  key={`done:${e.srv.url}#${e.row.id}`}
                  row={e.row}
                  srv={e.srv}
                  kind="inbox"
                  now={now}
                  onContextMenu={openMenu(e, "inbox")}
                />
              ))}

              {running.length > 0 && <SectionHead tone="bg-run" label={w("运行中")} />}
              {running.map((e) => (
                <HubRow
                  key={`run:${e.srv.url}#${e.row.id}`}
                  row={e.row}
                  srv={e.srv}
                  kind="inbox"
                  now={now}
                  onContextMenu={openMenu(e, "inbox")}
                />
              ))}
            </div>
          )
        ) : favEntries.length === 0 ? (
          <p className="m-0 py-14 text-center text-sm text-ink-4">{w("暂无收藏")}</p>
        ) : (
          <div role="tree" aria-label={w("收藏")} className="flex flex-col pt-1.5">
            {favEntries.map((e) => (
              <HubRow
                key={`fav:${e.srv.url}#${e.row.id}`}
                row={e.row}
                srv={e.srv}
                kind="favorites"
                now={now}
                onContextMenu={openMenu(e, "favorites")}
              />
            ))}
          </div>
        )}
      </main>

      <Menu.Root open={!!menuAt} onOpenChange={(o) => !o && setMenuAt(null)}>
        <MenuPortal>
          <Menu.Positioner anchor={anchor} side="bottom" align="start" sideOffset={2} className="z-50">
            <Menu.Popup className="g-unfold glass thick float min-w-40 rounded-lg p-1.5 text-ink outline-none">
              {menuAt && (
                <>
                  <Menu.Item
                    className={MENU_ITEM}
                    onClick={() => {
                      const { srv, row } = menuAt.entry;
                      setMenuAt(null);
                      hubAsk({ op: "open", server: srv.url, id: row.id });
                    }}
                  >
                    <ChevronRight size={15} className="text-ink-3" />
                    <span>{w("打开")}</span>
                  </Menu.Item>
                  <Menu.Item
                    className={MENU_ITEM}
                    onClick={() => {
                      const { srv, row } = menuAt.entry;
                      setMenuAt(null);
                      hubAsk({ op: "away", server: srv.url, id: row.id });
                    }}
                  >
                    <Copy size={15} className="text-ink-3" />
                    <span>{w("在新窗口打开")}</span>
                  </Menu.Item>
                  {menuAt.entry.row.needs && (
                    <Menu.Item
                      className={MENU_ITEM}
                      onClick={() => {
                        const { srv, row } = menuAt.entry;
                        setMenuAt(null);
                        setSt((prev) => ({
                          ...prev,
                          servers: prev.servers.map((s) => {
                            if (s.url !== srv.url || !s.side) return s;
                            const drop = (list?: SideRow[]) => list?.map((r) => (r.id === row.id ? { ...r, needs: undefined, needsNames: undefined } : r));
                            return {
                              ...s,
                              side: {
                                ...s.side,
                                needs: s.side.needs?.filter((r) => r.id !== row.id || r.at === "me").map((r) => (r.id === row.id ? { ...r, needs: undefined, needsNames: undefined, asked: undefined } : r)),
                                favs: drop(s.side.favs),
                                done: drop(s.side.done),
                                running: drop(s.side.running),
                              },
                            };
                          }),
                        }));
                        hubAsk({ op: "done", server: srv.url, id: row.id });
                      }}
                    >
                      <Check size={15} className="text-ink-3" />
                      <span>{w("标为已完成")}</span>
                    </Menu.Item>
                  )}
                  {(menuAt.entry.row.unread ?? 0) > 0 && (
                    <Menu.Item
                      className={MENU_ITEM}
                      onClick={() => {
                        const { srv, row } = menuAt.entry;
                        setMenuAt(null);
                        hubAsk({ op: "read", server: srv.url, id: row.id });
                      }}
                    >
                      <CheckCheck size={15} className="text-ink-3" />
                      <span>{w("标为已读")}</span>
                    </Menu.Item>
                  )}
                  {menuAt.kind === "favorites" && (
                    <Menu.Item
                      className={cn(MENU_ITEM, "text-err")}
                      onClick={() => {
                        const { srv, row } = menuAt.entry;
                        setMenuAt(null);
                        hubAsk({ op: "drop", server: srv.url, id: row.id });
                      }}
                    >
                      <BookmarkMinus size={15} className="text-err" />
                      <span>{w("取消收藏")}</span>
                    </Menu.Item>
                  )}
                </>
              )}
            </Menu.Popup>
          </Menu.Positioner>
        </MenuPortal>
      </Menu.Root>
    </div>
  );
}
