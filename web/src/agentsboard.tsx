import { Dialog } from "@base-ui/react/dialog";
import { ChevronRight, Hash, Search } from "lucide-react";
import { useEffect, useId, useMemo, useRef, useState, type ReactNode } from "react";
import { api } from "./api/client";
import { useQuery } from "./api/query";
import type { ManagedAgent, Me } from "./api/types.gen";
import { affectedAgents, agentGroups, agentSections, chunkAgents, dateOf, olderFromGroup, olderFromRow, olderPickedSet, pickRange, timeOf, toggleBatch, WORKING } from "./agentslist";
import { managedQ } from "./agentsopen";
import { AgentFace } from "./chat/channel/members";
import { Marked } from "./colors";
import { useNode } from "./nodebadge";
import { t, useLang } from "./i18n";
import { AgentBatchActions, setCapsuleBatch, useCapsuleMounted, type CapsuleBatch } from "./mobilecapsule";
import { change } from "./pending";
import { openChat } from "./route";
import { getCarried, useCarried, useList } from "./store";
import { errText, toast } from "./toast";
import { agentName, cn, PHONE, statusText, useMedia, useMinute } from "./ui";
import { agentID } from "./who";
import { useViewport, virtualRows } from "./virtual";

const rowHeight = 74;
const headHeight = 36;
const headHeightTouch = 44;
const key = "g-press h-10 shrink-0 rounded-lg px-3 text-[15px] font-medium text-ink-2 hover:text-ink pointer-coarse:h-11";
const check = "size-4 shrink-0 cursor-pointer accent-ink focus-visible:outline-2 focus-visible:outline-offset-2 pointer-coarse:size-5";
const microKey = "g-press min-h-7 shrink-0 rounded-md px-2 text-xs font-normal text-ink-3 hover:g-picked hover:text-ink pointer-coarse:min-h-11";

function heading(k: string) {
  switch (k) {
    case "working": return t("managed.working");
    case "today": return t("channel.mark.today");
    case "yesterday": return t("channel.mark.yesterday");
    case "undated": return t("managed.undated");
    default: return k;
  }
}

function AgentLine({ row, index, total, group, today, selected, olderPicked, picking, phone, busy, pick, pickOlder, visit, focus }: {
  row: ManagedAgent; index: number; total: number; group: string; today: string; selected: boolean; olderPicked: boolean; picking: boolean;
  phone: boolean; busy: boolean; focus: () => void;
  pick: (range: boolean) => void; pickOlder: () => void; visit: (id: string) => void;
}) {
  const box = useId();
  const date = new Date(row.updatedAt);
  const day = dateOf(date);
  const showTime = group === "today" || group === "yesterday" || (group === "working" && day === today);
  const kind = agentName(row.agent);
  const node = useNode({ node: row.node });
  const detail = [...new Set([kind, row.model, node?.name].filter((x) => x && x !== row.name))].join("  ");
  const member = agentID({ session: row.id });
  const pickingByRow = phone && picking;
  return (
    <li aria-posinset={index + 1} aria-setsize={total} onFocus={focus}
      style={{ height: rowHeight, top: index * rowHeight }}
      className={cn("absolute inset-x-0 flex items-center gap-3 rounded-xl pr-2 text-[15px]", !picking && "pl-2", selected && "g-picked-row")}>
      {picking && (
        <label className={cn("grid size-11 shrink-0 cursor-pointer place-items-center", pickingByRow && "after:absolute after:inset-0 after:z-1")}>
          <input type="checkbox" id={box} className={check} checked={selected}
            aria-label={t("managed.select", { name: row.name }) + " " + row.id.slice(0, 8)}
            onChange={(e) => pick((e.nativeEvent as MouseEvent).shiftKey)} />
        </label>
      )}
      <AgentFace size={36} channel={row.in?.[0]?.id ?? ""} may={false}
        a={{ session: row.id, member, agent: row.agent, status: row.status, nick: row.name, name: row.model || kind, on: [], avatar: row.avatar ?? "", node: row.node }} />
      <div className="flex min-w-0 flex-1 flex-col justify-center gap-0.5">
        <label htmlFor={picking ? box : undefined} className={cn("flex h-7 min-w-0 items-center gap-3", picking && "cursor-pointer select-none")}>
          <span className="no-bar flex min-w-0 flex-1 items-baseline gap-2 overflow-x-auto whitespace-nowrap">
            <Marked color={row.color} className="shrink-0 font-medium">{row.name}</Marked>
            <span className="text-xs whitespace-pre text-ink-3">{detail}</span>
          </span>
          {!row.archived && WORKING.has(row.status) && <span className="hidden shrink-0 text-xs text-ink-3 @lg:inline">{statusText(row.status)}</span>}
          {row.updatedAt > 0 && <time dateTime={date.toISOString()} title={day + " " + timeOf(date)} className="shrink-0 text-xs text-ink-3 tabular-nums">{showTime ? timeOf(date) : day}</time>}
        </label>
        {!!row.in?.length && (
          <div className="no-bar -ml-1 flex h-8 items-center gap-2 overflow-x-auto text-[13px] whitespace-nowrap text-ink-2">
            {row.in.map((ch) => (
              <button key={ch.id} type="button" disabled={pickingByRow} onClick={() => visit(ch.id)} className="g-press flex h-full shrink-0 items-center gap-0.5 rounded-md px-1 hover:g-picked hover:text-ink">
                <Hash size={13} aria-hidden />{ch.name || t("managed.unnamed")}
              </button>
            ))}
          </div>
        )}
      </div>
      {picking && group !== "working" && (
        <button
          type="button"
          disabled={busy}
          aria-pressed={olderPicked}
          aria-label={`${t("managed.pickOlder")} ${row.name}`}
          onClick={(e) => { e.stopPropagation(); pickOlder(); }}
          className={cn(microKey, "relative z-2", olderPicked && "g-picked text-ink")}
        >
          {t("managed.pickOlder")}
        </button>
      )}
    </li>
  );
}

export function AgentsBoard({ me, close, embedded = false, header }: { me: Me; close: () => void; embedded?: boolean; header?: (multiBtn: ReactNode) => ReactNode }) {
  useLang();
  const phone = useMedia(PHONE);
  const coarse = useMedia("(pointer: coarse)");
  const now = useMinute();
  const today = dateOf(new Date(now));
  const [archived, setArchived] = useState(false);
  const [search, setSearch] = useState("");
  const [multi, setMulti] = useState(false);
  const [picked, setPicked] = useState<Set<string>>(new Set());
  const [folded, setFolded] = useState<Set<string>>(new Set());
  const anchor = useRef<string | undefined>(undefined);
  const [busy, setBusy] = useState(false);
  const [progress, setProgress] = useState<{ done: number; total: number } | undefined>(undefined);
  const { box, view, reset: scrollTop } = useViewport();
  const [focused, setFocused] = useState("");
  const q = managedQ(me);
  const { data = [], refetch } = useQuery(q);
  const changes = useCarried<number>("channels");
  const seen = useRef(changes);
  useEffect(() => {
    if (seen.current === changes || busy) return;
    seen.current = changes;
    void refetch();
  }, [changes, busy, refetch]);
  // Only enrich rows returned for this login. The sidebar has a different audience.
  const list = useList();
  const rows = useMemo(() => {
    const by = new Map(list?.map((s) => [s.id, s]));
    return data.map((a) => {
      const live = by.get(a.id);
      return live ? { ...a, updatedAt: live.updatedAt, status: live.status, color: live.color } : a;
    });
  }, [data, list]);
  const head = coarse ? headHeightTouch : headHeight;
  const groups = useMemo(() => agentGroups(rows, archived, search, new Date(now)), [rows, archived, search, now]);
  const order = useMemo(() => groups.flatMap((g) => g.rows.map((a) => a.id)), [groups]);
  const sections = useMemo(() => agentSections(groups, folded, head, rowHeight), [groups, folded, head]);
  const selected = useMemo(() => order.filter((id) => picked.has(id)), [order, picked]);
  const olderPicked = useMemo(() => olderPickedSet(groups, picked), [groups, picked]);
  const affected = useMemo(() => selected.length ? affectedAgents(rows, new Set(selected), archived) : [], [rows, selected, archived]);
  const channels = new Set(affected.flatMap((a) => a.in?.map((c) => c.id) ?? []));
  const selecting = !phone || multi;
  const reset = () => {
    setPicked(new Set());
    anchor.current = undefined;
  };
  const cancel = () => { reset(); setMulti(false); };
  const pick = (id: string, range: boolean) => {
    if (busy) return;
    setPicked(pickRange(order, picked, id, range ? anchor.current : undefined));
    if (!range || !anchor.current) anchor.current = id;
  };
  const pickBatch = (ids: string[]) => {
    if (busy || !ids.length) return;
    setPicked((prev) => toggleBatch(prev, ids));
    anchor.current = undefined;
  };
  const toggleFold = (groupKey: string) => {
    setFolded((prev) => {
      const next = new Set(prev);
      if (next.has(groupKey)) next.delete(groupKey);
      else next.add(groupKey);
      return next;
    });
  };

  async function apply() {
    if (busy || !selected.length) return;
    setBusy(true);
    const ids = affected.map((a) => a.id);
    const chunks = chunkAgents(selected, rows);
    const total = selected.length;
    setProgress({ done: 0, total });
    try {
      await change(ids, { archived: !archived }, async () => {
        let done = 0;
        for (const chunk of chunks) {
          await api.archiveAgents(chunk, !archived);
          done += chunk.length;
          setProgress({ done, total });
        }
      });
      cancel();
    } catch (error) {
      toast(t("err.action"), { error: true, description: errText(error) });
    } finally {
      seen.current = getCarried<number>("channels");
      await refetch();
      setProgress(undefined);
      setBusy(false);
    }
  }
  const visit = (id: string) => { close(); openChat(id); };
  const capsuleMounted = useCapsuleMounted();
  const capsuleTakeover = phone && capsuleMounted;
  const selectionKey = selected.join("\n");

  const batchFns = useRef({ apply: () => {}, cancel: () => {} });
  batchFns.current = {
    apply: () => void apply(),
    cancel: reset,
  };

  const batch: CapsuleBatch = useMemo(() => ({
    selectionKey,
    picked: selected.length,
    affected: affected.length,
    channels: channels.size,
    archived,
    busy,
    progress,
    cancel: () => batchFns.current.cancel(),
    apply: () => batchFns.current.apply(),
  }), [selectionKey, selected.length, affected.length, channels.size, archived, busy, progress]);

  useEffect(() => {
    setCapsuleBatch(capsuleTakeover && selected.length > 0 ? batch : null);
  }, [capsuleTakeover, selected.length, batch]);

  useEffect(() => () => setCapsuleBatch(null), []);

  const multiBtn = phone ? (
    <button type="button" disabled={busy} className={key} onClick={multi ? cancel : () => setMulti(true)}>
      {multi ? t("me.cancel") : t("msg.pick")}
    </button>
  ) : null;

  return (
    <div className={cn("flex min-h-0 flex-1 flex-col", embedded ? "" : phone ? "px-4 pt-3" : "px-9 pt-7")}>
      {embedded ? (
        header ? header(multiBtn) : (
          <div className="flex shrink-0 items-center gap-3">
            <h2 className="mr-auto text-[18px] leading-8 font-semibold tracking-tight">{t("managed.title")}</h2>
            {multiBtn}
          </div>
        )
      ) : (
        <div className="flex shrink-0 items-center gap-3 pr-10 pointer-coarse:pr-11">
          <Dialog.Title className="mr-auto text-[22px] leading-9 font-semibold tracking-tight">{t("managed.title")}</Dialog.Title>
          {multiBtn}
        </div>
      )}
      <div className={cn("flex shrink-0 gap-2 pt-3 pb-2", phone ? "flex-col" : "items-center justify-between")}>
        <div className="flex items-center gap-1">
          {[false, true].map((isArchive) => (
            <button type="button" key={Number(isArchive)} aria-pressed={archived === isArchive} disabled={busy}
              className={cn(key, archived === isArchive && "g-picked text-ink")}
              onClick={() => { if (isArchive !== archived) { cancel(); setFolded(new Set()); setArchived(isArchive); scrollTop(); } }}>
              {t(isArchive ? "managed.archived" : "managed.active")}
            </button>
          ))}
        </div>
        <label className="g-field flex h-10 min-w-0 items-center gap-2 rounded-lg px-3 text-ink-3 pointer-coarse:h-11">
          <Search size={17} aria-hidden />
          <input type="search" aria-label={t("managed.find")} placeholder={t("managed.find")} value={search} disabled={busy}
            onChange={(e) => { reset(); setSearch(e.target.value); scrollTop(); }}
            className="min-w-0 flex-1 bg-transparent text-[15px] text-ink outline-none placeholder:text-ink-3" />
        </label>
      </div>
      <div ref={box} className="no-bar relative min-h-0 flex-1 overflow-y-auto overscroll-contain px-1 [overflow-anchor:none]">
        {!groups.length && <p className="py-10 text-center text-ink-3">{t(search ? "managed.noMatch" : "managed.empty")}</p>}
        {sections.map((g) => {
          const at = view.top - g.top;
          const keep = focused ? g.rows.findIndex((a) => a.id === focused) : -1;
          const { indices } = g.folded ? { indices: [] as number[] } : virtualRows(g.rows.length, Math.floor(at / rowHeight), Math.ceil((at + view.height) / rowHeight), keep < 0 ? [] : [keep]);
          const groupIds = g.rows.map((a) => a.id);
          const groupAll = groupIds.length > 0 && groupIds.every((id) => picked.has(id));
          const olderAll = g.key !== "working" && g.rows.length > 0 && olderPicked.has(g.rows[0]!.id);
          return (
            <section key={g.key} data-agent-group={g.key}>
              <div style={{ height: head }} className="sticky top-0 z-10 flex items-center gap-1 bg-paper text-sm font-medium text-ink-2">
                <h3 className="m-0 flex min-w-0 flex-1">
                  <button
                    type="button"
                    aria-expanded={!g.folded}
                    onClick={() => toggleFold(g.key)}
                    className="g-press flex min-h-7 min-w-0 flex-1 items-center gap-1.5 rounded-md px-1 text-left hover:text-ink pointer-coarse:min-h-11"
                  >
                    <ChevronRight size={14} aria-hidden className={cn("shrink-0 text-ink-3 transition-transform duration-(--dur-1)", !g.folded && "rotate-90")} />
                    <span>{heading(g.key)}</span>
                    <span className="shrink-0 text-xs font-normal text-ink-3 tabular-nums">{g.rows.length}</span>
                  </button>
                </h3>
                {selecting && (
                  <div className="flex shrink-0 items-center gap-1">
                    <button
                      type="button"
                      disabled={busy}
                      aria-pressed={groupAll}
                      aria-label={`${t("managed.pickGroup")} ${heading(g.key)}`}
                      onClick={() => pickBatch(groupIds)}
                      className={cn(microKey, groupAll && "g-picked text-ink")}
                    >
                      {t("managed.pickGroup")}
                    </button>
                    {g.key !== "working" && (
                      <button
                        type="button"
                        disabled={busy}
                        aria-pressed={olderAll}
                        aria-label={`${t("managed.pickOlder")} ${heading(g.key)}`}
                        onClick={() => pickBatch(olderFromGroup(groups, g.key))}
                        className={cn(microKey, olderAll && "g-picked text-ink")}
                      >
                        {t("managed.pickOlder")}
                      </button>
                    )}
                  </div>
                )}
              </div>
              {!g.folded && (
                <ul role="list" className="relative" style={{ height: g.height }}>
                  {indices.map((index) => {
                    const a = g.rows[index]!;
                    return <AgentLine key={a.id} row={a} index={index} total={g.rows.length} group={g.key} today={today}
                      selected={picked.has(a.id)} olderPicked={g.key !== "working" && olderPicked.has(a.id)} picking={selecting} phone={phone} busy={busy}
                      pick={(range) => pick(a.id, range)} pickOlder={() => pickBatch(olderFromRow(groups, a.id))} visit={visit} focus={() => setFocused(a.id)} />;
                  })}
                </ul>
              )}
            </section>
          );
        })}
      </div>
      {selected.length > 0 && !capsuleTakeover && <AgentBatchActions batch={batch} phone={phone} />}
    </div>
  );
}
