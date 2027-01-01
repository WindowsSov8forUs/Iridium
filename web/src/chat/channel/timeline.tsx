// Channel semantic zoom timeline view (kumo #1, #146, #148):
// - Consumes the single server-side chronological index (GET /v1/internal/channels/{id}/timeline?tz=),
//   prefetched on channel idle and cached in tab memory + dedicated IndexedDB "timeline" category
//   (when conf.chats is on) so opening draws the complete list without jumping.
// - Fixed-height 2-line rows keep date + HH:mm untruncated at any viewport width while giving the
//   1-line preview the full width of the chat column.
import { useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import { api } from "../../api/client";
import type { ChannelTimeline } from "../../api/types.gen";
import { loadTimeline, peekTimeline, saveTimeline } from "../../device/timelines";
import { t, useLang } from "../../i18n";
import { isFar } from "../../node";
import { errText } from "../../toast";
import { cn, Spinner } from "../../ui";
import { clock, markDay } from "../said";
import { MemberFace } from "./face";

const MAX_SENDERS = 3;
const inflight = new Map<string, Promise<ChannelTimeline>>();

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
  const [data, setData] = useState<ChannelTimeline | undefined>(() => peekTimeline(id));
  const [loading, setLoading] = useState(() => !peekTimeline(id));
  const [error, setError] = useState<string | null>(null);
  const [retryTick, setRetryTick] = useState(0);

  const prevId = useRef(id);
  if (prevId.current !== id) {
    prevId.current = id;
    const hit = peekTimeline(id);
    setData(hit);
    setLoading(!hit);
    setError(null);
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

  const listRef = useRef<HTMLDivElement>(null);
  const positioned = useRef<string | null>(null);
  useLayoutEffect(() => {
    const key = `${id}:${buckets.length}:${activeIdx}`;
    if (!buckets.length || positioned.current === key) return;
    positioned.current = key;
    const el = listRef.current?.querySelector<HTMLElement>(`[data-tl-idx="${activeIdx}"]`);
    el?.scrollIntoView({ block: "center", behavior: "auto" });
  }, [id, buckets.length, activeIdx]);

  return (
    <div
      ref={listRef}
      data-timeline-view=""
      className="g-fade no-bar absolute inset-0 z-[9] overflow-y-auto"
      style={{ paddingTop: top, paddingBottom: bottom }}
    >
      <div className="chat-scope mx-auto flex max-w-(--chat-w) flex-col gap-0.5 px-4 sm:px-6 phone:px-3.5">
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
          buckets.map((b, i) => {
            const active = i === activeIdx;
            return (
              <button
                key={`${b.first}-${b.last}`}
                type="button"
                data-tl-idx={i}
                data-tl-first={b.first}
                onClick={() => onPick(b.first)}
                className={cn(
                  "g-press flex h-14 w-full flex-col justify-center gap-0.5 rounded-lg px-2.5 text-left transition-colors hover:g-picked-row",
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
                            <MemberFace
                              member={snd.member}
                              name={snd.name}
                              agent={snd.agent}
                              avatar={far ? (snd.avatar ?? "") : snd.avatar}
                              size={16}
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
          })
        )}
      </div>
    </div>
  );
}
