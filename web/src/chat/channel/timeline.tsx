// Channel semantic zoom timeline view (kumo #1, #146, #148):
// - Consumes the single server-side chronological index (GET /v1/internal/channels/{id}/timeline?tz=),
//   prefetched on channel idle and cached in tab memory + dedicated IndexedDB "timeline" category
//   (when conf.chats is on) so opening draws the complete list without jumping.
// - Fixed-height 2-line rows (56px + 2px gap) are windowed around the viewport so channels with
//   hundreds of buckets open immediately without blocking the main thread.
import { memo, useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState, type RefObject, type UIEvent } from "react";
import { api } from "../../api/client";
import type { ChannelTimeline, TimelineBucket } from "../../api/types.gen";
import { useApps } from "../../data";
import { loadTimeline, peekTimeline, saveTimeline } from "../../device/timelines";
import { t, useLang } from "../../i18n";
import { isFar } from "../../node";
import { errText } from "../../toast";
import { cn, Spinner } from "../../ui";
import { clock, markDay } from "../said";
import { MemberPicView } from "./face";
import { useTimelineState } from "./timeline-ctl";

const MAX_SENDERS = 3;
const ROW_H = 56; // h-14 (--spacing: 4px)
const ROW_GAP = 2; // gap-0.5
const ROW_STRIDE = ROW_H + ROW_GAP;
const OVERSCAN = 5;
const SCROLL_STEP = ROW_STRIDE * 3;
const inflight = new Map<string, Promise<ChannelTimeline>>();
type AppsSnap = ReturnType<typeof useApps>["data"];

async function fetchTimeline(id: string): Promise<ChannelTimeline> {
  const prev = inflight.get(id);
  if (prev) return prev;
  const p = api
    .channelTimeline(id)
    .then(async (tl) => {
      await saveTimeline(id, tl);
      return tl;
    })
    .finally(() => {
      if (inflight.get(id) === p) inflight.delete(id);
    });
  inflight.set(id, p);
  return p;
}

/** Prefetches the channel's lightweight timeline on channel idle / hover / focus if missing or stale. */
export function prefetchTimeline(id: string, knownEnd = 0) {
  const hit = peekTimeline(id);
  if (hit && hit.end >= knownEnd && (hit.total > 0 || knownEnd === 0)) return;
  void loadTimeline(id).then((cached) => {
    if (cached && cached.end >= knownEnd && (cached.total > 0 || knownEnd === 0)) return;
    void fetchTimeline(id).catch(() => {});
  });
}

function formatBucketTime(at: number): string {
  if (!at) return "";
  const day = markDay(at);
  const hm = clock(at);
  return day ? `${day} ${hm}` : hm;
}

function centeredScroll(total: number, activeIdx: number, viewH: number, top: number, bottom: number): number {
  if (total <= 0 || activeIdx < 0) return 0;
  const bandH = Math.max(ROW_H, viewH - top - bottom);
  const maxScroll = Math.max(0, total * ROW_STRIDE - ROW_GAP - bandH);
  const raw = activeIdx * ROW_STRIDE - (bandH - ROW_H) / 2;
  return Math.max(0, Math.min(raw, maxScroll));
}

const TimelineRow = memo(function TimelineRow({
  bucket: b,
  idx,
  active,
  far,
  apps,
  onPick,
}: {
  bucket: TimelineBucket;
  idx: number;
  active: boolean;
  far: boolean;
  apps?: AppsSnap;
  onPick: (seq: number) => void;
}) {
  return (
    <button
      type="button"
      data-tl-idx={idx}
      data-tl-first={b.first}
      onClick={() => onPick(b.first)}
      className={cn(
        "g-press flex h-14 w-full shrink-0 flex-col justify-center gap-0.5 rounded-lg px-2.5 text-left transition-colors [contain:layout_style] hover:g-picked-row",
        active && "g-picked",
      )}
    >
      <span className="flex w-full items-center gap-2">
        <span data-tl-time="" className="shrink-0 whitespace-nowrap text-xs text-ink-3 tabular-nums">
          {formatBucketTime(b.at)}
        </span>
        <span className="ml-auto flex shrink-0 items-center gap-2">
          {!!b.senders?.length && (
            <span className="flex items-center">
              {b.senders.slice(0, MAX_SENDERS).map((snd, si) => (
                <span
                  key={snd.member}
                  className="grid rounded-face ring-[1.5px] ring-paper"
                  style={{ marginLeft: si ? -5 : 0, zIndex: MAX_SENDERS - si }}
                >
                  <MemberPicView
                    member={snd.member}
                    name={snd.name}
                    agent={snd.agent}
                    avatar={far ? (snd.avatar ?? "") : snd.avatar}
                    size={16}
                    apps={apps}
                  />
                </span>
              ))}
            </span>
          )}
          <span className="text-xs text-ink-3 tabular-nums">
            {t("timeline.count", { n: b.count })}
          </span>
        </span>
      </span>
      <span className={cn("w-full truncate text-sm leading-5", b.preview ? "text-ink" : "text-ink-3")}>
        {b.preview || t("timeline.media")}
      </span>
    </button>
  );
});

export function TimelineView({
  id,
  logEnd,
  anchorSeq,
  top,
  bottom,
  onPick,
}: {
  id: string;
  logEnd: number;
  anchorSeq?: number;
  top: number;
  bottom: number;
  onPick: (seq: number) => void;
}) {
  useLang();
  const far = isFar(id);
  const apps = useApps().data;
  const [data, setData] = useState<ChannelTimeline | undefined>(() => peekTimeline(id));
  const [loading, setLoading] = useState(() => !peekTimeline(id));
  const [error, setError] = useState<string | null>(null);
  const [retryTick, setRetryTick] = useState(0);
  const onPickRef = useRef(onPick);
  onPickRef.current = onPick;
  const handlePick = useCallback((seq: number) => onPickRef.current(seq), []);

  const listRef = useRef<HTMLDivElement>(null);
  const [win, setWin] = useState<{ top: number | null; height: number }>(() => ({
    top: null,
    height: typeof window !== "undefined" && window.innerHeight > 0 ? window.innerHeight : 720,
  }));
  const scrollRef = useRef(0);
  const positioned = useRef<string | null>(null);

  const prevId = useRef(id);
  if (prevId.current !== id) {
    prevId.current = id;
    positioned.current = null;
    scrollRef.current = 0;
    const hit = peekTimeline(id);
    setData(hit);
    setLoading(!hit);
    setError(null);
    if (win.top !== null) setWin((w) => ({ ...w, top: null }));
  }

  useEffect(() => {
    let live = true;
    void (async () => {
      const cached = peekTimeline(id) ?? (await loadTimeline(id));
      if (!live) return;
      if (cached) {
        setData(cached);
        setLoading(false);
        setError(null);
      }
      if (cached && cached.end >= logEnd && (cached.total > 0 || logEnd === 0)) return;
      if (!cached) {
        setLoading(true);
        setError(null);
      }
      try {
        const fresh = await fetchTimeline(id);
        if (!live) return;
        setData(fresh);
        setError(null);
      } catch (e) {
        if (!live) return;
        if (!cached) setError(errText(e) || t("timeline.failed"));
      } finally {
        if (live) setLoading(false);
      }
    })();
    return () => {
      live = false;
    };
  }, [id, logEnd, retryTick]);

  const buckets = data?.buckets ?? [];
  const activeIdx = useMemo(() => {
    if (!buckets.length) return -1;
    if (anchorSeq !== undefined) {
      const i = buckets.findIndex((b) => anchorSeq >= b.first && anchorSeq <= b.last);
      if (i >= 0) return i;
    }
    return buckets.length - 1;
  }, [buckets, anchorSeq]);

  const posKey = buckets.length > 0 ? `${id}:1` : null;

  useEffect(() => {
    const el = listRef.current;
    if (!el || typeof ResizeObserver === "undefined") return;
    const ro = new ResizeObserver(() => {
      const h = el.clientHeight;
      if (h > 0) setWin((w) => (Math.abs(w.height - h) < 4 ? w : { ...w, height: h }));
    });
    ro.observe(el);
    return () => ro.disconnect();
  }, []);

  useLayoutEffect(() => {
    if (!posKey || positioned.current === posKey) return;
    positioned.current = posKey;
    const el = listRef.current;
    const target = centeredScroll(buckets.length, activeIdx, win.height, top, bottom);
    if (el) el.scrollTop = target;
    scrollRef.current = target;
  }, [posKey, buckets.length, activeIdx, top, bottom, win.height]);

  const onScroll = (e: UIEvent<HTMLDivElement>) => {
    const el = e.currentTarget;
    const next = el.scrollTop;
    const h = el.clientHeight || win.height;
    const maxScroll = Math.max(0, el.scrollHeight - el.clientHeight);
    const atEdge = (next <= 0 && scrollRef.current > 0) || (maxScroll > 0 && next >= maxScroll && scrollRef.current < maxScroll);
    if (atEdge || Math.abs(next - scrollRef.current) >= SCROLL_STEP) {
      scrollRef.current = next;
      setWin((w) => (w.top === next && w.height === h ? w : { top: next, height: h }));
    }
  };

  // On the first frame before useLayoutEffect positions the scroller, compute the window around
  // activeIdx directly so opening never mounts rows from the wrong end of a large channel.
  const effectiveTop = posKey && positioned.current !== posKey
    ? centeredScroll(buckets.length, activeIdx, win.height, top, bottom)
    : (win.top ?? scrollRef.current);
  const firstVisible = Math.floor(Math.max(0, effectiveTop - top) / ROW_STRIDE);
  const lastVisible = Math.ceil((effectiveTop + win.height) / ROW_STRIDE);
  const start = Math.max(0, Math.min(firstVisible - OVERSCAN, Math.max(0, buckets.length - 1)));
  const end = Math.min(buckets.length, lastVisible + OVERSCAN);
  const topSpacer = start * ROW_STRIDE;
  const bottomSpacer = Math.max(0, (buckets.length - end) * ROW_STRIDE);

  return (
    <div
      ref={listRef}
      data-timeline-view=""
      onScroll={onScroll}
      className="g-fade no-bar absolute inset-0 z-[9] overflow-y-auto [contain:strict]"
      style={{ paddingTop: top, paddingBottom: bottom }}
    >
      <div className="chat-scope mx-auto flex max-w-(--chat-w) flex-col px-4 sm:px-6 phone:px-3.5">
        {loading && !buckets.length ? (
          <div className="flex items-center justify-center gap-2 py-16 text-xs text-ink-3">
            <Spinner />
            <span>{t("timeline.loading")}</span>
          </div>
        ) : error && !buckets.length ? (
          <div data-timeline-error="" className="flex flex-col items-center gap-2 py-16 text-center">
            <p className="m-0 text-sm text-ink-2">{t("timeline.failed")}</p>
            {error !== t("timeline.failed") && <p className="m-0 max-w-xs text-xs text-ink-3">{error}</p>}
            <button
              type="button"
              data-timeline-retry=""
              onClick={() => setRetryTick((n) => n + 1)}
              className="g-press mt-1 h-8 cursor-pointer rounded-md px-3 text-xs font-medium text-ink-2 hover:g-picked hover:text-ink"
            >
              {t("msg.retry")}
            </button>
          </div>
        ) : !buckets.length ? (
          <p className="m-0 py-16 text-center text-sm text-ink-3">{t("timeline.empty")}</p>
        ) : (
          <>
            {topSpacer > 0 && <div aria-hidden style={{ height: topSpacer }} />}
            <div className="flex flex-col gap-0.5">
              {buckets.slice(start, end).map((b, offset) => {
                const i = start + offset;
                return (
                  <TimelineRow
                    key={`${b.first}-${b.last}`}
                    bucket={b}
                    idx={i}
                    active={i === activeIdx}
                    far={far}
                    apps={apps}
                    onPick={handlePick}
                  />
                );
              })}
            </div>
            {bottomSpacer > 0 && <div aria-hidden style={{ height: bottomSpacer }} />}
          </>
        )}
      </div>
    </div>
  );
}

/** Isolated overlay wrapper subscribing to the external timeline open state so toggling the
 *  timeline never re-renders ChannelPage or the underlying conversation DOM tree. */
export const TimelineLayer = memo(function TimelineLayer({
  id,
  logEnd,
  top,
  bottom,
  chatWrap,
  onPick,
  onClose,
}: {
  id: string;
  logEnd: number;
  top: number;
  bottom: number;
  chatWrap: RefObject<HTMLDivElement | null>;
  onPick: (seq: number) => void;
  onClose: () => void;
}) {
  const { open, anchor } = useTimelineState(id);

  useLayoutEffect(() => {
    const el = chatWrap.current;
    if (!el) return;
    el.toggleAttribute("data-tl-open", open);
    if (open) el.setAttribute("aria-hidden", "true");
    else el.removeAttribute("aria-hidden");
    return () => {
      el.removeAttribute("data-tl-open");
      el.removeAttribute("aria-hidden");
    };
  }, [open, chatWrap]);

  useEffect(() => {
    if (!open) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== "Escape" || e.defaultPrevented) return;
      if (document.querySelector('[role="dialog"], [role="menu"]')) return;
      const el = e.target as HTMLElement | null;
      if (el?.closest?.("input, textarea, select, [contenteditable='true']")) return;
      e.preventDefault();
      onClose();
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [open, onClose]);

  if (!open) return null;
  return (
    <TimelineView
      id={id}
      logEnd={logEnd}
      anchorSeq={anchor}
      top={top}
      bottom={bottom}
      onPick={onPick}
    />
  );
});
