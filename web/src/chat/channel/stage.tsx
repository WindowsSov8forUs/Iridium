// Standalone channel interactive pages key (StageKey) and overlay (StageOverlay) for mounted
// static/service web pages (channel + guild shared) and inline HTML cards opened from chat messages.
// Completely independent from ICU Desktop (CUScreenKey / CUScreenOverlay).
import { useQueryClient } from "@tanstack/react-query";
import { Popover } from "@base-ui/react/popover";
import {
  Check,
  ChevronDown,
  ExternalLink,
  Lock,
  Maximize2,
  Minimize2,
  RotateCw,
  Trash2,
  Users,
} from "lucide-react";
import { memo, useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState, type RefObject } from "react";
import { api } from "../../api/client";
import type { WebPage } from "../../api/types.gen";
import { Choose, type ChooseOption } from "../../choose";
import { useApps, useMe, useSettings } from "../../data";
import { t, useLang } from "../../i18n";
import { isFar } from "../../node";
import { useAhead } from "../../prefetch";
import { errText, toast } from "../../toast";
import { cn, MonitorCodeIcon, PHONE, PopoverPortal, PopSurface, Tip, useMedia } from "../../ui";
import {
  closeInlineWebPage,
  dropFrames,
  frameKey,
  hideStage,
  openStage,
  reconcileFrames,
  reloadFrame,
  seeChannel,
  seeFrame,
  setStageExpanded,
  setStageSize,
  setStageTab,
  useResolvedStage,
  useStageChannel,
  useStageFrames,
  type InlineStagePage,
  type StageSize,
} from "./stagestate";
import { webpagesQ } from "./webpages";

const KEY_BAR = "g-press grid size-6 shrink-0 place-items-center rounded-md text-ink-2 hover:g-picked hover:text-ink disabled:opacity-40 pointer-coarse:size-7";

function readThemeVars(): { theme: "light" | "dark"; vars: Record<string, string> } {
  const root = document.documentElement;
  const theme = root.dataset.theme === "dark" ? "dark" : "light";
  const cs = getComputedStyle(root);
  const pick = (name: string) => cs.getPropertyValue(name).trim();
  const vars: Record<string, string> = {};
  const map: [string, string][] = [
    ["--ir-paper", "--paper"],
    ["--ir-ink", "--ink"],
    ["--ir-ink-2", "--ink-2"],
    ["--ir-ink-3", "--ink-3"],
    ["--ir-fill", "--fill"],
    ["--ir-edge", "--edge"],
    ["--ir-run", "--run"],
    ["--ir-need", "--need"],
    ["--ir-err", "--err"],
  ];
  for (const [dst, src] of map) {
    const v = pick(src);
    if (v) vars[dst] = v;
  }
  return { theme, vars };
}

function appendStageParams(baseUrl: string, theme: "light" | "dark", layout: "desktop" | "phone", rev: number): string {
  try {
    const u = new URL(baseUrl, window.location.origin);
    u.searchParams.set("theme", theme);
    u.searchParams.set("layout", layout);
    // A static entry is already versioned and must revalidate. Keep its URL for a 304.
    if (rev > 0 && !u.searchParams.has("_v")) u.searchParams.set("_r", String(rev));
    return u.pathname + u.search;
  } catch {
    return baseUrl;
  }
}

/** Standalone top-bar trigger key for interactive channel/guild pages.
 *  - Only appears when the current channel or its guild has pages (0px otherwise).
 *  - Sits side-by-side with CUScreenKey, never hijacking the Desktop monitor icon.
 *  - Clicking opens the live page view directly (zero collapsed stub card). */
export function StageKey({ id }: { id: string }) {
  useLang();
  const qc = useQueryClient();
  const phone = useMedia(PHONE);
  const far = isFar(id);
  const stage = useResolvedStage(id);

  const ahead = useAhead(() => {
    if (!far && id) void qc.prefetchQuery(webpagesQ(id));
  }, [qc, far, id]);

  if (!stage.hasWebPages) return null;

  const label = stage.hasOnlyGuildPages ? `${t("stage.pages")} · ${t("stage.guildShared")}` : t("stage.pages");

  return (
    <Tip label={label} side="bottom">
      <button
        type="button"
        data-stage-trigger=""
        aria-label={label}
        aria-pressed={stage.shown}
        {...ahead}
        onClick={() => (stage.shown ? hideStage(id, stage.latestAt, stage.guildPages) : openStage(id, stage.activeTab))}
        className={cn(
          "g-press relative flex shrink-0 items-center justify-center gap-1 rounded-md hover:g-picked hover:text-ink",
          phone ? "h-9 min-w-8" : "h-8 min-w-8 pointer-coarse:h-10 pointer-coarse:min-w-10",
          stage.itemCount > 1 && "px-1.5",
          stage.hasOnlyGuildPages ? "text-ink-3" : "text-ink-2",
          stage.shown && "g-picked text-ink",
        )}
      >
        <MonitorCodeIcon size={16} />
        {stage.itemCount > 1 ? (
          <span aria-hidden className={cn("text-xs leading-none tabular-nums", stage.liveDot && "text-run")}>
            {stage.itemCount}
          </span>
        ) : stage.liveDot ? (
          <span
            aria-hidden
            className="absolute top-1.5 right-1.5 size-1.5 rounded-full bg-run"
            style={{ boxShadow: "0 0 0 1.5px var(--paper)" }}
          />
        ) : stage.hasOnlyGuildPages ? (
          <span
            aria-hidden
            className="absolute top-1.5 right-1.5 size-1.5 rounded-full bg-ink-3"
            style={{ boxShadow: "0 0 0 1.5px var(--paper)" }}
          />
        ) : null}
      </button>
    </Tip>
  );
}

/** Per-webpage access scope control (All / Members / Selected members) for managers. */
function AccessControl({ channelId, page }: { channelId: string; page: WebPage }) {
  const qc = useQueryClient();
  const apps = useApps().data;
  const me = useMe().data;
  const [busy, setBusy] = useState(false);
  const [pickOpen, setPickOpen] = useState(false);

  const logins = useMemo(() => {
    const out: { id: string; name: string }[] = [];
    const seen = new Set<string>();
    for (const l of apps?.logins ?? []) {
      if (!l.id || seen.has(l.id)) continue;
      seen.add(l.id);
      out.push({ id: l.id, name: l.name || l.id });
    }
    return out;
  }, [apps?.logins]);

  const update = async (access: string, allowUsers?: string[]) => {
    setBusy(true);
    try {
      await api.patchWebPage(page.id, {
        access,
        ...(allowUsers !== undefined ? { allow_users: allowUsers } : {}),
      });
      await qc.invalidateQueries({ queryKey: ["webpages", channelId] });
    } catch (e) {
      toast(t("err.action"), { error: true, description: errText(e) });
    } finally {
      setBusy(false);
    }
  };

  const options: ChooseOption[] = [
    { value: "all", label: t("stage.access.all") },
    { value: "members", label: t("stage.access.members") },
    { value: "selected", label: t("stage.access.selected") },
  ];

  const selectedSet = useMemo(() => {
    const out = new Set<string>();
    for (const raw of page.allow_users ?? []) {
      if (!raw) continue;
      out.add(raw);
      const slash = raw.lastIndexOf("/");
      if (slash >= 0 && slash + 1 < raw.length) out.add(raw.slice(slash + 1));
    }
    return out;
  }, [page.allow_users]);

  const toggleUser = (uid: string) => {
    const next = (page.allow_users ?? []).filter((raw) => {
      const slash = raw.lastIndexOf("/");
      const bare = slash >= 0 ? raw.slice(slash + 1) : raw;
      return raw !== uid && bare !== uid;
    });
    if (!selectedSet.has(uid)) next.push(uid);
    void update("selected", next);
  };

  return (
    <div className="flex shrink-0 items-center gap-1">
      <Choose
        compact
        align="end"
        label={t("stage.access")}
        value={page.access || "all"}
        options={options}
        disabled={busy}
        onChange={(v) => {
          const initialAllow =
            v === "selected"
              ? (page.allow_users?.length ? page.allow_users : me?.login ? [me.login] : [])
              : undefined;
          void update(v, initialAllow);
          if (v === "selected") setPickOpen(true);
        }}
      />
      {page.access === "selected" && (
        <Popover.Root open={pickOpen} onOpenChange={setPickOpen}>
          <Popover.Trigger
            render={
              <button
                type="button"
                aria-label={t("stage.selectUsers")}
                className="g-press flex h-6 items-center gap-1 rounded-md border border-edge bg-paper px-1.5 text-[11px] text-ink-2 hover:g-picked hover:text-ink"
              >
                <Users size={11} />
                <span className="tabular-nums">{selectedSet.size}</span>
              </button>
            }
          />
          <PopoverPortal>
            <Popover.Positioner align="end" sideOffset={6} className="z-60">
              <PopSurface className="w-52 p-1.5">
                <div className="px-2 py-1 text-[11px] font-medium text-ink-3">{t("stage.selectUsers")}</div>
                <div className="no-bar max-h-48 overflow-y-auto">
                  {logins.length === 0 ? (
                    <div className="px-2 py-3 text-center text-xs text-ink-3">—</div>
                  ) : (
                    logins.map((l) => {
                      const on = selectedSet.has(l.id);
                      return (
                        <button
                          key={l.id}
                          type="button"
                          disabled={busy}
                          onClick={() => toggleUser(l.id)}
                          className="flex w-full items-center gap-2 rounded-md px-2 py-1.5 text-left text-xs text-ink hover:g-picked"
                        >
                          <span className={cn("grid size-4 shrink-0 place-items-center rounded border", on ? "border-ink bg-ink text-on-ink" : "border-edge bg-paper")}>
                            {on && <Check size={10} />}
                          </span>
                          <span className="min-w-0 flex-1 truncate">{l.name}</span>
                        </button>
                      );
                    })
                  )}
                </div>
              </PopSurface>
            </Popover.Positioner>
          </PopoverPortal>
        </Popover.Root>
      )}
    </div>
  );
}

/** Sandboxed iframe host that stays isolated on an opaque origin while syncing Iridium theme tokens.
 *  Its address is the one it was made with: a theme or a layout changed later is told to the page
 *  (injectWebPageRuntime, internal/server/routes_webpages.go), which loads nothing again. */
const SandboxedWebFrame = memo(function SandboxedWebFrame({
  url,
  title,
  layout,
  rev,
  shown,
}: {
  url: string;
  title: string;
  layout: "desktop" | "phone";
  rev: number;
  shown: boolean;
}) {
  const frameRef = useRef<HTMLIFrameElement>(null);
  const [src] = useState(() => appendStageParams(url, readThemeVars().theme, layout, rev));

  const pushTheme = useCallback(() => {
    frameRef.current?.contentWindow?.postMessage({ type: "ir-stage-theme", layout, ...readThemeVars() }, "*");
  }, [layout]);

  useEffect(() => {
    pushTheme();
    const obs = new MutationObserver(pushTheme);
    obs.observe(document.documentElement, { attributes: true, attributeFilter: ["data-theme"] });
    return () => obs.disconnect();
  }, [pushTheme]);

  const pushVisibility = useCallback(() => {
    frameRef.current?.contentWindow?.postMessage({ type: "ir-stage-visibility", visible: shown && !document.hidden }, "*");
  }, [shown]);
  useEffect(() => {
    if (!shown && document.activeElement === frameRef.current) frameRef.current?.blur();
    pushVisibility();
    if (!shown) return;
    document.addEventListener("visibilitychange", pushVisibility);
    return () => document.removeEventListener("visibilitychange", pushVisibility);
  }, [shown, pushVisibility]);

  return (
    <iframe
      ref={frameRef}
      title={title}
      src={src}
      sandbox="allow-scripts allow-forms allow-downloads allow-popups"
      referrerPolicy="no-referrer"
      onLoad={() => {
        pushTheme();
        pushVisibility();
      }}
      className={cn("absolute inset-0 size-full border-0 bg-paper", shown ? "block" : "hidden invisible")}
    />
  );
});

type PageSwitchItem = {
  id: string;
  title: string;
  scope: "channel" | "guild";
  dot: boolean;
  kindLabel: string;
};

const STAGE_MIN = { w: 384, h: 320 };
/** What the pane keeps around the panel: right-3 on both sides, top-12 and as much as bottom-3. */
const STAGE_ROOM = { w: 24, h: 60 };
const EDGES = [
  { id: "left", x: 1, y: 0, at: "inset-y-0 left-0 w-1.5 cursor-ew-resize pointer-coarse:w-4" },
  { id: "bottom", x: 0, y: 1, at: "inset-x-0 bottom-0 h-1.5 cursor-ns-resize pointer-coarse:h-4" },
  { id: "corner", x: 1, y: 1, at: "bottom-0 left-0 size-4 cursor-nesw-resize pointer-coarse:size-7" },
] as const;

/** The panel's left edge, bottom edge and the corner between, dragged to size it (its top right
 *  corner stays); a double click puts the default size back; the arrows by a step. */
function StageEdges({
  panel,
  onDrag,
  onSize,
}: {
  panel: RefObject<HTMLElement | null>;
  onDrag: (s: StageSize | null) => void;
  onSize: (s: StageSize | null) => void;
}) {
  const from = useRef<{ x: number; y: number; w: number; h: number; to: StageSize | null } | null>(null);
  const sized = (w: number, h: number): StageSize => {
    const pane = panel.current?.offsetParent;
    const fit = (v: number, min: number, max: number) => Math.round(Math.max(min, Math.min(v, max)));
    return {
      w: fit(w, STAGE_MIN.w, (pane?.clientWidth ?? innerWidth) - STAGE_ROOM.w),
      h: fit(h, STAGE_MIN.h, (pane?.clientHeight ?? innerHeight) - STAGE_ROOM.h),
    };
  };
  const end = (keep: boolean) => {
    const to = from.current?.to;
    from.current = null;
    if (to && keep) onSize(to);
    onDrag(null);
  };
  return EDGES.map((edge) => (
    <div
      key={edge.id}
      role="separator"
      aria-orientation={edge.x ? "vertical" : "horizontal"}
      aria-label={t("stage.resize")}
      data-stage-edge={edge.id}
      tabIndex={edge.id === "corner" ? -1 : 0}
      onPointerDown={(e) => {
        const el = panel.current;
        if (e.button !== 0 || !el) return;
        e.preventDefault();
        e.currentTarget.setPointerCapture?.(e.pointerId);
        from.current = { x: e.clientX, y: e.clientY, w: el.offsetWidth, h: el.offsetHeight, to: null };
      }}
      onPointerMove={(e) => {
        const f = from.current;
        if (!f || (!f.to && e.clientX === f.x && e.clientY === f.y)) return;
        f.to = sized(f.w + edge.x * (f.x - e.clientX), f.h + edge.y * (e.clientY - f.y));
        onDrag(f.to);
      }}
      onPointerUp={() => end(true)}
      onPointerCancel={() => end(false)}
      onDoubleClick={() => onSize(null)}
      onKeyDown={(e) => {
        const el = panel.current;
        const dx = edge.x * ({ ArrowLeft: 16, ArrowRight: -16 }[e.key] ?? 0);
        const dy = edge.y * ({ ArrowDown: 16, ArrowUp: -16 }[e.key] ?? 0);
        if (!el || (!dx && !dy)) return;
        e.preventDefault();
        onSize(sized(el.offsetWidth + dx, el.offsetHeight + dy));
      }}
      className={cn("absolute z-10 touch-none outline-none focus-visible:bg-ink-4/40", edge.at)}
    />
  ));
}

/** How long a frame out of sight is kept, ms: 空闲停止 as the server says it ("30m", "4h", "0" never
 *  let go); its default where the settings are not one's to read. */
function idleMs(v = "30m"): number {
  const unit = { h: 3_600_000, m: 60_000, s: 1000 };
  return [...v.matchAll(/([\d.]+)([hms])/g)].reduce((sum, [, n, u]) => sum + Number(n) * unit[u as keyof typeof unit], 0);
}

/** The channel page's place for its pages panel, which is drawn in StageLayer. */
export function StageSeat({ id }: { id: string }) {
  useLayoutEffect(() => seeChannel(id), [id]);
  return null;
}

/** One panel outside the chat keeps the same frame across channels, even for a shared page. */
export function StageLayer() {
  const at = useStageChannel();
  const frames = useStageFrames();
  const idle = idleMs(useSettings().data?.idleReap);
  useEffect(() => {
    const left = frames.filter((f) => f.leftAt).map((f) => f.leftAt);
    if (!idle || !left.length) return;
    const wait = Math.min(...left) + idle - Date.now();
    const timer = setTimeout(() => dropFrames(Date.now() - idle), Math.min(wait, 2 ** 31 - 1));
    return () => clearTimeout(timer);
  }, [frames, idle]);
  return (
    <div className="pointer-events-none absolute inset-0 overflow-clip">
      <StageOverlay id={at} />
    </div>
  );
}

export function StageOverlay({ id }: { id: string }) {
  useLang();
  const qc = useQueryClient();
  const phone = useMedia(PHONE);
  const stage = useResolvedStage(id);
  const [drawerOpen, setDrawerOpen] = useState(false);
  const asideRef = useRef<HTMLElement>(null);
  const [drag, setDrag] = useState<StageSize | null>(null);
  const size = drag ?? (stage.expanded ? null : stage.size);

  const isOpen = stage.shown && !!stage.activeTab;
  const { latestAt, guildPages, activeTab, pages, inlines, listed } = stage;
  const frames = useStageFrames();
  const mounted: WebPage | undefined = pages.find((p) => p.id === activeTab);
  const inline: InlineStagePage | undefined = mounted ? undefined : inlines.find((x) => x.id === activeTab);
  const title = mounted?.title ?? inline?.title ?? "";
  const serveURL = (mounted ? mounted.allowed && mounted.serve_url : inline?.url) || "";
  const inSight = isOpen && serveURL ? frameKey(id, activeTab) : "";
  useLayoutEffect(() => {
    reconcileFrames(id, listed ? pages : undefined, inlines);
  }, [id, listed, pages, inlines]);
  useLayoutEffect(() => {
    if (inSight) return seeFrame(id, activeTab, serveURL, title);
  }, [id, inSight, activeTab, serveURL, title]);

  // Close drawer when switching channels, viewport, or closing overlay.
  useEffect(() => {
    setDrawerOpen(false);
    setDrag(null);
  }, [id, phone, isOpen]);

  useEffect(() => {
    if (!isOpen) return;
    const onPointerDown = (e: PointerEvent) => {
      if (e.pointerType === "mouse" && e.button !== 0) return;
      const target = e.target instanceof Element ? e.target : null;
      if (!target) return;
      if (asideRef.current?.contains(target)) return;
      if (target.closest("[data-stage-trigger], [data-overlay-keep], [role='listbox'], [role='dialog'], [role='alertdialog']")) return;
      hideStage(id, latestAt, guildPages);
    };
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.defaultPrevented || e.key !== "Escape") return;
      if (document.querySelector("[role='dialog'], [role='alertdialog'], [role='menu'], [role='listbox']")) return;
      e.preventDefault();
      hideStage(id, latestAt, guildPages);
    };
    document.addEventListener("pointerdown", onPointerDown, true);
    document.addEventListener("keydown", onKeyDown);
    return () => {
      document.removeEventListener("pointerdown", onPointerDown, true);
      document.removeEventListener("keydown", onKeyDown);
    };
  }, [isOpen, id, latestAt, guildPages]);

  // Build ordered page items: current channel (inline + mounted channel) first, then guild shared.
  const { channelItems, guildItems, allItems } = useMemo(() => {
    const ch: PageSwitchItem[] = [];
    for (const inl of stage.inlines) {
      ch.push({ id: inl.id, title: inl.title, scope: "channel", dot: false, kindLabel: t("stage.static") });
    }
    for (const p of stage.channelPages) {
      ch.push({
        id: p.id,
        title: p.title,
        scope: "channel",
        dot: p.kind === "service" && p.proc_state === "running",
        kindLabel: p.kind === "service" ? `${t("stage.service")}${p.port ? ` :${p.port}` : ""}` : t("stage.static"),
      });
    }
    const gu: PageSwitchItem[] = [];
    for (const p of stage.guildPages) {
      gu.push({
        id: p.id,
        title: p.title,
        scope: "guild",
        dot: p.kind === "service" && p.proc_state === "running",
        kindLabel: p.kind === "service" ? `${t("stage.service")}${p.port ? ` :${p.port}` : ""}` : t("stage.static"),
      });
    }
    return { channelItems: ch, guildItems: gu, allItems: [...ch, ...gu] };
  }, [stage.inlines, stage.channelPages, stage.guildPages]);

  if (!isOpen && !frames.length) return null;

  const isGuild = mounted?.scope === "guild";
  const isRunning = mounted?.kind === "service" && mounted.proc_state === "running";
  const kindTag = mounted
    ? mounted.kind === "service"
      ? `${t("stage.service")}${mounted.port ? ` :${mounted.port}` : ""}`
      : t("stage.static")
    : t("stage.static");

  const multi = allItems.length > 1;

  const removePage = async () => {
    if (inline) {
      closeInlineWebPage(id, inline.id);
      if (stage.pages.length === 0 && stage.inlines.length <= 1) hideStage(id, stage.latestAt);
      return;
    }
    if (!mounted) return;
    try {
      await api.deleteWebPage(mounted.id);
      await qc.invalidateQueries({ queryKey: ["webpages", id] });
    } catch (e) {
      toast(t("err.action"), { error: true, description: errText(e) });
    }
  };

  const selectTab = (tabId: string) => {
    setStageTab(id, tabId);
    setDrawerOpen(false);
  };

  return (
    <aside
      ref={asideRef}
      aria-label={title}
      inert={!isOpen}
      className={cn(
        isOpen ? "g-fade pointer-events-auto flex" : "hidden invisible",
        "absolute flex-col overflow-hidden bg-paper shadow-[0_0_0_0.5px_var(--edge),var(--shadow-float)] select-none",
        phone
          ? "inset-x-2 top-11.5 bottom-[var(--phone-stage-foot)] z-30 rounded-xl"
          : cn(
              // One top right corner at both sizes: it grows left and down from where it is.
              "top-12 right-3 z-30 max-h-[calc(100%-3.75rem)] min-h-80 min-w-96 max-w-[calc(100%-1.5rem)] rounded-xl",
              drag ? "[&_iframe]:pointer-events-none" : "transition-[width,height] duration-(--dur-2) ease-(--ease-out) motion-reduce:transition-none",
              !size && (stage.expanded ? "h-[calc(100%-3.75rem)] w-[calc(100%-1.5rem)]" : "h-[68dvh] w-[min(44rem,56vw)]"),
            ),
      )}
      style={!phone && size ? { width: size.w, height: size.h } : undefined}
    >
      {/* Header Bar */}
      <div className={cn("relative flex shrink-0 items-center gap-1.5 border-b border-edge bg-paper px-2 text-xs text-ink-2", phone ? "h-10" : "h-10")}>
        {phone ? (
          <>
            {multi ? (
              <button
                type="button"
                aria-expanded={drawerOpen}
                onClick={() => setDrawerOpen((v) => !v)}
                className="g-press flex h-7 min-w-0 flex-1 items-center gap-1.5 rounded-md px-1.5 text-left hover:g-picked"
              >
                <span aria-hidden className={cn("size-1.5 shrink-0 rounded-full", isRunning ? "bg-run" : "bg-ink-4")} />
                <span className="min-w-0 truncate text-[13px] font-semibold text-ink">{title}</span>
                {isGuild && (
                  <span className="shrink-0 rounded bg-fill px-1.5 py-0.5 text-[10px] font-medium text-ink-2">
                    {t("stage.guild")}
                  </span>
                )}
                <ChevronDown size={13} className={cn("shrink-0 text-ink-3 transition-transform", drawerOpen && "rotate-z-180")} />
              </button>
            ) : (
              <span className="flex min-w-0 flex-1 items-center gap-1.5 px-1">
                <span aria-hidden className={cn("size-1.5 shrink-0 rounded-full", isRunning ? "bg-run" : "bg-ink-4")} />
                <span className="min-w-0 truncate text-[13px] font-semibold text-ink">{title}</span>
                {isGuild && (
                  <span className="shrink-0 rounded bg-fill px-1.5 py-0.5 text-[10px] font-medium text-ink-2">
                    {t("stage.guild")}
                  </span>
                )}
              </span>
            )}
          </>
        ) : multi ? (
          <div className="no-bar flex min-w-0 flex-1 items-center gap-0.5 overflow-x-auto" role="tablist">
            {channelItems.map((it) => {
              const active = it.id === stage.activeTab;
              return (
                <button
                  key={it.id}
                  type="button"
                  role="tab"
                  aria-selected={active}
                  onClick={() => selectTab(it.id)}
                  className={cn(
                    "g-press flex h-7 max-w-44 shrink-0 items-center gap-1.5 rounded-md px-2 text-xs whitespace-nowrap transition-colors",
                    active ? "g-picked font-semibold text-ink" : "text-ink-2 hover:bg-fill/70 hover:text-ink",
                  )}
                >
                  {it.dot && <span aria-hidden className="size-1.5 shrink-0 rounded-full bg-run" />}
                  <span className="truncate">{it.title}</span>
                </button>
              );
            })}
            {channelItems.length > 0 && guildItems.length > 0 && (
              <span aria-hidden className="mx-1 h-4 w-px shrink-0 bg-edge" />
            )}
            {guildItems.map((it) => {
              const active = it.id === stage.activeTab;
              return (
                <button
                  key={it.id}
                  type="button"
                  role="tab"
                  aria-selected={active}
                  onClick={() => selectTab(it.id)}
                  className={cn(
                    "g-press flex h-7 max-w-48 shrink-0 items-center gap-1.5 rounded-md px-2 text-xs whitespace-nowrap transition-colors",
                    active ? "g-picked font-semibold text-ink" : "text-ink-2 hover:bg-fill/70 hover:text-ink",
                  )}
                >
                  {it.dot && <span aria-hidden className="size-1.5 shrink-0 rounded-full bg-run" />}
                  <span className="shrink-0 rounded bg-fill px-1 py-0.5 text-[10px] font-medium text-ink-3">
                    {t("stage.guild")}
                  </span>
                  <span className="truncate">{it.title}</span>
                </button>
              );
            })}
          </div>
        ) : (
          <span className="flex min-w-0 flex-1 items-center gap-1.5 px-1 font-semibold text-ink">
            <MonitorCodeIcon size={14} className="shrink-0 text-ink-2" />
            <span className="truncate">{title}</span>
            {isGuild && (
              <span className="shrink-0 rounded bg-fill px-1.5 py-0.5 text-[10px] font-medium text-ink-3">
                {t("stage.guild")}
              </span>
            )}
            <span className="shrink-0 text-[11px] font-normal text-ink-3 tabular-nums">{kindTag}</span>
          </span>
        )}

        <div className="ml-auto flex shrink-0 items-center gap-1">
          {isOpen && mounted?.can_manage && !phone && <AccessControl channelId={id} page={mounted} />}
          {serveURL && (
            <Tip label={t("stage.reload")} side="bottom">
              <button
                type="button"
                aria-label={t("stage.reload")}
                onClick={() => reloadFrame(inSight)}
                className={KEY_BAR}
              >
                <RotateCw size={12} />
              </button>
            </Tip>
          )}
          {serveURL && (
            <Tip label={t("stage.newTab")} side="bottom">
              <a
                href={serveURL}
                target="_blank"
                rel="noopener noreferrer"
                aria-label={t("stage.newTab")}
                className={KEY_BAR}
              >
                <ExternalLink size={12} />
              </a>
            </Tip>
          )}
          {(mounted?.can_manage || inline) && (
            <Tip label={t("stage.remove")} side="bottom">
              <button
                type="button"
                aria-label={t("stage.remove")}
                onClick={() => void removePage()}
                className={cn(KEY_BAR, "hover:text-err")}
              >
                <Trash2 size={12} />
              </button>
            </Tip>
          )}
          {!phone && (
            <Tip label={stage.expanded ? t("stage.collapse") : t("stage.expand")} side="bottom">
              <button
                type="button"
                aria-label={stage.expanded ? t("stage.collapse") : t("stage.expand")}
                onClick={() => setStageExpanded(id, !stage.expanded)}
                className={KEY_BAR}
              >
                {stage.expanded ? <Minimize2 size={12} /> : <Maximize2 size={12} />}
              </button>
            </Tip>
          )}
        </div>
      </div>

      {/* Phone quick single-line horizontal page pills when multiple pages exist */}
      {phone && multi && (
        <div className="no-bar flex shrink-0 items-center gap-1.5 overflow-x-auto border-b border-edge bg-paper px-2.5 py-1.5">
          {allItems.map((it) => {
            const active = it.id === stage.activeTab;
            return (
              <button
                key={it.id}
                type="button"
                onClick={() => selectTab(it.id)}
                className={cn(
                  "g-press inline-flex h-7 shrink-0 items-center gap-1 rounded-md px-2.5 text-xs whitespace-nowrap transition-colors",
                  active ? "g-picked font-semibold text-ink" : "bg-fill/75 text-ink-2 hover:text-ink",
                )}
              >
                {it.dot && <span aria-hidden className="size-1.5 shrink-0 rounded-full bg-run" />}
                {it.scope === "guild" && <span className="text-[10px] text-ink-3">{t("stage.guild")}</span>}
                <span className="max-w-36 truncate">{it.title}</span>
              </button>
            );
          })}
        </div>
      )}

      {/* Phone full-width anchored drawer (grouped cleanly by Current Channel vs Group Shared) */}
      {phone && multi && drawerOpen && (
        <div
          role="listbox"
          aria-label={t("stage.pages")}
          className="absolute inset-x-0 top-10 z-20 max-h-[62%] overflow-y-auto border-b border-edge bg-paper p-2 shadow-[var(--shadow-float)]"
        >
          {channelItems.length > 0 && (
            <div className="mb-1">
              <div className="px-2 py-1 text-[11px] font-medium text-ink-3">{t("stage.channel")}</div>
              {channelItems.map((it) => {
                const active = it.id === stage.activeTab;
                return (
                  <button
                    key={it.id}
                    type="button"
                    role="option"
                    aria-selected={active}
                    onClick={() => selectTab(it.id)}
                    className={cn(
                      "flex w-full items-center gap-2.5 rounded-lg px-2.5 py-2 text-left text-xs",
                      active ? "g-picked font-semibold text-ink" : "text-ink-2 hover:bg-fill/70 hover:text-ink",
                    )}
                  >
                    <span aria-hidden className={cn("size-1.5 shrink-0 rounded-full", it.dot ? "bg-run" : "bg-ink-4")} />
                    <span className="min-w-0 flex-1">
                      <span className="block truncate text-[13px] text-ink">{it.title}</span>
                      <span className="block text-[11px] font-normal text-ink-3 tabular-nums">{it.kindLabel}</span>
                    </span>
                    {active && <Check size={13} className="shrink-0 text-ink" />}
                  </button>
                );
              })}
            </div>
          )}
          {guildItems.length > 0 && (
            <div>
              <div className="px-2 py-1 text-[11px] font-medium text-ink-3">{t("stage.guildShared")}</div>
              {guildItems.map((it) => {
                const active = it.id === stage.activeTab;
                return (
                  <button
                    key={it.id}
                    type="button"
                    role="option"
                    aria-selected={active}
                    onClick={() => selectTab(it.id)}
                    className={cn(
                      "flex w-full items-center gap-2.5 rounded-lg px-2.5 py-2 text-left text-xs",
                      active ? "g-picked font-semibold text-ink" : "text-ink-2 hover:bg-fill/70 hover:text-ink",
                    )}
                  >
                    <span aria-hidden className={cn("size-1.5 shrink-0 rounded-full", it.dot ? "bg-run" : "bg-ink-4")} />
                    <span className="min-w-0 flex-1">
                      <span className="block truncate text-[13px] text-ink">{it.title}</span>
                      <span className="block text-[11px] font-normal text-ink-3 tabular-nums">{it.kindLabel}</span>
                    </span>
                    {active && <Check size={13} className="shrink-0 text-ink" />}
                  </button>
                );
              })}
            </div>
          )}
        </div>
      )}

      {/* Live Page Body */}
      <div className="relative min-h-0 flex-1">
        {frames.map((frame) => (
          <SandboxedWebFrame
            key={`${frame.key}|${frame.url}|${frame.rev}`}
            url={frame.url}
            title={frame.title}
            layout={phone ? "phone" : "desktop"}
            rev={frame.rev}
            shown={frame.key === inSight && frame.url === serveURL}
          />
        ))}
        {mounted && !mounted.allowed ? (
          <div className="flex size-full flex-col items-center justify-center gap-2 p-6 text-ink-3">
            <Lock size={20} />
            <span className="text-sm">{t("stage.restricted")}</span>
          </div>
        ) : (
          !serveURL && <div className="flex size-full items-center justify-center p-6 text-sm text-ink-3">—</div>
        )}
      </div>
      {!phone && <StageEdges panel={asideRef} onDrag={setDrag} onSize={(s) => setStageSize(id, s)} />}
    </aside>
  );
}
