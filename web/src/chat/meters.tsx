// The composer's meters (plan "网页"), in a row under it: the approval-mode key, the model key, the
// quota bars after them, a bar and its percent per window, amber nearly full, red full, faded when
// last read long ago or no process runs, each window in a popover; at the right the context ring,
// its breakdown in a popover. On a phone no percents in the row, and the bars stacked in one place,
// one over another (the user, 2026-11-06); the popovers still say them.
import { Menu } from "@base-ui/react/menu";
import { Popover } from "@base-ui/react/popover";
import { useQueryClient } from "@tanstack/react-query";
import { Check, ChevronDown, ChevronRight, Clock, LoaderCircle, ScrollText, Workflow } from "lucide-react";
import { useQuery } from "../api/query";
import { Fragment, useEffect, useRef, useState, type CSSProperties, type MouseEvent, type PointerEvent, type ReactNode } from "react";
import type { SessionState as LiveSession } from "../api/types.gen";
import { api } from "../api/client";
import type { Agent, AgentQuota, Attached, Context, ContextCategory, InputTokens, Model, Preset, QuotaCredits, QuotaWindow } from "../api/types.gen";
import { parse, type El } from "../satori";
import { useAgent, useHostAccess } from "../data";
import { t, useLang } from "../i18n";
import { getCarried, onCarried, setCarried, useCarried, useCarriedPick, useContextState } from "../store";
import { errText, toast } from "../toast";
import { agentName, ago, buzz, cn, Logo, PHONE, PopSurface, Scrolled, Tip, tokens as tok, useLongPress, useMedia, useMinute, MenuPortal, MENU_LABEL, MENU_PICK, MENU_PICK_ROW } from "../ui";
import { choicesQ, HERE, notePicked, rememberedLevel, type At } from "./choices";
import { sessionQuotaQ } from "../chats";
import { recordAhead, showRecord } from "./recordopen";
import { refreshNodeState } from "../chats";
import { farNode, isFar } from "../node";
import { EffortSlider, levelName, noteLevelNames } from "./effort";
import { hasMark, ModeMark, modeName } from "../modes";
import { waveLeaf } from "../wavehue";
import { openUsage, type UsageAt } from "../route";
import { currentWindows, providerName, quotaAccountKey, quotaFor, quotaKey, quotaRead, refreshQuota, shortWindowTag, useQuota, useReading, useUsageQuota, windowFor, windowName } from "../quota";

export const formatTokens = (n: number) => (n >= 100_000 ? `${Math.round(n / 1000)}k` : n >= 1000 ? `${(n / 1000).toFixed(1)}k` : `${n}`);
const k = formatTokens;

type CtxKind = "free" | "reserve" | "mcp" | "memory" | "agents" | "skills" | "tools" | "system" | "messages" | "other";
/** What a category is, by the names Claude gives. */
function ctxKind(c: ContextCategory): CtxKind {
  const n = `${c.id} ${c.name}`.toLowerCase();
  if (c.kind === "free" || n.includes("free")) return "free";
  if (c.kind === "buffer" || n.includes("buffer") || n.includes("compact")) return "reserve";
  if (n.includes("mcp")) return "mcp";
  if (n.includes("memory")) return "memory";
  if (n.includes("agent")) return "agents";
  if (n.includes("skill")) return "skills";
  if (n.includes("tool")) return "tools";
  if (n.includes("system")) return "system";
  if (n.includes("message")) return "messages";
  return "other";
}
/** A category's name in the page's language; any other as given. */
const ctxName = (c: ContextCategory) => {
  const kind = ctxKind(c);
  return kind === "other" ? c.name : t(`ctx.${kind}`);
};

/** Each category its own colour, whatever its size (a colour follows what it is, never its rank):
 *  the three that are most of a context in the chart's first three hues, the only three that stay
 *  apart for every eye in both themes (validated, all pairs); the smaller ones in greys of their
 *  own, each named in the list under the bar (the user, 2026-11-08: the popover in colour). */
const TONE: Record<Exclude<CtxKind, "free" | "reserve">, string> = {
  messages: "var(--series-1)",
  tools: "var(--series-2)",
  system: "var(--series-3)",
  mcp: "var(--ctx-2)",
  memory: "var(--ctx-3)",
  agents: "var(--ctx-4)",
  skills: "var(--ctx-4)",
  other: "var(--ctx-5)",
};
const HATCH = "repeating-linear-gradient(135deg, var(--ink-4) 0 1.5px, transparent 1.5px 4px)";

/** The parts in the bar's order: what is used, largest first, each in its category's colour; then
 *  the reserve, then free; with only a total, what is used and free. */
type Part = { key: string; name: string; tokens: number; tone: string; ring?: boolean };
export function ctxParts(c: Context): Part[] {
  const cats = c.categories ?? [];
  const used = cats.filter((x) => x.kind === "used" && x.tokens > 0).sort((a, b) => b.tokens - a.tokens);
  const parts: Part[] = used.map((x) => {
    const kind = ctxKind(x);
    return { key: x.id || x.name, name: ctxName(x), tokens: x.tokens, tone: TONE[kind === "free" || kind === "reserve" ? "other" : kind] };
  });
  // Only a total (the agent tells no categories): what is used, one part, so the bar is there
  // all the same (the user, 2026-11-12).
  if (!parts.length && c.used > 0) parts.push({ key: "used", name: t("ctx.inUse"), tokens: c.used, tone: "var(--ink-2)" });
  for (const x of cats.filter((x) => x.kind === "buffer" && x.tokens > 0)) parts.push({ key: x.id || x.name, name: ctxName(x), tokens: x.tokens, tone: HATCH, ring: true });
  const free = cats.find((x) => x.kind === "free");
  const freeTokens = free?.tokens ?? (c.max ? Math.max(0, c.max - c.used - parts.filter((p) => p.ring).reduce((n, p) => n + p.tokens, 0)) : 0);
  if (freeTokens > 0) parts.push({ key: "free", name: t("ctx.free"), tokens: freeTokens, tone: "var(--fill-2)", ring: true });
  return parts;
}

/** The cache's hit rate over a session's input so far, to a tenth of a percent; "" with no input. */
export function hitRate(t?: InputTokens): string {
  const all = t ? t.input + t.cacheRead + t.cacheWrite : 0;
  return all > 0 ? `${(Math.floor((t!.cacheRead / all) * 1000) / 10).toFixed(1)}%` : "";
}

/** How full a context is, as a ring alone (no number): pct of it used. Compacting, it is
 *  shrinking under a spell (kumo, 2026-12-03: 神秘特效): what is used ebbs, a yellow comet circles
 *  it, a dust of light turns the other way about it, a glow behind it breathes; transform and
 *  opacity alone move (styles.css .ring-spell). */
export function Ring({ pct, size = 16, compacting }: { pct: number; size?: number; compacting?: boolean }) {
  const r = 7;
  const circ = 2 * Math.PI * r;
  // The comet's tail and head: a third of the ring from three o'clock (twelve, turned), clear to bright.
  const a = 0.34 * 2 * Math.PI;
  const layer = (children: ReactNode, cls?: string) => (
    <svg width={size} height={size} viewBox="0 0 18 18" className={cn("shrink-0 -rotate-90 overflow-visible", cls)} aria-hidden>
      {children}
    </svg>
  );
  const track = <circle cx="9" cy="9" r={r} fill="none" stroke="var(--fill-2)" strokeWidth="2.25" />;
  const used = <circle cx="9" cy="9" r={r} fill="none" stroke={pct >= 90 ? "var(--need)" : "var(--ink-2)"} strokeWidth="2.25" strokeLinecap="round" strokeDasharray={`${(circ * pct) / 100} ${circ}`} />;
  if (!compacting)
    return layer(
      <>
        {track}
        {used}
      </>,
    );
  return (
    <span className="ring-spell grid shrink-0">
      {layer(track)}
      {layer(used, "ring-ebb")}
      {layer(
        <>
          <defs>
            <linearGradient id="ring-comet" gradientUnits="userSpaceOnUse" x1={9 + r} y1={9} x2={9 + r * Math.cos(a)} y2={9 + r * Math.sin(a)}>
              <stop offset="0" stopColor="var(--compact)" stopOpacity="0" />
              <stop offset="1" stopColor="var(--compact)" />
            </linearGradient>
          </defs>
          <circle cx="9" cy="9" r={r} fill="none" stroke="url(#ring-comet)" strokeWidth="2.25" strokeLinecap="round" strokeDasharray={`${(circ * a) / (2 * Math.PI)} ${circ}`} />
        </>,
        "ring-orbit",
      )}
      {layer(<circle cx="9" cy="9" r={r + 2.6} fill="none" stroke="var(--compact)" strokeWidth="0.9" strokeLinecap="round" strokeDasharray="0.01 3.1" />, "ring-dust")}
    </span>
  );
}

/** Whether a session is compacting its context now. */
const useCompacting = (session: string) => useCarriedPick<LiveSession, boolean>(`session:${session}`, (st) => st?.status === "compacting");

/** Session's context as a ring alone, before an agent's name (the user, 2026-11-13); none known,
 *  nothing. */
export function ContextMark({ session, summary, size = 14 }: { session: string; summary?: Context; size?: number }) {
  const c = useContextState(session) ?? summary;
  const compacting = useCompacting(session);
  if (!c || !c.max) return null;
  const pct = Math.min(100, Math.round((c.used / c.max) * 100));
  return (
    <span role="img" aria-label={`${t("ctx.title")} ${pct}%`} className="grid shrink-0">
      <Ring pct={pct} size={size} compacting={compacting} />
    </span>
  );
}

/** tokens: the session's input so far, its cache's hit rate under the parts (the user, 2026-11-10:
 *  the total, in the popover only, never in the row). */
/** compact: the ring alone, as on a phone, small (after an agent's model name). */
export function ContextRing({ session, summary, tokens, open, onOpenChange, compact }: { session: string; summary?: Context; tokens?: InputTokens; open?: boolean; onOpenChange?: (o: boolean) => void; compact?: boolean }) {
  useLang();
  const phone = useMedia(PHONE) || !!compact;
  // The breakdown when the stream carries one; the total the session's state has, else.
  const c = useContextState(session) ?? summary;
  const compacting = useCompacting(session);
  // Its record as its agent had it, the 上下文 window (kumo, 2026-12-06): the ring's right press, a
  // finger held on it, or the key in its popover; fetched as it is pointed at.
  const [mine, setMine] = useState(false);
  const shown = open ?? mine;
  const setShown = onOpenChange ?? setMine;
  const whole = () => (setShown(false), showRecord(session));
  const held = useLongPress(whole, { suppressTouchClick: true });
  if (!c || !c.max) return null;
  const pct = Math.min(100, Math.round((c.used / c.max) * 100));
  const label = `${t("ctx.title")} · ${t("ctx.used", { used: k(c.used), total: k(c.max) })}`;
  return (
    <Popover.Root open={shown} onOpenChange={setShown}>
      <Tip label={label}>
        <Popover.Trigger
          render={
            <button
              type="button"
              aria-label={label}
              {...held}
              onPointerEnter={() => void recordAhead(session)}
              onContextMenu={(e) => (e.stopPropagation(), void (held.onContextMenu(e) || (e.preventDefault(), whole())))}
              className={cn("g-press flex shrink-0 items-center gap-1.5 rounded-md text-xs text-ink-3 tabular-nums hover:g-picked hover:text-ink-2 data-popup-open:g-picked", compact ? "-my-1 h-6 px-1 pointer-coarse:h-8" : "h-7 px-1.5 pointer-coarse:h-9")}>
              <Ring pct={pct} size={compact ? 13 : 16} compacting={compacting} />
              {!phone && `${pct}%`}
            </button>
          }
        />
      </Tip>
      <PopSurface side={compact ? "bottom" : "top"} align={compact ? "start" : "end"} className="w-[min(calc(300px*var(--s)),calc(100vw-16px))] p-3.5">
        <ContextDetail c={c} tokens={tokens} />
        <button type="button" onClick={whole} onPointerEnter={() => void recordAhead(session)} className="g-press mt-3 flex h-8 w-full items-center gap-2 rounded-md px-2 text-sm text-ink-2 hover:g-picked hover:text-ink pointer-coarse:h-10">
          <ScrollText size={14} className="shrink-0" />
          <span className="min-w-0 flex-1 truncate text-left">{t("channel.session")}</span>
          <ChevronRight size={14} className="shrink-0 text-ink-3" />
        </button>
      </PopSurface>
    </Popover.Root>
  );
}

/** The context's breakdown, as the ring's popover says it: how full, the parts, deferred tools, the cache. */
export function ContextDetail({ c, tokens }: { c: Context; tokens?: InputTokens }) {
  const parts = ctxParts(c);
  const deferred = (c.categories ?? []).filter((x) => x.kind === "deferred" && x.tokens > 0);
  const hit = hitRate(tokens);
  return (
    <>
      <div className="flex items-baseline justify-between">
        <span className="text-sm font-semibold">{t("ctx.title")}</span>
        <span className="text-xs text-ink-3 tabular-nums">{t("ctx.used", { used: k(c.used), total: k(c.max ?? 0) })}</span>
      </div>
      {parts.length > 1 && <Meter parts={parts} label={k} />}
      {deferred.length > 0 && (
        <ul className="m-0 mt-2 grid list-none gap-1 border-t border-(--edge) pt-2 p-0">
          {deferred.map((x) => (
            <li key={x.id || x.name} className="flex items-center gap-2 text-xs text-ink-3">
              <span className="flex-1">{x.id.includes("tool") || x.name.toLowerCase().includes("tool") ? t("ctx.deferredTools") : x.name}</span>
              <span className="tabular-nums">{k(x.tokens)}</span>
            </li>
          ))}
        </ul>
      )}
      {/* The cache: a section as the context's above it, its title and rate, a bar of what was
          read from the cache, written to it, and neither, a line each (the user, 2026-11-12:
          not a footnote under a rule). */}
      {hit && tokens && (
        <section className="mt-4" aria-label={t("ctx.cacheHit")}>
          <div className="flex items-baseline justify-between">
            <span className="text-sm font-semibold">{t("ctx.cacheHit")}</span>
            <span className="text-xs text-ink-3 tabular-nums">{hit}</span>
          </div>
          <Meter parts={cacheParts(tokens)} label={tok} />
        </section>
      )}
    </>
  );
}

/** What a session's input was: read from the cache, written to it, neither; in greys, the read the
 *  darkest, the uncached as the context's free. */
const cacheParts = (x: InputTokens): Part[] =>
  [
    { key: "read", name: t("ctx.cacheRead"), tokens: x.cacheRead, tone: "var(--ctx-2)" },
    { key: "write", name: t("ctx.cacheWrite"), tokens: x.cacheWrite, tone: "var(--ctx-5)" },
    { key: "input", name: t("ctx.uncached"), tokens: x.input, tone: "var(--fill-2)", ring: true },
  ].filter((p) => p.tokens > 0);

/** A bar of parts, each its share in its tone, every one a rounded rectangle of the same corners
 *  (the user, 2026-11-12: not a half circle at the ends and square ones between), and under it a
 *  line each: its dot, name and size. */
function Meter({ parts, label }: { parts: Part[]; label: (n: number) => string }) {
  return (
    <>
      <div className="mt-2.5 flex h-2 gap-0.5" role="img" aria-label={parts.map((p) => `${p.name} ${label(p.tokens)}`).join(", ")}>
        {parts.map((p, i) => (
          <Tip key={p.key} label={`${p.name} · ${label(p.tokens)}`}>
            <span
              className="g-fade h-full rounded-[calc(2px*var(--s))]"
              style={{ flexGrow: p.tokens, flexBasis: 0, minWidth: 4, background: p.tone, animationDelay: `${i * 20}ms` } as CSSProperties}
            />
          </Tip>
        ))}
      </div>
      <ul className="m-0 mt-3 grid list-none gap-1 p-0">
        {parts.map((p) => (
          <li key={p.key} className="flex items-center gap-2 text-sm">
            <span className="size-2 shrink-0 rounded-full" style={{ background: p.tone, boxShadow: p.ring ? "inset 0 0 0 1px var(--ink-4)" : undefined }} />
            <span className="flex-1 text-ink-2">{p.name}</span>
            <span className="text-ink tabular-nums">{label(p.tokens)}</span>
          </li>
        ))}
      </ul>
    </>
  );
}

/** The formats, made once each: a toLocaleString with options makes one anew each call, and the
 *  bars are drawn under every agent's head. */
const formats = new Map<string, Intl.DateTimeFormat>();
function resetIn(at: number | undefined, lang: string): string {
  if (!at) return "";
  const d = new Date(at);
  const today = new Date().toDateString() === d.toDateString();
  const key = `${lang}${today}`;
  let f = formats.get(key);
  if (!f) formats.set(key, (f = new Intl.DateTimeFormat(lang === "zh" ? "zh-CN" : "en", today ? { hour: "2-digit", minute: "2-digit" } : { weekday: "short", hour: "2-digit", minute: "2-digit" })));
  return f.format(d);
}

const STALE = 15 * 60_000;

/** Show the reset status and, for a window missing from the last read, its read time. */
export function windowNote(w: QuotaWindow, lang: string, now = Date.now()): string {
  if (w.resetsAt && w.resetsAt <= now) return t("quota.wasReset");
  const time = resetIn(w.resetsAt, lang);
  const parts = time ? [t("quota.resets", { time })] : [];
  if (w.cached && w.at) parts.push(t("quota.readAt", { time: resetIn(w.at, lang) }));
  return parts.join(" · ");
}

/** A window's name and percent, as the bars' label says it: one kept from an earlier read with
 *  when that was. */
const windowLabel = (q: AgentQuota, w: QuotaWindow, lang: string) =>
  `${windowName(q.agent, w, q.provider)} ${Math.round(w.percent)}%${w.cached ? ` (${windowNote(w, lang)})` : ""}`;

/** A window's fill and text tones: red full, amber nearly full. */
export const quotaTone = (pct: number) => (pct >= 95 ? ["bg-err", "text-err"] : pct >= 80 ? ["bg-need", "text-need"] : ["bg-ink-3", "text-ink-3"]) as [string, string];

/** The agent's quota bars, after the model key in the row under the composer; clicked, each window
 *  in a popover as Claude Code's /usage: its name, a wide bar, the percent and when it resets
 *  (the user, 2026-11-06), no heading nor account over them (the user, 2026-11-08: "用量" is the
 *  usage page's). /usage in the composer opens it too, with nothing read yet as well. Held down,
 *  or right-clicked, the bars open the usage instead (the user, 2026-11-08); the popover's foot
 *  has a key to it too, as a hold is not seen. */
/** using: what the session names the model it uses (chat.tsx): a window of one model shows only
 *  where that model is in use. machine: one that ran at another computer (before 2026-12-04):
 *  no account's bars are its own. */
const SHORT_QUOTA_GROUPS = new Set(["session", "daily", "five_hour", "5h", "1d"]);

/** The small bars' rows (docs/前端设计规范.md:14): at most two stacked full-width bars — row 0 for
 *  short windows (5-hour / daily) and row 1 for long windows (weekly / monthly), each taking the
 *  most-used window of its duration across model families (never a split 2×2 grid). */
export function barRows<W extends { group: string; model?: string; percent?: number }>(windows: readonly W[]): [W[], W[]] {
  const short: W[] = [];
  const long: W[] = [];
  for (const w of windows) (SHORT_QUOTA_GROUPS.has(w.group) ? short : long).push(w);
  const peak = (ws: W[]): W[] => (ws.length ? [ws.reduce((best, w) => ((w.percent ?? 0) > (best.percent ?? 0) ? w : best))] : []);
  return [peak(short), peak(long)];
}

/** The small bars of windows (the phone's row under the composer, a computer's row in the usage,
 *  the home page's capsule): up to two rows (barRows), omitting empty rows so single-window
 *  agents (e.g. weekly-only Codex) do not show a blank placeholder bar; a row of several windows
 *  draws shorter bars side by side; each fill gliding to its new percent; faded when stale. */
export function MiniBars({ q, windows, stale, className, width = 36, bar = 3 }: { q: Pick<AgentQuota, "agent" | "provider" | "account">; windows: QuotaWindow[]; stale: boolean; className?: string; width?: number; bar?: number }) {
  const rows = barRows(windows).filter((row) => row.length > 0);
  return (
    <span className={cn("flex flex-col justify-center transition-opacity", stale && "opacity-50", className)} style={{ width, gap: bar }}>
      {rows.map((row, i) => (
        <span key={i} className="flex" style={{ gap: bar }}>
          {row.map((w) => {
            const pct = Math.round(w.percent);
            return (
              <span key={quotaKey(q, w)} className="relative block min-w-0 flex-1 overflow-hidden rounded-full bg-fill-2" style={{ height: bar }}>
                <span className={cn("absolute inset-y-0 left-0 w-full origin-left rounded-full transition-transform duration-(--dur-3)", quotaTone(pct)[0])} style={{ transform: `scaleX(${Math.min(100, pct) / 100})` }} />
              </span>
            );
          })}
        </span>
      ))}
    </span>
  );
}

/** Whether an account's windows are no longer fresh: no process of the agent runs (the daemon says,
 *  else live), or they were read long ago. */
export function quotaAge(q: AgentQuota, live = false) {
  const idle = !(q.live ?? live);
  return { idle, stale: idle || Date.now() - q.at > STALE };
}

/** An account's quota as the bars' popover says it: its balance, each window (its name, a wide bar
 *  gliding to a new percent, the percent, when it resets), when it was read (读取中 while it is read
 *  again: refreshQuota); toUsage: the key to the usage at its foot. The popover's and Iridium's
 *  card's (AccountsQuota). */
/** Whether to display remaining extra credits beside the quota bars:
 *  on desktop whenever remaining > 0; on portrait/phone only once the 5-hour or weekly window is
 *  full (100%) and credits are actually being consumed (kumo, 2026-12-16 #17). */
export function showCreditsInline(credits: QuotaCredits | undefined, windows: QuotaWindow[], phone: boolean): boolean {
  if (!credits || !(credits.remaining > 0)) return false;
  if (!phone) return true;
  return windows.some((w) => (w.group === "session" || w.group === "weekly") && Math.round(w.percent) >= 100);
}

/** Formats remaining credits without unit suffix (used in QuotaDetail where the row label already
 *  says 剩余积分 / Credits); currency amounts still format with their symbol (e.g. $15.20). */
export function creditsValue(c: QuotaCredits): string {
  if (c.currency) return money(c.currency, c.remaining);
  const rounded = Math.round(c.remaining * 100) / 100;
  return Number.isInteger(rounded) ? rounded.toLocaleString() : rounded.toLocaleString(undefined, { maximumFractionDigits: 1 });
}

/** Formats remaining credits with unit for inline display beside quota bars. */
export function creditsText(c: QuotaCredits): string {
  if (c.currency) return money(c.currency, c.remaining);
  return t("quota.creditsUnit", { n: creditsValue(c) });
}

export function QuotaDetail({ q, windows, live, session, model, toUsage }: { q: AgentQuota; windows: QuotaWindow[]; live?: boolean; session?: string; model?: string; toUsage?: () => void }) {
  const lang = useLang();
  const { idle, stale } = quotaAge(q, live);
  const reading = useReading(q.agent, session, model);
  const balance = q.balance ?? [];
  const credits = q.credits && q.credits.remaining > 0 ? q.credits : undefined;
  return (
    <>
      {(balance.length > 0 || credits) && (
        <ul className={cn("m-0 grid list-none gap-2 p-0", windows.length > 0 && "mb-3")}>
          {balance.map((b) => (
            <li key={b.currency} className="grid gap-0.5">
              <div className="flex items-baseline justify-between gap-3 text-sm">
                <span className="min-w-0 truncate text-ink-2">{t("quota.balance")}</span>
                <span className="text-ink tabular-nums">{money(b.currency, b.total)}</span>
              </div>
              {b.toppedUp > 0 && b.granted > 0 && (
                <span className="text-xs text-ink-3 tabular-nums">{t("quota.balanceParts", { paid: money(b.currency, b.toppedUp), given: money(b.currency, b.granted) })}</span>
              )}
            </li>
          ))}
          {credits && (
            <li className="flex items-baseline justify-between gap-3 text-sm">
              <span className="min-w-0 truncate text-ink-2">{t("quota.credits")}</span>
              <span className="text-ink tabular-nums">{creditsValue(credits)}</span>
            </li>
          )}
        </ul>
      )}
      <ul className="m-0 grid list-none gap-3 p-0">
        {windows.map((w) => {
          const pct = Math.round(w.percent);
          const [fill, text] = quotaTone(pct);
          const name = windowName(q.agent, w, q.provider);
          const note = windowNote(w, lang);
          return (
            <li key={quotaKey(q, w)} className="grid gap-1.5">
              <div className="flex items-baseline justify-between gap-3 text-sm">
                <span className="min-w-0 truncate text-ink-2">{name}</span>
                <span className={cn("tabular-nums transition-colors duration-(--dur-2)", pct >= 80 ? text : "text-ink")}>{pct}%</span>
              </div>
              <span role="meter" aria-label={name} aria-valuenow={pct} aria-valuemin={0} aria-valuemax={100} className="relative block h-1.5 overflow-hidden rounded-full bg-fill-2">
                {/* Read again, the fill glides to the new percent. */}
                <span className={cn("absolute inset-y-0 left-0 w-full origin-left rounded-full transition-[transform,background-color] duration-(--dur-3) ease-(--ease-out)", pct >= 80 ? fill : "bg-ink-2")} style={{ transform: `scaleX(${Math.min(100, pct) / 100})` }} />
              </span>
              {note && <span className="text-xs text-ink-3 tabular-nums">{note}</span>}
            </li>
          );
        })}
      </ul>
      <div className="mt-3 flex items-center gap-3">
        <p className={cn("m-0 min-w-0 flex-1 truncate text-xs transition-colors duration-(--dur-2)", stale && !reading ? "text-ink-4" : "text-ink-3")}>
          {/* Being read: said as a state in its place (a quick read says nothing), then the new time. */}
          <span key={String(reading)} className="g-fade">
            {reading ? t("quota.reading") : t("quota.read", { ago: ago(q.at) })}
            {!reading && idle && ` · ${t("quota.idle")}`}
          </span>
        </p>
        {toUsage && (
          <button type="button" onClick={toUsage} className="g-press -my-1 -mr-1.5 flex shrink-0 items-center gap-0.5 rounded-md px-1.5 py-1 text-xs text-ink-2 hover:g-picked hover:text-ink">
            {t("quota.stats")}
            <ChevronRight size={12} />
          </button>
        )}
      </div>
    </>
  );
}

/** session identifies the quota to read. usageAt selects where to open usage, which
 *  includes everyone here for a local session.
 *  compact: the phone's bars wherever it is (after an agent's model name, the user, 2026-11-13);
 *  pressed, the popover. Pointed at, pressed or opened, the quota is read again (refreshQuota):
 *  the popover opens with the last read at once, the new one gliding in. */
export function QuotaBars({ agent, machine, session, usageAt, live, using, open, onOpenChange, compact, usage = true }: { agent: Agent; machine?: string; session: string; usageAt: UsageAt; live: boolean; using: (string | undefined)[]; open?: boolean; onOpenChange?: (o: boolean) => void; compact?: boolean; usage?: boolean }) {
  const lang = useLang();
  const phone = useMedia(PHONE) || !!compact;
  useMinute(); // "read 5 min ago" and the fading, again each minute
  const model = using[0];
  const quota = useQuota(session, model);
  const qc = useQueryClient();
  const refresh = () => {
    if (quota && !machine) refreshQuota(agent, session, qc, model);
  };
  // Opened from elsewhere (/usage), as pressed.
  useEffect(() => {
    if (open) refresh();
  }, [open]);
  const opened = (o: boolean) => (o && refresh(), onOpenChange?.(o));
  // Held down (a finger), or the right button: the usage, at the bars (the user, 2026-11-08);
  // where the agent runs, as its quota is (kumo, 2026-12-06: another Iridium's showed this one's).
  // Not where its usage is not this one's to read (usage false: a node's agent's, who.ts Can.usage).
  const toUsage = () => {
    if (!usage) return;
    onOpenChange?.(false);
    openUsage(usageAt);
  };
  const lp = useLongPress(() => toUsage());
  // Pressed (a hold or the right button begins so): the usage it opens asked for ahead.
  const usageAhead = () => void (quota && usage && import("../usage").then((m) => m.usageAhead(usageAt)).catch(() => {}));
  const hold = { ...lp, onPointerDown: (e: PointerEvent) => (refresh(), usageAhead(), lp.onPointerDown(e)), onPointerEnter: refresh, onFocus: refresh, onContextMenu: (e: MouseEvent) => (e.preventDefault(), toUsage()) };
  const q = machine || !quota ? undefined : quotaFor(quota.agents, agent, using);
  const allWindows = q ? currentWindows(q) : [];
  const windows = allWindows.filter((w) => windowFor(w, using, allWindows)); // all shown: no setting hides one (the user, 2026-11-06)
  // dsh has no windows but money: its balance where the bars would be (the user, 2026-11-08).
  const balance = q?.balance ?? [];
  const credits = q?.credits && q.credits.remaining > 0 ? q.credits : undefined;
  const inlineCredits = showCreditsInline(credits, windows, phone);
  if (compact && (!q || (!windows.length && !balance.length && !credits))) return null;
  if (!q || (!windows.length && !balance.length && !credits))
    // No bars, but /usage still opens the popover, from where they would be.
    return (
      <Popover.Root open={open} onOpenChange={opened}>
        <Popover.Trigger nativeButton={false} render={<span aria-hidden className="h-7 w-0 shrink-0 pointer-coarse:h-9" />} />
        <PopSurface side="top" align="start" className="w-[min(calc(300px*var(--s)),calc(100vw-16px))] p-3.5">
          <p className="m-0 text-sm text-ink-3">{t("quota.none")}</p>
        </PopSurface>
      </Popover.Root>
    );
  const { stale } = quotaAge(q, live);
  const title = windows.length ? t("quota.title") : credits && !balance.length ? t("quota.credits") : t("quota.balance");
  const label = `${title}: ${[...windows.map((w) => windowLabel(q, w, lang)), ...balance.map((b) => money(b.currency, b.total)), ...(credits ? [creditsText(credits)] : [])].join(", ")}`;
  return (
    <Popover.Root open={open} onOpenChange={opened}>
      <Tip label={title}>
        <Popover.Trigger
          render={
            <button type="button" aria-label={label} {...hold} className={cn("g-press flex shrink-0 items-center rounded-md select-none hover:g-picked data-popup-open:g-picked [-webkit-touch-callout:none]", compact ? "-my-1 h-6 px-1 pointer-coarse:h-8" : "h-7 px-1.5 pointer-coarse:h-9")}>
              {!windows.length ? (
                <span className={cn("text-xs text-ink-3 tabular-nums transition-opacity", stale && "opacity-50")}>{[...balance.map((b) => money(b.currency, b.total)), ...(credits ? [creditsText(credits)] : [])].join(" · ")}</span>
              ) : phone ? (
                <span className={cn("flex items-center gap-1.5 transition-opacity", stale && "opacity-50")}>
                  <MiniBars q={q} windows={windows} stale={false} />
                  {inlineCredits && credits && <span data-quota-credits="" className="text-xs text-ink-3 tabular-nums">{creditsText(credits)}</span>}
                </span>
              ) : (
                <span className={cn("flex items-center gap-3 transition-opacity @max-md:gap-2", stale && "opacity-50")}>
                  {windows.map((w) => {
                    const pct = Math.round(w.percent);
                    const [fill, text] = quotaTone(pct);
                    return (
                      <span key={quotaKey(q, w)} className="flex items-center gap-1.5 @max-md:gap-1">
                        {/* Shorter as the composer narrows (its @container): the row fits, not scrolled. */}
                        <span className="relative h-1 w-9 overflow-hidden rounded-full bg-fill-2 @max-lg:w-6 @max-md:w-4">
                          <span className={cn("absolute inset-y-0 left-0 w-full origin-left rounded-full transition-transform duration-(--dur-3)", fill)} style={{ transform: `scaleX(${Math.min(100, pct) / 100})` }} />
                        </span>
                        <span className={cn("text-xs tabular-nums", text)}>{pct}%</span>
                      </span>
                    );
                  })}
                  {inlineCredits && credits && <span data-quota-credits="" className="text-xs text-ink-3 tabular-nums">{creditsText(credits)}</span>}
                </span>
              )}
            </button>
          }
        />
      </Tip>
      <PopSurface side="top" align="start" className="w-[min(calc(300px*var(--s)),calc(100vw-16px))] p-3.5">
        <QuotaDetail q={q} windows={windows} live={live} session={session} model={model} toUsage={usage ? toUsage : undefined} />
      </PopSurface>
    </Popover.Root>
  );
}

/** Tiny bottom-aligned quota bars strictly inside a hand card's top colored band (hand.tsx CardKey;
 *  kumo, 2026-12-20): positioned clear of the avatar, picked checkmark, band edge, and adjacent
 *  overlapping fan card (fanOf minPitch 0.86). One thin bar per window in message-header order;
 *  balance text for accounts without windows (dsh). */
export function CardQuotaBars({ agent, using, local, node, picked, phone }: { agent: Agent; using: (string | undefined)[]; local: boolean; node?: string; picked: boolean; phone: boolean }) {
  const lang = useLang();
  useMinute();
  const localQuota = useQuota(undefined, undefined, local && !node);
  const peerQuota = useUsageQuota("used", local && !!node);
  const q = quotaFor(quotaRead(node ? peerQuota : localQuota), agent, using, node ?? "");
  if (!local || !q) return null;
  const windows = q.windows.filter((w) => windowFor(w, using, q.windows));
  const balance = q.balance ?? [];
  if (!windows.length && !balance.length) return null;
  const { stale } = quotaAge(q, false);
  const label = `${windows.length ? t("quota.title") : t("quota.balance")}: ${[...windows.map((w) => windowLabel(q, w, lang)), ...balance.map((b) => money(b.currency, b.total))].join(", ")}`;
  return (
    <span
      data-card-quota-slot=""
      className={cn(
        "pointer-events-none absolute inset-x-0 top-0 flex h-[34%] items-end justify-end",
        phone ? "pr-[19px] pb-1.5 pl-[56px]" : "pr-[28px] pb-2 pl-[86px]",
      )}
    >
      {!windows.length ? (
        <span
          data-card-quota=""
          role="img"
          aria-label={label}
          className={cn(
            "max-w-full truncate leading-none tabular-nums transition-opacity",
            phone ? "text-[9.5px]" : "text-[10px]",
            picked ? "text-[#fff]/92" : "text-ink-2",
            stale && "opacity-50",
          )}
        >
          {balance.map((b) => money(b.currency, b.total)).join(" · ")}
        </span>
      ) : (
        <span
          data-card-quota=""
          role="img"
          aria-label={label}
          className={cn(
            "flex w-full flex-col justify-end transition-opacity",
            phone ? "max-w-[34px] gap-[2.5px]" : "max-w-[44px] gap-[3px]",
            stale && "opacity-50",
          )}
        >
          {windows.map((w) => {
            const pct = Math.round(w.percent);
            const fill = picked ? "bg-[#fff]" : pct >= 80 ? quotaTone(pct)[0] : "bg-ink-2";
            return (
              <span
                key={quotaKey(q, w)}
                className={cn(
                  "relative block w-full overflow-hidden rounded-full",
                  phone ? "h-[2.5px]" : "h-[3px]",
                  picked ? "bg-[#fff]/32" : "bg-ink/12",
                )}
              >
                <span
                  className={cn("absolute inset-y-0 left-0 w-full origin-left rounded-full transition-transform duration-(--dur-3)", fill)}
                  style={{ transform: `scaleX(${Math.min(100, pct) / 100})` }}
                />
              </span>
            );
          })}
        </span>
      )}
    </span>
  );
}

/** Resolves a session's active quota entry, filtered windows, balance/credits, staleness, and
 *  refresh action; returns undefined when none exist (or for a guest / machine-scoped row). */
export function useSessionQuota(agent: Agent, machine: string | undefined, session: string, live: boolean, using: (string | undefined)[]) {
  useMinute();
  const model = using[0];
  const qc = useQueryClient();
  // Only subscribe when already cached or in flight (same pattern as AgentCard's self-wake row:
  // never fetch fresh from inside a popup).
  const entry = qc.getQueryCache().find({ queryKey: sessionQuotaQ(session).queryKey, exact: true });
  const ready = !!entry && (entry.state.data !== undefined || entry.state.fetchStatus === "fetching");
  const quota = useQuota(session, model, !machine && ready);
  const q = machine || !quota ? undefined : quotaFor(quota.agents, agent, using);
  const allWindows = q ? currentWindows(q) : [];
  const windows = allWindows.filter((w) => windowFor(w, using, allWindows));
  const balance = q?.balance ?? [];
  const credits = q?.credits && q.credits.remaining > 0 ? q.credits : undefined;
  if (!q || (!windows.length && !balance.length && !credits)) return undefined;
  const { stale } = quotaAge(q, live);
  const refresh = () => {
    if (quota && !machine) refreshQuota(agent, session, qc, model);
  };
  return { q, windows, balance, credits, stale, model, refresh };
}

/** Compact quota summary shared by AgentCard and MemberItems: stacked mini-meter cells
 *  (tag + percent above a 3px bar) so 1-3 windows fit with zero clipping even in min-w-52 menus,
 *  wrapping cleanly if 4+ appear; single-line balance/credits for accounts without windows. */
export function QuotaSummary({ q, windows, balance, credits, stale }: { q: AgentQuota; windows: QuotaWindow[]; balance: NonNullable<AgentQuota["balance"]>; credits?: QuotaCredits; stale: boolean }) {
  if (!windows.length) {
    const label = credits && !balance.length ? t("quota.credits") : t("quota.balance");
    const value = [...balance.map((b) => money(b.currency, b.total)), ...(credits ? [creditsText(credits)] : [])].join(" · ");
    return (
      <span className={cn("flex min-w-0 flex-1 items-center gap-2 text-xs transition-opacity", stale && "opacity-50")}>
        <span className="shrink-0 text-ink-3">{label}</span>
        <span className="ml-auto truncate font-medium text-ink tabular-nums">{value}</span>
      </span>
    );
  }
  return (
    <span className={cn("flex w-full min-w-0 flex-wrap items-center gap-x-2.5 gap-y-1.5 transition-opacity", stale && "opacity-50")}>
      {windows.map((w) => {
        const pct = Math.round(w.percent);
        const [fill, text] = quotaTone(pct);
        const tag = shortWindowTag(w, windows);
        return (
          <span key={quotaKey(q, w)} className="flex min-w-fit flex-1 flex-col gap-[3px]">
            <span className="flex items-baseline justify-between gap-1 text-[11px] leading-none">
              <span className="text-ink-3">{tag}</span>
              <span className={cn("shrink-0 tabular-nums", pct >= 80 ? text : "text-ink-2")}>{pct}%</span>
            </span>
            <span className="relative h-[3px] w-full overflow-hidden rounded-full bg-fill-2">
              <span className={cn("absolute inset-y-0 left-0 w-full origin-left rounded-full transition-transform duration-(--dur-3)", fill)} style={{ transform: `scaleX(${Math.min(100, pct) / 100})` }} />
            </span>
          </span>
        );
      })}
    </span>
  );
}

/** Compact one-line quota row for AgentCard; clicking opens the full QuotaDetail popover. */
export function SessionQuotaRow({ agent, machine, session, usageAt, live, using, usage = true, onUsage }: { agent: Agent; machine?: string; session: string; usageAt: UsageAt; live: boolean; using: (string | undefined)[]; usage?: boolean; onUsage?: () => void }) {
  const lang = useLang();
  const [open, setOpen] = useState(false);
  const found = useSessionQuota(agent, machine, session, live, using);
  if (!found) return null;
  const { q, windows, balance, credits, stale, model, refresh } = found;
  const title = windows.length ? t("quota.title") : credits && !balance.length ? t("quota.credits") : t("quota.balance");
  const label = `${title}: ${[...windows.map((w) => windowLabel(q, w, lang)), ...balance.map((b) => money(b.currency, b.total)), ...(credits ? [creditsText(credits)] : [])].join(", ")}`;
  const toUsage = usage
    ? () => {
        setOpen(false);
        onUsage?.();
        openUsage(usageAt);
      }
    : undefined;
  return (
    <Popover.Root open={open} onOpenChange={(o) => (o && refresh(), setOpen(o))}>
      <Popover.Trigger
        render={
          <button
            type="button"
            aria-label={label}
            onPointerEnter={refresh}
            onFocus={refresh}
            onPointerDown={refresh}
            className="g-press -mx-1 flex min-h-8 w-[calc(100%+8px)] items-center rounded-md px-1 py-1.5 text-left outline-none hover:g-picked data-popup-open:g-picked pointer-coarse:min-h-9"
          >
            <QuotaSummary q={q} windows={windows} balance={balance} credits={credits} stale={stale} />
          </button>
        }
      />
      <PopSurface side="bottom" align="start" className="w-[min(calc(300px*var(--s)),calc(100vw-16px))] p-3.5">
        <QuotaDetail q={q} windows={windows} live={live} session={session} model={model} toUsage={toUsage} />
      </PopSurface>
    </Popover.Root>
  );
}

/** The quota of each agent's account (the one it is logged in to: the server gives that one
 *  alone), each under its agent's mark, name and account, as the bars'
 *  popover says it (QuotaDetail), with its read time: Iridium's card (manage.tsx). Nothing read:
 *  nothing drawn. */
/** agent: that kind's accounts alone (its detail in the settings). */
export function AccountsQuota({ className, agent }: { className?: string; agent?: Agent }) {
  useLang();
  useMinute();
  const qs = quotaRead(useQuota()).filter((q) => !agent || q.agent === agent);
  if (!qs.length) return null;
  return (
    <div className={cn("grid gap-4", className)}>
      {qs.map((q) => (
        <section key={quotaAccountKey(q)} aria-label={providerName(q.provider) || agentName(q.agent)} className="grid content-start gap-2">
          <div className="flex min-w-0 items-center gap-2 text-sm">
            <Logo agent={q.agent} size={14} />
            <span className="shrink-0 font-medium">{providerName(q.provider) || agentName(q.agent)}</span>
            {(q.account || q.plan) && <span className="min-w-0 truncate text-xs text-ink-3">{[q.account, q.plan].filter(Boolean).join(" ")}</span>}
          </div>
          <div>
            <QuotaDetail q={q} windows={q.windows ?? []} />
          </div>
        </section>
      ))}
    </div>
  );
}

/** An amount in its currency: ¥9.83, $1.20. */
export const money = (currency: string, n: number) => {
  try {
    return n.toLocaleString(document.documentElement.lang || undefined, { style: "currency", currency, currencyDisplay: "narrowSymbol" });
  } catch {
    return `${n.toFixed(2)} ${currency}`;
  }
};

/** An agent's approval modes, in the order the key cycles them: as GET /v1/internal/agents lists them, else
 *  Claude's own. */
const MODES: Partial<Record<Agent, string[]>> = { claude: ["manual", "acceptEdits", "plan", "auto", "dontAsk", "bypassPermissions"], codex: ["untrusted", "on-request", "granular", "auto"], pi: ["auto", "ask"] };
type Mode = { id: string };

/** Modes that ask nobody about anything: not offered to a guest (docs/access.md "成员"); one an agent
 *  is in already stays shown. */
export const BYPASS_MODES = ["bypassPermissions", "dontAsk", "danger-full-access"];

export { modeName };

/** Sets the mode; what it shows meanwhile is the one picked. */
export function useMode(s: LiveSession) {
  const [want, setWant] = useState<string | null>(null);
  const info = useAgent(s.agent);
  const full = useHostAccess();
  const modes: Mode[] = (s.modes ?? info?.modes ?? MODES[s.agent] ?? []).filter((id) => full || id === s.mode || !BYPASS_MODES.includes(id)).map((id) => ({ id }));
  const now = want ?? s.mode ?? info?.defaultMode ?? modes[0]?.id ?? "default";
  if (want !== null && s.mode === want) setWant(null);
  const set = async (m: string) => {
    if (m === now) return;
    setWant(m);
    try {
      await api.mode(s.id, m);
      // Not every agent switches at once (GET /v1/internal/agents modeSwitch): say when it does.
      if (info?.modeSwitch === "next turn") toast(t("mode.nextTurn"));
      else if (info?.modeSwitch === "restart") toast(t("mode.restart"));
    } catch (e) {
      setWant(null);
      toast(t("err.mode"), { error: true, description: errText(e) });
    }
  };
  const cycle = () => modes.length > 1 && void set(modes[(modes.findIndex((m) => m.id === now) + 1) % modes.length]!.id);
  return { agent: s.agent, modes, now, set, cycle };
}

/** The approval mode, under the composer, its name alone: no icon (the user, 2026-11-08); on a phone,
 *  its mark alone instead. The menu lists both. A mode picked closes the menu. */
export function ModeKey({ mode, open, onOpenChange }: { mode: ReturnType<typeof useMode>; open?: boolean; onOpenChange?: (o: boolean) => void }) {
  useLang();
  const phone = useMedia(PHONE);
  if (!mode.modes.length) return null;
  const label = modeName({ id: mode.now });
  const marked = phone && hasMark(mode.agent, mode.now);
  return (
    <Menu.Root open={open} onOpenChange={onOpenChange}>
      <Tip label={t("composer.mode")}>
        <Menu.Trigger
          render={
            <button type="button" aria-label={`${t("composer.mode")}: ${label}`} className="g-press flex h-7 min-w-0 shrink-0 items-center gap-1 rounded-md px-2 text-xs whitespace-nowrap text-ink-3 hover:g-picked hover:text-ink data-popup-open:g-picked pointer-coarse:h-9">
              {marked ? (
                <ModeMark key={mode.now} agent={mode.agent} id={mode.now} size={16} className="g-fade shrink-0" />
              ) : (
                <span key={label} className="g-fade truncate">
                  {label}
                </span>
              )}
              <ChevronDown size={12} className="shrink-0 text-ink-4" />
            </button>
          }
        />
      </Tip>
      <MenuPortal>
        <Menu.Positioner side="top" align="start" sideOffset={6} collisionPadding={8} className="z-50">
          <Menu.Popup finalFocus={false} className="g-unfold glass thick float min-w-52 rounded-lg p-1.5 text-ink outline-none">
            <Menu.RadioGroup value={mode.now} onValueChange={(v) => void mode.set(v as string)} className="g-stagger flex flex-col">
              {mode.modes.map((m, i) => (
                <Menu.RadioItem key={m.id} value={m.id} closeOnClick style={{ "--i": i } as CSSProperties} className={MENU_PICK}>
                  <ModeMark agent={mode.agent} id={m.id} size={16} className="shrink-0 text-ink-3" />
                  <span className="flex-1">{modeName(m)}</span>
                  <Menu.RadioItemIndicator className="text-ink">
                    <Check size={14} />
                  </Menu.RadioItemIndicator>
                </Menu.RadioItem>
              ))}
            </Menu.RadioGroup>
          </Menu.Popup>
        </Menu.Positioner>
      </MenuPortal>
    </Menu.Root>
  );
}

/** The models an agent offers when neither the session nor a session of its kind before it lists
 *  them. Which one it runs with none set is not known: none is ticked. */
const MODELS: Partial<Record<Agent, Model[]>> = {
  claude: [
    { value: "opus", name: "Opus" },
    { value: "sonnet", name: "Sonnet" },
    { value: "haiku", name: "Haiku" },
  ],
};

/** ran: the model its kind last ran there, for an agent that names no default. */
type ModelOf = Pick<LiveSession, "agent" | "model" | "pick" | "modelWait" | "models" | "efforts" | "effort" | "effortNow"> & { ran?: string };

/** What the model key shows, from the session's state (want: a model just picked, not yet in it).
 *  No model is called "default" (the user, 2026-11-16): def is the one the agent runs with none
 *  set (the row marked default, else ran). cur: the entry in use: the one set while it is what
 *  runs, else by the id in use (its value, the full id it resolves to), else, nothing said yet,
 *  def; one in use that the agent's list lacks is a row of its own, by its id. name: its name;
 *  "" when nothing is known. value: the menu's tick. levels: the efforts the model takes (none:
 *  it takes none), else the agent's. level: the one in use: set, if this model takes it, else
 *  the agent's own; "" not known. */
export function modelView(s: ModelOf, want?: string | null) {
  let models = s.models ?? MODELS[s.agent] ?? [];
  noteLevelNames(models);
  // "default" from a state kept from before: none set.
  const named = (x?: string | null) => (x && x !== "default" ? x : "");
  const pick = named(want ?? (s.modelWait ? s.model : s.pick));
  const now = named(want ?? s.model);
  const def = models.find((m) => m.default) ?? (s.ran ? models.find((m) => m.value === s.ran) : undefined);
  // The value set, while what is in use is it (two aliases may resolve to one id).
  const picked = pick ? models.find((m) => m.value === pick && (!now || now === pick || !m.resolved || m.resolved === now)) : undefined;
  // None set: of two aliases of the id in use, the agent's own.
  const own = !pick && def && (def.value === now || def.resolved === now) ? def : undefined;
  const used = now ? (own ?? models.find((m) => m.value === now) ?? models.find((m) => m.resolved === now) ?? models.find((m) => m.name === now)) : undefined;
  let cur = picked ?? used ?? (!pick && !now ? def : undefined);
  if (!cur && now && s.models) {
    cur = { value: now, name: now };
    models = [cur, ...models];
  }
  const name = cur?.name ?? now;
  const value = cur?.value ?? pick;
  const levels = cur?.efforts?.length ? cur.efforts : cur?.noEffort ? [] : (s.efforts ?? []);
  const takes = (l?: string) => (l && (!levels.length || levels.includes(l)) ? l : "");
  // The level set, while this model takes it; else the one the agent says it runs at (before it
  // says: not known; the level an earlier one said is not taken for it, otae, 2026-11-30).
  const level = takes(s.effort) || s.effortNow || "";
  return { models, cur, def, name, value, levels, level };
}

/** A button attached at the effort track (Claude's UltraCode, a plugin's: what the session's
 *  `attached` says, docs/exec.md "挂元素"): pressed as "att:<session>:<from>:<id>"; its mark a data:
 *  image in it (<img>). */
export type AttachedKey = { press: string; label: string; pressed: boolean; disabled: boolean; title?: string; icon?: string };

/** The <img> in a button, a data: image: its mark. Nothing fetched from elsewhere. */
const iconIn = (els: El[]): string | undefined => {
  for (const e of els) {
    const src = e.type === "img" ? e.attrs.src : undefined;
    if (typeof src === "string" && /^data:image\//i.test(src)) return src;
    const inner = iconIn(e.children);
    if (inner) return inner;
  }
};

/** A key's mark: its own (a plugin's), drawn as a mask in the text's colour (an image's script never
 *  runs, its colours never show), else UltraCode's. */
export function KeyMark({ icon, size, className }: { icon?: string; size: number; className?: string }) {
  if (!icon) return <Workflow size={size} aria-hidden className={className} />;
  const url = `url("${icon.replace(/["\\\n\r]/g, encodeURIComponent)}")`;
  const mask = { maskImage: url, WebkitMaskImage: url, maskSize: "contain", WebkitMaskSize: "contain", maskRepeat: "no-repeat", WebkitMaskRepeat: "no-repeat", maskPosition: "center", WebkitMaskPosition: "center" };
  return <span aria-hidden className={cn("inline-block shrink-0", className)} style={{ width: size, height: size, backgroundColor: "currentColor", ...mask }} />;
}

/** A key with sub-modes is one key: off, or the sub-mode on; a press, the next (off, each sub-mode,
 *  off; a disabled one passed over). Its sub-mode now, the button to press next and what that
 *  turns on and off. Without sub-modes, a switch. */
export function keyCycle(keys: AttachedKey[]): { cur?: AttachedKey; next: AttachedKey; want: Record<string, boolean> } | undefined {
  const [feat, ...opts] = keys;
  if (!feat) return undefined;
  const live = opts.filter((o) => !o.disabled);
  if (!live.length) return { next: feat, want: { [feat.press]: !feat.pressed } };
  const cur = feat.pressed ? (opts.find((o) => o.pressed) ?? undefined) : undefined;
  const after = feat.pressed ? (cur ? live.slice(live.indexOf(cur) + 1)[0] : undefined) : live[0];
  if (!after) return { cur, next: feat, want: { [feat.press]: false } };
  return { cur, next: after, want: { [feat.press]: true, [after.press]: true, ...(cur ? { [cur.press]: false } : {}) } };
}

const textIn = (els: El[]): string => els.map((e) => (e.type === "text" ? (e.text ?? "") : textIn(e.children))).join("");

/** The buttons of the first piece attached at place, in the page's language (else the one for any,
 *  else the first). */
export function attachedKeys(s: LiveSession, place: string, lang: string): AttachedKey[] {
  const a = (s.attached ?? []).find((x) => x.place === place);
  return a ? keysIn(a, lang, (id) => `att:${s.id}:${a.from}:${id}`) : [];
}

/** The buttons of a, in lang (else the one for any, else the first); press: what one presses, by
 *  its id. */
function keysIn(a: Attached, lang: string, press: (id: string) => string): AttachedKey[] {
  const c = a.content;
  const text = c[lang] ?? c[""] ?? Object.values(c)[0] ?? "";
  const out: AttachedKey[] = [];
  const walk = (els: El[]) => {
    for (const e of els) {
      if (e.type === "button" && typeof e.attrs.id === "string") {
        const title = e.attrs.title;
        out.push({
          press: press(e.attrs.id),
          label: textIn(e.children).trim() || e.attrs.id,
          pressed: e.attrs.pressed !== undefined && e.attrs.pressed !== "false",
          disabled: e.attrs.disabled !== undefined && e.attrs.disabled !== "false",
          title: typeof title === "string" ? title : undefined,
          icon: iconIn(e.children),
        });
      } else walk(e.children);
    }
  };
  walk(parse(text));
  return out;
}

/** The key at place a new session may start with (AgentChoices.attached: Claude's UltraCode, OMD's
 *  Ultra), all off as sent, shown with pick ("" none, else the press of one of its buttons): the
 *  head pressed with any, the one picked pressed. A key for some presets alone, under another
 *  (preset; "" not known: fits): its head disabled, no pick shown (fits false). */
export function startKeys(attached: Attached[] | undefined, place: string, lang: string, pick: string, preset: string, press: (id: string) => string): { keys: AttachedKey[]; fits: boolean } {
  const a = attached?.find((x) => x.place === place);
  if (!a) return { keys: [], fits: true };
  const fits = !a.presets?.length || !preset || a.presets.includes(preset);
  const on = fits ? pick : "";
  const keys = keysIn(a, lang, press).map((x, i) => ({ ...x, pressed: i === 0 ? on !== "" : x.press === on, disabled: x.disabled || (i === 0 && !fits) }));
  return { keys, fits };
}

/** The pick a press of start keys' key makes (keyCycle): the head alone on or off, else the next
 *  sub-mode; the last one passed, none. */
export function nextPick(keys: AttachedKey[]): string | undefined {
  const c = keyCycle(keys);
  const head = keys[0];
  if (!c || !head) return undefined;
  return c.next === head ? (c.want[head.press] ? head.press : "") : c.next.press;
}

/** The key at the effort track's right for keys (a session's, a new agent's: chat/channel/pick.tsx):
 *  the first button the key; the rest its sub-modes, shown in it one at a time, a press the next
 *  (the user, 2026-11-11: no row of them under the track). press: the button to press and what
 *  that turns on and off. featTag: its name beside the level while on. */
export function featKeys(keys: AttachedKey[], press: (next: AttachedKey, want: Record<string, boolean>) => void) {
  const feat = keys[0];
  const cycle = keyCycle(keys);
  const cur = cycle?.cur;
  const name = feat && [feat.label, cur?.label].filter(Boolean).join(" · ");
  const tip = feat && [name, feat.title].filter(Boolean).join(" · ");
  // One key, its mark, pressed or not (the user, 2026-11-06); lit in the liquid's colour when on. A
  // plugin's the same (the user, 2026-11-09).
  const featKey = feat && (
    <Tip label={tip}>
      <button
        type="button"
        aria-pressed={feat.pressed}
        aria-label={name}
        disabled={feat.disabled}
        onClick={() => cycle && press(cycle.next, cycle.want)}
        className={cn("g-press grid size-7 shrink-0 place-items-center rounded-md transition-colors duration-(--dur-2) disabled:opacity-40 pointer-coarse:size-10", feat.pressed ? "g-picked hover:g-picked" : "text-ink-4 hover:g-picked hover:text-ink-2")}
      >
        <span key={cur?.press ?? ""} {...(feat.pressed ? waveLeaf : {})} className={cn("g-pop grid place-items-center", feat.pressed && "g-tint-accent")}>
          <KeyMark icon={cur?.icon ?? feat.icon} size={16} className={cn("transition-transform duration-(--dur-2) ease-(--ease-spring)", feat.pressed && "scale-110")} />
        </span>
      </button>
    </Tip>
  );
  // On: said in words beside the level too (the user, 2026-11-06).
  const featTag = feat?.pressed && (
    <span key={name} {...waveLeaf} className="g-fade g-tint-accent text-xs font-medium">
      {name}
    </span>
  );
  return { feat, cur, name, featKey, featTag };
}

// Share the pending selection across the composer and member menus, even
// when the menu that submitted it closes before the new session state arrives.
const switchKey = (id: string) => "model-switch:" + id;
const effortKey = (id: string) => "effort-switch:" + id;
type PendingModel = { model: string };
// One writer per session. Its entry is the latest selection, even when
// another menu made that selection while the current PUT was in flight.
const modelWrites = new Map<string, PendingModel>();
const effortSeq = new Map<string, number>();
onCarried((key) => {
  if (!key.startsWith("session:")) return;
  const id = key.slice(8);
  const s = getCarried<LiveSession>(key);
  const k = switchKey(id);
  const target = getCarried<PendingModel>(k)?.model;
  if (target !== undefined && (!s || (s.pick ?? "") === target || s.model === target)) setCarried(k, null);
  const ek = effortKey(id);
  const wantEffort = getCarried<string>(ek);
  if (wantEffort && (!s || s.effort === wantEffort || s.effortNow === wantEffort)) setCarried(ek, null);
});

/** A pending selection never moves the check off the active model. */
function SwitchMark({ wait, compact }: { wait: string; compact?: boolean }) {
  if (compact && wait === "turn_end") return <Clock size={13} className="shrink-0 text-ink-2" aria-label={t("model.nextTurn")} />;
  return wait === "turn_end" ? (
    <span className="flex shrink-0 items-center gap-1 text-xs text-ink-2">
      <Clock size={14} />{t("model.nextTurn")}
    </span>
  ) : <LoaderCircle size={compact ? 13 : 14} className="shrink-0 animate-spin" aria-label={t("model.switching")} />;
}

/** at: where its kind's models are asked where it has said none: a node's agent's, its channel there
 *  (its node says them, docs/link.md "谁"); its state asked of its node again as a pick is made. */
export function useModelMenu(s: LiveSession, at: At = HERE) {
  const lang = useLang();
  const qc = useQueryClient();
  const pending = useCarried<PendingModel>(switchKey(s.id));
  const pendingEffort = useCarried<string>(effortKey(s.id));
  // A key pressed shows at once, till the session says it is so (or the press failed).
  const [pressWant, setPressWant] = useState<Record<string, boolean>>({});
  // Its agent has not said its models yet (not started): those a session of its kind there said
  // last, the one it will run among them.
  const node = s.node || farNode(s.id);
  const where = node && !isFar(at.channel) ? { ...at, node, login: s.agent } : at;
  const current = modelView(s);
  const needsCatalog = !s.models?.length || (!current.cur?.noEffort && !current.levels.length);
  const asked = useQuery({ ...choicesQ(s.agent, where), enabled: needsCatalog }).data;
  const again = () => isFar(s.id) && refreshNodeState(s.id);
  const info = useAgent(s.agent);
  const own = attachedKeys(s, "effort", lang);
  // Before its agent runs (none attached yet), Claude's UltraCode, off: a press goes to Iridium's
  // own ("ir"). Another agent's start keys are the session's own state's (the server's, with its pick).
  const base = own.length || !info?.ultracode ? own : startKeys(asked?.attached, "effort", lang, "", s.preset || asked?.presets?.default || "", (id) => `att:${s.id}:ir:${id}`).keys;
  const keys = base.map((x) => (x.press in pressWant ? { ...x, pressed: pressWant[x.press] } : x));
  const reached = Object.keys(pressWant).filter((p) => {
    const x = base.find((y) => y.press === p);
    return !x || x.pressed === pressWant[p];
  });
  if (reached.length) setPressWant((m) => Object.fromEntries(Object.entries(m).filter(([p]) => !reached.includes(p))));
  // A linked session may carry model IDs alone. Use its own node's catalog
  // for capabilities, keeping any restrictions on the session's model list.
  const catalog = needsCatalog && asked?.models.length ? asked : undefined;
  let v = current;
  if (catalog) {
    const available = s.models?.length ? current.models.map((m) => {
      const entry = catalog.models.find((x) => x.value === m.value || x.resolved === m.value);
      return entry && !m.noEffort && !m.efforts?.length ? { ...entry, ...m, efforts: entry.efforts } : m;
    }) : catalog.models;
    v = modelView({ ...s, models: available, efforts: s.efforts?.length ? s.efforts : catalog.efforts, ran: catalog.ran });
  }
  const { models, levels, level: liveLevel } = v;
  const level = (pendingEffort && (!levels.length || levels.includes(pendingEffort)) ? pendingEffort : "") || liveLevel;
  // Not known yet: the agent's name alone, till it says its model.
  const label = v.name || agentName(s.agent);
  const wait = pending !== undefined ? "switching" : s.modelWait;
  const target = pending?.model ?? s.pick ?? "";
  const switching = wait ? { value: target || v.def?.value || "default", wait, mark: <SwitchMark wait={wait} compact /> } : undefined;
  const pickModel = async (model: string) => {
    const key = switchKey(s.id);
    const previous = modelWrites.get(s.id);
    const selection = { model: model === "default" ? "" : model };
    if (previous?.model === selection.model) return;
    modelWrites.set(s.id, selection);
    setCarried(key, selection);
    if (previous) return;

    for (;;) {
      const request = modelWrites.get(s.id)!;
      let result;
      try {
        result = await api.model(s.id, request.model);
      } catch (e) {
        toast(t("err.model"), { error: true, description: errText(e) });
      }
      if (modelWrites.get(s.id) !== request) continue;
      modelWrites.delete(s.id);
      const clear = () => {
        if (getCarried(key) === request) setCarried(key, null);
      };
      if (!result) return clear();

      // A dropped local event must not leave the spinner up indefinitely.
      if (!isFar(s.id)) setTimeout(clear, 5000);
      const next = modelView({ ...s, models, efforts: s.efforts?.length ? s.efforts : catalog?.efforts }, request.model);
      const remembered = rememberedLevel(next.cur?.resolved || next.value);
      if (result.modelWait === "turn_end") {
        toast(t(s.asks?.length ? "model.waitAsk" : "model.waitTurn"), { description: next.name || request.model });
      }
      if (remembered && next.levels.includes(remembered) && !result.modelWait) {
        await api.effort(s.id, remembered).catch((e) => toast(t("err.effort"), { error: true, description: errText(e) }));
      }
      if (isFar(s.id)) {
        await refreshNodeState(s.id);
        clear();
      }
      return;
    }
  };
  const setEffort = async (effort: string) => {
    const ek = effortKey(s.id);
    const seq = (effortSeq.get(s.id) ?? 0) + 1;
    effortSeq.set(s.id, seq);
    setCarried(ek, effort);
    try {
      await api.effort(s.id, effort);
      notePicked(qc, s.agent, v.cur?.resolved || v.value || s.model || s.pick || "", effort);
      if (isFar(s.id)) {
        await refreshNodeState(s.id);
        if (effortSeq.get(s.id) === seq) setCarried(ek, null);
      } else {
        setTimeout(() => {
          if (effortSeq.get(s.id) === seq && getCarried(ek) === effort) setCarried(ek, null);
        }, 5000);
      }
      return true;
    } catch (e) {
      if (effortSeq.get(s.id) === seq) setCarried(ek, null);
      toast(t("err.effort"), { error: true, description: errText(e) });
      return false;
    }
  };
  // What it is to become shown at once: the button pressed and the sub-modes it turns on or off.
  const press = async (x: AttachedKey, want: Record<string, boolean>) => {
    setPressWant((m) => ({ ...m, ...want }));
    try {
      // A node's agent's: pressed there, by its id there (its channel's id saying where).
      const far = isFar(s.id) ? at.channel : undefined;
      await api.button(far ? x.press.replace(`att:${farNode(s.id)}/`, "att:") : x.press, far);
      again();
    } catch (e) {
      setPressWant((m) => Object.fromEntries(Object.entries(m).filter(([p]) => !(p in want))));
      toast(t("err.feature", { name: x.label }), { error: true, description: errText(e) });
    }
  };
  const { feat, cur, name, featKey, featTag } = featKeys(keys, (x, w) => void press(x, w));
  const on = feat?.pressed ? [feat] : [];
  return { v, models, levels, level, label, name, feat, cur, on, featKey, featTag, pickModel, setEffort, switching };
}

/** The model menu's inside for a session (useModelMenu): the composer's key's and an agent's
 *  face's menu's. */
export function SessionModels({ m, bounded }: { m: ReturnType<typeof useModelMenu>; bounded?: boolean }) {
  return <ModelList keepOpen bounded={bounded} switching={m.switching} models={m.models} value={m.v.value} pickModel={(x) => void m.pickModel(x)} levels={m.levels} level={m.level} setEffort={m.setEffort} featKey={m.featKey} featTag={m.featTag} foot={!!m.feat} name={m.name} />;
}

/** The model menu's popup, the composer's and a face's menu's submenu alike. */
export const MODEL_POPUP = "g-unfold glass thick float flex max-h-[min(calc(640px*var(--s)),calc(var(--available-height)-40px))] w-72 max-w-[calc(100vw-16px)] flex-col rounded-lg p-1.5 text-ink outline-none";

/** The model, its thinking level and its features (UltraCode), under the composer, each in use at
 *  once. The menu stays open for all three changes. */
export function ModelKey({ s, at, open, onOpenChange }: { s: LiveSession; at?: At; open?: boolean; onOpenChange?: (o: boolean) => void }) {
  const m = useModelMenu(s, at);
  const { models, levels, level, label, name, feat, cur, on } = m;
  if (!models.length && !m.v.name) return null;
  return (
    <Menu.Root open={open} onOpenChange={onOpenChange}>
      <Tip label={t("composer.model")}>
        <Menu.Trigger
          disabled={!models.length}
          render={
            <button type="button" aria-label={`${t("composer.model")}: ${label}${level ? ` · ${levelName(level)}` : ""}${on.length ? ` · ${name}` : ""}`} className="g-press flex h-7 min-w-0 items-center gap-1 rounded-md px-2 text-xs text-ink-3 hover:g-picked hover:text-ink data-popup-open:g-picked disabled:hover:bg-transparent pointer-coarse:h-9">
              {m.switching?.mark}
              <span key={label} className="g-fade truncate">
                {label}
              </span>
              {level && levels.length > 0 && (
                <span key={level} className="g-fade shrink-0 text-ink-4">
                  {levelName(level)}
                </span>
              )}
              {on.length > 0 && <KeyMark key={cur?.press ?? ""} icon={cur?.icon ?? feat?.icon} size={12} className={cn("g-pop shrink-0", on.some((f) => !f.disabled) ? "text-ink-2" : "text-ink-4")} />}
              {models.length > 0 && <ChevronDown size={12} className="shrink-0 text-ink-4" />}
            </button>
          }
        />
      </Tip>
      <MenuPortal>
        <Menu.Positioner side="top" align="start" sideOffset={6} collisionPadding={8} className="z-50">
          <Menu.Popup finalFocus={false} className={MODEL_POPUP}>
            <SessionModels m={m} />
          </Menu.Popup>
        </Menu.Positioner>
      </MenuPortal>
    </Menu.Root>
  );
}

/** The model menu's inside (ModelKey's, and a new agent's under 邀请, chat/channel/pick.tsx):
 *  keepOpen keeps a draft editable after a pick. Presets sit above the effort track. foot: a key at the
 *  track's right (featKey) even with no levels. */
export function ModelList({ keepOpen, bounded, switching, presets, models, value, pickModel, levels, level, setEffort, featKey, featTag, foot, name }: { keepOpen?: boolean; bounded?: boolean; switching?: { value: string; wait: string }; presets?: ReactNode; models: Model[]; value: string; pickModel: (v: string) => void; levels: string[]; level: string; setEffort: (e: string) => Promise<boolean>; featKey?: ReactNode; featTag?: ReactNode; foot?: boolean; name?: string }) {
  const grouped = new Set(models.map((m) => m.group).filter(Boolean)).size > 1;
  const phone = useMedia(PHONE);
  const effort = (
    <>
      {(levels.length > 1 || foot) && (
        // The foot: tuned in place, never closing the menu.
        <div className="mt-1 shrink-0 border-t border-(--edge) pt-0.5">
          <EffortFoot levels={levels} level={level} setEffort={setEffort} featKey={featKey} featTag={featTag} name={name} bare={phone} />
        </div>
      )}
    </>
  );
  const list = (
    <Scrolled bar={phone} className={cn("min-h-0", presets ? "-mx-1.5 px-1.5" : "-m-1.5 p-1.5", phone && "touch-pan-y", phone && !bounded && "max-h-[calc(min(480px,50dvh)-9.5rem)] shrink-0")}>
      <Menu.RadioGroup value={value} onValueChange={(x) => pickModel(x as string)} className="g-stagger flex flex-col">
        {models.map((m, i) => (
          <Fragment key={m.value}>
            {/* Each provider's models under its name (dsh), when there is more than one
                (the user, 2026-11-09). */}
            {grouped && m.group && m.group !== models[i - 1]?.group && (
              <div className={MENU_LABEL}>{m.group}</div>
            )}
            <Menu.RadioItem
              value={m.value}
              closeOnClick={!keepOpen}
              // Selecting the already checked model cancels a queued switch.
              onClick={m.value === value && switching && switching.value !== value ? () => pickModel(m.value) : undefined}
              style={{ "--i": i } as CSSProperties}
              className={MENU_PICK_ROW}
            >
              {/* The name alone: no model's blurb under it (the user, 2026-11-06). */}
              <span className="min-w-0 flex-1 truncate py-1">{m.name}</span>
              {switching?.value === m.value && <SwitchMark wait={switching.wait} />}
              <Menu.RadioItemIndicator className="text-ink">
                <Check size={14} />
              </Menu.RadioItemIndicator>
            </Menu.RadioItem>
          </Fragment>
        ))}
      </Menu.RadioGroup>
    </Scrolled>
  );
  return (
    <>
      {presets ? (
        <div className={cn("min-h-0", phone ? "grid h-[50dvh] grid-rows-2" : "flex flex-col")}>
          {list}
          <div className="flex min-h-0 flex-col border-t border-(--edge)">
            <Scrolled bar={phone} className="-mx-1.5 min-h-0 flex-auto px-1.5 pt-1 touch-pan-y">{presets}</Scrolled>
          </div>
        </div>
      ) : list}
      {effort}
    </>
  );
}

/** The effort under a model list (ModelList's foot), a role's own line of it (roleboard.tsx),
 *  and an agent card's compact control row (members.tsx): the model's own levels on the slider,
 *  drawn anew for another model; UltraCode/Workflow a switch at the track's right, not a row of
 *  its own (the user, 2026-11-06). A model with one level or none: the key alone, by its name. */
export function EffortFoot({ levels, level, setEffort, featKey, featTag, name, bare, page, loose, compact }: { levels: string[]; level: string; setEffort: (e: string) => Promise<boolean>; featKey?: ReactNode; featTag?: ReactNode; name?: string; bare?: boolean; page?: boolean; loose?: boolean; compact?: boolean }) {
  return levels.length > 1 ? (
    <EffortSlider key={levels.join(" ")} levels={levels} value={level || undefined} set={setEffort} aside={featKey} tag={featTag} bare={bare} page={page} loose={loose} compact={compact} />
  ) : (
    <div className={cn("flex items-center justify-between gap-3", compact ? "min-h-8 px-0 py-1" : cn("px-2.5", page ? "h-12" : "h-10"))}>
      {featTag || <span className={page ? "text-[15px]" : "text-xs text-ink-3"}>{name}</span>}
      {featKey}
    </div>
  );
}

/** What pick turns on of the start keys in attached: its name (featKeys': "UltraCode", "Ultra ·
 *  Workflow") and its mark; none for none, or a key not for preset. A role's card's (roleboard.tsx,
 *  hand.tsx: its mark after the effort, its name its tip). */
export function pickedKey(attached: Attached[] | undefined, lang: string, pick: string, preset: string): { name: string; icon?: string } | undefined {
  if (!pick) return undefined;
  const { keys } = startKeys(attached, "effort", lang, pick, preset, (id) => id);
  const head = keys[0];
  const cur = keyCycle(keys)?.cur;
  return head?.pressed ? { name: [head.label, cur?.label].filter(Boolean).join(" · "), icon: cur?.icon ?? head.icon } : undefined;
}

/** A role's card's line of what it starts at (roleboard.tsx, hand.tsx): what it says, then a word
 *  fainter (dsh's mode) or a key's mark (pickedKey), at the line's end. */
export function CardRunsLine({ text, more, mark, lead, className }: { text: string; more?: string; mark?: { name: string; icon?: string }; lead?: ReactNode; className?: string }) {
  return (
    <small className={cn("relative flex min-w-0 items-center gap-1.5", className)}>
      {text && lead}
      {text && <span className="min-w-0 truncate">{text}</span>}
      {more && <span className="min-w-0 truncate text-ink-4">{more}</span>}
      {mark && (
        <span title={mark.name} {...waveLeaf} className="g-tint-accent flex shrink-0 items-center">
          <KeyMark icon={mark.icon} size={11} />
          <span className="sr-only">{mark.name}</span>
        </span>
      )}
    </small>
  );
}

/** The chip's measures (px): the track's length and height, the knob's size; small, a phone's
 *  small card's (roleboard.tsx's 112×154). */
const CHIP = { w: 44, h: 13, k: 11 };
const CHIP_SMALL = { w: 38, h: 12, k: 10 };

/** The effort's chip before its level on a card (kumo, 2026-12-08: as the effort slider, small,
 *  not signal bars): the slider's track, its liquid filled up to the level, the white knob there;
 *  none set, the track empty, the knob at its start. set: it is a slider of its own (kumo,
 *  2026-12-08: "真的可以拖动"): pressed or dragged along, the knob snaps to the level under the
 *  finger, gliding, the liquid after it; the arrow keys too; each level passed is told (live), the
 *  one let go of set. Its presses never reach the card under it. Only transforms move. */
export function EffortBars({ level, levels, set, live, name = levelName, small }: { level: string; levels?: string[]; set?: (level: string) => void; live?: (level: string | null) => void; name?: (level: string) => string; small?: boolean }) {
  const all = levels?.length ? levels : [level];
  const n = all.length;
  const [drag, setDrag] = useState<number | null>(null);
  const track = useRef<HTMLSpanElement>(null);
  // The stop held while a pointer drags, as the events see it at once.
  const held = useRef<number | null>(null);
  const can = !!set && n > 1;
  const i = drag ?? all.indexOf(level);
  const on = i >= 0 && (drag !== null || !!level);
  const f = !on ? 0 : n > 1 ? i / (n - 1) : 1;
  const { w, h, k } = small ? CHIP_SMALL : CHIP;
  const run = w - h;
  const glide = "transition-[transform,opacity] duration-(--dur-2) ease-(--ease-out)";
  const chip = (
    <span ref={track} className="relative block shrink-0 overflow-hidden rounded-full bg-fill-2 shadow-[inset_0_1px_1.5px_oklch(0_0_0/0.14)]" style={{ width: w, height: h }}>
      {/* The liquid: a window over it slid back from the front, the liquid slid as far the other
          way, so it stays where it is and only its front moves. */}
      <span className={cn("absolute inset-0 overflow-hidden rounded-full", glide, !on && "opacity-0")} style={{ transform: `translateX(${-(1 - f) * run}px)` }}>
        <span {...waveLeaf} className={cn("g-tint-grad-x absolute inset-0", glide)} style={{ transform: `translateX(${(1 - f) * run}px)` }} />
      </span>
      <span className={cn("absolute left-0 rounded-full bg-[#fff] shadow-[0_0.5px_1.5px_oklch(0_0_0/0.3)]", glide)} style={{ width: k, height: k, top: (h - k) / 2, transform: `translateX(${(h - k) / 2 + f * run}px)` }} />
    </span>
  );
  if (!can) return <span aria-hidden className="shrink-0">{chip}</span>;
  /** The stop under x. */
  const stopAt = (x: number) => {
    const r = track.current!.getBoundingClientRect();
    const p = r.width > h ? (x - r.left - h / 2) / (r.width - h) : 0;
    return Math.round(Math.min(1, Math.max(0, p)) * (n - 1));
  };
  const to = (j: number) => {
    if (j === held.current) return;
    if (held.current !== null) buzz();
    held.current = j;
    setDrag(j);
    live?.(all[j]!);
  };
  const done = (j: number | null) => {
    held.current = null;
    setDrag(null);
    if (j !== null && all[j] !== level) set!(all[j]!);
    live?.(null);
  };
  const keys: Record<string, (j: number) => number> = {
    ArrowRight: (j) => j + 1,
    ArrowUp: (j) => j + 1,
    ArrowLeft: (j) => j - 1,
    ArrowDown: (j) => j - 1,
    Home: () => 0,
    End: () => n - 1,
  };
  return (
    // The place pressed is a little taller and wider than the track (its margins give it back: the
    // line stays as it is); a finger on it drags, never scrolls the strip.
    <span
      role="slider"
      tabIndex={0}
      aria-label={t("composer.effort")}
      aria-valuemin={0}
      aria-valuemax={n - 1}
      aria-valuenow={Math.max(0, i)}
      aria-valuetext={on ? name(all[i]!) : t("effort.default")}
      className="pointer-events-auto relative -mx-1 -my-1.5 shrink-0 cursor-grab touch-none rounded-full px-1 py-1.5 outline-none focus-visible:[&>span]:outline-2 focus-visible:[&>span]:outline-offset-1 focus-visible:[&>span]:outline-ink-3 active:cursor-grabbing pointer-coarse:-my-2.5 pointer-coarse:py-2.5"
      onPointerDown={(e) => {
        e.stopPropagation();
        if (e.button !== 0) return;
        // No focus taken, no words picked, nothing under it pressed.
        e.preventDefault();
        e.currentTarget.setPointerCapture?.(e.pointerId);
        to(stopAt(e.clientX));
      }}
      onPointerMove={(e) => held.current !== null && to(stopAt(e.clientX))}
      onPointerUp={(e) => (e.stopPropagation(), held.current !== null && done(stopAt(e.clientX)))}
      onPointerCancel={() => held.current !== null && done(null)}
      onLostPointerCapture={() => held.current !== null && done(held.current)}
      onMouseDown={(e) => (e.stopPropagation(), e.preventDefault())}
      onClick={(e) => (e.stopPropagation(), e.preventDefault())}
      onKeyDown={(e) => {
        const step = keys[e.key];
        if (!step) return;
        e.preventDefault();
        e.stopPropagation();
        // None set (-1): the first step right or left is the first level.
        done(Math.min(n - 1, Math.max(0, step(i))));
      }}
    >
      {chip}
    </span>
  );
}

/** A card's effort line: the chip (EffortBars), its level's name after it (name; none set, 默认),
 *  the mark of the key it starts with at the end. set: the chip a slider, the name following it as
 *  it is dragged. */
export function CardEffortLine({ level, levels, name, set, mark, small, className }: { level: string; levels?: string[]; name: (level: string) => string; set?: (level: string) => void; mark?: { name: string; icon?: string }; small?: boolean; className?: string }) {
  const [now, setNow] = useState<string | null>(null);
  const shown = now ?? level;
  return <CardRunsLine text={shown ? name(shown) : levels?.length ? t("effort.default") : ""} lead={<EffortBars level={level} levels={levels} set={set} live={setNow} name={name} small={small} />} mark={mark} className={className} />;
}

/** The presets dsh ships: a name and what it gives, in the page's language. One that publishes its
 *  own name (a bundle's, the user's) shows as it says (dsh's display rule). */
const PRESET_KEY: Record<string, [Parameters<typeof t>[0], Parameters<typeof t>[0]]> = {
  standard: ["preset.standard", "preset.standardHint"],
  ptc: ["preset.ptc", "preset.ptcHint"],
  minimal: ["preset.minimal", "preset.minimalHint"],
  cordis: ["preset.cordis", "preset.cordisHint"],
};
export const presetName = (id: string, p?: Preset) => p?.name || (PRESET_KEY[id] ? t(PRESET_KEY[id][0]) : id);
