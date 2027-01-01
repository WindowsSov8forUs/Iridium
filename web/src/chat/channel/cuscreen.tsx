// Top-of-pane live ICU preview and low-bandwidth interactive remote control (desktop + mobile RDP-style).
// Renders binary dirty-tile JPEG frames onto one persistent <canvas> inside ChannelPage (never portaled
// into the phone bottom dock and never covering the desktop left sidebar).
import { faultOf } from "../../faults";
import { errText, failed } from "../../toast";
import { writeText } from "../../clipboard";
import { useQueryClient } from "@tanstack/react-query";
import {
  ArrowDown,
  ArrowLeft,
  ArrowUp,
  Gauge,
  Home,
  Keyboard,
  Laptop,
  Maximize2,
  Minimize2,
  Monitor,
  MousePointer,
  MousePointerClick,
  Pause,
  Play,
  Smartphone,
  Square,
  ZoomIn,
} from "lucide-react";
import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { api } from "../../api/client";
import { useQuery } from "../../api/query";
import type { App, CUAction, Phones, CUHostInfo, CUInput, CULiveState, PhoneInput } from "../../api/types.gen";
import { Choose, type ChooseOption } from "../../choose";
import { phonesEntryQ, cuHostsQ, useApps, useCUAccess, useHostAccess, useMachines } from "../../data";
import { t, useLang } from "../../i18n";
import { phoneStateText } from "../../phones";
import { KEY } from "../../rows";
import { MachineFace, type Machine } from "../../machines";
import { farNode, NODE_TYPE } from "../../node";
import { useAhead } from "../../prefetch";
import { useCarried } from "../../store";
import { cn, PeerFace, PHONE, ServerFace, Tip, useMedia } from "../../ui";
import {
  clientToCanvasNorm,
  CUFrameDecoder,
  setPhoneVideoFailed,
  dismissCUScreen,
  formatBytesCompact,
  isCUScreenShown,
  cuInputQueue,
  mapKeyboardEventToCU,
  objectContainRect,
  onCUScreenResetForTest,
  paintCUPacket,
  CU_HOME,
  setCUScreenMode,
  takeCUScreenTarget,
  useCUDismissedSeq,
  useCUScreenTarget,
  setCUHighFps,
  useCUHighFps,
  useCUScreenAuto,
  useCUScreenMode,
} from "./custream";
import { useCUAgentRunning } from "./stagestate";

type StreamStatus = "connecting" | "live" | "idle" | "paused" | "error";
type StreamTier = "mini" | "large" | "high";
type PhoneTouchMode = "trackpad" | "direct";

interface StreamStats {
  status: StreamStatus;
  fps: number;
  lastBytes: number;
  target: string;
  host: string;
  os: string;
  error: string;
  errorCode?: string;
  hasFrame: boolean;
  frameW: number;
  frameH: number;
  revoked?: boolean;
}

const EMPTY_STATS: StreamStats = {
  status: "connecting",
  fps: 0,
  lastBytes: 0,
  target: "",
  host: "",
  os: "",
  error: "",
  errorCode: "",
  hasFrame: false,
  frameW: 0,
  frameH: 0,
};

function useDocVisible(): boolean {
  const [vis, setVis] = useState(() => (typeof document === "undefined" ? true : document.visibilityState !== "hidden"));
  useEffect(() => {
    const onVis = () => setVis(document.visibilityState !== "hidden");
    document.addEventListener("visibilitychange", onVis);
    return () => document.removeEventListener("visibilitychange", onVis);
  }, []);
  return vis;
}

/** How long an unsubscribed session stream stays connected across channel switches before closing. */
export const CU_STREAM_KEEP_WARM_MS = 60_000;
/** Shortened warm stream retention while the browser tab is hidden. */
export const CU_STREAM_HIDDEN_WARM_MS = 3_000;
const MAX_WARM_STREAMS = 4;
const MAX_CACHED_SLOTS = 12;

function releaseCanvas(canvas: HTMLCanvasElement) {
  canvas.width = 0;
  canvas.height = 0;
}

function warmKeepMs(docVisible?: boolean): number {
  const visible = docVisible ?? (typeof document === "undefined" || document.visibilityState !== "hidden");
  return visible ? CU_STREAM_KEEP_WARM_MS : CU_STREAM_HIDDEN_WARM_MS;
}

interface StreamOpts {
  visible: boolean;
  paused: boolean;
  isPhone?: boolean;
  usePhoneStream?: boolean;
  computer?: string;
  channel?: string;
  windowId?: number;
  displayId?: number;
  tier: StreamTier;
}

interface SlotSubscriber {
  getCanvas: () => HTMLCanvasElement | null;
  onStats: (next: StreamStats) => void;
}

interface StreamSlot {
  key: string;
  targetKey: string;
  isPhone: boolean;
  buffer: HTMLCanvasElement;
  stats: StreamStats;
  runningUrl: string;
  gen: number;
  ac: AbortController | null;
  retryTimer?: ReturnType<typeof setTimeout>;
  idleTimer?: ReturnType<typeof setTimeout>;
  warmTimer?: ReturnType<typeof setTimeout>;
  lastDetachedAt: number;
  videoDecoder?: VideoDecoder | null;
  videoCfg?: string;
  videoFallback?: boolean;
  hiddenDuringVideo?: boolean;
  lastVideoBytes: number;
  lastStatsAt: number;
  frameTimes: number[];
  subs: Set<SlotSubscriber>;
}

const slotPool = new Map<string, StreamSlot>();
// Computers that stopped screen capture for this viewer; keyed by computer ref/host so
// neither window/display changes nor switching channels to the same computer auto-reconnects.
const stoppedComputers = new Map<string, string>();

function stopKeysOf(...refs: Array<string | undefined>): string[] {
  const out: string[] = [];
  for (const r of refs) {
    const k = r?.trim();
    if (k && !out.includes(k)) out.push(k);
  }
  if (out.length === 0) out.push("__local__");
  return out;
}

function stoppedMessageOf(...refs: Array<string | undefined>): string | undefined {
  for (const k of stopKeysOf(...refs)) {
    const msg = stoppedComputers.get(k);
    if (msg !== undefined) return msg;
  }
  return undefined;
}

// Computer VP8 capability probe and failure tracking stay strictly separate from phoneVideoFailed.
let vp8Supported: boolean | null = null;
let vp8Probe: Promise<boolean> | null = null;
let vp8VisBound = false;
const vp8Listeners = new Set<() => void>();
const computerVideoFailed = new Set<string>();

function isComputerVideoFailed(host: string): boolean {
  return host !== "" && computerVideoFailed.has(host);
}

function setComputerVideoFailed(host: string, failed: boolean) {
  if (!host) return;
  if (failed) computerVideoFailed.add(host);
  else computerVideoFailed.delete(host);
}

function streamComputerKey(url: string): string {
  try {
    return new URL(url, "http://localhost").searchParams.get("computer") || "__local__";
  } catch {
    return "__local__";
  }
}

function bindVP8VisibilityListener() {
  if (vp8VisBound || typeof document === "undefined") return;
  vp8VisBound = true;
  document.addEventListener("visibilitychange", () => {
    if (document.visibilityState === "hidden") {
      slotPool.forEach((slot) => {
        if (slot.videoDecoder || /[?&]video=vp8(&|$)/.test(slot.runningUrl)) {
          slot.hiddenDuringVideo = true;
        }
      });
    } else if (document.visibilityState === "visible") {
      slotPool.forEach((slot) => {
        if (slot.hiddenDuringVideo && /[?&]video=vp8(&|$)/.test(slot.runningUrl) && (!slot.videoDecoder || slot.videoDecoder.state === "closed")) {
          slot.hiddenDuringVideo = false;
          startSlotStream(slot, slot.runningUrl);
        }
      });
    }
  });
}

function ensureVP8Probe() {
  bindVP8VisibilityListener();
  if (vp8Supported !== null || vp8Probe) return;
  if (typeof VideoDecoder !== "function" || typeof VideoDecoder.isConfigSupported !== "function") {
    vp8Supported = false;
    return;
  }
  vp8Probe = VideoDecoder.isConfigSupported({ codec: "vp8" })
    .then((res) => {
      vp8Supported = res?.supported === true;
      return vp8Supported;
    })
    .catch(() => {
      vp8Supported = false;
      return false;
    })
    .finally(() => {
      vp8Probe = null;
      vp8Listeners.forEach((fn) => fn());
    });
}

function stripVideoParam(url: string): string {
  const idx = url.indexOf("?");
  if (idx < 0) return url;
  const path = url.slice(0, idx);
  const p = new URLSearchParams(url.slice(idx + 1));
  p.delete("video");
  const rest = p.toString();
  return rest ? `${path}?${rest}` : path;
}

export function resetComputerVP8ForTest() {
  vp8Supported = null;
  vp8Probe = null;
  computerVideoFailed.clear();
  vp8Listeners.clear();
  slotPool.forEach((slot) => {
    slot.hiddenDuringVideo = false;
    slot.videoFallback = false;
  });
}

function makeSlotKey(opts: { channel?: string; computer?: string }): string {
  return `${opts.channel ?? ""}\0${opts.computer ?? ""}`;
}

function makeTargetKey(opts: { computer?: string; windowId?: number; displayId?: number }): string {
  if (!opts.computer) return "";
  return `${opts.computer}\0${opts.windowId ?? 0}\0${opts.displayId ?? 0}`;
}

function blitCanvas(src: HTMLCanvasElement, dst: HTMLCanvasElement): boolean {
  if (src === dst || src.width <= 0 || src.height <= 0) return false;
  if (dst.width !== src.width || dst.height !== src.height) {
    dst.width = src.width;
    dst.height = src.height;
  }
  const ctx = dst.getContext("2d");
  if (!ctx) return false;
  ctx.drawImage(src, 0, 0);
  return true;
}

function publishSlotStats(slot: StreamSlot, next: StreamStats) {
  slot.stats = next;
  slot.subs.forEach((sub) => sub.onStats(next));
}

function closeSlotVideo(slot: StreamSlot) {
  if (slot.videoDecoder) {
    try {
      slot.videoDecoder.close();
    } catch {
      // Decoder may already be closed after an error.
    }
    slot.videoDecoder = null;
    slot.videoCfg = "";
  }
  slot.lastVideoBytes = 0;
  slot.frameTimes.length = 0;
}

function clearSlotCanvas(slot: StreamSlot) {
  closeSlotVideo(slot);
  slot.buffer.width = 0;
  slot.buffer.height = 0;
  slot.subs.forEach((sub) => {
    const dst = sub.getCanvas();
    if (dst) {
      const ctx = dst.getContext("2d");
      if (ctx) ctx.clearRect(0, 0, dst.width, dst.height);
    }
  });
}

function clearTargetFrames(slot: StreamSlot) {
  clearSlotCanvas(slot);
  if (!slot.targetKey) return;
  for (const sl of slotPool.values()) {
    if (sl === slot || sl.targetKey !== slot.targetKey) continue;
    clearSlotCanvas(sl);
    publishSlotStats(sl, { ...sl.stats, hasFrame: false, frameW: 0, frameH: 0, fps: 0 });
  }
}

function stopSlotStream(slot: StreamSlot, nextStatus?: StreamStatus) {
  slot.gen++;
  closeSlotVideo(slot);
  if (nextStatus === "idle" || nextStatus === "paused") slot.videoFallback = false;
  clearTimeout(slot.retryTimer);
  clearTimeout(slot.idleTimer);
  clearTimeout(slot.warmTimer);
  slot.retryTimer = undefined;
  slot.idleTimer = undefined;
  slot.warmTimer = undefined;
  const prevAc = slot.ac;
  slot.ac = null;
  slot.runningUrl = "";
  prevAc?.abort();
  if (nextStatus && (slot.stats.status !== nextStatus || slot.stats.fps !== 0)) {
    publishSlotStats(slot, { ...slot.stats, status: nextStatus, fps: 0 });
  }
}

function trimSlotCaches() {
  // Evict oldest unsubscribed warm HTTP streams past MAX_WARM_STREAMS while keeping their cached frames.
  const warmIdle: StreamSlot[] = [];
  for (const sl of slotPool.values()) {
    if (sl.subs.size === 0 && (sl.ac !== null || sl.retryTimer !== undefined)) {
      warmIdle.push(sl);
    }
  }
  if (warmIdle.length > MAX_WARM_STREAMS) {
    warmIdle.sort((a, b) => a.lastDetachedAt - b.lastDetachedAt);
    for (let i = 0; i < warmIdle.length - MAX_WARM_STREAMS; i++) {
      stopSlotStream(warmIdle[i]!, "idle");
    }
  }

  // Bound total cached offscreen canvases in LRU insertion order and zero evicted backing stores immediately.
  if (slotPool.size > MAX_CACHED_SLOTS) {
    for (const [k, sl] of slotPool) {
      if (slotPool.size <= MAX_CACHED_SLOTS) break;
      if (sl.subs.size === 0 && sl.ac === null && sl.retryTimer === undefined) {
        stopSlotStream(sl);
        releaseCanvas(sl.buffer);
        slotPool.delete(k);
      }
    }
  }
}

function findTargetDonor(tKey: string, skip: StreamSlot): StreamSlot | undefined {
  let donor: StreamSlot | undefined;
  for (const sl of slotPool.values()) {
    if (sl === skip || sl.targetKey !== tKey || !sl.stats.hasFrame) continue;
    if (sl.buffer.width > 0 && sl.buffer.height > 0 && sl.stats.frameW > 0 && sl.stats.frameH > 0) {
      donor = sl;
    }
  }
  return donor;
}

function tightenHiddenWarmTimers() {
  const now = Date.now();
  for (const sl of slotPool.values()) {
    if (sl.subs.size === 0 && (sl.ac !== null || sl.retryTimer !== undefined)) {
      if (sl.isPhone) {
        stopSlotStream(sl, "idle");
        continue;
      }
      const elapsed = sl.lastDetachedAt > 0 ? Math.max(0, now - sl.lastDetachedAt) : 0;
      const delay = Math.max(0, CU_STREAM_HIDDEN_WARM_MS - elapsed);
      clearTimeout(sl.warmTimer);
      sl.warmTimer = setTimeout(() => stopSlotStream(sl, "idle"), delay);
    }
  }
}

function getOrCreateSlot(key: string, opts: StreamOpts, active: boolean, hasTarget: boolean): StreamSlot {
  const tKey = makeTargetKey(opts);
  let slot = slotPool.get(key);
  if (slot) {
    // Touch LRU order.
    slotPool.delete(key);
    slotPool.set(key, slot);
    slot.targetKey = tKey;
    if (opts.isPhone) slot.isPhone = true;
  } else {
    const buf = typeof document !== "undefined" ? document.createElement("canvas") : ({ width: 0, height: 0, getContext: () => null } as unknown as HTMLCanvasElement);
    slot = {
      key,
      targetKey: tKey,
      isPhone: !!opts.isPhone,
      buffer: buf,
      stats: {
        ...EMPTY_STATS,
        host: opts.computer ?? "",
        status: !hasTarget ? "error" : opts.paused ? "paused" : active ? "connecting" : "idle",
      },
      runningUrl: "",
      gen: 0,
      ac: null,
      lastDetachedAt: 0,
      lastVideoBytes: 0,
      lastStatsAt: 0,
      frameTimes: [],
      subs: new Set(),
    };
    slotPool.set(key, slot);
  }

  // Seed a fresh session slot directly from an existing warm slotPool entry matching (computer, window, display)
  // so switching to another channel on the same host shows its last image on frame 0 without duplicating 12 canvases.
  if (!slot.stats.hasFrame && tKey) {
    const donor = findTargetDonor(tKey, slot);
    if (donor && blitCanvas(donor.buffer, slot.buffer)) {
      slot.stats = {
        ...slot.stats,
        status: opts.paused ? "paused" : "idle",
        hasFrame: true,
        frameW: donor.stats.frameW,
        frameH: donor.stats.frameH,
        host: donor.stats.host || opts.computer || "",
        os: donor.stats.os,
        target: donor.stats.target,
        error: "",
      };
    }
  }
  return slot;
}

function startSlotStream(slot: StreamSlot, url: string) {
  stopSlotStream(slot);
  const myGen = ++slot.gen;
  slot.runningUrl = url;
  let retryMs = 1000;

  const isStale = () => slot.gen !== myGen;

  const resetIdle = (ms = 3000) => {
    clearTimeout(slot.idleTimer);
    slot.idleTimer = setTimeout(() => {
      if (!isStale() && slot.stats.status === "live") {
        publishSlotStats(slot, { ...slot.stats, status: "idle", fps: 0, lastBytes: slot.lastVideoBytes || slot.stats.lastBytes });
      }
    }, ms);
  };

  const connect = async () => {
    if (isStale()) return;
    closeSlotVideo(slot);
    const ac = new AbortController();
    slot.ac = ac;
    // Keep any cached frame & non-connecting status up while reconnecting in the background.
    publishSlotStats(slot, {
      ...slot.stats,
      status: slot.stats.hasFrame ? (slot.stats.status === "paused" || slot.stats.status === "error" ? "idle" : slot.stats.status) : "connecting",
      error: "",
      errorCode: "",
    });

    try {
      const res = await fetch(url, { signal: ac.signal, credentials: "same-origin", cache: "no-store" });
      if (!res.ok) {
        let msg = `${res.status}`;
        try {
          const body = (await res.json()) as { error?: string; message?: string };
          msg = body.error || body.message || msg;
        } catch {
          // Non-JSON error body.
        }
        const revoked = res.status === 401 || res.status === 403;
        const clearFrame = revoked || (res.status === 501 && slot.isPhone);
        if (!isStale()) {
          if (clearFrame) clearTargetFrames(slot);
          publishSlotStats(slot, {
            ...slot.stats,
            status: "error",
            error: msg,
            errorCode: "",
            fps: 0,
            ...(clearFrame ? { hasFrame: false, frameW: 0, frameH: 0 } : {}),
            revoked,
          });
        }
        if (revoked || res.status === 501) {
          if (!isStale()) {
            slot.ac = null;
            slot.runningUrl = "";
          }
          return;
        }
        throw new Error(msg);
      }
      if (!res.body) throw new Error("empty stream body");

      retryMs = 1000;
      const streamId = res.headers?.get("X-Iridium-Stream")?.trim() || "";
      let processedBytes = 0;
      let sentAckBytes = -1;
      let ackInFlight = false;
      let ackDisabled = !streamId;
      let ackIntervalMs = 200;
      let lastFailedBytes = -1;
      let failCount = 0;
      let lastAckAt = -1;
      let ackTimer: ReturnType<typeof setTimeout> | undefined;
      const clearAck = () => {
        if (ackTimer !== undefined) {
          clearTimeout(ackTimer);
          ackTimer = undefined;
        }
      };
      const onAckFail = (bytes: number) => {
        if (isStale() || ac.signal.aborted) return;
        ackIntervalMs = Math.min(ackIntervalMs * 2, 8000);
        if (lastFailedBytes === bytes) {
          failCount++;
        } else {
          lastFailedBytes = bytes;
          failCount = 1;
        }
      };
      const sendAck = () => {
        if (ackDisabled || ackInFlight || isStale() || ac.signal.aborted) return;
        if (processedBytes <= sentAckBytes) return;
        if (processedBytes === lastFailedBytes && failCount >= 3) return;
        const wait = lastAckAt < 0 ? 0 : Math.max(0, ackIntervalMs - (performance.now() - lastAckAt));
        if (wait > 0) {
          if (ackTimer === undefined) {
            ackTimer = setTimeout(() => {
              ackTimer = undefined;
              sendAck();
            }, wait);
          }
          return;
        }
        const bytes = processedBytes;
        ackInFlight = true;
        lastAckAt = performance.now();
        void fetch("/v1/internal/cu/stream/ack", {
          method: "POST",
          credentials: "same-origin",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({ stream: streamId, bytes }),
          signal: ac.signal,
        })
          .then((ackRes) => {
            if (ackRes.status >= 400 && ackRes.status < 500) {
              ackDisabled = true;
              clearAck();
              return;
            }
            if (ackRes.ok) {
              sentAckBytes = Math.max(sentAckBytes, bytes);
              ackIntervalMs = 200;
              lastFailedBytes = -1;
              failCount = 0;
            } else {
              onAckFail(bytes);
            }
          })
          .catch(() => onAckFail(bytes))
          .finally(() => {
            ackInFlight = false;
            if (!ackDisabled && !isStale() && !ac.signal.aborted && processedBytes > sentAckBytes && !(processedBytes === lastFailedBytes && failCount >= 3)) {
              sendAck();
            }
          });
      };
      const handlePacket = async (pkt: ReturnType<CUFrameDecoder["push"]>[number]): Promise<"ok" | "abort"> => {
        const h = pkt.header;
        if (h.kind === "keepalive") return "ok";
        if (h.os === "android") slot.isPhone = true;
        if (h.kind === "error") {
          closeSlotVideo(slot);
          if (h.errorCode === "cu_stopped") {
            clearTimeout(slot.retryTimer);
            clearTimeout(slot.idleTimer);
            clearTimeout(slot.warmTimer);
            slot.retryTimer = undefined;
            slot.idleTimer = undefined;
            slot.warmTimer = undefined;
            slot.ac = null;
            slot.runningUrl = "";
            const name = hostShort(h.host || slot.stats.host);
            const msg = name ? t("cu.stoppedOn", { host: name }) : t("code.cu_stopped");
            for (const k of stopKeysOf(streamComputerKey(url), h.host, slot.stats.host)) {
              stoppedComputers.set(k, msg);
            }
            publishSlotStats(slot, {
              ...slot.stats,
              status: "paused",
              error: msg,
              errorCode: "cu_stopped",
              fps: 0,
              ...(h.os ? { os: h.os } : {}),
              revoked: false,
            });
            return "abort";
          }
          const clearFrame = !!h.clear || slot.isPhone || slot.stats.os === "android" || h.os === "android";
          if (clearFrame) clearTargetFrames(slot);
          publishSlotStats(slot, {
            ...slot.stats,
            status: "error",
            error: h.errorCode ? phoneErrorText(h.errorCode, h.error) : h.error || t("cu.offline"),
            errorCode: h.errorCode || "",
            fps: 0,
            ...(clearFrame ? { hasFrame: false, frameW: 0, frameH: 0 } : {}),
            ...(h.os ? { os: h.os } : {}),
            revoked: false,
          });
          return "ok";
        }
        if (h.kind === "video") {
          const data = pkt.slices[0];
          if (!data || typeof VideoDecoder !== "function") return "ok";
          const isComputerVP8 = !slot.isPhone && (h.mime === "vp8" || /[?&]video=vp8(&|$)/.test(url));
          const hostKey = h.host || slot.stats.host || slot.targetKey.split("\0")[0] || "";
          const paramKey = streamComputerKey(url);
          const fallback = () => {
            if (isStale()) return;
            const hiddenNow = typeof document !== "undefined" && document.visibilityState === "hidden";
            if (isComputerVP8 && (hiddenNow || slot.hiddenDuringVideo)) {
              // Background tab decoder reclamation is not a codec failure; keep video=vp8 for keyframe recovery.
              closeSlotVideo(slot);
              if (hiddenNow) {
                slot.ac?.abort();
                slot.ac = null;
                slot.runningUrl = "";
              } else {
                slot.hiddenDuringVideo = false;
                startSlotStream(slot, url);
              }
              return;
            }
            closeSlotVideo(slot);
            slot.videoFallback = true;
            if (isComputerVP8) {
              setComputerVideoFailed(paramKey, true);
              setComputerVideoFailed(hostKey, true);
            }
            else setPhoneVideoFailed(hostKey, true);
            startSlotStream(slot, stripVideoParam(url));
          };
          const cfg = `${h.mime || slot.videoCfg?.split(":")[0] || "avc1.420029"}:${h.w || 0}x${h.h || 0}`;
          if (!slot.videoDecoder || slot.videoDecoder.state === "closed" || slot.videoCfg !== cfg) {
            if (!h.key) {
              if (slot.videoDecoder?.state === "closed" && isComputerVP8 && slot.hiddenDuringVideo) {
                fallback();
                return "abort";
              }
              return "ok";
            }
            closeSlotVideo(slot);
            try {
              const dec = new VideoDecoder({
                output: (frame) => {
                  try {
                    if (isStale() || slot.videoDecoder !== dec) return;
                    const dw = frame.displayWidth || frame.codedWidth;
                    const dh = frame.displayHeight || frame.codedHeight;
                    if (dw > 0 && dh > 0) {
                      if (slot.buffer.width !== dw || slot.buffer.height !== dh) {
                        slot.buffer.width = dw;
                        slot.buffer.height = dh;
                      }
                      slot.buffer.getContext("2d")?.drawImage(frame, 0, 0, dw, dh);
                      slot.subs.forEach((sub) => { const dst = sub.getCanvas(); if (dst) blitCanvas(slot.buffer, dst); });
                      if (typeof document === "undefined" || document.visibilityState !== "hidden") {
                        slot.hiddenDuringVideo = false;
                      }
                      if (isComputerVP8) setComputerVideoFailed(hostKey, false);
                      else setPhoneVideoFailed(hostKey, false);
                      const now = performance.now();
                      slot.frameTimes.push(now);
                      while (slot.frameTimes.length && now - slot.frameTimes[0]! > 1000) slot.frameTimes.shift();
                      resetIdle(1600);
                      if (!slot.stats.hasFrame || slot.stats.status !== "live" || slot.stats.frameW !== dw || slot.stats.frameH !== dh || now - slot.lastStatsAt >= 250) {
                        slot.lastStatsAt = now;
                        publishSlotStats(slot, {
                          status: "live", fps: slot.frameTimes.length, lastBytes: slot.lastVideoBytes || slot.stats.lastBytes,
                          target: h.target || slot.stats.target, host: h.host || slot.stats.host, os: h.os || slot.stats.os,
                          error: "", errorCode: "", hasFrame: true, frameW: dw, frameH: dh,
                        });
                      }
                    }
                  } finally {
                    frame.close();
                  }
                },
                error: fallback,
              });
              dec.configure({ codec: h.mime || "avc1.420029", optimizeForLatency: true });
              slot.videoDecoder = dec;
              slot.videoCfg = cfg;
            } catch {
              fallback();
              return "abort";
            }
          }
          slot.lastVideoBytes = h.bytes ?? pkt.wireBytes;
          try {
            slot.videoDecoder.decode(new EncodedVideoChunk({ type: h.key ? "key" : "delta", timestamp: h.seq * 16667, data }));
          } catch {
            fallback();
            return "abort";
          }
          return "ok";
        }
        closeSlotVideo(slot);
        const painted = await paintCUPacket(slot.buffer, pkt, isStale);
        if (painted && !isStale()) {
          resetIdle();
          slot.subs.forEach((sub) => {
            const dst = sub.getCanvas();
            if (dst) blitCanvas(slot.buffer, dst);
          });
          const nextStats: StreamStats = {
            status: "live",
            fps: h.fps ?? slot.stats.fps,
            lastBytes: h.bytes ?? pkt.wireBytes,
            target: h.target || slot.stats.target,
            host: h.host || slot.stats.host,
            os: h.os || slot.stats.os,
            error: "",
            errorCode: "",
            hasFrame: true,
            frameW: h.w && h.w > 0 ? h.w : slot.buffer.width || slot.stats.frameW,
            frameH: h.h && h.h > 0 ? h.h : slot.buffer.height || slot.stats.frameH,
          };
          publishSlotStats(slot, nextStats);
        }
        return "ok";
      };
      if (streamId) {
        // Send bytes: 0 immediately on response headers so the server measures clean propagation minRTT.
        sendAck();
      }
      const decoder = new CUFrameDecoder();
      const reader = res.body.getReader();
      try {
        while (!isStale()) {
          const { value, done } = await reader.read();
          if (done) break;
          if (!value || value.byteLength === 0) continue;
          const packets = decoder.push(value);
          for (const pkt of packets) {
            if (isStale()) break;
            if ((await handlePacket(pkt)) === "abort") return;
            processedBytes += pkt.wireBytes;
            sendAck();
          }
        }
      } finally {
        clearAck();
      }
    } catch {
      if (isStale() || ac.signal.aborted) return;
    }

    if (!isStale()) {
      slot.ac = null;
      slot.retryTimer = setTimeout(() => void connect(), retryMs);
      retryMs = Math.min(retryMs * 2, 8000);
    }
  };

  void connect();
}

onCUScreenResetForTest(() => {
  for (const sl of slotPool.values()) {
    stopSlotStream(sl);
    releaseCanvas(sl.buffer);
    sl.subs.clear();
  }
  slotPool.clear();
  stoppedComputers.clear();
});

function useCUStream(
  canvasRef: React.RefObject<HTMLCanvasElement | null>,
  opts: StreamOpts,
): { stats: StreamStats; resume: () => void } {
  const docVisible = useDocVisible();
  const hasTarget = !!(opts.computer || opts.channel);
  const active = opts.visible && !opts.paused && docVisible && hasTarget;
  const slotKey = makeSlotKey(opts);
  const [resumeSeq, setResumeSeq] = useState(0);

  const computeInitialStats = (): StreamStats => {
    if (!hasTarget) return { ...EMPTY_STATS, status: "error" };
    const slot = getOrCreateSlot(slotKey, opts, active, hasTarget);
    const stoppedMsg = stoppedMessageOf(opts.computer, slot.stats.host);
    if (stoppedMsg !== undefined) {
      return { ...slot.stats, status: "paused", error: stoppedMsg, errorCode: "cu_stopped", fps: 0, revoked: false };
    }
    if (opts.paused) return { ...slot.stats, status: "paused", fps: 0 };
    if (slot.stats.hasFrame) return slot.stats;
    return {
      ...slot.stats,
      host: opts.computer ?? slot.stats.host,
      status: active ? "connecting" : "idle",
    };
  };

  const [boundKey, setBoundKey] = useState(slotKey);
  const [, setVP8Tick] = useState(0);
  useEffect(() => {
    if (opts.usePhoneStream || opts.isPhone || opts.tier !== "high" || vp8Supported !== null) return;
    ensureVP8Probe();
    const onDone = () => setVP8Tick((n) => n + 1);
    vp8Listeners.add(onDone);
    return () => {
      vp8Listeners.delete(onDone);
    };
  }, [opts.usePhoneStream, opts.isPhone, opts.tier]);
  const [stats, setStats] = useState<StreamStats>(computeInitialStats);
  const resume = useCallback(() => {
    const slot = slotPool.get(slotKey);
    for (const k of stopKeysOf(opts.computer, slot?.stats.host)) {
      stoppedComputers.delete(k);
    }
    if (slot) {
      slot.stats = { ...slot.stats, status: "connecting", error: "", errorCode: "" };
      setStats(slot.stats);
    }
    setResumeSeq((n) => n + 1);
  }, [slotKey, opts.computer]);

  // Synchronously adopt cached slot stats during render on session/host switches so "连接中" never flashes.
  if (boundKey !== slotKey) {
    setBoundKey(slotKey);
    setStats(computeInitialStats());
  }

  const prevSlotRef = useRef(slotKey);
  useLayoutEffect(() => {
    const switched = prevSlotRef.current !== slotKey;
    prevSlotRef.current = slotKey;
    const canvas = canvasRef.current;
    if (!canvas) return;
    if (!hasTarget) {
      if (switched) canvas.getContext("2d")?.clearRect(0, 0, canvas.width, canvas.height);
      return;
    }
    const slot = getOrCreateSlot(slotKey, opts, active, hasTarget);
    if (slot.stats.hasFrame && slot.buffer.width > 0 && slot.buffer.height > 0) {
      blitCanvas(slot.buffer, canvas);
    } else if (switched) {
      // Switching to a different host that has no cached image yet clears the old host's pixels.
      canvas.getContext("2d")?.clearRect(0, 0, canvas.width, canvas.height);
    }
  }, [slotKey, opts.visible, hasTarget, active, opts.computer, opts.channel, opts.windowId, opts.displayId, opts.tier, opts.paused, canvasRef]);

  useEffect(() => {
    if (!hasTarget) {
      setStats((prev) => ({ ...prev, status: "error", error: "", fps: 0 }));
      return;
    }
    const slot = getOrCreateSlot(slotKey, opts, active, hasTarget);

    if (opts.paused) {
      stopSlotStream(slot, "paused");
      setStats(slot.stats);
      return;
    }

    if (!active) {
      // Phones stop capturing immediately when detached/hidden; computers keep a short warm connection.
      if (slot.subs.size === 0 && (slot.ac !== null || slot.retryTimer !== undefined)) {
        if (slot.isPhone) {
          stopSlotStream(slot, "idle");
        } else if (!slot.warmTimer) {
          slot.lastDetachedAt = Date.now();
          slot.warmTimer = setTimeout(() => stopSlotStream(slot, "idle"), warmKeepMs(docVisible));
          trimSlotCaches();
        }
      }
      if (!docVisible) {
        tightenHiddenWarmTimers();
      }
      setStats((prev) => ({ ...prev, status: prev.hasFrame ? "idle" : "paused", fps: 0 }));
      return;
    }

    clearTimeout(slot.warmTimer);
    slot.warmTimer = undefined;

    const sub: SlotSubscriber = {
      getCanvas: () => canvasRef.current,
      onStats: (next) => setStats(next),
    };
    slot.subs.add(sub);

    const paramKey = opts.computer || "__local__";
    const wantComputerVP8 = !opts.usePhoneStream && !opts.isPhone && opts.tier === "high" && !slot.videoFallback && !isComputerVideoFailed(paramKey) && !isComputerVideoFailed(slot.stats.host);
    if (wantComputerVP8) ensureVP8Probe();
    const video: boolean | "vp8" = opts.usePhoneStream
      ? !!opts.isPhone && typeof VideoDecoder === "function" && !slot.videoFallback
      : wantComputerVP8 && vp8Supported === true
        ? "vp8"
        : false;
    const wantUrl = opts.usePhoneStream && opts.computer
      ? api.phoneStreamURL({ phone: opts.computer, video: video === true })
      : api.cuStreamURL({ computer: opts.computer, channel: opts.channel, window: opts.windowId, display: opts.displayId, tier: opts.tier, video });

    const stoppedMsg = stoppedMessageOf(opts.computer, slot.stats.host);
    if (stoppedMsg !== undefined) {
      stopSlotStream(slot, "paused");
      publishSlotStats(slot, {
        ...slot.stats,
        status: "paused",
        error: stoppedMsg,
        errorCode: "cu_stopped",
        fps: 0,
        revoked: false,
      });
      if (slot.stats.hasFrame && canvasRef.current) {
        blitCanvas(slot.buffer, canvasRef.current);
      }
    } else if (slot.runningUrl !== wantUrl || (slot.ac === null && slot.retryTimer === undefined)) {
      startSlotStream(slot, wantUrl);
    } else {
      setStats(slot.stats);
      if (slot.stats.hasFrame && canvasRef.current) {
        blitCanvas(slot.buffer, canvasRef.current);
      }
    }
    trimSlotCaches();

    return () => {
      slot.subs.delete(sub);
      if (slot.subs.size === 0 && (slot.ac !== null || slot.retryTimer !== undefined)) {
        clearTimeout(slot.warmTimer);
        if (slot.isPhone) {
          stopSlotStream(slot, "idle");
        } else {
          slot.lastDetachedAt = Date.now();
          slot.warmTimer = setTimeout(() => stopSlotStream(slot, "idle"), warmKeepMs());
          trimSlotCaches();
        }
      }
    };
  }, [active, docVisible, hasTarget, slotKey, opts.visible, opts.paused, opts.isPhone, opts.usePhoneStream, opts.computer, opts.channel, opts.windowId, opts.displayId, opts.tier, canvasRef, vp8Supported, resumeSeq]);

  return { stats, resume };
}

function hostShort(host?: string): string {
  if (!host) return "";
  const at = host.indexOf("@");
  return at >= 0 ? host.slice(at + 1) : host;
}

function statusDotClass(status: StreamStatus, hasTarget: boolean): string {
  if (!hasTarget) return "bg-ink-4";
  switch (status) {
    case "live":
      return "bg-run";
    case "idle":
      return "bg-run/55";
    case "connecting":
      return "bg-need";
    case "error":
      return "bg-err";
    default:
      return "bg-ink-4";
  }
}

function statusLabel(status: StreamStatus, hasTarget: boolean): string {
  if (!hasTarget) return t("cu.offline");
  switch (status) {
    case "live":
      return t("cu.live");
    case "idle":
      return t("cu.idle");
    case "connecting":
      return t("cu.connecting");
    case "error":
      return t("cu.offline");
    default:
      return t("cu.paused");
  }
}

function buttonNameFromMouse(btn: number): "left" | "right" | "middle" {
  if (btn === 2) return "right";
  if (btn === 1) return "middle";
  return "left";
}

function modsFromEvent(e: { shiftKey: boolean; ctrlKey: boolean; altKey: boolean; metaKey: boolean }): string[] {
  const out: string[] = [];
  if (e.shiftKey) out.push("shift");
  if (e.ctrlKey) out.push("ctrl");
  if (e.altKey) out.push("alt");
  if (e.metaKey) out.push("cmd");
  return out;
}

function safeCapture(el: Element, pointerId: number) {
  try {
    el.setPointerCapture?.(pointerId);
  } catch {
    // Synthetic events or canceled pointers may not support capture.
  }
}

function WindowsMark({ size }: { size: number }) {
  return (
    <svg viewBox="0 0 16 16" width={size} height={size} aria-hidden>
      <path fill="currentColor" d="M1 2.6 6.7 1.8v5.6H1zm6.6-.9L15 .7v6.7H7.6zM1 8.3h5.7v5.6L1 13.1zm6.6 0H15V15l-7.4-1z" />
    </svg>
  );
}

/** Machine avatar matching the rest of the app: ServerFace (local), PeerFace (Link node), MachineFace (Computer Use). */
function HostFace({
  host,
  size,
  apps,
  machines,
}: {
  host: CUHostInfo;
  size: number;
  apps?: readonly App[];
  machines: readonly Machine[];
}) {
  if (host.kind === "phone" || host.os === "android") {
    return (
      <span className="g-disc grid shrink-0 place-items-center rounded-full text-ink-2" style={{ width: size, height: size }}>
        <Smartphone size={Math.round(size * 0.56)} aria-hidden="true" />
      </span>
    );
  }
  if (host.local) return <ServerFace size={size} badge={false} />;
  if (host.host.startsWith("host@")) {
    const nodeApp = apps?.find((a) => a.type === NODE_TYPE && a.name === host.name);
    if (nodeApp) {
      return (
        <span className={cn("inline-flex shrink-0 rounded-full", !nodeApp.online && "opacity-50 grayscale")}>
          <PeerFace src={nodeApp.avatar} size={size} id={nodeApp.id} name={nodeApp.name} />
        </span>
      );
    }
    return <PeerFace size={size} id={host.host} name={host.name} />;
  }
  const machine =
    machines.find((m) => m.name === host.name) ??
    machines.find((m) => m.name.toLowerCase() === host.name.toLowerCase());
  if (machine) {
    return <MachineFace m={machine} size={size} className={!machine.online ? "opacity-50 grayscale" : undefined} />;
  }
  const inner = Math.round(size * 0.66);
  return (
    <span className="g-disc grid shrink-0 place-items-center rounded-full text-ink-2" style={{ width: size, height: size }}>
      {host.os === "windows" ? <WindowsMark size={inner} /> : host.os === "darwin" ? <Laptop size={inner} strokeWidth={2.5} /> : <Monitor size={inner} strokeWidth={2.5} />}
    </span>
  );
}

function phoneHostsOf(data: Phones | undefined, ownName: string): CUHostInfo[] {
  return (data?.phones ?? []).filter((p) => p.use).map((p) => ({ host: ownName ? `${p.name}@${ownName}` : p.name, name: p.name, os: "android", kind: "phone", supported: true }));
}

export { CU_HOME };

/** Compact monitor toggle key in the channel top bar (TopRight) and Home header.
 *  Always keeps its pure Monitor icon, never hijacked by channel web pages. */
export function CUScreenKey({ id, hideIdleOnPhone = false }: { id: string; hideIdleOnPhone?: boolean }) {
  useLang();
  const qc = useQueryClient();
  const full = useHostAccess();
  const canCU = useCUAccess();
  const phone = useMedia(PHONE);
  const appsData = useApps().data;
  const live = useCarried<CULiveState>(`cu:${id}`);
  const memberPhones = useQuery({ ...phonesEntryQ, enabled: !full && canCU }).data;
  const mode = useCUScreenMode(id);
  const autoOn = useCUScreenAuto();
  const dismissedSeq = useCUDismissedSeq(id);
  const ahead = useAhead(() => {
    if (full) void qc.prefetchQuery(cuHostsQ);
  }, [qc, full]);
  if (!canCU) return null;

  const canSeeLive = full || (!!live?.host && phoneHostsOf(memberPhones, appsData?.ownName ?? "").some((h) => h.host === live.host));
  const active = id !== CU_HOME && !!live?.active && canSeeLive;
  const shown = isCUScreenShown(mode, autoOn, active, live?.seq ?? 0, dismissedSeq);
  if (phone && hideIdleOnPhone && !shown && !active) return null;

  return (
    <button
      type="button"
      data-cu-trigger=""
      aria-label={t("cu.screen")}
      aria-pressed={shown}
      {...ahead}
      onClick={() => setCUScreenMode(id, shown ? "hidden" : "open")}
      className={cn(
        "g-press relative grid shrink-0 place-items-center rounded-md text-ink-2 hover:g-picked hover:text-ink",
        phone ? "h-9 w-8" : "size-8 pointer-coarse:size-10",
        shown && "g-picked text-ink",
      )}
    >
      <Monitor size={15} />
      {active && (
        <span
          aria-hidden
          className="absolute top-1.5 right-1.5 size-1.5 rounded-full bg-run"
          style={{ boxShadow: "0 0 0 1.5px var(--paper)" }}
        />
      )}
    </button>
  );
}

const KEY_MINI = "g-press grid size-6 shrink-0 place-items-center rounded-md text-ink-3 hover:g-picked hover:text-ink disabled:opacity-40 pointer-coarse:size-7";
const KEY_BAR = "g-press grid size-6 shrink-0 place-items-center rounded-md text-ink-2 hover:g-picked hover:text-ink disabled:opacity-40 pointer-coarse:size-7";
const KEY_TOUCH_BASE = "g-press flex h-7 shrink-0 items-center justify-center gap-1 rounded-md hover:g-picked hover:text-ink";
const KEY_TOUCH = `${KEY_TOUCH_BASE} px-2 text-xs text-ink-2`;
const KEY_TOUCH_ICON = `${KEY_TOUCH_BASE} w-7 text-ink-2`;
const KEY_TOUCH_KEY = `${KEY_TOUCH_BASE} px-1.5 text-[11px] text-ink-2 uppercase`;

/** Top-of-pane mini-screen, top-anchored expanded preview, and interactive remote control inside ChannelPage. */
export function CUScreenOverlay({
  id,
  forceVisible,
  switcher,
  expanded: controlledExpanded,
  onExpandedChange,
  onOutsideDismiss,
}: {
  id: string;
  forceVisible?: boolean;
  switcher?: ReactNode;
  expanded?: boolean;
  onExpandedChange?: (v: boolean) => void;
  onOutsideDismiss?: () => void;
}) {
  useLang();
  const full = useHostAccess();
  const canCU = useCUAccess();
  const phone = useMedia(PHONE);
  const appsData = useApps().data;
  const apps = appsData?.apps;
  const machines = useMachines();
  const live = useCarried<CULiveState>(`cu:${id}`);
  const mode = useCUScreenMode(id);
  const autoOn = useCUScreenAuto();
  const dismissedSeq = useCUDismissedSeq(id);
  const cuAgentRunning = useCUAgentRunning(id, live);

  const [forId, setForId] = useState(id);
  const [innerExpanded, setInnerExpanded] = useState(false);
  const expanded = controlledExpanded ?? innerExpanded;
  const setExpanded = useCallback(
    (v: boolean | ((prev: boolean) => boolean)) => {
      const next = typeof v === "function" ? v(controlledExpanded ?? innerExpanded) : v;
      setInnerExpanded(next);
      onExpandedChange?.(next);
    },
    [controlledExpanded, innerExpanded, onExpandedChange],
  );
  const [paused, setPaused] = useState(false);
  const highFps = useCUHighFps(phone);
  const [controlling, setControlling] = useState(false);
  const [touchMode, setTouchMode] = useState<PhoneTouchMode>("trackpad");
  const [zoom2x, setZoom2x] = useState(false);
  const [rightArmed, setRightArmed] = useState(false);
  const [notice, setNotice] = useState("");
  const [cursor, setCursor] = useState<{ x: number; y: number }>({ x: 0.5, y: 0.5 });
  const [pickedHost, setPickedHost] = useState<string>("");
  const [pickedKind, setPickedKind] = useState<"phone" | "">("");
  const [stageSize, setStageSize] = useState<{ w: number; h: number }>({ w: 0, h: 0 });

  // Reset transient per-channel UI state synchronously when switching channels.
  if (forId !== id) {
    setForId(id);
    if (expanded) setExpanded(false);
    if (paused) setPaused(false);
    if (controlling) setControlling(false);
    if (zoom2x) setZoom2x(false);
    if (rightArmed) setRightArmed(false);
    if (pickedHost) setPickedHost("");
    if (pickedKind) setPickedKind("");
    if (notice) setNotice("");
  }

  const hostsQuery = useQuery({ ...cuHostsQ, enabled: full });
  const memberPhonesQ = useQuery({ ...phonesEntryQ, enabled: !full && canCU });
  const hosts = useMemo(() => (full ? (hostsQuery.data ?? []) : phoneHostsOf(memberPhonesQ.data, appsData?.ownName ?? "")), [full, hostsQuery.data, memberPhonesQ.data, appsData?.ownName]);
  const hostsFetched = full ? hostsQuery.isFetched : memberPhonesQ.isFetched;
  const hostsFetching = full ? hostsQuery.isFetching : memberPhonesQ.isFetching;
  const canSeeLive = full || (!!live?.host && hosts.some((h) => h.host === live.host));
  const pendingTarget = useCUScreenTarget(id);
  const wantHost = pendingTarget?.host ?? pickedHost;
  const wantKind = pendingTarget ? (pendingTarget.kind ?? "") : pickedKind;
  useEffect(() => {
    if (!pendingTarget) return;
    const t = takeCUScreenTarget(id);
    if (!t) return;
    setPickedHost(t.host);
    setPickedKind(t.kind ?? "");
  }, [id, pendingTarget]);

  const asideRef = useRef<HTMLElement>(null);
  const boundsRef = useRef<HTMLDivElement>(null);
  const headerRef = useRef<HTMLDivElement>(null);
  const phoneNavRef = useRef<HTMLDivElement>(null);
  const footRef = useRef<HTMLDivElement>(null);
  const canvasRef = useRef<HTMLCanvasElement>(null);
  const stageRef = useRef<HTMLDivElement>(null);
  const lastPhoneRatioRef = useRef(9 / 19.5);
  const lastPhoneHostRef = useRef("");
  const [phoneBounds, setPhoneBounds] = useState<{ availW: number; availH: number; chromeH: number }>({
    availW: 0,
    availH: 0,
    chromeH: 0,
  });
  const mobileInputRef = useRef<HTMLInputElement>(null);
  const deskInputRef = useRef<HTMLInputElement>(null);
  const [composing, setComposing] = useState(false);
  const noticeTimerRef = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  const cursorRef = useRef<{ x: number; y: number }>({ x: 0.5, y: 0.5 });
  const composingRef = useRef(false);

  const updateCursor = useCallback((next: { x: number; y: number } | ((prev: { x: number; y: number }) => { x: number; y: number })) => {
    const val = typeof next === "function" ? next(cursorRef.current) : next;
    cursorRef.current = val;
    setCursor(val);
  }, []);

  // Gesture state refs so pointer handlers stay synchronous and allocation-light.
  const lastPreviewTapRef = useRef<{ at: number; x: number; y: number }>({ at: 0, x: 0, y: 0 });
  const lastControlTapRef = useRef<{ at: number; x: number; y: number }>({ at: 0, x: 0, y: 0 });
  const mouseDragRef = useRef<{
    id: number;
    startX: number;
    startY: number;
    startNorm: { x: number; y: number };
    button: "left" | "right" | "middle";
    mods: string[];
    dragging: boolean;
    lastMoveSent: number;
  } | null>(null);
  const touchPointersRef = useRef<Map<number, { x: number; y: number }>>(new Map());
  const touchGestureRef = useRef<{
    id: number;
    startX: number;
    startY: number;
    lastX: number;
    lastY: number;
    moved: boolean;
    twoFinger: boolean;
    longFired: boolean;
    longTimer?: ReturnType<typeof setTimeout>;
    directDragging: boolean;
    lastSendAt: number;
    scrollLast: { x: number; y: number } | null;
    scrollAccX: number;
    scrollAccY: number;
  } | null>(null);
  const wheelAccRef = useRef<{ dx: number; dy: number; x: number; y: number; timer?: ReturnType<typeof setTimeout> }>({
    dx: 0,
    dy: 0,
    x: 0.5,
    y: 0.5,
  });

  const visible = canCU && (forceVisible || isCUScreenShown(mode, autoOn, id !== CU_HOME && !!live?.active && canSeeLive, live?.seq ?? 0, dismissedSeq));
  const liveSeq = live?.seq ?? 0;
  const onOutsideDismissRef = useRef(onOutsideDismiss);
  onOutsideDismissRef.current = onOutsideDismiss;

  // Collapse on outside click unless an agent using ICU in this channel is actively running
  // (manual close via StageKey/CUScreenKey still hides it permanently for that run).
  useEffect(() => {
    if (!visible || cuAgentRunning) return;
    const onPointerDown = (e: PointerEvent) => {
      if (e.pointerType === "mouse" && e.button !== 0) return;
      const target = e.target instanceof Element ? e.target : null;
      if (!target) return;
      if (asideRef.current?.contains(target)) return;
      if (target.closest("[data-cu-trigger], [data-overlay-keep], [role='listbox'], [role='dialog'], [role='alertdialog']")) return;
      setControlling(false);
      setZoom2x(false);
      setRightArmed(false);
      if (onOutsideDismissRef.current) onOutsideDismissRef.current();
      else dismissCUScreen(id, liveSeq);
    };
    document.addEventListener("pointerdown", onPointerDown, true);
    return () => document.removeEventListener("pointerdown", onPointerDown, true);
  }, [visible, cuAgentRunning, id, liveSeq]);

  const flashNotice = useCallback((msg: string) => {
    setNotice(msg);
    clearTimeout(noticeTimerRef.current);
    if (msg) {
      noticeTimerRef.current = setTimeout(() => setNotice(""), 2400);
    }
  }, []);

  useEffect(() => () => clearTimeout(noticeTimerRef.current), []);

  // Build host list options for Choose (including live?.host when not yet probed or temporarily missing).
  const allHosts = useMemo<CUHostInfo[]>(() => {
    const out = !canSeeLive || !live?.host || hosts.some((h) => h.host === live.host)
      ? hosts
      : [{ host: live.host, name: hostShort(live.host), os: live.os, supported: !hostsFetched }, ...hosts];
    if (wantHost && wantKind === "phone" && !out.some((h) => h.host === wantHost) && (!hostsFetched || hostsFetching)) {
      const at = wantHost.indexOf("@");
      return [{ host: wantHost, name: at >= 0 ? wantHost.slice(0, at) : wantHost, os: "android", kind: "phone", supported: true }, ...out];
    }
    return out;
  }, [canSeeLive, hosts, live?.host, live?.os, hostsFetched, hostsFetching, wantHost, wantKind]);

  // Default host resolution: user pick -> channel's live host -> far channel's node host -> first supported host.
  const farNodeId = farNode(id);
  const farNodeName = useMemo(() => {
    if (!farNodeId) return "";
    return apps?.find((a) => a.type === NODE_TYPE && a.id === farNodeId)?.name ?? "";
  }, [apps, farNodeId]);

  const effectivePicked = wantHost && allHosts.some((h) => h.host === wantHost) ? wantHost : "";
  const defaultHost =
    (canSeeLive && live?.host) ||
    (farNodeName ? hosts.find((h) => h.supported && h.host === `host@${farNodeName}`)?.host : "") ||
    hosts.find((h) => h.supported)?.host ||
    "";
  const effectiveHost = effectivePicked || defaultHost;
  const followChannelTarget = !effectivePicked && canSeeLive && (!live?.host || effectiveHost === live.host);
  const effectiveWindow = followChannelTarget ? (live?.windowId ?? 0) : 0;
  const effectiveDisplay = followChannelTarget ? (live?.displayId ?? 0) : 0;
  const streamChannel = !effectivePicked && canSeeLive && !!live?.host ? id : undefined;
  const hasTarget = !!(effectiveHost || streamChannel);

  const selectedInfo = allHosts.find((h) => h.host === effectiveHost);
  const knownPhone = selectedInfo?.kind === "phone" || (followChannelTarget && live?.kind === "phone");
  const tier: StreamTier = !expanded ? "mini" : !knownPhone && (controlling || highFps) ? "high" : "large";
  const { stats, resume: resumeStream } = useCUStream(canvasRef, {
    visible,
    paused,
    isPhone: knownPhone,
    usePhoneStream: !full,
    computer: effectiveHost || undefined,
    channel: streamChannel,
    windowId: effectiveWindow,
    displayId: effectiveDisplay,
    tier,
  });
  const hostStopped = stats.errorCode === "cu_stopped";
  const isPhone = knownPhone || stats.os === "android";
  const activeControl = controlling && !isPhone && !hostStopped;
  useEffect(() => {
    if ((isPhone || hostStopped) && controlling) {
      setControlling(false);
      setZoom2x(false);
      setRightArmed(false);
    }
  }, [isPhone, hostStopped, controlling]);

  const [phoneInputRevoked, setPhoneInputRevoked] = useState(false);
  const [phoneWaking, setPhoneWaking] = useState(false);
  const phoneGestureRef = useRef<{ id: number; sx: number; sy: number; nx: number; ny: number; t0: number; moved: boolean; longFired: boolean; timer: ReturnType<typeof setTimeout> | null } | null>(null);
  const phoneRevoked = phoneInputRevoked || !!stats.revoked;
  const phoneRevokedRef = useRef(phoneRevoked);
  phoneRevokedRef.current = phoneRevoked;
  useEffect(() => { setPhoneInputRevoked(false); }, [effectiveHost]);
  useEffect(() => { if (stats.hasFrame && !stats.revoked) setPhoneInputRevoked(false); }, [stats.hasFrame, stats.revoked]);
  useEffect(() => () => { if (phoneGestureRef.current?.timer) clearTimeout(phoneGestureRef.current.timer); phoneGestureRef.current = null; }, [effectiveHost, paused, visible]);

  const [queuePhoneInput] = useState(() =>
    cuInputQueue<PhoneInput>(async (req) => {
      if (phoneRevokedRef.current) return null;
      try {
        return await api.phoneInput(req);
      } catch (err) {
        const fc = faultOf(err);
        if (fc === "no_permission" || fc === "forbidden" || fc === "unauthenticated") {
          phoneRevokedRef.current = true;
          setPhoneInputRevoked(true);
        }
        failed(err);
        return null;
      }
    }),
  );
  const sendPhoneInput = useCallback(
    (req: Omit<PhoneInput, "phone">) => {
      if (!effectiveHost || paused || phoneRevoked) return Promise.resolve(null);
      return queuePhoneInput({ phone: effectiveHost, ...req });
    },
    [queuePhoneInput, effectiveHost, paused, phoneRevoked],
  );

  const normCanvasPt = (canvas: HTMLCanvasElement, cx: number, cy: number, clampOnly = false) => {
    const r = canvas.getBoundingClientRect();
    if (r.width <= 0 || r.height <= 0) return null;
    if (!clampOnly && (cx < r.left || cx > r.right || cy < r.top || cy > r.bottom)) return null;
    return { x: Math.max(0, Math.min(1, (cx - r.left) / r.width)), y: Math.max(0, Math.min(1, (cy - r.top) / r.height)) };
  };
  const clearPhoneGesture = () => {
    const g = phoneGestureRef.current;
    if (g?.timer) clearTimeout(g.timer);
    phoneGestureRef.current = null;
  };
  const onPhonePointerDown = (e: React.PointerEvent<HTMLCanvasElement>) => {
    if (!isPhone || !stats.hasFrame || paused || phoneRevoked || (e.pointerType === "mouse" && e.button !== 0)) return;
    const canvas = canvasRef.current;
    const pt = canvas && normCanvasPt(canvas, e.clientX, e.clientY);
    if (!canvas || !pt) return;
    e.stopPropagation();
    clearPhoneGesture();
    try { canvas.setPointerCapture(e.pointerId); } catch { /* ignore synthetic capture failures */ }
    const g: NonNullable<typeof phoneGestureRef.current> = {
      id: e.pointerId, sx: e.clientX, sy: e.clientY, nx: pt.x, ny: pt.y, t0: Date.now(), moved: false, longFired: false,
      timer: setTimeout(() => {
        if (phoneGestureRef.current !== g || g.moved) return;
        g.longFired = true; g.timer = null;
        void sendPhoneInput({ kind: "hold", x: g.nx, y: g.ny, durationMs: 600 });
      }, 480),
    };
    phoneGestureRef.current = g;
  };
  const onPhonePointerMove = (e: React.PointerEvent<HTMLCanvasElement>) => {
    const g = phoneGestureRef.current;
    if (!g || g.id !== e.pointerId || g.moved) return;
    if (Math.hypot(e.clientX - g.sx, e.clientY - g.sy) >= 7) {
      g.moved = true;
      if (g.timer) { clearTimeout(g.timer); g.timer = null; }
    }
  };
  const onPhonePointerUp = (e: React.PointerEvent<HTMLCanvasElement>) => {
    const g = phoneGestureRef.current;
    if (!g || g.id !== e.pointerId) return;
    clearPhoneGesture();
    if (g.longFired || !canvasRef.current) return;
    const end = normCanvasPt(canvasRef.current, e.clientX, e.clientY, true) ?? { x: g.nx, y: g.ny };
    void sendPhoneInput(g.moved
      ? { kind: "swipe", x: g.nx, y: g.ny, x2: end.x, y2: end.y, durationMs: Math.max(120, Math.min(1000, Date.now() - g.t0)) }
      : { kind: "tap", x: end.x, y: end.y });
  };
  const onPhonePointerCancel = (e: React.PointerEvent<HTMLCanvasElement>) => {
    if (phoneGestureRef.current?.id === e.pointerId) clearPhoneGesture();
  };

  const phoneNavDisabled = !effectiveHost || paused || phoneRevoked;
  const phoneNavItems: { kind: "back" | "home" | "recents"; label: string; icon: ReactNode }[] = [
    { kind: "back", label: t("phones.back"), icon: <ArrowLeft size={13} aria-hidden="true" /> },
    { kind: "home", label: t("phones.home"), icon: <Home size={13} aria-hidden="true" /> },
    { kind: "recents", label: t("phones.recents"), icon: <Square size={11} aria-hidden="true" /> },
  ];


  const actions: CUAction[] = live?.actions ?? [];
  let lastAction: CUAction | undefined;
  if (effectiveHost) {
    for (let i = actions.length - 1; i >= 0; i--) {
      if (actions[i].host === effectiveHost) {
        lastAction = actions[i];
        break;
      }
    }
  }
  const hasLiveLastAction = expanded && !controlling && !!lastAction;
  // Measure the single CSS-positioned bounds anchor and fixed chrome height (single source of truth for phone height/width).
  useLayoutEffect(() => {
    if (!visible || !isPhone) return;
    const bounds = boundsRef.current;
    if (!bounds) return;
    const measure = () => {
      const br = bounds.getBoundingClientRect();
      const hh = headerRef.current?.getBoundingClientRect().height ?? 0;
      const nh = phoneNavRef.current?.getBoundingClientRect().height ?? 0;
      const fh = footRef.current?.getBoundingClientRect().height ?? 0;
      const borderY = asideRef.current ? Math.max(0, asideRef.current.offsetHeight - asideRef.current.clientHeight) : 0;
      const next = { availW: br.width, availH: br.height, chromeH: hh + nh + fh + borderY };
      setPhoneBounds((prev) =>
        Math.abs(prev.availW - next.availW) < 0.5 && Math.abs(prev.availH - next.availH) < 0.5 && Math.abs(prev.chromeH - next.chromeH) < 0.5 ? prev : next,
      );
    };
    measure();
    if (typeof ResizeObserver === "undefined") return;
    const ro = new ResizeObserver(measure);
    ro.observe(bounds);
    if (headerRef.current) ro.observe(headerRef.current);
    if (phoneNavRef.current) ro.observe(phoneNavRef.current);
    if (footRef.current) ro.observe(footRef.current);
    return () => ro.disconnect();
  }, [visible, isPhone, expanded, phone, controlling, hasLiveLastAction]);

  // Measure the outer stage box so the inner image frame matches exact rendered pixels (zero cursor drift).
  useEffect(() => {
    if (!visible) return;
    const el = stageRef.current;
    if (!el || typeof ResizeObserver === "undefined") return;
    const measure = () => {
      const r = el.getBoundingClientRect();
      setStageSize((prev) => (Math.abs(prev.w - r.width) < 0.5 && Math.abs(prev.h - r.height) < 0.5 ? prev : { w: r.width, h: r.height }));
    };
    measure();
    const ro = new ResizeObserver(measure);
    ro.observe(el);
    return () => ro.disconnect();
  }, [visible, expanded, controlling]);

  const [queueInput] = useState(() =>
    cuInputQueue(async (req) => {
      try {
        const res = await api.cuInput(req);
        if (!res.ok && res.error) {
          flashNotice(res.error);
        }
        return res;
      } catch (err) {
        if (faultOf(err) === "cu_busy") {
          flashNotice(t("cu.busy"));
        } else if (err instanceof Error) {
          flashNotice(errText(err));
        }
        return null;
      }
    }),
  );
  const sendInput = useCallback(
    (payload: Omit<CUInput, "computer" | "windowId" | "displayId">) =>
      queueInput({
        computer: effectiveHost || undefined,
        windowId: effectiveWindow || undefined,
        displayId: effectiveDisplay || undefined,
        ...payload,
      }),
    [queueInput, effectiveHost, effectiveWindow, effectiveDisplay],
  );

  // The keyboard goes to a text field over the pointer (a phone has its own key): an input method
  // composes only in one.
  const focusStage = useCallback(() => (deskInputRef.current ?? stageRef.current)?.focus({ preventScroll: true }), []);

  const toggleControl = useCallback(
    (next?: boolean) => {
      const on = next ?? !controlling;
      setControlling(on);
      if (on) {
        setExpanded(true);
        setPaused(false);
        if (stats.errorCode === "cu_stopped") resumeStream();
        requestAnimationFrame(focusStage);
      } else {
        setZoom2x(false);
        setRightArmed(false);
      }
    },
    [controlling, focusStage],
  );

  const normFromClient = useCallback(
    (clientX: number, clientY: number): { x: number; y: number } => {
      const canvas = canvasRef.current;
      if (!canvas) return cursorRef.current;
      const rect = canvas.getBoundingClientRect();
      return clientToCanvasNorm(rect, canvas.width || stats.frameW || 16, canvas.height || stats.frameH || 10, clientX, clientY);
    },
    [stats.frameW, stats.frameH],
  );

  // Non-passive wheel listener so scrolling over the remote stage never scrolls the chat behind it.
  useEffect(() => {
    const el = stageRef.current;
    if (!visible || !controlling || !el) return;
    const onWheel = (e: WheelEvent) => {
      e.preventDefault();
      e.stopPropagation();
      const norm = normFromClient(e.clientX, e.clientY);
      const acc = wheelAccRef.current;
      acc.x = norm.x;
      acc.y = norm.y;
      acc.dy += -e.deltaY;
      acc.dx += -e.deltaX;
      if (!acc.timer) {
        acc.timer = setTimeout(() => {
          const step = 40;
          let dy = Math.round(acc.dy / step);
          let dx = Math.round(acc.dx / step);
          if (dy === 0 && Math.abs(acc.dy) >= 4) dy = acc.dy > 0 ? 1 : -1;
          if (dx === 0 && Math.abs(acc.dx) >= 4) dx = acc.dx > 0 ? 1 : -1;
          acc.dx = 0;
          acc.dy = 0;
          acc.timer = undefined;
          if (dx !== 0 || dy !== 0) {
            void sendInput({ kind: "scroll", x: acc.x, y: acc.y, dx, dy });
          }
        }, 50);
      }
    };
    el.addEventListener("wheel", onWheel, { passive: false });
    return () => el.removeEventListener("wheel", onWheel);
  }, [visible, controlling, normFromClient, sendInput]);

  // Clear pending wheel timer on unmount.
  useEffect(() => () => clearTimeout(wheelAccRef.current.timer), []);

  const midpoint = () => {
    const pts = [...touchPointersRef.current.values()];
    if (pts.length === 0) return null;
    let sx = 0;
    let sy = 0;
    for (const p of pts) {
      sx += p.x;
      sy += p.y;
    }
    return { x: sx / pts.length, y: sy / pts.length };
  };

  // Preview mode double-tap support for touch browsers where native dblclick can be suppressed.
  const handlePreviewPointerUp = (e: React.PointerEvent) => {
    if (controlling || e.pointerType === "mouse") return;
    const now = Date.now();
    const prev = lastPreviewTapRef.current;
    if (now - prev.at < 300 && Math.hypot(e.clientX - prev.x, e.clientY - prev.y) < 26) {
      lastPreviewTapRef.current = { at: 0, x: 0, y: 0 };
      setExpanded((v) => !v);
    } else {
      lastPreviewTapRef.current = { at: now, x: e.clientX, y: e.clientY };
    }
  };

  // --- Desktop mouse vs touch pointer dispatch (follows pointerType, not viewport shape) ---
  const onControlPointerDown = (e: React.PointerEvent) => {
    if (!controlling) return;
    e.stopPropagation();

    if (e.pointerType === "touch") {
      onTouchControlDown(e);
      return;
    }

    e.preventDefault();
    focusStage();
    safeCapture(e.currentTarget, e.pointerId);
    const norm = normFromClient(e.clientX, e.clientY);
    updateCursor(norm);
    mouseDragRef.current = {
      id: e.pointerId,
      startX: e.clientX,
      startY: e.clientY,
      startNorm: norm,
      button: buttonNameFromMouse(e.button),
      mods: modsFromEvent(e),
      dragging: false,
      lastMoveSent: 0,
    };
  };

  const onControlPointerMove = (e: React.PointerEvent) => {
    if (!controlling) return;
    e.stopPropagation();
    if (e.pointerType === "touch") {
      onTouchControlMove(e);
      return;
    }
    const st = mouseDragRef.current;
    if (!st || st.id !== e.pointerId) return;
    const dist = Math.hypot(e.clientX - st.startX, e.clientY - st.startY);
    const norm = normFromClient(e.clientX, e.clientY);
    updateCursor(norm);
    if (!st.dragging && dist >= 5) {
      st.dragging = true;
      void sendInput({
        kind: "down",
        x: st.startNorm.x,
        y: st.startNorm.y,
        button: st.button,
        mods: st.mods.length ? st.mods : undefined,
      });
    }
    if (st.dragging) {
      const now = Date.now();
      if (now - st.lastMoveSent >= 45) {
        st.lastMoveSent = now;
        void sendInput({ kind: "move", x: norm.x, y: norm.y });
      }
    }
  };

  const onControlPointerUp = (e: React.PointerEvent) => {
    if (!controlling) {
      handlePreviewPointerUp(e);
      return;
    }
    e.stopPropagation();
    if (e.pointerType === "touch") {
      onTouchControlUp(e);
      return;
    }
    const st = mouseDragRef.current;
    if (!st || st.id !== e.pointerId) return;
    mouseDragRef.current = null;
    const norm = normFromClient(e.clientX, e.clientY);
    updateCursor(norm);

    if (st.dragging) {
      void sendInput({ kind: "up", x: norm.x, y: norm.y, button: st.button });
      return;
    }

    const now = Date.now();
    const prev = lastControlTapRef.current;
    const isDouble = st.button === "left" && now - prev.at < 320 && Math.hypot(e.clientX - prev.x, e.clientY - prev.y) < 12;
    lastControlTapRef.current = isDouble ? { at: 0, x: 0, y: 0 } : { at: now, x: e.clientX, y: e.clientY };

    void sendInput({
      kind: "click",
      x: norm.x,
      y: norm.y,
      button: st.button,
      count: isDouble ? 2 : 1,
      mods: st.mods.length ? st.mods : undefined,
    });
  };

  // --- Touch RDP-style Trackpad & Direct Touch handlers ---
  const onTouchControlDown = (e: React.PointerEvent) => {
    e.preventDefault();
    safeCapture(e.currentTarget, e.pointerId);
    touchPointersRef.current.set(e.pointerId, { x: e.clientX, y: e.clientY });

    if (touchPointersRef.current.size >= 2) {
      const g = touchGestureRef.current;
      if (g) {
        if (g.longTimer) clearTimeout(g.longTimer);
        g.twoFinger = true;
        g.scrollLast = midpoint();
      }
      return;
    }

    focusStage();
    const g = {
      id: e.pointerId,
      startX: e.clientX,
      startY: e.clientY,
      lastX: e.clientX,
      lastY: e.clientY,
      moved: false,
      twoFinger: false,
      longFired: false,
      directDragging: false,
      lastSendAt: 0,
      scrollLast: null as { x: number; y: number } | null,
      scrollAccX: 0,
      scrollAccY: 0,
      longTimer: undefined as ReturnType<typeof setTimeout> | undefined,
    };

    // Long press (420ms without moving) fires a right-click like Microsoft RD Client.
    g.longTimer = setTimeout(() => {
      if (!g.moved && !g.twoFinger) {
        g.longFired = true;
        const targetPt = touchMode === "trackpad" ? cursorRef.current : normFromClient(g.startX, g.startY);
        if (touchMode === "direct") updateCursor(targetPt);
        void sendInput({ kind: "click", x: targetPt.x, y: targetPt.y, button: "right", count: 1 });
      }
    }, 420);

    touchGestureRef.current = g;
  };

  const onTouchControlMove = (e: React.PointerEvent) => {
    if (!touchPointersRef.current.has(e.pointerId)) return;
    touchPointersRef.current.set(e.pointerId, { x: e.clientX, y: e.clientY });
    const g = touchGestureRef.current;
    if (!g) return;

    // Two-finger pan scrolls using the midpoint delta (avoids 2x per-finger duplication).
    if (touchPointersRef.current.size >= 2) {
      g.twoFinger = true;
      if (g.longTimer) clearTimeout(g.longTimer);
      const mid = midpoint();
      if (!mid) return;
      if (!g.scrollLast) {
        g.scrollLast = mid;
        return;
      }
      g.scrollAccY += mid.y - g.scrollLast.y;
      g.scrollAccX += mid.x - g.scrollLast.x;
      g.scrollLast = mid;
      const stepPx = 20;
      const ticksY = Math.trunc(g.scrollAccY / stepPx);
      const ticksX = Math.trunc(g.scrollAccX / stepPx);
      if (ticksY !== 0 || ticksX !== 0) {
        g.scrollAccY -= ticksY * stepPx;
        g.scrollAccX -= ticksX * stepPx;
        const pt = cursorRef.current;
        void sendInput({ kind: "scroll", x: pt.x, y: pt.y, dx: ticksX, dy: ticksY });
      }
      return;
    }

    if (g.id !== e.pointerId || g.twoFinger || g.longFired) return;
    const totalDist = Math.hypot(e.clientX - g.startX, e.clientY - g.startY);
    if (totalDist >= 7 && !g.moved) {
      g.moved = true;
      if (g.longTimer) clearTimeout(g.longTimer);
    }
    if (!g.moved) return;

    if (touchMode === "trackpad") {
      const box = stageRef.current?.getBoundingClientRect();
      const w = Math.max(120, box?.width ?? 320);
      const h = Math.max(90, box?.height ?? 200);
      const gain = zoom2x ? 0.65 : 1.35;
      const dx = ((e.clientX - g.lastX) / w) * gain;
      const dy = ((e.clientY - g.lastY) / h) * gain;
      g.lastX = e.clientX;
      g.lastY = e.clientY;
      updateCursor((prev) => ({
        x: Math.max(0, Math.min(0.9995, prev.x + dx)),
        y: Math.max(0, Math.min(0.9995, prev.y + dy)),
      }));
    } else {
      const norm = normFromClient(e.clientX, e.clientY);
      updateCursor(norm);
      if (!g.directDragging) {
        g.directDragging = true;
        const startNorm = normFromClient(g.startX, g.startY);
        void sendInput({ kind: "down", x: startNorm.x, y: startNorm.y, button: "left" });
      } else if (Date.now() - g.lastSendAt >= 50) {
        g.lastSendAt = Date.now();
        void sendInput({ kind: "move", x: norm.x, y: norm.y });
      }
    }
  };

  const onTouchControlUp = (e: React.PointerEvent) => {
    touchPointersRef.current.delete(e.pointerId);
    const g = touchGestureRef.current;
    if (!g) return;
    if (touchPointersRef.current.size < 2) g.scrollLast = null;
    if (g.id !== e.pointerId) return;
    if (g.longTimer) clearTimeout(g.longTimer);
    touchGestureRef.current = null;

    if (g.twoFinger || g.longFired) return;

    if (g.directDragging) {
      const norm = normFromClient(e.clientX, e.clientY);
      updateCursor(norm);
      void sendInput({ kind: "up", x: norm.x, y: norm.y, button: "left" });
      return;
    }

    if (!g.moved) {
      const targetPt = touchMode === "trackpad" ? cursorRef.current : normFromClient(e.clientX, e.clientY);
      if (touchMode === "direct") updateCursor(targetPt);
      const btn: "left" | "right" = rightArmed ? "right" : "left";
      if (rightArmed) setRightArmed(false);

      const now = Date.now();
      const prev = lastControlTapRef.current;
      const isDouble = btn === "left" && now - prev.at < 320 && Math.hypot(e.clientX - prev.x, e.clientY - prev.y) < 28;
      lastControlTapRef.current = isDouble ? { at: 0, x: 0, y: 0 } : { at: now, x: e.clientX, y: e.clientY };

      void sendInput({ kind: "click", x: targetPt.x, y: targetPt.y, button: btn, count: isDouble ? 2 : 1 });
    }
  };

  const onControlPointerCancel = (e: React.PointerEvent) => {
    touchPointersRef.current.delete(e.pointerId);
    const g = touchGestureRef.current;
    if (g?.id === e.pointerId) {
      if (g.longTimer) clearTimeout(g.longTimer);
      if (g.directDragging) {
        const pt = cursorRef.current;
        void sendInput({ kind: "up", x: pt.x, y: pt.y, button: "left" });
      }
      touchGestureRef.current = null;
    }
    if (mouseDragRef.current?.id === e.pointerId) {
      if (mouseDragRef.current.dragging) {
        const pt = cursorRef.current;
        void sendInput({ kind: "up", x: pt.x, y: pt.y, button: mouseDragRef.current.button });
      }
      mouseDragRef.current = null;
    }
  };

  const onStageKeyDown = async (e: React.KeyboardEvent) => {
    // 229: a key the input method took.
    if (!controlling || e.nativeEvent.isComposing || e.keyCode === 229) return;
    const mapped = mapKeyboardEventToCU(e, stats.os);
    if (!mapped) return;
    e.preventDefault();
    e.stopPropagation();
    const pt = cursorRef.current;
    if (mapped.kind === "type") {
      await sendInput({ kind: "type", x: pt.x, y: pt.y, text: mapped.text });
    } else {
      const res = await sendInput({ kind: "key", x: pt.x, y: pt.y, key: mapped.key });
      if (res?.text) void writeText(res.text).catch(() => {});
    }
  };

  // Text an input method or a soft keyboard leaves in a field is typed there, and the field emptied.
  const typeField = (el: HTMLInputElement) => {
    const text = el.value;
    if (!text) return;
    el.value = "";
    const pt = cursorRef.current;
    void sendInput({ kind: "type", x: pt.x, y: pt.y, text });
  };
  const composeProps = {
    onCompositionStart: () => {
      composingRef.current = true;
      setComposing(true);
    },
    onCompositionEnd: (e: React.CompositionEvent<HTMLInputElement>) => {
      composingRef.current = false;
      setComposing(false);
      typeField(e.currentTarget);
    },
    onInput: (e: React.FormEvent<HTMLInputElement>) => {
      if (composingRef.current || (e.nativeEvent as InputEvent).isComposing) return;
      typeField(e.currentTarget);
    },
  };

  const onStagePaste = (e: React.ClipboardEvent) => {
    if (!controlling) return;
    const txt = e.clipboardData.getData("text");
    if (!txt) return;
    e.preventDefault();
    const pt = cursorRef.current;
    void sendInput({ kind: "paste", x: pt.x, y: pt.y, text: txt }).then((res) => {
      if (res?.ok) flashNotice(t("cu.pasted"));
    });
  };

  const handlePhonePaste = async () => {
    if (typeof navigator === "undefined" || !navigator.clipboard?.readText) {
      flashNotice(t("cu.clipBlocked"));
      return;
    }
    let txt = "";
    try {
      txt = await navigator.clipboard.readText();
    } catch {
      flashNotice(t("cu.clipBlocked"));
      return;
    }
    if (!txt) {
      flashNotice(t("cu.clipEmpty"));
      return;
    }
    const pt = cursorRef.current;
    const res = await sendInput({ kind: "paste", x: pt.x, y: pt.y, text: txt });
    if (res?.ok) {
      flashNotice(t("cu.pasted"));
    }
  };

  const handleCopyRemote = async () => {
    const res = await sendInput({ kind: "copy" });
    if (res?.ok) {
      const copied = !res.text || (await writeText(res.text).then(() => true, () => false));
      flashNotice(t(copied ? "cu.copied" : "err.action"));
    }
  };

  if (!visible) return null;

  const avatarSize = expanded ? 15 : 14;
  const hostOptions: ChooseOption[] = allHosts.map((h) => ({
    value: h.host,
    disabled: !h.supported,
    label: (
      <span className="flex min-w-0 items-center gap-1.5">
        <HostFace host={h} size={avatarSize} apps={apps} machines={machines} />
        <span className="truncate">{h.name}</span>
      </span>
    ),
  }));

  if (lastPhoneHostRef.current !== effectiveHost) {
    lastPhoneHostRef.current = effectiveHost;
    lastPhoneRatioRef.current = 9 / 19.5;
  }
  if (isPhone && stats.frameW > 0 && stats.frameH > 0) {
    lastPhoneRatioRef.current = Math.max(0.3, Math.min(3.2, stats.frameW / stats.frameH));
  }
  const phoneBox = isPhone
    ? (() => {
        const maxW = Math.max(160, Math.floor(phoneBounds.availW > 0 ? phoneBounds.availW : 300));
        const chromeH = phoneBounds.chromeH > 0 ? phoneBounds.chromeH : 0;
        const maxStageH = Math.max(100, Math.floor((phoneBounds.availH > 0 ? phoneBounds.availH : 500) - chromeH));
        const fitted = objectContainRect({ left: 0, top: 0, width: maxW, height: maxStageH }, lastPhoneRatioRef.current, 1);
        const fitW = Math.max(1, Math.floor(fitted.width));
        const fitH = Math.max(1, Math.floor(fitted.height));
        const minPanelW = Math.min(maxW, 208);
        return { panelW: Math.max(minPanelW, fitW), stageH: fitH, frameW: fitW, frameH: fitH };
      })()
    : null;

  const rawRatio = stats.frameW > 0 && stats.frameH > 0 ? stats.frameW / stats.frameH : 16 / 10;
  const stageAspect = !expanded ? Math.max(1.25, Math.min(2.1, rawRatio)) : Math.max(0.55, Math.min(2.5, rawRatio));
  const frameBoxStyle = phoneBox
    ? { width: `${phoneBox.frameW}px`, height: `${phoneBox.frameH}px` }
    : stageSize.w > 0 && stageSize.h > 0
      ? (() => {
          const fitted = objectContainRect(
            { left: 0, top: 0, width: stageSize.w, height: stageSize.h },
            stats.frameW > 0 ? stats.frameW : stageAspect,
            stats.frameH > 0 ? stats.frameH : 1,
          );
          return { width: `${Math.max(1, fitted.width)}px`, height: `${Math.max(1, fitted.height)}px` };
        })()
      : { width: "100%", height: "100%" };

  const statusText = notice || [
    statusLabel(stats.status, hasTarget),
    stats.status === "live" && stats.fps > 0 ? `${stats.fps.toFixed(1)}fps` : "",
    stats.lastBytes > 0 ? formatBytesCompact(stats.lastBytes) : "",
  ].filter(Boolean).join(" ");

  const hostSelect =
    hostOptions.length > 0 ? (
      <div className="flex min-w-0 max-w-44 shrink sm:max-w-52">
        <Choose
          compact
          align="start"
          label={t("cu.host")}
          value={effectiveHost}
          options={hostOptions}
          onChange={(v) => {
            setPickedHost(v);
            setPickedKind("");
            setZoom2x(false);
            setRightArmed(false);
          }}
          suffix={<span aria-hidden data-cu-dot="" className={cn("size-1.5 shrink-0 rounded-full", statusDotClass(stats.status, hasTarget))} />}
          popupClassName="min-w-[max(var(--anchor-width),11rem)]"
        />
      </div>
    ) : (
      <span className="flex min-w-0 shrink items-center gap-1.5 px-1.5 text-[11px] text-ink-3">
        <span className="truncate">{t("cu.offline")}</span>
        <span aria-hidden data-cu-dot="" className={cn("size-1.5 shrink-0 rounded-full", statusDotClass(stats.status, false))} />
      </span>
    );

  return (
    <>
      {isPhone && (
        <div
          ref={boundsRef}
          aria-hidden
          className={cn(
            "pointer-events-none invisible absolute",
            phone
              ? expanded
                ? "inset-x-2 top-11.5 bottom-[calc(var(--phone-stage-foot)+0.375rem)]"
                : "inset-x-2 top-11.5 h-[min(66dvh,calc(100%-var(--phone-stage-foot)-3.25rem))]"
              : expanded
                ? "inset-x-3 top-12.5 bottom-3 mx-auto max-w-5xl"
                : "top-13 right-3 h-[min(68dvh,35rem,calc(100%-3.75rem))] w-[min(calc(100%-1.5rem),clamp(21.25rem,36%,27.5rem))]",
          )}
        />
      )}
    <aside
      ref={asideRef}
      aria-label={t("cu.screen")}
      style={phoneBox ? { width: `${phoneBox.panelW}px` } : undefined}
      className={cn(
        "g-fade glass thick float absolute flex flex-col overflow-hidden rounded-lg select-none",
        !expanded
          ? phone
            ? isPhone
              ? "inset-x-2 top-11.5 z-20 mx-auto"
              : "inset-x-2 top-11.5 z-20"
            : isPhone
              ? "top-13 right-3 z-20"
              : "top-13 right-3 z-20 w-[clamp(20rem,38%,34rem)] max-w-[calc(100%-1.5rem)]"
          : phone
            ? isPhone
              ? "inset-x-2 top-11.5 z-30 mx-auto"
              : "inset-x-2 top-11.5 z-30 max-h-[calc(100%-var(--phone-stage-foot)-3.25rem)]"
            : isPhone
              ? "inset-x-3 top-12.5 z-30 mx-auto"
              : cn("inset-x-3 top-12.5 z-30 mx-auto max-h-[calc(100%-3.75rem)]", controlling || highFps ? "max-w-7xl" : "max-w-5xl"),
        controlling && "overscroll-none",
      )}
    >
      {/* Compact single-row header: optional shared stage switcher + machine dropdown with trailing status dot. */}
      <div
        ref={headerRef}
        className={cn(
          "flex shrink-0 items-center gap-1 border-b border-edge text-xs text-ink-2",
          expanded ? "h-8.5 px-1.5 pointer-coarse:h-9" : phone ? "h-8.5 px-1.5" : "h-7.5 px-1.5",
        )}
      >
        {switcher}
        {hostSelect}

        {expanded && (
          <span className={cn("min-w-0 truncate px-1 text-[11px] text-ink-3 tabular-nums", !notice && "hidden sm:inline")}>
            {statusText}
          </span>
        )}

        <div className="ml-auto flex shrink-0 items-center gap-0.5">
          {expanded && !isPhone && !activeControl && (
            <Tip label={t("cu.highFps")} side="bottom">
              <button
                type="button"
                aria-label={t("cu.highFps")}
                aria-pressed={highFps}
                onClick={() => setCUHighFps(!highFps)}
                className={
                  phone
                    ? cn(KEY_BAR, highFps && "g-picked text-ink")
                    : cn(
                        "g-press flex h-6 items-center gap-1 rounded-md px-1.5 text-[11px] text-ink-2 hover:g-picked hover:text-ink",
                        highFps && "g-picked font-medium text-ink",
                      )
                }
              >
                <Gauge size={12} />
                {!phone && <span>{t("cu.highFps")}</span>}
              </button>
            </Tip>
          )}

          {!isPhone && (expanded ? (
            <button
              type="button"
              disabled={!hasTarget && !activeControl}
              aria-pressed={activeControl}
              onClick={() => toggleControl()}
              className={cn(
                "g-press flex h-6 shrink-0 items-center gap-1 rounded-md px-2 text-[11px] text-ink-2 hover:g-picked hover:text-ink disabled:opacity-40 pointer-coarse:h-7",
                activeControl && "g-picked font-medium text-ink",
              )}
            >
              {activeControl ? <span aria-hidden className="size-1.5 rounded-full bg-run" /> : <MousePointerClick size={12} />}
              <span>{activeControl ? t("cu.exitControl") : t("cu.control")}</span>
            </button>
          ) : (
            <Tip label={t("cu.control")} side="bottom">
              <button
                type="button"
                aria-label={t("cu.control")}
                disabled={!hasTarget}
                onClick={() => toggleControl(true)}
                className={KEY_MINI}
              >
                <MousePointerClick size={11} />
              </button>
            </Tip>
          ))}

          {expanded && stats.errorCode !== "cu_stopped" && (
            <Tip label={paused ? t("cu.resume") : t("cu.pause")} side="bottom">
              <button
                type="button"
                aria-label={paused ? t("cu.resume") : t("cu.pause")}
                onClick={() => setPaused((p) => !p)}
                className={KEY_BAR}
              >
                {paused ? <Play size={12} /> : <Pause size={12} />}
              </button>
            </Tip>
          )}

          <Tip label={expanded ? t("cu.collapse") : t("cu.expand")} side="bottom">
            <button
              type="button"
              aria-label={expanded ? t("cu.collapse") : t("cu.expand")}
              onClick={() => {
                if (expanded) {
                  setControlling(false);
                  setZoom2x(false);
                  setRightArmed(false);
                  setExpanded(false);
                } else {
                  setExpanded(true);
                }
              }}
              className={expanded ? KEY_BAR : KEY_MINI}
            >
              {expanded ? <Minimize2 size={12} /> : <Maximize2 size={11} />}
            </button>
          </Tip>
        </div>
      </div>

      {/* Main screen stage: exact fitted inner box keeps canvas and virtual pointer aligned. */}
      <div
        ref={stageRef}
        data-cu-stage=""
        tabIndex={isPhone ? undefined : activeControl ? 0 : -1}
        onDoubleClick={
          isPhone
            ? undefined
            : () => {
                if (!activeControl) setExpanded((v) => !v);
              }
        }
        onContextMenu={isPhone ? undefined : (e) => {
          if (activeControl) e.preventDefault();
        }}
        onPointerDown={isPhone ? undefined : onControlPointerDown}
        onPointerMove={isPhone ? undefined : onControlPointerMove}
        onPointerUp={isPhone ? undefined : onControlPointerUp}
        onPointerCancel={isPhone ? undefined : onControlPointerCancel}
        onKeyDown={isPhone ? undefined : (e) => void onStageKeyDown(e)}
        onPaste={isPhone ? undefined : onStagePaste}
        style={
          phoneBox
            ? {
                height: `${phoneBox.stageH}px`,
                background: "oklch(0.12 0 0)",
              }
            : {
                aspectRatio: String(stageAspect),
                background: "oklch(0.12 0 0)",
                boxShadow: activeControl ? "inset 0 0 0 1px var(--run)" : undefined,
              }
        }
        className={cn(
          "relative flex min-h-0 w-full flex-1 items-center justify-center overflow-hidden outline-none",
          isPhone ? "cursor-default" : activeControl ? "touch-none cursor-crosshair" : "touch-manipulation cursor-pointer",
        )}
      >
        <div
          data-cu-frame=""
          style={{
            ...frameBoxStyle,
            ...(controlling && zoom2x
              ? {
                  transform: "scale(2)",
                  transformOrigin: `${(cursor.x * 100).toFixed(2)}% ${(cursor.y * 100).toFixed(2)}%`,
                }
              : undefined),
          }}
          className="relative shrink-0"
        >
          <canvas
            ref={canvasRef}
            onPointerDown={isPhone ? onPhonePointerDown : undefined}
            onPointerMove={isPhone ? onPhonePointerMove : undefined}
            onPointerUp={isPhone ? onPhonePointerUp : undefined}
            onPointerCancel={isPhone ? onPhonePointerCancel : undefined}
            className={cn("block size-full", isPhone && stats.hasFrame && !paused && !phoneRevoked && "touch-none cursor-pointer")}
          />

          {/* Virtual RDP trackpad pointer on phone control mode. */}
          {activeControl && phone && touchMode === "trackpad" && (
            <span
              aria-hidden
              data-cu-cursor=""
              className="pointer-events-none absolute z-10 -translate-x-0.5 -translate-y-0.5"
              style={{
                left: `${(cursor.x * 100).toFixed(2)}%`,
                top: `${(cursor.y * 100).toFixed(2)}%`,
                filter: "drop-shadow(0 1px 2px oklch(0 0 0 / 0.85))",
              }}
            >
              <svg width="16" height="16" viewBox="0 0 24 24" fill="none">
                <path
                  d="M4 3L11.5 20.5L14.2 13.8L21 11.2L4 3Z"
                  fill={rightArmed ? "var(--err)" : "var(--run)"}
                  stroke="oklch(0.14 0 0)"
                  strokeWidth="2"
                  strokeLinejoin="round"
                />
              </svg>
            </span>
          )}

          {/* Takes the desktop's keyboard; seen only while an input method composes in it. */}
          {activeControl && !phone && (
            <input
              ref={deskInputRef}
              type="text"
              autoCapitalize="off"
              autoCorrect="off"
              autoComplete="off"
              spellCheck={false}
              aria-label={t("cu.keyboard")}
              style={{ left: `${(cursor.x * 100).toFixed(2)}%`, top: `${(cursor.y * 100).toFixed(2)}%` }}
              className={cn(
                "pointer-events-none absolute z-10 outline-none",
                composing ? "h-6 w-40 rounded bg-paper px-1 text-xs text-ink" : "size-px opacity-0",
              )}
              {...composeProps}
            />
          )}
        </div>

        {stats.errorCode === "cu_stopped" && (
          <div
            role="status"
            aria-live="polite"
            className="absolute inset-0 flex flex-col items-center justify-center gap-2 bg-black/55 px-3 text-center text-xs"
            style={{ color: "oklch(0.92 0 0)" }}
          >
            <span>{stats.error || t("code.cu_stopped")}</span>
            <button
              type="button"
              onClick={() => {
                setPaused(false);
                resumeStream();
              }}
              className={cn(KEY, "h-7 border border-edge bg-paper px-2.5 text-xs font-medium text-ink pointer-coarse:h-9")}
            >
              {t("cu.resume")}
            </button>
          </div>
        )}

        {!stats.hasFrame && stats.errorCode !== "cu_stopped" && (
          stats.status === "error" ? (
            isPhone && stats.errorCode === "screen_off" && !phoneRevoked && !paused ? (
              <div
                role="status"
                aria-live="polite"
                className="absolute inset-0 flex flex-col items-center justify-center gap-2 px-3 text-center text-xs"
                style={{ color: "oklch(0.86 0 0)" }}
              >
                <span>{stats.error || t("phones.state.screen_off")}</span>
                <button
                  type="button"
                  disabled={phoneWaking}
                  onClick={() => {
                    setPhoneWaking(true);
                    void sendPhoneInput({ kind: "wake" }).finally(() => setPhoneWaking(false));
                  }}
                  className={cn(KEY, "h-7 border border-edge bg-paper px-2.5 text-xs font-medium text-ink pointer-coarse:h-9")}
                >
                  {t("phones.wakeScreen")}
                </button>
              </div>
            ) : (
              <span
                role="status"
                aria-live="polite"
                className="pointer-events-none absolute inset-0 grid place-items-center px-3 text-center text-xs"
                style={{ color: "oklch(0.86 0 0)" }}
              >
                {stats.error || t("cu.offline")}
              </span>
            )
          ) : (
            <span
              className="pointer-events-none absolute inset-0 grid place-items-center px-3 text-center text-xs"
              style={{ color: "oklch(0.86 0 0)" }}
            >
              {statusLabel(stats.status, hasTarget)}
            </span>
          )
        )}
      </div>

      {/* Bottom 3-button Android navigation toolbar (always stays clickable on FLAG_SECURE). */}
      {isPhone && (
        <div
          ref={phoneNavRef}
          role="toolbar"
          aria-label={t("phones.navBar")}
          data-phone-navbar=""
          className="flex shrink-0 items-center justify-around gap-0.5 border-t border-edge px-1 py-1 text-xs"
        >
          {phoneNavItems.map((item) => (
            <button
              key={item.kind}
              type="button"
              disabled={phoneNavDisabled}
              onClick={() => {
                void sendPhoneInput({ kind: item.kind });
              }}
              className={cn(
                "flex min-h-7 flex-auto items-center justify-center gap-1 rounded px-1.5 text-xs whitespace-nowrap text-ink-2 transition-colors pointer-coarse:min-h-11 disabled:cursor-default disabled:opacity-45",
                !phoneNavDisabled && "hover:bg-hover hover:text-ink active:bg-hover",
              )}
            >
              {item.icon}
              <span>{item.label}</span>
            </button>
          ))}
        </div>
      )}

      {/* Single-row horizontally scrollable touch toolbar on vertical screens while controlling. */}
      {expanded && activeControl && phone && (
        <div
          data-cu-touchbar=""
          className="no-bar flex shrink-0 flex-nowrap items-center gap-1 overflow-x-auto border-t border-edge px-1.5 py-1.5 text-xs"
        >
          <button
            type="button"
            aria-pressed={touchMode === "direct"}
            onClick={() => setTouchMode((m) => (m === "trackpad" ? "direct" : "trackpad"))}
            className={cn(KEY_TOUCH_BASE, "px-2 text-xs font-medium text-ink", touchMode === "direct" && "g-picked")}
          >
            <MousePointer size={12} />
            <span>{touchMode === "trackpad" ? t("cu.trackpad") : t("cu.directTouch")}</span>
          </button>

          <button
            type="button"
            aria-pressed={zoom2x}
            onClick={() => setZoom2x((v) => !v)}
            className={cn(KEY_TOUCH_BASE, "px-2 text-xs", zoom2x ? "g-picked font-medium text-ink" : "text-ink-2")}
          >
            <ZoomIn size={12} />
            <span>2×</span>
          </button>

          <button
            type="button"
            aria-pressed={rightArmed}
            onClick={() => {
              if (touchMode === "trackpad") {
                const pt = cursorRef.current;
                void sendInput({ kind: "click", x: pt.x, y: pt.y, button: "right", count: 1 });
              } else {
                setRightArmed((v) => !v);
              }
            }}
            className={cn(KEY_TOUCH_BASE, "px-2 text-xs", rightArmed ? "g-picked font-medium text-ink" : "text-ink-2")}
          >
            {rightArmed && <span aria-hidden className="size-1.5 rounded-full bg-err" />}
            <span>{t("cu.rightClick")}</span>
          </button>

          <button
            type="button"
            aria-label="Scroll up"
            onClick={() => {
              const pt = cursorRef.current;
              void sendInput({ kind: "scroll", x: pt.x, y: pt.y, dy: 5 });
            }}
            className={KEY_TOUCH_ICON}
          >
            <ArrowUp size={13} />
          </button>
          <button
            type="button"
            aria-label="Scroll down"
            onClick={() => {
              const pt = cursorRef.current;
              void sendInput({ kind: "scroll", x: pt.x, y: pt.y, dy: -5 });
            }}
            className={KEY_TOUCH_ICON}
          >
            <ArrowDown size={13} />
          </button>

          <button
            type="button"
            onClick={() => mobileInputRef.current?.focus({ preventScroll: true })}
            className={KEY_TOUCH}
          >
            <Keyboard size={12} />
            <span>{t("cu.keyboard")}</span>
          </button>

          <span aria-hidden className="mx-0.5 h-4 w-px shrink-0 bg-edge" />

          <button
            type="button"
            onClick={() => void handlePhonePaste()}
            className={cn(KEY_TOUCH_BASE, "px-2 text-xs font-medium text-ink")}
          >
            {t("cu.sendPaste")}
          </button>
          <button
            type="button"
            onClick={() => void handleCopyRemote()}
            className={cn(KEY_TOUCH_BASE, "px-2 text-xs font-medium text-ink")}
          >
            {t("cu.copy")}
          </button>

          <span aria-hidden className="mx-0.5 h-4 w-px shrink-0 bg-edge" />

          {(["esc", "tab", "backspace", "enter"] as const).map((k) => (
            <button
              key={k}
              type="button"
              onClick={() => {
                const pt = cursorRef.current;
                void sendInput({ kind: "key", x: pt.x, y: pt.y, key: k });
              }}
              className={KEY_TOUCH_KEY}
            >
              {k === "backspace" ? "⌫" : k === "enter" ? "↵" : k}
            </button>
          ))}

          {/* IME-safe soft keyboard bridge for phone typing. */}
          <input
            ref={mobileInputRef}
            type="text"
            inputMode="text"
            enterKeyHint="send"
            autoCapitalize="off"
            autoCorrect="off"
            autoComplete="off"
            aria-label={t("cu.keyboard")}
            className="pointer-events-none absolute bottom-0 left-0 size-px opacity-0"
            {...composeProps}
            onKeyDown={(e) => {
              if (composingRef.current || e.nativeEvent.isComposing) return;
              if (e.key === "Backspace" || e.key === "Enter" || e.key === "Escape" || e.key === "Tab") {
                e.preventDefault();
                const mapped = mapKeyboardEventToCU(e, stats.os);
                if (mapped && mapped.kind === "key") {
                  const pt = cursorRef.current;
                  void sendInput({ kind: "key", x: pt.x, y: pt.y, key: mapped.key });
                }
              }
            }}
          />
        </div>
      )}

      {/* Single-line model action summary in expanded preview mode only (keeps mini footprint small). */}
      {hasLiveLastAction && lastAction && (
        <div ref={footRef} className="flex h-6 shrink-0 items-center gap-1.5 border-t border-edge px-2 text-[11px] text-ink-2">
          {lastAction.agent && <span className="shrink-0 font-medium text-ink">{lastAction.agent}</span>}
          <span className={cn("min-w-0 flex-1 truncate", !lastAction.ok && "text-err")}>
            {lastAction.summary}
          </span>
          {lastAction.error && <span className="max-w-44 shrink-0 truncate text-err">{lastAction.error}</span>}
        </div>
      )}
    </aside>
    </>
  );
}

function phoneErrorText(code: string, fallback?: string): string {
  if (code === "timeout" || code === "screen_off" || code === "secure" || code === "phone_command_failed") {
    return t(`phones.state.${code}`);
  }
  if (code === "no_usb_permission" || code === "offline" || code === "command_failed") {
    return phoneStateText("disconnected", code);
  }
  if (code === "disconnected" || code === "unauthorized" || code === "computer_offline" || code === "no_shell" || code === "no_adb") {
    return phoneStateText(code);
  }
  return fallback || t("cu.offline");
}
