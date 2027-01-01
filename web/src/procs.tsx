// Non-modal top-anchored Managed Containers panel (prochost + procmon), mirroring CUScreenOverlay's
// non-blocking geometry so users can keep switching channels and chatting.
// One panel and one card on every screen: the machine once at the top, then the containers; a card
// opens its workbench (SSE live console + stdin bar, startup/env/secrets config, files, terminal).
import { useQueryClient } from "@tanstack/react-query";
import {
  ArrowLeft,
  ArrowUpRight,
  ChevronDown,
  ChevronRight,
  CornerDownLeft,
  FolderOpen,
  GripVertical,
  Lock,
  Pin,
  Play,
  Plus,
  RefreshCw,
  RotateCw,
  Search,
  SendHorizontal,
  Square,
  Trash2,
  X,
} from "lucide-react";
import { useDeferredValue, useEffect, useId, useMemo, useRef, useState, type DragEvent, type FormEvent, type ReactNode } from "react";
import { api } from "./api/client";
import { useQuery } from "./api/query";
import type { Agent, ManagedProc, ProcDetectedStart, ProcHost, ProcSample } from "./api/types.gen";
import { Face } from "./chat/channel/face";
import { openStage } from "./chat/channel/stagestate";
import { webpagesQ } from "./chat/channel/webpages";
import { PROC_DRAG, procLink } from "./chat/refs";
import { Choose, type ChooseOption } from "./choose";
import { t, useLang } from "./i18n";
import { useMoves } from "./motion";
import { createAt } from "./places";
import { closeProcs, consumeProcFocus, handProcToChat, procsQ, setProcDragging, useProcFocus, useProcsOpen } from "./procsopen";
import { agentIdle, procDot, procLabel } from "./procstate";
import { openChat, useRoute } from "./route";
import { errText, toast } from "./toast";
import { openTermAt } from "./tty/open";
import { agentName, cn, IconKey, IrMark, keep, kept, MonitorCodeIcon, PHONE, TerminalIcon, Tip, useMedia } from "./ui";

function formatBytes(n?: number): string {
  if (!n || n <= 0) return "0 B";
  if (n < 1024) return `${n} B`;
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(n < 10 * 1024 ? 1 : 0)} KB`;
  if (n < 1024 * 1024 * 1024) return `${(n / (1024 * 1024)).toFixed(n < 100 * 1024 * 1024 ? 1 : 0)} MB`;
  return `${(n / (1024 * 1024 * 1024)).toFixed(2)} GB`;
}

function formatCPU(v?: number): string {
  if (!v || v <= 0.05) return "0%";
  return `${v.toFixed(v >= 10 ? 0 : 1)}%`;
}

function formatUptime(startedAt?: number): string {
  if (!startedAt || startedAt <= 0) return "";
  const sec = Math.max(0, Math.floor((Date.now() - startedAt) / 1000));
  if (sec < 60) return `${sec}s`;
  const min = Math.floor(sec / 60);
  if (min < 60) return `${min}m`;
  const hr = Math.floor(min / 60);
  const remMin = min % 60;
  if (hr < 24) return remMin ? `${hr}h ${remMin}m` : `${hr}h`;
  const days = Math.floor(hr / 24);
  const remHr = hr % 24;
  return remHr ? `${days}d ${remHr}h` : `${days}d`;
}

/** Splits a shell-style command line into argv tokens (respects single/double quotes). */
export function parseArgv(line: string): string[] {
  const out: string[] = [];
  let cur = "";
  let quote: "'" | '"' | "" = "";
  let has = false;
  for (let i = 0; i < line.length; i++) {
    const ch = line[i]!;
    if (quote) {
      if (ch === quote) {
        quote = "";
      } else if (ch === "\\" && quote === '"' && i + 1 < line.length) {
        cur += line[++i]!;
      } else {
        cur += ch;
      }
      has = true;
      continue;
    }
    if (ch === "'" || ch === '"') {
      quote = ch;
      has = true;
      continue;
    }
    if (/\s/.test(ch)) {
      if (has) {
        out.push(cur);
        cur = "";
        has = false;
      }
      continue;
    }
    if (ch === "\\" && i + 1 < line.length) {
      cur += line[++i]!;
    } else {
      cur += ch;
    }
    has = true;
  }
  if (has) out.push(cur);
  return out;
}

function formatArgv(argv?: string[]): string {
  if (!argv || argv.length === 0) return "";
  return argv
    .map((a) => (/[\s"'\\]/.test(a) ? `"${a.replace(/(["\\])/g, "\\$1")}"` : a))
    .join(" ");
}

function parseEnvLines(raw: string): Record<string, string> {
  const out: Record<string, string> = {};
  for (const line of raw.split(/\r?\n/)) {
    const trimmed = line.trim();
    if (!trimmed || trimmed.startsWith("#")) continue;
    const eq = trimmed.indexOf("=");
    if (eq <= 0) continue;
    const k = trimmed.slice(0, eq).trim();
    const v = trimmed.slice(eq + 1);
    if (k) out[k] = v;
  }
  return out;
}

function formatEnvLines(env?: Record<string, string>): string {
  if (!env) return "";
  return Object.keys(env)
    .sort()
    .map((k) => `${k}=${env[k] ?? ""}`)
    .join("\n");
}

function parseSecretsList(raw: string): string[] {
  return raw
    .split(/[,\n]/)
    .map((s) => s.trim())
    .filter(Boolean);
}

function restartLabel(policy?: string): string {
  if (policy === "on-failure") return t("procs.restart.onFailure");
  if (policy === "always") return t("procs.restart.always");
  return "";
}

/** One measure of the machine: all in use, and within it what Iridium runs, on one bar. */
function Meter({ name, all, of, ours, part, most }: { name: string; all: string; of: string; ours: string; part: number; most: number }) {
  const pc = (v: number) => `${Math.min(100, Math.max(0, v * 100)).toFixed(1)}%`;
  return (
    <div className="flex min-w-0 flex-col gap-1.5 text-[11px] whitespace-nowrap text-ink-3 tabular-nums">
      <div className="flex items-baseline gap-2">
        <span>{name}</span>
        <span className="text-[13px] font-medium text-ink">{all}</span>
        <span className="-ml-1">/ {of}</span>
      </div>
      <div className="relative h-1.5 overflow-hidden rounded-full bg-[var(--edge)]">
        <span className="absolute inset-y-0 left-0 rounded-full bg-ink-4" style={{ width: pc(most) }} />
        <span className="absolute inset-y-0 left-0 rounded-full bg-[var(--wave-a)]" style={{ width: pc(Math.min(part, most)) }} />
      </div>
      <div className="flex items-center gap-1.5">
        <span aria-hidden className="size-1.5 rounded-full bg-[var(--wave-a)]" />
        <span>Iridium {ours}</span>
      </div>
    </div>
  );
}

/** The machine, said once: Iridium's share is a part of it, never a second total beside it. */
function Summary({ host, total, running, count, history, className }: { host: ProcHost; total: ProcSample; running: number; count: number; history?: ProcSample[]; className?: string }) {
  const cpu = host.cores * 100;
  return (
    <div className={cn("grid shrink-0 gap-x-3", className)}>
      <Meter name="CPU" all={formatCPU(host.cpuPercent)} of={`${cpu}%`} ours={formatCPU(total.cpuPercent)} part={total.cpuPercent / cpu} most={host.cpuPercent / cpu} />
      <Meter name={t("procs.memory")} all={formatBytes(host.memBytes)} of={formatBytes(host.memTotal)} ours={formatBytes(total.memBytes)} part={total.memBytes / host.memTotal} most={host.memBytes / host.memTotal} />
      <div className="flex min-w-0 items-end justify-between gap-3 text-[11px] phone:col-span-2 whitespace-nowrap text-ink-3 tabular-nums">
        <div className="flex h-full flex-col justify-between">
          <div className="flex items-baseline gap-2">
            <span>{t("procs.running")}</span>
            <span className="text-[13px] font-medium text-ink">{running}</span>
            <span className="-ml-1">/ {count}</span>
          </div>
          <div className="flex items-center gap-1.5">
            <span aria-hidden className="size-1.5 rounded-full bg-[var(--wave-a)]" />
            <span>Iridium CPU</span>
          </div>
        </div>
        <Curve series={history} width={150} height={40} />
      </div>
    </div>
  );
}

/** A key with a word, bare until pointed at. */
const TEXT_KEY =
  "g-press inline-flex h-7 shrink-0 items-center gap-1 rounded-md px-2 text-xs text-ink-2 whitespace-nowrap hover:g-picked hover:text-ink disabled:opacity-45";

type FilterKind = "all" | "service" | "agent" | "system";
type SortKind = "default" | "cpu" | "memory" | "uptime";
/** The order picked, kept on this device. */
const SORT_KEY = "ir.procsSort";
const sortKept = (): SortKind => {
  const v = kept(SORT_KEY);
  return v === "cpu" || v === "memory" || v === "uptime" ? v : "default";
};

/** What a process is sorted by, the most first; one not running is last. CPU is the mean of its
 *  last samples: the latest alone jumps at every one. */
function weight(p: ManagedProc, by: SortKind): number {
  if (p.state !== "running" && p.state !== "starting") return -1;
  if (by === "memory") return p.latest.memBytes;
  if (by === "uptime") return p.startedAt ? Date.now() - p.startedAt : 0;
  const last = p.history?.slice(-5) ?? [];
  return last.length ? last.reduce((n, x) => n + x.cpuPercent, 0) / last.length : p.latest.cpuPercent;
}

/** procs in the order picked. As their use changes they change places at most once in RESORT, and
 *  not while the pointer moves among them (held); a choice, or a process come or gone, at once. */
const RESORT = 8000;
function useSorted(procs: ManagedProc[], by: SortKind, held: () => boolean): ManagedProc[] {
  const was = useRef<{ of: string; at: number; ids: string[] }>({ of: "", at: 0, ids: [] });
  if (by === "default") {
    was.current.of = "";
    return procs;
  }
  const of = `${by}:${procs.map((p) => p.id).sort().join(",")}`;
  const now = performance.now();
  if (of !== was.current.of || (now - was.current.at > RESORT && !held())) {
    const w = new Map(procs.map((p) => [p.id, weight(p, by)]));
    was.current = { of, at: now, ids: [...procs].sort((a, b) => w.get(b.id)! - w.get(a.id)!).map((p) => p.id) };
  }
  const byID = new Map(procs.map((p) => [p.id, p]));
  return was.current.ids.map((id) => byID.get(id)!);
}

const isActiveProc = (p: ManagedProc) => p.state === "running" || p.state === "starting";

/** What a process is found by: its name, port, PID, agent and channels. */
const found = (p: ManagedProc, needle: string) =>
  [procName(p), p.port && `:${p.port}`, p.pid && `#${p.pid}`, p.agent && agentName(p.agent as Agent), ...(p.channels ?? []).map((c) => c.name)].some((x) => x && x.toLowerCase().includes(needle));

/** The cards, gliding as they change places. */
function ProcGrid({ procs, by, draw }: { procs: ManagedProc[]; by: SortKind; draw: (p: ManagedProc) => ReactNode }) {
  const ref = useRef<HTMLDivElement>(null);
  const moved = useRef(-Infinity);
  const sorted = useSorted(procs, by, () => performance.now() - moved.current < 3000);
  useMoves(ref, true)(sorted.map((p) => p.id).join(","));
  return (
    <div ref={ref} onPointerMove={() => void (moved.current = performance.now())} className="grid grid-cols-1 gap-3 sm:grid-cols-[repeat(auto-fill,minmax(290px,1fr))]">
      {sorted.map((p) => (
        <div key={p.id} data-flip={p.id} className="grid min-w-0 grid-cols-1">
          {draw(p)}
        </div>
      ))}
    </div>
  );
}

type PanelView = { kind: "grid" } | { kind: "create" } | { kind: "detail"; id: string; tab: "console" | "config" };

export default function ProcsWindow() {
  useLang();
  const open = useProcsOpen();
  const focusedID = useProcFocus();
  const phone = useMedia(PHONE);
  const route = useRoute();
  const currentChannel = route.name === "chat" ? route.id : "";
  const qc = useQueryClient();

  const [filter, setFilter] = useState<FilterKind>("all");
  const [sort, setSort] = useState(sortKept);
  const [query, setQuery] = useState("");
  const needle = useDeferredValue(query).trim().toLowerCase();
  const [view, setView] = useState<PanelView>({ kind: "grid" });
  const [showInactive, setShowInactive] = useState(false);
  const [busyID, setBusyID] = useState<string | null>(null);
  const panelRef = useRef<HTMLElement>(null);

  useEffect(() => {
    if (!open || !focusedID) return;
    const id = consumeProcFocus();
    if (id) setView({ kind: "detail", id, tab: "console" });
  }, [open, focusedID]);

  useEffect(() => {
    if (!open) {
      setProcDragging(null);
      setQuery("");
      setShowInactive(false);
    }
    return () => setProcDragging(null);
  }, [open]);

  const { data, isFetching } = useQuery({
    ...procsQ,
    enabled: open,
    placeholderData: (prev) => prev,
    refetchInterval: open ? 2000 : false,
  });

  useEffect(() => {
    if (!open) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape" && !e.defaultPrevented) {
        const tag = (e.target as HTMLElement | null)?.tagName;
        if (tag === "INPUT" || tag === "TEXTAREA" || tag === "SELECT") return;
        if (view.kind !== "grid") setView({ kind: "grid" });
        else closeProcs();
      }
    };
    const onPointerDown = (e: PointerEvent) => {
      if (e.pointerType === "mouse" && e.button !== 0) return;
      const target = e.target instanceof Element ? e.target : null;
      if (!target) return;
      if (panelRef.current?.contains(target)) return;
      if (target.closest("[data-procs-trigger], [data-overlay-keep], [role='listbox'], [role='dialog'], [role='alertdialog']")) return;
      closeProcs();
    };
    window.addEventListener("keydown", onKey);
    document.addEventListener("pointerdown", onPointerDown, true);
    return () => {
      window.removeEventListener("keydown", onKey);
      document.removeEventListener("pointerdown", onPointerDown, true);
    };
  }, [open, view.kind]);

  const procs = data?.procs ?? [];
  const services = useMemo(() => procs.filter((p) => p.kind === "service"), [procs]);
  const agents = useMemo(() => procs.filter((p) => p.kind === "agent"), [procs]);
  const system = useMemo(() => procs.filter((p) => p.kind === "self" || p.kind === "tunnel"), [procs]);
  const idleAgents = useMemo(() => agents.filter(agentIdle).length, [agents]);
  const cleanableServices = useMemo(
    () => services.filter((p) => p.canManage && !p.persistent && !isActiveProc(p)).length,
    [services],
  );

  const visibleProcs = useMemo(() => {
    switch (filter) {
      case "service":
        return services;
      case "agent":
        return agents;
      case "system":
        return system;
      default:
        // System (Iridium first) -> Services -> Agents
        return [...system, ...services, ...agents];
    }
  }, [filter, system, services, agents]);
  const shown = needle ? visibleProcs.filter((p) => found(p, needle)) : visibleProcs;
  const activeShown = useMemo(() => shown.filter(isActiveProc), [shown]);
  const inactiveShown = useMemo(
    () =>
      shown
        .filter((p) => !isActiveProc(p))
        .sort((a, b) => {
          const rank = (p: ManagedProc) => (p.state === "failed" ? 0 : p.persistent ? 1 : 2);
          return rank(a) - rank(b);
        }),
    [shown],
  );
  const failedInactive = useMemo(() => inactiveShown.filter((p) => p.state === "failed").length, [inactiveShown]);
  const inactiveOpen = showInactive || Boolean(needle) || activeShown.length === 0;

  const refresh = () => void qc.invalidateQueries({ queryKey: ["procs"] });

  const runAction = async (id: string, fn: () => Promise<unknown>) => {
    setBusyID(id);
    try {
      await fn();
      await qc.invalidateQueries({ queryKey: ["procs"] });
    } catch (e) {
      toast(t("err.action"), { error: true, description: errText(e) });
    } finally {
      setBusyID(null);
    }
  };

  const onStopIdle = async () => {
    setBusyID("__clear__");
    try {
      const res = await api.stopIdleAgents();
      toast(t("procs.stoppedAgents", { n: res.stopped }));
      await qc.invalidateQueries({ queryKey: ["procs"] });
    } catch (e) {
      toast(t("err.action"), { error: true, description: errText(e) });
    } finally {
      setBusyID(null);
    }
  };

  const onClearTemp = async () => {
    setBusyID("__clear_services__");
    try {
      const res = await api.clearTempServices();
      toast(t("procs.clearedServices", { n: res.removed }));
      await qc.invalidateQueries({ queryKey: ["procs"] });
    } catch (e) {
      toast(t("err.action"), { error: true, description: errText(e) });
    } finally {
      setBusyID(null);
    }
  };

  const openServiceWeb = async (p: ManagedProc) => {
    if (!p.port) return;
    if (!currentChannel) {
      window.open(`http://127.0.0.1:${p.port}/`, "_blank", "noopener,noreferrer");
      return;
    }
    setBusyID(p.id);
    const id = `wp-${p.id.toLowerCase().replace(/[^a-z0-9_-]/g, "-")}`;
    try {
      // Put up once: again, it would be a new page to everyone who has it open.
      if (!(await qc.fetchQuery(webpagesQ(currentChannel))).pages.some((x) => x.id === id)) {
        await api.upsertWebPage({
          id,
          channel: currentChannel,
          title: p.name || p.id,
          kind: "service",
          proc_id: p.id,
          port: p.port,
        });
        await qc.invalidateQueries({ queryKey: ["webpages", currentChannel] });
      }
      closeProcs();
      openStage(currentChannel, id);
    } catch (e) {
      toast(t("err.action"), { error: true, description: errText(e) });
    } finally {
      setBusyID(null);
    }
  };

  const handToChat = (p: ManagedProc) => {
    const label = p.kind === "tunnel" ? t("procs.tunnel") : p.name;
    if (handProcToChat({ id: p.id, name: label })) {
      toast(t("procs.sentToChat"));
    }
  };

  if (!open) return null;

  const selectedProc = view.kind === "detail" ? procs.find((p) => p.id === view.id) : undefined;
  const total = data?.total;
  const runningCount = procs.filter((p) => p.state === "running" || p.state === "starting").length;

  return (
    <>
      {phone && (
        <div
          aria-hidden
          onClick={closeProcs}
          className="fixed inset-0 z-47 bg-[oklch(0_0_0/0.25)] dark:bg-[oklch(0_0_0/0.5)]"
        />
      )}
      <aside
        ref={panelRef}
        data-tint-surface=""
        data-procs-panel=""
        aria-label={t("procs.title")}
        className={cn(
          // Over the settings (z-46) and the phone's dock (z-45), under the menus and dialogs (z-50).
          "g-fade fixed z-48 flex flex-col overflow-hidden bg-paper shadow-[0_0_0_0.5px_var(--edge),var(--shadow-float)] [contain:layout_style] outline-none",
          phone
            ? "inset-x-3 top-[calc(env(safe-area-inset-top)+0.75rem)] bottom-[calc(env(safe-area-inset-bottom)+0.75rem)] rounded-2xl"
            : "top-12 left-3 h-[74dvh] min-h-72 w-[min(68rem,80vw)] min-w-80 max-w-[calc(100vw-24px)] rounded-2xl",
        )}
      >
        {view.kind === "detail" && selectedProc ? (
          <InstanceWorkbench
            key={selectedProc.id}
            p={selectedProc}
            tab={view.tab}
            onTab={(tab) => setView({ kind: "detail", id: selectedProc.id, tab })}
            onBack={() => setView({ kind: "grid" })}
            busy={busyID === selectedProc.id}
            onStart={() => void runAction(selectedProc.id, () => api.startProc(selectedProc.id))}
            onStop={() => void runAction(selectedProc.id, () => api.stopProc(selectedProc.id))}
            onRestart={() => void runAction(selectedProc.id, () => api.restartProc(selectedProc.id))}
            onDelete={() =>
              void runAction(selectedProc.id, async () => {
                await api.deleteProc(selectedProc.id);
                setView({ kind: "grid" });
              })
            }
            onOpenWeb={selectedProc.web && (selectedProc.kind !== "service" || selectedProc.canManage) ? () => void openServiceWeb(selectedProc) : undefined}
            onHandToChat={currentChannel && (selectedProc.kind !== "service" || selectedProc.canManage) ? () => handToChat(selectedProc) : undefined}
            onSaved={refresh}
          />
        ) : view.kind === "create" ? (
          <CreateContainerView
            currentChannel={currentChannel}
            onBack={() => setView({ kind: "grid" })}
            onCreated={(created) => {
              refresh();
              setView({ kind: "detail", id: created.id, tab: "console" });
            }}
          />
        ) : (
          <>
            {/* Overview Header */}
              <div className="flex shrink-0 items-center gap-3 px-4 pt-3 pb-1">
                <span className="shrink-0 text-sm font-semibold text-ink whitespace-nowrap">{t("procs.title")}</span>
                <div className="ml-auto flex shrink-0 items-center gap-1">
                  {cleanableServices > 0 && (
                    <button type="button" disabled={busyID !== null} onClick={() => void onClearTemp()} className={TEXT_KEY}>
                      <span>{phone ? t("procs.clearTempShort") : t("procs.clearTemp")}</span>
                      <span className="text-ink-3 tabular-nums">{cleanableServices}</span>
                    </button>
                  )}
                  {idleAgents > 0 && (
                    <button type="button" disabled={busyID !== null} onClick={() => void onStopIdle()} className={TEXT_KEY}>
                      <span>{phone ? t("procs.stopIdleShort") : t("procs.stopIdle")}</span>
                      <span className="text-ink-3 tabular-nums">{idleAgents}</span>
                    </button>
                  )}
                  <button type="button" onClick={() => setView({ kind: "create" })} className={TEXT_KEY}>
                    <Plus size={14} aria-hidden="true" />
                    <span>{phone ? t("procs.newShort") : t("procs.new")}</span>
                  </button>
                  <IconKey label={t("procs.refresh")} onClick={refresh} className="size-7">
                    <RefreshCw size={13} className={cn(isFetching && "animate-spin")} />
                  </IconKey>
                  <IconKey label={t("nav.close")} onClick={closeProcs} className="size-7">
                    <X size={14} />
                  </IconKey>
                </div>
              </div>

            {data?.host && total && (
              <Summary
                host={data.host}
                total={total}
                running={runningCount}
                count={procs.length}
                history={data.history}
                className={cn("px-3.5 pt-2 pb-3 [&>*]:px-4", phone ? "grid-cols-2 gap-y-4" : "grid-cols-3")}
              />
            )}

            {/* Filter Strip */}
            <div
              className={cn(
                "flex shrink-0 flex-wrap items-center justify-between gap-2 px-3.5",
                phone ? "pt-0.5 pb-2" : "pt-1 pb-1",
              )}
            >
              <div
                className="no-bar -m-1 flex items-center gap-1 overflow-x-auto p-1"
              >
                {(
                  [
                    { id: "all", label: t("procs.all"), count: procs.length },
                    { id: "service", label: t("procs.services"), count: services.length },
                    { id: "agent", label: t("procs.agents"), count: agents.length },
                    { id: "system", label: t("procs.system"), count: system.length },
                  ] as const
                ).map((item) => (
                  <button
                    key={item.id}
                    type="button"
                    onClick={() => setFilter(item.id)}
                    className={cn(
                      "g-press flex h-7 shrink-0 items-center gap-1 rounded-md px-2.5 text-xs whitespace-nowrap transition-colors",
                      filter === item.id ? "g-picked font-medium text-ink" : "text-ink-2 hover:text-ink",
                    )}
                  >
                    <span>{item.label}</span>
                    <span className="text-[11px] text-ink-3 tabular-nums">{item.count}</span>
                  </button>
                ))}
              </div>
              <div className={cn("flex min-w-0 items-center gap-1", phone && "w-full")}>
                <label className={cn("g-field flex h-7 min-w-0 items-center gap-1.5 rounded-md px-2 text-ink-3 pointer-coarse:h-9", phone ? "flex-1" : "w-44")}>
                  <Search size={13} aria-hidden className="shrink-0" />
                  <input
                    type="text"
                    value={query}
                    onChange={(e) => setQuery(e.target.value)}
                    onKeyDown={(e) => {
                      if (e.key !== "Escape") return;
                      if (query) setQuery("");
                      else e.currentTarget.blur();
                    }}
                    placeholder={t("procs.find")}
                    aria-label={t("procs.find")}
                    autoCapitalize="none"
                    autoCorrect="off"
                    spellCheck={false}
                    className="no-ring min-w-0 flex-1 bg-transparent text-xs text-ink outline-none placeholder:text-ink-3 pointer-coarse:text-base"
                  />
                </label>
                <Choose
                  value={sort}
                  label={t("procs.sort")}
                  className="h-7 shrink-0 text-xs text-ink-2 pointer-coarse:h-9"
                  onChange={(v) => {
                    setSort(v as SortKind);
                    keep(SORT_KEY, v === "default" ? null : v);
                  }}
                  options={[
                    { value: "default", label: t("procs.sort.default") },
                    { value: "cpu", label: "CPU" },
                    { value: "memory", label: t("procs.memory") },
                    { value: "uptime", label: t("procs.uptime") },
                  ]}
                />
              </div>
            </div>

            {/* Container List / Card Grid */}
            <div className={"no-bar min-h-0 flex-1 overflow-y-auto overscroll-contain px-3.5 pt-1.5 pb-3.5"}>
              {shown.length === 0 ? (
                <p className="m-0 py-14 text-center text-sm text-ink-4">{needle ? t("managed.noMatch") : t("procs.empty")}</p>
              ) : (
                (() => {
                  const drawCard = (p: ManagedProc) => {
                    const canManage = p.kind !== "service" || p.canManage;
                    return (
                      <ContainerCard
                        p={p}
                        busy={busyID === p.id}
                        onInspect={() => setView({ kind: "detail", id: p.id, tab: "console" })}
                        onStart={p.kind === "service" && canManage ? () => void runAction(p.id, () => api.startProc(p.id)) : undefined}
                        onStop={(p.kind === "service" && canManage) || p.kind === "agent" ? () => void runAction(p.id, () => api.stopProc(p.id)) : undefined}
                        onRestart={p.kind === "service" && canManage ? () => void runAction(p.id, () => api.restartProc(p.id)) : undefined}
                        onTogglePersistent={
                          p.kind === "service" && canManage
                            ? () => void runAction(p.id, () => api.patchProc(p.id, { persistent: !p.persistent }))
                            : undefined
                        }
                        onDelete={
                          p.kind === "service" && canManage && !isActiveProc(p)
                            ? () => void runAction(p.id, () => api.deleteProc(p.id))
                            : undefined
                        }
                        onOpenWeb={p.kind === "service" && canManage && p.web ? () => void openServiceWeb(p) : undefined}
                        onHandToChat={currentChannel && canManage ? () => handToChat(p) : undefined}
                        onOpenChannel={(chID) => {
                          closeProcs();
                          openChat(chID);
                        }}
                      />
                    );
                  };
                  return (
                    <div className="flex flex-col gap-3">
                      {activeShown.length > 0 && <ProcGrid procs={activeShown} by={sort} draw={drawCard} />}
                      {inactiveShown.length > 0 && (
                        <div data-procs-inactive="" className="flex flex-col gap-2">
                          <button
                            type="button"
                            aria-expanded={inactiveOpen}
                            onClick={() => setShowInactive((v) => !v)}
                            className="g-press flex h-7 w-fit items-center gap-1.5 rounded-md px-2 text-xs text-ink-3 hover:g-picked hover:text-ink"
                          >
                            {inactiveOpen ? <ChevronDown size={13} aria-hidden /> : <ChevronRight size={13} aria-hidden />}
                            <span>{t("procs.inactive")}</span>
                            <span className="tabular-nums">{inactiveShown.length}</span>
                            {failedInactive > 0 && (
                              <span className="ml-1 inline-flex items-center gap-1 text-err tabular-nums">
                                <span aria-hidden className="size-1.5 rounded-full bg-err" />
                                <span>
                                  {t("procs.failed")} {failedInactive}
                                </span>
                              </span>
                            )}
                          </button>
                          {inactiveOpen && <ProcGrid procs={inactiveShown} by="default" draw={drawCard} />}
                        </div>
                      )}
                    </div>
                  );
                })()
              )}
            </div>
          </>
        )}
      </aside>
    </>
  );
}

/** What a process is, bare on the card. */
function ProcIcon({ p }: { p: ManagedProc }) {
  return (
    <span className="grid size-7 shrink-0 place-items-center text-ink-2">
      {p.kind === "self" ? (
        <IrMark size={22} className="text-ink" />
      ) : p.kind === "agent" && p.session ? (
        <Face id={p.session} agent={(p.agent as Agent) || "claude"} size={28} />
      ) : p.web ? (
        <MonitorCodeIcon size={19} />
      ) : (
        <TerminalIcon size={19} />
      )}
    </span>
  );
}

const procName = (p: ManagedProc) => (p.kind === "tunnel" ? t("procs.tunnel") : p.name);

/** The state in a word, its lamp before it. */
function ProcState({ p }: { p: ManagedProc }) {
  const bad = p.state === "failed";
  const wait = p.state === "starting" || p.healthState === "unhealthy";
  return (
    <span className={cn("flex shrink-0 items-center gap-1.5 text-[11px] whitespace-nowrap", bad ? "text-err" : wait ? "text-need" : "text-ink-3")}>
      <span aria-hidden className={cn("size-1.5 rounded-full", procDot(p))} />
      {bad && p.exitCode != null ? `exit ${p.exitCode}` : p.kind === "self" ? t("procs.healthy") : procLabel(p)}
    </span>
  );
}

/** What it is and how long it has run, a gap between each. */
function ProcFacts({ p }: { p: ManagedProc }) {
  const running = p.state === "running" || p.state === "starting";
  const uptime = running && formatUptime(p.startedAt);
  const owner = p.kind === "service" && !p.canManage ? p.ownerName || p.owner : "";
  const facts =
    p.kind === "service"
      ? [
          owner && t("procs.ownerTag", { owner }),
          p.persistent ? t("procs.persistent") : !running ? t("procs.temporary") : "",
          p.mode === "console" ? t("procs.preset.console") : p.web ? t("procs.preset.web") : p.port ? "" : t("procs.preset.script"),
          running ? restartLabel(p.restart) : "",
        ]
      : [p.version, p.agent && agentName(p.agent as Agent), p.pid && `#${p.pid}`];
  return (
    <span className="no-bar flex h-4 min-w-0 items-center gap-2.5 overflow-x-auto text-[11px] whitespace-nowrap text-ink-3 tabular-nums">
      {[...facts, uptime && p.kind === "agent" ? t("procs.upFor", { d: uptime }) : uptime].filter(Boolean).map((x, i) => (
        <span key={i} className="shrink-0">
          {x}
        </span>
      ))}
      {p.restartRequired && <span className="shrink-0 text-need">{t("procs.restartRequired")}</span>}
      {p.lastError && <span className="shrink-0 text-need">{t("procs.reverted")}</span>}
    </span>
  );
}

/** A process's CPU as the home page draws its line: the device's own colour, fading out under it. */
function Curve({ series, tone = "var(--wave-a)", width, height }: { series?: ProcSample[]; tone?: string; width: number; height: number }) {
  const id = useId();
  const vals = series && series.length > 1 ? series.map((x) => x.cpuPercent) : [0, 0];
  const max = Math.max(10, ...vals);
  const pts = vals.map((v, i) => [2 + (i / (vals.length - 1)) * (width - 4), height - 2 - (v / max) * (height - 5)] as const);
  let line = `M${pts[0]![0]},${pts[0]![1].toFixed(1)}`;
  for (let i = 1; i < pts.length; i++) {
    const [x0, y0] = pts[i - 1]!;
    const [x, y] = pts[i]!;
    const mid = ((x0 + x) / 2).toFixed(1);
    line += `C${mid},${y0.toFixed(1)} ${mid},${y.toFixed(1)} ${x.toFixed(1)},${y.toFixed(1)}`;
  }
  return (
    <svg width={width} height={height} viewBox={`0 0 ${width} ${height}`} className="shrink-0" aria-hidden="true">
      <linearGradient id={id} x1="0" y1="0" x2="0" y2="1">
        <stop offset="0" stopColor={tone} stopOpacity="0.28" />
        <stop offset="1" stopColor={tone} stopOpacity="0" />
      </linearGradient>
      <path d={`${line}V${height}H2Z`} fill={`url(#${id})`} />
      <path d={line} fill="none" stroke={tone} strokeWidth="1.5" strokeLinecap="round" />
    </svg>
  );
}

const CARD_KEY = "size-7 text-ink-3 pointer-coarse:size-9";
const CARD_TEXT = "g-press inline-flex h-7 min-w-0 items-center gap-1 rounded-md px-2 text-xs whitespace-nowrap hover:g-picked hover:text-ink disabled:opacity-45";

/** A container, in three parts set apart by space alone: what it is, its use, its keys. */
function ContainerCard({
  p,
  busy,
  onInspect,
  onStart,
  onStop,
  onRestart,
  onTogglePersistent,
  onDelete,
  onOpenWeb,
  onHandToChat,
  onOpenChannel,
}: {
  p: ManagedProc;
  busy: boolean;
  onInspect: () => void;
  onStart?: () => void;
  onStop?: () => void;
  onRestart?: () => void;
  onTogglePersistent?: () => void;
  onDelete?: () => void;
  onOpenWeb?: () => void;
  onHandToChat?: () => void;
  onOpenChannel: (id: string) => void;
}) {
  const running = p.state === "running" || p.state === "starting";
  const [armedDelete, setArmedDelete] = useState(false);
  useEffect(() => {
    if (running) setArmedDelete(false);
  }, [running]);
  const name = procName(p);
  const canManage = p.kind !== "service" || p.canManage;
  const ch = p.channels?.[0];

  const onDragStart = (e: DragEvent<HTMLDivElement>) => {
    if (!canManage) {
      e.preventDefault();
      return;
    }
    e.dataTransfer.setData(PROC_DRAG, JSON.stringify({ id: p.id, name }));
    e.dataTransfer.setData("text/plain", procLink(name, p.id));
    e.dataTransfer.effectAllowed = "copy";
    setProcDragging({ id: p.id, name });
  };

  return (
    <div
      draggable={canManage}
      onDragStart={onDragStart}
      onDragEnd={() => setProcDragging(null)}
      className={cn("group/card flex flex-col rounded-2xl bg-[var(--picked)] p-2 shadow-[var(--lift-soft)]", canManage && "cursor-grab active:cursor-grabbing")}
    >
      <button type="button" onClick={onInspect} className="flex w-full flex-col gap-2.5 px-2 pt-1.5 text-left outline-none">
        <span className="flex w-full items-center gap-2.5">
          <ProcIcon p={p} />
          <span className="min-w-0 flex-1">
            <span className="flex items-center gap-2">
              <span className="truncate text-[13px] leading-5 font-semibold text-ink">{name}</span>
              {p.port ? <span className="shrink-0 text-[11px] text-ink-3 tabular-nums">:{p.port}</span> : null}
              <span className="ml-auto flex shrink-0 items-center gap-1 pl-1 text-ink-4">
                {canManage ? (
                  <GripVertical size={11} className="opacity-0 transition-opacity group-hover/card:opacity-65" aria-hidden="true" />
                ) : (
                  <Lock size={11} className="text-ink-3" aria-hidden="true" />
                )}
                <ProcState p={p} />
                <ChevronRight size={12} aria-hidden="true" />
              </span>
            </span>
            <ProcFacts p={p} />
          </span>
        </span>
        <span className="flex w-full items-end gap-5 pl-9.5 tabular-nums">
          <span className="flex min-w-11 flex-col">
            <span className="text-[10.5px] text-ink-3">CPU</span>
            <span className="text-[15px] leading-5 font-medium text-ink">{running ? formatCPU(p.latest.cpuPercent) : "—"}</span>
          </span>
          <span className="flex flex-col whitespace-nowrap">
            <span className="text-[10.5px] text-ink-3">{t("procs.memory")}</span>
            <span className="text-[15px] leading-5 font-medium text-ink">{running ? formatBytes(p.latest.memBytes) : "—"}</span>
          </span>
          <span className="ml-auto">
            <Curve series={p.history} tone={p.state === "failed" ? "var(--err)" : running ? undefined : "var(--ink-4)"} width={104} height={34} />
          </span>
        </span>
      </button>

      <div className="mt-1.5 flex h-7 items-center pl-9.5">
        {p.kind === "service" && running && onOpenWeb && (
          <button type="button" disabled={busy} onClick={onOpenWeb} className={cn(CARD_TEXT, "font-medium text-ink")}>
            <span>{t("procs.openWeb")}</span>
            <ArrowUpRight size={12} />
          </button>
        )}
        {p.kind === "service" && !running && onStart && (
          <button type="button" disabled={busy} onClick={onStart} className={cn(CARD_TEXT, "font-medium text-ink")}>
            <Play size={10} fill="currentColor" />
            <span>{t("procs.start")}</span>
          </button>
        )}
        {ch && (
          <button type="button" onClick={() => onOpenChannel(ch.id)} className={cn(CARD_TEXT, ch.archived ? "text-ink-4" : "text-ink-2")}>
            <span className="truncate">{ch.name}</span>
          </button>
        )}
        <span className="ml-auto flex shrink-0 items-center">
          <button type="button" onClick={onInspect} className={cn(CARD_TEXT, "text-ink-2")}>
            {p.kind === "service" ? (canManage ? t("procs.console") : t("procs.readOnly")) : t("procs.logs")}
          </button>
          {onTogglePersistent && (
            <IconKey
              label={p.persistent ? t("procs.markTemporary") : t("procs.markPersistent")}
              disabled={busy}
              onClick={onTogglePersistent}
              className={cn(CARD_KEY, p.persistent && "text-ink")}
            >
              <Pin size={12} fill={p.persistent ? "currentColor" : "none"} />
            </IconKey>
          )}
          {onHandToChat && (
            <IconKey label={t("procs.sendToChat")} onClick={onHandToChat} className={CARD_KEY}>
              <SendHorizontal size={12} />
            </IconKey>
          )}
          {running && onRestart && (
            <IconKey label={t("procs.restart")} disabled={busy} onClick={onRestart} className={CARD_KEY}>
              <RotateCw size={12} />
            </IconKey>
          )}
          {running && onStop && (
            <IconKey label={t("procs.stop")} disabled={busy} onClick={onStop} className={CARD_KEY}>
              <Square size={9} fill="currentColor" />
            </IconKey>
          )}
          {!running && onDelete && (armedDelete ? (
            <button
              type="button"
              disabled={busy}
              onClick={() => {
                setArmedDelete(false);
                onDelete();
              }}
              onBlur={() => setArmedDelete(false)}
              className="g-press ml-0.5 inline-flex h-7 items-center gap-1 rounded-md bg-err px-2 text-xs text-[oklch(1_0_0)] whitespace-nowrap disabled:opacity-45"
            >
              {t("procs.confirmDelete")}
            </button>
          ) : (
            <IconKey label={t("procs.delete")} disabled={busy} onClick={() => setArmedDelete(true)} className={cn(CARD_KEY, "hover:text-err")}>
              <Trash2 size={12} />
            </IconKey>
          ))}
        </span>
      </div>
    </div>
  );
}

/** MCSM-style Instance Workbench sliding inside the same floating panel. */
function InstanceWorkbench({
  p,
  tab,
  onTab,
  onBack,
  busy,
  onStart,
  onStop,
  onRestart,
  onDelete,
  onOpenWeb,
  onHandToChat,
  onSaved,
}: {
  p: ManagedProc;
  tab: "console" | "config";
  onTab: (tab: "console" | "config") => void;
  onBack: () => void;
  busy: boolean;
  onStart: () => void;
  onStop: () => void;
  onRestart: () => void;
  onDelete: () => void;
  onOpenWeb?: () => void;
  onHandToChat?: () => void;
  onSaved: () => void;
}) {
  const running = p.state === "running" || p.state === "starting";
  const uptime = running ? formatUptime(p.startedAt) : "";
  const isService = p.kind === "service";
  const canManage = !isService || p.canManage;
  const ownerLabel = p.ownerName || p.owner;

  // Live SSE console stream state
  const [logLines, setLogLines] = useState<{ stream: "out" | "err"; text: string }[]>([]);
  const [streamFilter, setStreamFilter] = useState<"all" | "err">("all");
  const [sseLive, setSseLive] = useState(false);
  const [stdinText, setStdinText] = useState("");
  const [sendingStdin, setSendingStdin] = useState(false);
  const logBoxRef = useRef<HTMLPreElement>(null);

  // Fallback query for read-only / environments where EventSource isn't available.
  const canStream = p.kind === "self" || (canManage && !!p.dir);
  const fallbackLogs = useQuery({
    queryKey: ["proc-logs", p.id],
    queryFn: () => api.procLogs(p.id, { tail: 200, stream: "all" }),
    enabled: canStream && !sseLive && tab === "console",
    meta: { inside: true },
  });

  useEffect(() => {
    setLogLines([]);
    setSseLive(false);
    if (!canStream || tab !== "console" || typeof EventSource === "undefined") return;
    let connectedOnce = false;
    let replaceNext = false;
    const es = new EventSource(api.procLogsStreamURL(p.id, 200));
    es.onopen = () => {
      setSseLive(true);
      if (connectedOnce) replaceNext = true;
      connectedOnce = true;
    };
    es.onmessage = (ev) => {
      try {
        const chunk = JSON.parse(ev.data) as { stream?: "out" | "err"; text?: string };
        if (!chunk.text) return;
        const stream: "out" | "err" = chunk.stream === "err" ? "err" : "out";
        const reset = replaceNext;
        replaceNext = false;
        setLogLines((prev) => {
          const next = reset ? [{ stream, text: chunk.text! }] : [...prev, { stream, text: chunk.text! }];
          return next.length > 400 ? next.slice(-400) : next;
        });
      } catch {
        // Ignore malformed SSE chunks.
      }
    };
    es.onerror = () => {
      setSseLive(false);
      replaceNext = true;
    };
    return () => {
      es.close();
    };
  }, [canStream, p.id, tab]);

  useEffect(() => {
    const el = logBoxRef.current;
    if (el) el.scrollTop = el.scrollHeight;
  }, [logLines.length]);

  const sendStdin = async (e: FormEvent) => {
    e.preventDefault();
    const text = stdinText.trim();
    if (!text) return;
    setSendingStdin(true);
    try {
      await api.procStdin(p.id, text);
      setLogLines((prev) => [...prev, { stream: "out", text: `> ${text}\n` }]);
      setStdinText("");
    } catch (err) {
      toast(t("err.action"), { error: true, description: errText(err) });
    } finally {
      setSendingStdin(false);
    }
  };

  // Config editor state
  const [name, setName] = useState(p.name);
  const [cmdLine, setCmdLine] = useState(formatArgv(p.argv));
  const [cwd, setCwd] = useState(p.cwd ?? "");
  const [port, setPort] = useState(p.port ? String(p.port) : "");
  const [mode, setMode] = useState<"service" | "console">(p.mode === "console" ? "console" : "service");
  const [health, setHealth] = useState(p.health ?? "");
  const [stopCmd, setStopCmd] = useState(p.stopCmd ?? "");
  const [restart, setRestart] = useState<"no" | "on-failure" | "always">((p.restart as "no" | "on-failure" | "always") || "no");
  const [persistent, setPersistent] = useState(Boolean(p.persistent));
  const [envText, setEnvText] = useState(formatEnvLines(p.env));
  const [secretsText, setSecretsText] = useState((p.secrets ?? []).join(", "));
  const [saving, setSaving] = useState(false);
  const [pendingConfirm, setPendingConfirm] = useState("");
  const [armedDelete, setArmedDelete] = useState(false);

  const saveConfig = async (e: FormEvent) => {
    e.preventDefault();
    const argv = parseArgv(cmdLine);
    if (!argv.length) return;
    const portNum = port.trim() ? Number.parseInt(port.trim(), 10) : 0;
    if (Number.isNaN(portNum) || portNum < 0 || portNum > 65535) {
      toast(t("err.action"), { error: true, description: "Port must be 1..65535" });
      return;
    }
    setSaving(true);
    try {
      const res = await api.patchProc(p.id, {
        name: name.trim() || p.name,
        argv,
        cwd: cwd.trim(),
        port: portNum,
        mode,
        health: health.trim(),
        stop_cmd: stopCmd.trim(),
        restart,
        persistent,
        env: parseEnvLines(envText),
        secrets: parseSecretsList(secretsText),
        ...(pendingConfirm ? { confirm: pendingConfirm } : {}),
      });
      if ("need" in res) {
        setPendingConfirm(res.need.id);
        toast(t("procs.needApproval"));
        return;
      }
      setPendingConfirm("");
      toast(t("procs.saved"));
      onSaved();
    } catch (err) {
      toast(t("err.action"), { error: true, description: errText(err) });
    } finally {
      setSaving(false);
    }
  };

  const renderedLogs = useMemo(() => {
    if (logLines.length > 0) {
      return logLines.filter((l) => streamFilter === "all" || l.stream === "err");
    }
    const out: { stream: "out" | "err"; text: string }[] = [];
    if (streamFilter === "all" && fallbackLogs.data?.out) out.push({ stream: "out", text: fallbackLogs.data.out });
    if (fallbackLogs.data?.err) out.push({ stream: "err", text: fallbackLogs.data.err });
    return out;
  }, [logLines, streamFilter, fallbackLogs.data]);

  const modeOpts: ChooseOption[] = [
    { value: "service", label: t("procs.mode.service") },
    { value: "console", label: t("procs.mode.console") },
  ];
  const healthOpts: ChooseOption[] = [
    { value: "", label: t("procs.health.none") },
    { value: "port", label: t("procs.health.port") },
    { value: "http:/health", label: t("procs.health.http") },
  ];
  const restartOpts: ChooseOption[] = [
    { value: "no", label: t("procs.restart.no") },
    { value: "on-failure", label: t("procs.restart.onFailure") },
    { value: "always", label: t("procs.restart.always") },
  ];

  return (
    <div className="g-slide flex min-h-0 flex-1 flex-col">
      {/* Detail Top Bar */}
      <div className="flex shrink-0 flex-wrap items-center gap-2 px-3 pt-2 pb-1">
        <button
          type="button"
          onClick={onBack}
          className={TEXT_KEY}
        >
          <ArrowLeft size={12} />
          <span>{t("procs.all")}</span>
        </button>
        <span className="truncate text-sm font-semibold text-ink">{procName(p)}</span>
        {p.port ? <span className="shrink-0 text-xs text-ink-3 tabular-nums">:{p.port}</span> : null}
        {p.version && <span className="shrink-0 text-xs text-ink-3 tabular-nums">{p.version}</span>}
        {isService && ownerLabel && (
          <span className="shrink-0 text-xs text-ink-3 tabular-nums">{t("procs.ownerTag", { owner: ownerLabel })}</span>
        )}

        <div className="ml-auto flex items-center gap-1.5">
          {canManage && onHandToChat && (
            <Tip label={t("procs.sendToChat")} side="bottom">
              <button
                type="button"
                onClick={onHandToChat}
                className={TEXT_KEY}
              >
                <SendHorizontal size={11} />
                <span className="hidden sm:inline">{t("procs.sendToChat")}</span>
              </button>
            </Tip>
          )}
          {canManage && running && onOpenWeb && (
            <button
              type="button"
              onClick={onOpenWeb}
              className={TEXT_KEY}
            >
              <span>{t("procs.openWeb")}</span>
              <ArrowUpRight size={12} />
            </button>
          )}
          {isService && canManage && !running && (
            <button
              type="button"
              disabled={busy}
              onClick={onStart}
              className={TEXT_KEY}
            >
              <Play size={11} fill="currentColor" />
              <span>{t("procs.start")}</span>
            </button>
          )}
          {isService && canManage && running && (
            <button
              type="button"
              disabled={busy}
              onClick={onRestart}
              className={TEXT_KEY}
            >
              <RotateCw size={11} />
              <span>{t("procs.restart")}</span>
            </button>
          )}
          {((isService && canManage) || p.kind === "agent") && running && (
            <button
              type="button"
              disabled={busy}
              onClick={onStop}
              className={TEXT_KEY}
            >
              <Square size={10} fill="currentColor" />
              <span>{t("procs.stop")}</span>
            </button>
          )}
          <IconKey label={t("nav.close")} onClick={closeProcs} className="size-7">
            <X size={14} />
          </IconKey>
        </div>
      </div>

      {/* Tabs + Quick Dir/Terminal Shortcuts */}
      <div className="flex shrink-0 items-center gap-1 px-3 py-1">
        <button
          type="button"
          onClick={() => onTab("console")}
          className={cn(TEXT_KEY, tab === "console" && "g-picked font-medium text-ink")}
        >
          {t("procs.console")}
        </button>
        {isService && canManage && (
          <button
            type="button"
            onClick={() => onTab("config")}
            className={cn(TEXT_KEY, tab === "config" && "g-picked font-medium text-ink")}
          >
            {t("procs.config")}
          </button>
        )}
        <div className="ml-auto flex items-center gap-1">
          {canManage && p.cwd && (
            <>
              <button
                type="button"
                onClick={() => {
                  closeProcs();
                  createAt({ path: p.cwd! });
                }}
                className={TEXT_KEY}
              >
                <FolderOpen size={11} />
                <span>{t("procs.openDir")}</span>
              </button>
              <button
                type="button"
                onClick={() => {
                  closeProcs();
                  void openTermAt(p.cwd!);
                }}
                className={TEXT_KEY}
              >
                <TerminalIcon size={11} />
                <span>{t("procs.openTerm")}</span>
              </button>
            </>
          )}
        </div>
      </div>

      {tab === "console" || !canManage ? (
        <div className="flex min-h-0 flex-1 flex-col gap-2.5 p-3.5">
          <div className="flex shrink-0 flex-wrap items-center gap-x-5 gap-y-1 px-1 text-xs text-ink-3 tabular-nums">
            <span className={cn(p.state === "failed" ? "text-err" : p.healthState === "unhealthy" && running && "text-need")}>
              {procLabel(p)}
            </span>
            {running && (
              <>
                <span>
                  CPU <span className="text-ink">{formatCPU(p.latest.cpuPercent)}</span>
                </span>
                <span>
                  {t("procs.memory")} <span className="text-ink">{formatBytes(p.latest.memBytes)}</span>
                </span>
                <span>{t("procs.count", { n: p.latest.procs || 1 })}</span>
              </>
            )}
            {uptime && (
              <span>
                {t("procs.uptime")} <span className="text-ink">{uptime}</span>
              </span>
            )}
            {restartLabel(p.restart) && <span>{restartLabel(p.restart)}</span>}
            {p.agent && <span>{agentName(p.agent as Agent)}</span>}
            {p.pid ? <span>PID {p.pid}</span> : null}
            {running && <Curve series={p.history} width={72} height={20} />}
          </div>

          {p.lastError && (
            <div className="shrink-0 px-1 text-xs">
              <div className="text-need">{t("procs.tookBack")}</div>
              <pre className="no-bar mt-1 max-h-24 overflow-auto font-mono text-[11px] leading-4 whitespace-pre-wrap text-ink-3">{p.lastError}</pre>
            </div>
          )}

          {/* Live Console */}
          {canStream ? (
            <div className="flex min-h-56 flex-1 flex-col overflow-hidden rounded-lg border border-edge bg-[#16171b] text-[#d8dce6]">
              <div className="flex h-8 shrink-0 items-center gap-2 border-b border-[oklch(1_0_0/0.1)] px-2.5 text-[11px] text-[oklch(1_0_0/0.65)]">
                <span className="flex items-center gap-1.5">
                  <span aria-hidden className={cn("size-1.5 rounded-full", sseLive ? "bg-run" : "bg-[oklch(1_0_0/0.35)]")} />
                  <span>{t("procs.liveStream")}</span>
                </span>
                <div className="ml-2 flex items-center gap-1">
                  <button
                    type="button"
                    onClick={() => setStreamFilter("all")}
                    className={cn("rounded px-1.5 py-0.5 text-[10.5px]", streamFilter === "all" ? "bg-[oklch(1_0_0/0.14)] text-[oklch(1_0_0)]" : "hover:text-[oklch(1_0_0)]")}
                  >
                    {t("procs.all")}
                  </button>
                  <button
                    type="button"
                    onClick={() => setStreamFilter("err")}
                    className={cn("rounded px-1.5 py-0.5 text-[10.5px]", streamFilter === "err" ? "bg-[oklch(1_0_0/0.14)] text-[oklch(1_0_0)]" : "hover:text-[oklch(1_0_0)]")}
                  >
                    stderr
                  </button>
                </div>
                <button
                  type="button"
                  onClick={() => setLogLines([])}
                  className="ml-auto rounded px-1.5 py-0.5 text-[10.5px] hover:bg-[oklch(1_0_0/0.1)] hover:text-[oklch(1_0_0)]"
                >
                  {t("procs.clearConsole")}
                </button>
              </div>
              <pre
                ref={logBoxRef}
                className="no-bar m-0 min-h-0 flex-1 overflow-auto px-3 py-2 font-mono text-[11.5px] leading-[1.6] break-all whitespace-pre-wrap select-text"
              >
                {renderedLogs.length === 0 ? (
                  <span className="text-[oklch(1_0_0/0.4)]">{t("procs.noLogs")}</span>
                ) : (
                  renderedLogs.map((l, i) => (
                    <span key={i} className={l.stream === "err" ? "text-[#ff8f85]" : undefined}>
                      {l.text}
                    </span>
                  ))
                )}
              </pre>
              {isService && (
                <form
                  onSubmit={(e) => void sendStdin(e)}
                  className="flex h-9 shrink-0 items-center gap-2 border-t border-[oklch(1_0_0/0.1)] bg-[oklch(1_0_0/0.04)] px-2.5"
                >
                  <span className="font-mono text-xs font-bold text-run">&gt;</span>
                  <input
                    type="text"
                    disabled={!running || p.mode !== "console" || sendingStdin}
                    value={stdinText}
                    onChange={(e) => setStdinText(e.target.value)}
                    placeholder={p.mode === "console" ? t("procs.stdinPlaceholder") : t("procs.stdinReadOnly")}
                    className="min-w-0 flex-1 bg-transparent font-mono text-xs text-[oklch(1_0_0)] placeholder:text-[oklch(1_0_0/0.35)] outline-none disabled:opacity-50"
                  />
                  {p.mode === "console" && running && (
                    <button
                      type="submit"
                      disabled={sendingStdin || !stdinText.trim()}
                      className="g-press inline-flex h-6 items-center gap-1 rounded bg-[oklch(1_0_0/0.14)] px-2 text-[11px] text-[oklch(1_0_0)] hover:bg-[oklch(1_0_0/0.22)] disabled:opacity-40"
                    >
                      <span>{t("procs.stdinSend")}</span>
                      <CornerDownLeft size={10} />
                    </button>
                  )}
                </form>
              )}
            </div>
          ) : isService && !canManage ? (
            <div className="flex flex-1 flex-col items-center justify-center gap-1.5 p-6 text-xs text-ink-3">
              <Lock size={20} className="text-ink-2" />
              <span>{t("procs.ownerOnly", { owner: ownerLabel || "Master" })}</span>
              {p.pid ? <span className="font-mono">PID #{p.pid}</span> : null}
            </div>
          ) : (
            <div className="flex flex-1 flex-col items-center justify-center gap-1.5 p-6 text-xs text-ink-3">
              <IrMark size={24} className="text-ink-2" />
              <span>{t("procs.selfNote")}</span>
              {p.pid ? <span className="font-mono">PID #{p.pid}</span> : null}
            </div>
          )}
        </div>
      ) : (
        /* Config Editor Tab */
        <form onSubmit={(e) => void saveConfig(e)} className="no-bar flex min-h-0 flex-1 flex-col gap-3 overflow-y-auto p-3.5 text-xs">
          <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-2">
            <label className="flex flex-col gap-1">
              <span className="text-[11px] text-ink-3">{t("procs.name")}</span>
              <input
                type="text"
                value={name}
                onChange={(e) => setName(e.target.value)}
                className="h-8 rounded-md border border-edge bg-paper px-2.5 text-xs text-ink outline-none focus:border-ink-3"
              />
            </label>
            <label className="flex flex-col gap-1">
              <span className="text-[11px] text-ink-3">{t("procs.cmd")}</span>
              <input
                type="text"
                required
                value={cmdLine}
                onChange={(e) => setCmdLine(e.target.value)}
                className="h-8 rounded-md border border-edge bg-paper px-2.5 font-mono text-xs text-ink outline-none focus:border-ink-3"
              />
            </label>
            <label className="flex flex-col gap-1">
              <span className="text-[11px] text-ink-3">{t("procs.cwd")}</span>
              <input
                type="text"
                value={cwd}
                onChange={(e) => setCwd(e.target.value)}
                className="h-8 rounded-md border border-edge bg-paper px-2.5 font-mono text-xs text-ink outline-none focus:border-ink-3"
              />
            </label>
            <label className="flex flex-col gap-1">
              <span className="text-[11px] text-ink-3">{t("procs.port")}</span>
              <input
                type="text"
                inputMode="numeric"
                value={port}
                onChange={(e) => setPort(e.target.value)}
                className="h-8 rounded-md border border-edge bg-paper px-2.5 font-mono text-xs text-ink outline-none focus:border-ink-3"
              />
            </label>
            <div className="flex flex-col gap-1">
              <span className="text-[11px] text-ink-3">{t("procs.mode")}</span>
              <Choose align="start" label={t("procs.mode")} value={mode} options={modeOpts} onChange={(v) => setMode(v === "console" ? "console" : "service")} />
            </div>
            <div className="flex flex-col gap-1">
              <span className="text-[11px] text-ink-3">{t("procs.health")}</span>
              <Choose align="start" label={t("procs.health")} value={health} options={healthOpts} onChange={setHealth} />
            </div>
            <div className="flex flex-col gap-1">
              <span className="text-[11px] text-ink-3">{t("procs.restartPolicy")}</span>
              <Choose align="start" label={t("procs.restartPolicy")} value={restart} options={restartOpts} onChange={(v) => setRestart(v as "no" | "on-failure" | "always")} />
            </div>
            <label className="flex flex-col gap-1">
              <span className="text-[11px] text-ink-3">{t("procs.stopCmd")}</span>
              <input
                type="text"
                value={stopCmd}
                onChange={(e) => setStopCmd(e.target.value)}
                placeholder="stop"
                className="h-8 rounded-md border border-edge bg-paper px-2.5 font-mono text-xs text-ink outline-none focus:border-ink-3"
              />
            </label>
          </div>

          <label className="flex flex-col gap-1">
            <span className="text-[11px] text-ink-3">{t("procs.secrets")}</span>
            <input
              type="text"
              value={secretsText}
              onChange={(e) => setSecretsText(e.target.value)}
              placeholder="OPENAI_API_KEY, DATABASE_URL"
              className="h-8 rounded-md border border-edge bg-paper px-2.5 font-mono text-xs text-ink outline-none focus:border-ink-3"
            />
          </label>

          <label className="flex flex-col gap-1">
            <span className="text-[11px] text-ink-3">{t("procs.env")}</span>
            <textarea
              rows={3}
              value={envText}
              onChange={(e) => setEnvText(e.target.value)}
              placeholder="NODE_ENV=production"
              className="rounded-md border border-edge bg-paper p-2 font-mono text-xs text-ink outline-none focus:border-ink-3"
            />
          </label>

          <label className="flex items-center gap-2 text-xs text-ink-2 select-none">
            <input
              type="checkbox"
              checked={persistent}
              onChange={(e) => setPersistent(e.target.checked)}
              className="rounded border-edge"
            />
            <span>{t("procs.keepPersistent")}</span>
          </label>

          <div className="mt-auto flex items-center justify-between pt-2.5">
            <button
              type="button"
              onClick={() => {
                if (!armedDelete) return setArmedDelete(true);
                setArmedDelete(false);
                onDelete();
              }}
              className={cn(
                "g-press inline-flex h-7.5 items-center gap-1 rounded-md px-2.5 text-xs",
                armedDelete ? "bg-err text-[oklch(1_0_0)]" : "text-err hover:bg-err/10",
              )}
            >
              <Trash2 size={12} />
              <span>{armedDelete ? t("procs.confirmDelete") : t("procs.delete")}</span>
            </button>
            <button
              type="submit"
              disabled={saving || !cmdLine.trim()}
              className="g-press h-7.5 rounded-md bg-ink px-3.5 text-xs font-medium text-on-ink hover:opacity-92 disabled:opacity-45"
            >
              {t("procs.save")}
            </button>
          </div>
        </form>
      )}
    </div>
  );
}

/** Create Container view with 3 presets + Directory Auto-Detect + optional channel webpage auto-mount. */
function CreateContainerView({
  currentChannel,
  onBack,
  onCreated,
}: {
  currentChannel: string;
  onBack: () => void;
  onCreated: (p: ManagedProc) => void;
}) {
  const [preset, setPreset] = useState<"web" | "script" | "console">("web");
  const [name, setName] = useState("");
  const [cmdLine, setCmdLine] = useState("");
  const [cwd, setCwd] = useState("");
  const [port, setPort] = useState("");
  const [mode, setMode] = useState<"service" | "console">("service");
  const [health, setHealth] = useState("port");
  const [stopCmd, setStopCmd] = useState("");
  const [restart, setRestart] = useState<"no" | "on-failure" | "always">("on-failure");
  const [persistent, setPersistent] = useState(false);
  const [secretsText, setSecretsText] = useState("");
  const [mountToChannel, setMountToChannel] = useState(!!currentChannel);
  const [detecting, setDetecting] = useState(false);
  const [detected, setDetected] = useState<ProcDetectedStart[] | null>(null);
  const [submitting, setSubmitting] = useState(false);
  const [pendingConfirm, setPendingConfirm] = useState("");

  const applyPreset = (p: "web" | "script" | "console") => {
    setPreset(p);
    if (p === "web") {
      setMode("service");
      setHealth("port");
      setStopCmd("");
    } else if (p === "script") {
      setMode("service");
      setHealth("");
      setStopCmd("");
    } else {
      setMode("console");
      setHealth("");
      setStopCmd("stop");
    }
  };

  const runDetect = async () => {
    if (!cwd.trim()) return;
    setDetecting(true);
    try {
      const res = await api.detectProcs(cwd.trim());
      setDetected(res.items ?? []);
    } catch (err) {
      toast(t("err.action"), { error: true, description: errText(err) });
    } finally {
      setDetecting(false);
    }
  };

  const pickDetected = (it: ProcDetectedStart) => {
    if (!name.trim()) setName(it.name);
    setCmdLine(formatArgv(it.argv));
    setMode(it.mode === "console" ? "console" : "service");
    setPort(it.port ? String(it.port) : "");
    setHealth(it.health ?? "");
    setStopCmd(it.stop_cmd ?? "");
  };

  const onSubmit = async (e: FormEvent) => {
    e.preventDefault();
    const argv = parseArgv(cmdLine);
    if (!argv.length) return;
    const portNum = port.trim() ? Number.parseInt(port.trim(), 10) : 0;
    if (Number.isNaN(portNum) || portNum < 0 || portNum > 65535) {
      toast(t("err.action"), { error: true, description: "Port must be 1..65535" });
      return;
    }
    setSubmitting(true);
    try {
      const res = await api.createProc({
        name: name.trim() || argv[0]!,
        argv,
        cwd: cwd.trim() || undefined,
        port: portNum || undefined,
        mode,
        health: health || undefined,
        stop_cmd: stopCmd.trim() || undefined,
        restart,
        persistent,
        secrets: parseSecretsList(secretsText),
        start: true,
        ...(pendingConfirm ? { confirm: pendingConfirm } : {}),
        ...(mountToChannel && currentChannel && portNum > 0
          ? { mount: { channel: currentChannel, title: name.trim() || argv[0]! } }
          : {}),
      });
      if ("need" in res) {
        setPendingConfirm(res.need.id);
        toast(t("procs.needApproval"));
        return;
      }
      setPendingConfirm("");
      onCreated(res);
    } catch (err) {
      toast(t("err.action"), { error: true, description: errText(err) });
    } finally {
      setSubmitting(false);
    }
  };

  const restartOpts: ChooseOption[] = [
    { value: "no", label: t("procs.restart.no") },
    { value: "on-failure", label: t("procs.restart.onFailure") },
    { value: "always", label: t("procs.restart.always") },
  ];
  const healthOpts: ChooseOption[] = [
    { value: "", label: t("procs.health.none") },
    { value: "port", label: t("procs.health.port") },
    { value: "http:/health", label: t("procs.health.http") },
  ];

  return (
    <div className="g-slide flex min-h-0 flex-1 flex-col">
      <div className="flex shrink-0 items-center gap-2 px-3 pt-2 pb-1">
        <button
          type="button"
          onClick={onBack}
          className={TEXT_KEY}
        >
          <ArrowLeft size={12} />
          <span>{t("procs.all")}</span>
        </button>
        <span className="text-sm font-semibold text-ink">{t("procs.new")}</span>
        <div className="ml-auto">
          <IconKey label={t("nav.close")} onClick={closeProcs} className="size-7">
            <X size={14} />
          </IconKey>
        </div>
      </div>

      <form onSubmit={(e) => void onSubmit(e)} className="no-bar flex min-h-0 flex-1 flex-col gap-3 overflow-y-auto p-3.5 text-xs">
        {/* Presets */}
        <div className="flex flex-wrap items-center gap-1.5">
          {(
            [
              { id: "web", label: t("procs.preset.web"), icon: <MonitorCodeIcon size={13} /> },
              { id: "script", label: t("procs.preset.script"), icon: <TerminalIcon size={13} /> },
              { id: "console", label: t("procs.preset.console"), icon: <TerminalIcon size={13} /> },
            ] as const
          ).map((item) => (
            <button
              key={item.id}
              type="button"
              onClick={() => applyPreset(item.id)}
              className={cn(
                "g-press inline-flex h-7.5 items-center gap-1.5 rounded-lg px-2.5 text-xs",
                preset === item.id ? "g-picked font-medium text-ink" : "text-ink-2 hover:text-ink",
              )}
            >
              {item.icon}
              <span>{item.label}</span>
            </button>
          ))}
        </div>

        {/* Directory + Auto-Detect */}
        <div className="flex flex-col gap-1.5">
          <div className="flex items-center gap-1.5">
            <input
              type="text"
              value={cwd}
              onChange={(e) => setCwd(e.target.value)}
              placeholder={t("procs.cwd")}
              className="h-8 min-w-0 flex-1 rounded-md border border-edge bg-paper px-2.5 font-mono text-xs text-ink outline-none focus:border-ink-3"
            />
            <button
              type="button"
              disabled={!cwd.trim() || detecting}
              onClick={() => void runDetect()}
              className="g-press inline-flex h-8 shrink-0 items-center gap-1 rounded-md border border-edge bg-paper px-2.5 text-xs text-ink-2 hover:g-picked hover:text-ink disabled:opacity-45"
            >
              <Search size={12} />
              <span>{t("procs.detect")}</span>
            </button>
          </div>
          {detected !== null && (
            <div className="flex flex-wrap items-center gap-1.5">
              {detected.length === 0 ? (
                <span className="text-[11px] text-ink-3">{t("procs.detectEmpty")}</span>
              ) : (
                detected.map((it, idx) => (
                  <button
                    key={`${it.source}-${idx}`}
                    type="button"
                    onClick={() => pickDetected(it)}
                    className="g-press inline-flex items-center gap-1.5 rounded-md px-2 py-1 text-[11px] text-ink hover:g-picked"
                  >
                    <span className="font-mono font-medium">{it.label}</span>
                    {it.port ? <span className="font-mono text-ink-3">:{it.port}</span> : null}
                    <span className="text-ink-3">{it.source}</span>
                  </button>
                ))
              )}
            </div>
          )}
        </div>

        <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-2">
          <input
            type="text"
            value={name}
            onChange={(e) => setName(e.target.value)}
            placeholder={t("procs.name")}
            className="h-8 rounded-md border border-edge bg-paper px-2.5 text-xs text-ink outline-none focus:border-ink-3"
          />
          <input
            type="text"
            required
            value={cmdLine}
            onChange={(e) => setCmdLine(e.target.value)}
            placeholder={t("procs.cmd")}
            className="h-8 rounded-md border border-edge bg-paper px-2.5 font-mono text-xs text-ink outline-none focus:border-ink-3"
          />
          <input
            type="text"
            inputMode="numeric"
            value={port}
            onChange={(e) => setPort(e.target.value)}
            placeholder={t("procs.port")}
            className="h-8 rounded-md border border-edge bg-paper px-2.5 font-mono text-xs text-ink outline-none focus:border-ink-3"
          />
          <Choose align="start" label={t("procs.restartPolicy")} value={restart} options={restartOpts} onChange={(v) => setRestart(v as "no" | "on-failure" | "always")} />
          <Choose align="start" label={t("procs.health")} value={health} options={healthOpts} onChange={setHealth} />
          <input
            type="text"
            value={stopCmd}
            onChange={(e) => setStopCmd(e.target.value)}
            placeholder={t("procs.stopCmd")}
            className="h-8 rounded-md border border-edge bg-paper px-2.5 font-mono text-xs text-ink outline-none focus:border-ink-3"
          />
        </div>

        <input
          type="text"
          value={secretsText}
          onChange={(e) => setSecretsText(e.target.value)}
          placeholder={t("procs.secrets")}
          className="h-8 rounded-md border border-edge bg-paper px-2.5 font-mono text-xs text-ink outline-none focus:border-ink-3"
        />

        <label className="flex items-center gap-2 text-xs text-ink-2 select-none">
          <input
            type="checkbox"
            checked={persistent}
            onChange={(e) => setPersistent(e.target.checked)}
            className="rounded border-edge"
          />
          <span>{t("procs.keepPersistent")}</span>
        </label>

        {currentChannel && port.trim() !== "" && (
          <label className="flex items-center gap-2 text-xs text-ink-2 select-none">
            <input
              type="checkbox"
              checked={mountToChannel}
              onChange={(e) => setMountToChannel(e.target.checked)}
              className="rounded border-edge"
            />
            <span>{t("procs.mountChannel")}</span>
          </label>
        )}

        <div className="mt-auto flex items-center justify-end gap-1.5 pt-2.5">
          <button type="button" onClick={onBack} className="g-press h-7.5 rounded-md px-3 text-xs text-ink-3 hover:text-ink">
            {t("procs.cancel")}
          </button>
          <button
            type="submit"
            disabled={submitting || !cmdLine.trim()}
            className="g-press h-7.5 rounded-md bg-ink px-3.5 text-xs font-medium text-on-ink hover:opacity-92 disabled:opacity-45"
          >
            {t("procs.create")}
          </button>
        </div>
      </form>
    </div>
  );
}
