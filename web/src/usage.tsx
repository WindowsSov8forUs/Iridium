// The usage: the tokens the turns used and what they cost, by day, login, agent and
// model (GET /v1/internal/usage). One page (#/settings/usage, from the settings), one chart for
// everyone (the user, 2026-11-08); asked for at a session at another computer, that computer's
// sessions only, its name by the title (the user, 2026-11-12). Its measure (the user, 2026-11-10)
// is the cost at first (the agent's own, else the model's maker's list price: the server's), or the
// tokens: the figure, the bars, the order of the list all go by it. The figure's line under it has
// the other measure, the turns and the cache's hit rate; under that the tokens' four parts, under
// either measure, so switching moves nothing (no bar of them: the user, 2026-11-12). Below them a
// line kept for what the page is narrowed to (the harnesses, a day, the logins in), as chips, scrolling sideways;
// the chart's switch at the figures' right, under the measure's. The chart is a bar a day stacked by login, each in its own
// colour (its avatar's main colour, kept apart from the others': hues.ts), or a heat map of the
// weekdays by hour in squares, the busiest hour over them, the range's days added up (none for 1 天: one day's
// hours are the bars). Under it the logins, the most first, each its bar in its colour: the row
// pressed takes it out of the chart and the total or puts it back; right-clicked or held (phones)
// it is the only one left in (again: everyone); its avatar, pointed at, floats its models
// in a panel over the page, each with its cache's hit rate, tokens and cost. The chip puts everyone back. A bar pressed narrows the page to that day. With one login in, the bars are
// its models. Over it all, the harnesses (the user, 2026-11-08): all four at first; pressed, one
// leaves the whole page or comes back, and the last one taken out puts all four back.
import { Dialog } from "@base-ui/react/dialog";
import { Popover } from "@base-ui/react/popover";
import { useQueryClient } from "@tanstack/react-query";
import { useQuery } from "./api/query";
import { ChevronRight, CircleHelp, Hash, LoaderCircle, UserX, X } from "lucide-react";
import { memo, useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState, type CSSProperties, type MouseEvent, type PointerEvent, type ReactNode, type RefObject } from "react";
import { api, apiAt, queryClient } from "./api/client";
import { type Agent, type AgentQuota, type Apps, type Me, type Quota, SystemID, type Usage, type UsageRow } from "./api/types.gen";
import { hitRate } from "./chat/meters";
import { t, useLang } from "./i18n";
import { SystemMark } from "./me";
import { motion, reduced } from "./motion";
import { errText } from "./toast";
import { hueColor, useHues } from "./hues";
import { keptQuery, canUseHost, useApps } from "./data";
import { setUsageAt, useUsageAt, type UsageAt } from "./route";
import { Choose, type ChooseOption } from "./choose";
import { NodePlace } from "./machines";
import { useCarriedPick, useListRow } from "./store";
import { agentName, AGENTS, Avatar, cn, keep, kept, Logo, PeerFace, PHONE, PopSurface, ServerFace, TerminalIcon, Tip, tokens, useMedia } from "./ui";
import { personPattern, selfNode } from "./who";
import { byNode, byVia, grouped, groupOf, IRIDIUM, loginOf, type UsageScope } from "./usagevia";
import { Pills } from "./pills";
import { quotaQ, quotaRead, usageQuotaQ, useUsageQuota, useRefreshQuota } from "./quota";
import { UsageQuota } from "./usagequota";
import { farNode, NODE_TYPE, nodeIn, type NodeInfo } from "./node";
import { useRowHeight, useViewport, virtualRows } from "./virtual";

export const dollars = (n: number) => (n >= 1000 ? `$${Math.round(n).toLocaleString("en-US")}` : n >= 100 ? `$${Math.round(n)}` : `$${n.toFixed(2)}`);

/** 1: the last 24 hours, a bar an hour (the user, 2026-11-08); else a bar a day. */
const RANGES = [1, 7, 30] as const;

/** Everyone's usage here, where another Iridium is linked (#162): 本机使用, this node's own
 *  wherever it ran (scope=used), or 本机 Agent, the turns run here (the server's default). */
const SCOPES: readonly UsageScope[] = ["used", "agents"];
/** The scope the page draws: the one last chosen on this device (chosen), defaulting to 本机使用
 *  where the page is everyone's here and a node is among the apps, or all of a linked node's
 *  (App.usage); else the turns run here. */
export const scopeOf = (at: UsageAt | undefined, apps: Apps | null | undefined, chosen: string | null): UsageScope =>
  chosen !== "agents" && !at?.node && !at?.session && (at?.peer ? readsAll(apps, at.peer) : !!apps?.apps.some((a) => a.type === NODE_TYPE)) ? "used" : "agents";

/** All of a linked node's usage is this login's to read (App.usage): its own page's. */
const readsAll = (apps: Apps | null | undefined, peer: string) => !!apps?.apps.some((a) => a.id === peer && a.usage === "all");
const askUsage = (days: number, by: Parameters<typeof api.usage>[2], at: UsageAt, scope: UsageScope) =>
  at.peer && readsAll(queryClient.getQueryData<Apps>(["apps"]), at.peer)
    ? apiAt(at.peer).usage(days, undefined, by, undefined, undefined, scope)
    : api.usage(days, undefined, by, at.node, at.session, scope, at.peer);
/** The last days' usage. The last answer stays while another range loads. */
export const usageQ = (days: number, at: UsageAt = {}, scope: UsageScope = "agents") => ({ queryKey: ["usage", days, at.node ?? "", at.session ?? "", at.peer ?? "", scope], staleTime: 30_000, ...keptQuery(`usage:${days}:${at.node ?? ""}${at.session ? `:${at.session}` : ""}${at.peer ? `:peer:${at.peer}` : ""}${scope === "used" ? ":used" : ""}`, () => askUsage(days, days === 1 ? "hour" : undefined, at, scope)) });
// A previous time range can stand in while loading, but its target and scope must match the list's keys.
const withinTarget = (at: UsageAt, scope: UsageScope) => (previous: Usage | undefined, query?: { queryKey: readonly unknown[] }) => {
  const k = query?.queryKey;
  return k && k[2] === (at.node ?? "") && k[3] === (at.session ?? "") && k[4] === (at.peer ?? "") && k.at(-1) === scope ? previous : undefined;
};
const useUsage = (days: number, at: UsageAt, scope: UsageScope) => useQuery({ ...usageQ(days, at, scope), placeholderData: withinTarget(at, scope) });
/** The range the page opens on, days. */
const FIRST_RANGE = 7;
// A billing month can overlap 32 calendar days, including both partial days.
const MONTH_DAYS = 32;
const hasMonth = (qs: AgentQuota[]) => qs.some((q) => q.windows.some((w) => w.group === "monthly"));
async function quotaAhead(client: typeof queryClient, at: UsageAt | undefined, scope: UsageScope) {
  const q = usageQuotaQ(scope);
  await client.prefetchQuery(q);
  if (hasMonth(quotaRead(client.getQueryData<Quota>(q.queryKey)))) await client.prefetchQuery(usageQ(MONTH_DAYS, at, scope));
}
/** What the page first draws, asked for ahead of it as a key to it is pointed at or pressed
 *  (docs/前端设计规范.md "弹窗、页面打开时就是完整的"): everyone's, as that key asks. */
export const usageAhead = (at?: UsageAt) => {
  const scope = scopeOf(at, queryClient.getQueryData<Apps>(["apps"]), kept("usage.scope"));
  void queryClient.prefetchQuery(usageQ(FIRST_RANGE, at, scope));
  // Everyone's here: its 额度 too, and the usage here its 5 小时 and 7 天 windows are split by.
  if (at?.node || at?.session || at?.peer || !canUseHost(queryClient.getQueryData<Me>(["me"]))) return;
  void queryClient.prefetchQuery(usageQ(1, at, scope));
  void quotaAhead(queryClient, at, scope);
  if (scope === "used") void queryClient.prefetchQuery(quotaQ); // The local accounts to refresh on open.
};
/** The last days' usage by weekday and hour: the heat map's. */
const heatQ = (days: number, at: UsageAt, scope: UsageScope) => ({ queryKey: ["usage", days, at.node ?? "", at.session ?? "", at.peer ?? "", "weekhour", scope], queryFn: () => askUsage(days, "weekhour", at, scope), staleTime: 30_000 });
/** The last days' usage grouped by channel (by=channel), fetched on hover/pick inside the window. */
const channelQ = (days: number, at: UsageAt, scope: UsageScope) => ({ queryKey: ["usage", days, at.node ?? "", at.session ?? "", at.peer ?? "", "channel", scope], queryFn: () => askUsage(days, "channel", at, scope), staleTime: 30_000, meta: { inside: true } });
function usePlaceID(at: UsageAt): string {
  // A session another node hosts for us has no list row. An explicitly
  // qualified session still asks its channel's node, wherever it runs.
  const row = useListRow(at.session);
  const node = useCarriedPick<{ node?: string }, string | undefined>(at.session ? "session:" + at.session : null, (s) => s?.node);
  return at.peer || at.node || farNode(at.session) || node || row?.node || "";
}
/** The name of where the usage was asked for (route.ts UsageAt): the Iridium the turns ran at,
 *  or the one the session runs at, as the apps name it; "" everyone's here. */
export function usePlaceName(at: UsageAt): string {
  const apps = useApps().data?.apps;
  const id = usePlaceID(at);
  return id ? (apps?.find((a) => a.id === id)?.name ?? id) : "";
}
const rangeName = (days: number) => (days === 1 ? t("usage.last24h") : t("usage.lastDays", { n: days }));

type Sum = { turns: number; input: number; output: number; cacheRead: number; cacheWrite: number; cost: number };
const zero = (): Sum => ({ turns: 0, input: 0, output: 0, cacheRead: 0, cacheWrite: 0, cost: 0 });
const add = (s: Sum, r: UsageRow | Sum) => {
  s.turns += r.turns;
  s.input += r.input;
  s.output += r.output;
  s.cacheRead += r.cacheRead;
  s.cacheWrite += r.cacheWrite;
  s.cost += "costUsd" in r ? (r.costUsd ?? 0) : "cost" in r ? r.cost : 0;
};
export const netOf = (s: Sum) => s.input + s.output + s.cacheWrite;
const totalOf = (s: Sum) => s.input + s.output + s.cacheRead + s.cacheWrite;

/** What the page goes by: what the turns cost, their net (non-cached) tokens, or all tokens. */
type Metric = "cost" | "net" | "tokens";
type Measure = { value: (s: Sum) => number; fmt: (n: number) => string };
const MEASURES: Record<Metric, Measure> = { cost: { value: (s) => s.cost, fmt: dollars }, net: { value: netOf, fmt: tokens }, tokens: { value: totalOf, fmt: tokens } };

/** The share of the input read from the cache, 0 to 1; undefined with no input. */
export const hitOf = (s: { input: number; cacheRead: number; cacheWrite: number }) => {
  const all = s.input + s.cacheRead + s.cacheWrite;
  return all > 0 ? s.cacheRead / all : undefined;
};
/** Under this, a model's hit rate is drawn in amber (the user, 2026-11-10). */
const LOW_HIT = 0.8;

/** cli: what CLI agents run in web terminals used of it, counted from their transcripts (CLI 补发统计,
 *  docs/term.md "底下"): a line of its own under the model's, its logo marked. */
type ModelSum = { key: string; agent: Agent; model: string; sum: Sum; cli?: boolean };
type LoginSum = { id: string; sum: Sum; rangeValue: number; models: ModelSum[] };

type PickLogin = { login: string } | { group: string };
type LoginFilter = { only?: PickLogin; toggled: ReadonlySet<string> };
const ALL_LOGINS: LoginFilter = { toggled: new Set() };
const matchesPick = (id: string, pick: PickLogin, u: Usage | undefined, scope: UsageScope, home?: string) =>
  "group" in pick ? groupOf(u, id, scope, home) === pick.group : id === pick.login;

const MAKERS: Record<string, string> = { gpt: "GPT", deepseek: "DeepSeek", glm: "GLM", qwen: "Qwen", kimi: "Kimi", gemini: "Gemini", grok: "Grok", claude: "" };

/** A model as people say it: no provider, no date; versions with dots ("mistral/deepseek-v4-1-flash-1017":
 *  DeepSeek V4.1 Flash; claude-opus-5-5: Opus 5.5; gpt-6.1-sol: GPT-6.1 Sol). */
export function prettyModel(model: string, agent?: Agent): string {
  // OpenCode model IDs may contain nested paths and meaningful variant suffixes.
  if (agent === "opencode" && model) return model;
  const bare = model.split("/").pop()?.replace(/[@:].*$/, "") ?? "";
  // A row that names no model (its agent's logo beside it says whose): so said, never its agent's name.
  if (!bare) return t("usage.unknownModel");
  const words = bare.split(/[-_\s]+/).filter(Boolean);
  if (words.length > 1 && /^(\d{4}|\d{8})$/.test(words[words.length - 1]!)) words.pop();
  // Numbers in a row are one version: 5, 5: 5.5; v4, 1: v4.1.
  const parts: string[] = [];
  for (const w of words) {
    const last = parts[parts.length - 1];
    if (/^\d+$/.test(w) && last && /^v?\d+(\.\d+)*$/i.test(last)) parts[parts.length - 1] = `${last}.${w}`;
    else parts.push(w);
  }
  const out = parts.map((p) => {
    const lower = p.toLowerCase();
    if (lower in MAKERS) return MAKERS[lower]!;
    return /^v\d/i.test(p) ? `V${p.slice(1)}` : p[0]!.toUpperCase() + p.slice(1);
  });
  // GPT's version joins it: GPT-6.1.
  if (out[0] === "GPT" && out[1] && /^\d/.test(out[1])) out.splice(0, 2, `GPT-${out[1]}`);
  return out.filter(Boolean).join(" ") || bare;
}

/** A model's key: its harness and its name as people say it, so one model under two routes or
 *  spellings (deepseek-flash, deepseek-official/deepseek-flash) is one line. */
const modelKey = (r: UsageRow) => `${r.agent}\u0000${prettyModel(r.model, r.agent)}`;
/** A model's line in the tables: a CLI's use of it apart (CLI 补发统计). The chart's parts stay
 *  modelKey's: a bar is the model's whole. */
const lineKey = (r: UsageRow) => (r.cli ? `${modelKey(r)}\u0000cli` : modelKey(r));
const CLI_SUFFIX = "\u0000cli";

/** models in order (the most first), each CLI line right under its model's line; one used only
 *  by CLIs where its own figures put it. */
export function withCLIUnder<T extends { key: string; cli?: boolean }>(models: readonly T[]): T[] {
  const byKey = new Map(models.map((m) => [m.key, m]));
  const out: T[] = [];
  for (const m of models) {
    if (m.cli && byKey.has(m.key.slice(0, -CLI_SUFFIX.length))) continue; // under its model's
    out.push(m);
    const twin = !m.cli && byKey.get(m.key + CLI_SUFFIX);
    if (twin) out.push(twin);
  }
  return out;
}

/** Selected logins' bars by execution node or model. The day key can also be an hour. */
function stacksBy(rows: UsageRow[], on: (id: string) => boolean, key: (r: UsageRow) => string, value: Measure["value"]) {
  const perDay = new Map<string, Map<string, Sum>>();
  const range = new Map<string, Sum>();
  for (const r of rows) {
    if (!on(r.terminal)) continue;
    const k = key(r);
    const d = perDay.get(r.day) ?? new Map<string, Sum>();
    perDay.set(r.day, d);
    const ds = d.get(k) ?? zero();
    d.set(k, ds);
    add(ds, r);
    const rs = range.get(k) ?? zero();
    range.set(k, rs);
    add(rs, r);
  }
  const order = [...range.keys()].sort((a, b) => value(range.get(b)!) - value(range.get(a)!) || a.localeCompare(b));
  return { perDay, order };
}

/** The range by day and login; the logins in the order of the whole range, the most first
 *  (the list and the stacks keep it as a day is chosen: nothing moves), each with its figures for
 *  the day chosen, else the range, and its models the most first. */
export function summarize(rows: UsageRow[], day: string | null, value: (s: Sum) => number) {
  const perDay = new Map<string, Map<string, Sum>>();
  const range = new Map<string, Sum>();
  const terms = new Map<string, { sum: Sum; models: Map<string, ModelSum> }>();
  for (const r of rows) {
    const d = perDay.get(r.day) ?? new Map<string, Sum>();
    perDay.set(r.day, d);
    const ds = d.get(r.terminal) ?? zero();
    d.set(r.terminal, ds);
    add(ds, r);
    const rs = range.get(r.terminal) ?? zero();
    range.set(r.terminal, rs);
    add(rs, r);
    const tm = terms.get(r.terminal) ?? { sum: zero(), models: new Map() };
    terms.set(r.terminal, tm);
    if (day && r.day !== day) continue;
    add(tm.sum, r);
    const k = lineKey(r);
    const m = tm.models.get(k) ?? { key: k, agent: r.agent, model: r.model, sum: zero(), cli: !!r.cli };
    tm.models.set(k, m);
    add(m.sum, r);
  }
  const order = [...range.keys()].sort((a, b) => value(range.get(b)!) - value(range.get(a)!) || a.localeCompare(b));
  const byLogin: LoginSum[] = order.map((id) => {
    const x = terms.get(id)!;
    return { id, sum: x.sum, rangeValue: value(range.get(id)!), models: withCLIUnder([...x.models.values()].sort((a, b) => value(b.sum) - value(a.sum) || totalOf(b.sum) - totalOf(a.sum))) };
  });
  return { perDay, order, byLogin };
}

/** Summarizes a by=channel usage response (where each row's day carries its channel ID). */
function summarizeChannels(rows: UsageRow[], value: (s: Sum) => number) {
  const chans = new Map<string, { sum: Sum; models: Map<string, ModelSum> }>();
  for (const r of rows) {
    const id = r.day;
    const ch = chans.get(id) ?? { sum: zero(), models: new Map() };
    chans.set(id, ch);
    add(ch.sum, r);
    const k = lineKey(r);
    const m = ch.models.get(k) ?? { key: k, agent: r.agent, model: r.model, sum: zero(), cli: !!r.cli };
    ch.models.set(k, m);
    add(m.sum, r);
  }
  const order = [...chans.keys()].sort((a, b) => value(chans.get(b)!.sum) - value(chans.get(a)!.sum) || (a === "" ? 1 : b === "" ? -1 : a.localeCompare(b)));
  const byChannel: LoginSum[] = order.map((id) => {
    const x = chans.get(id)!;
    return { id, sum: x.sum, rangeValue: value(x.sum), models: withCLIUnder([...x.models.values()].sort((a, b) => value(b.sum) - value(a.sum) || totalOf(b.sum) - totalOf(a.sum))) };
  });
  return { order, byChannel };
}

const SLOTS = 8;
const fnv = (s: string) => {
  let h = 0x811c9dc5;
  for (let i = 0; i < s.length; i++) h = Math.imul(h ^ s.charCodeAt(i), 0x01000193);
  return h >>> 0;
};

/** Model and execution node colours (the logins' are their avatars', hues.ts), from their keys alone so
 *  they are the same on every device and range: the slot a key hashes to, else the next free one,
 *  the keys taken in order. Past eight, hues spread round the circle: never grey. */
function paint(ids: string[]): Map<string, string> {
  const out = new Map<string, string>();
  const used = new Set<number>();
  for (const [n, id] of [...ids].sort().entries()) {
    if (used.size >= SLOTS) {
      out.set(id, hueColor((fnv(id) % 360) + n * 137.5));
      continue;
    }
    let i = fnv(id) % SLOTS;
    while (used.has(i)) i = (i + 1) % SLOTS;
    used.add(i);
    out.set(id, `var(--series-${i + 1})`);
  }
  return out;
}

const hourly = (key: string) => key.includes("T");
/** A formatter for the page's language, made once: a new one each call was the chart's cost. */
const fmts = new Map<string, Intl.DateTimeFormat>();
const fmt = (kind: "hm" | "md" | "mdw" | "w" | "ws", o: Intl.DateTimeFormatOptions) => {
  const k = `${document.documentElement.lang} ${kind}`;
  let f = fmts.get(k);
  if (!f) fmts.set(k, (f = new Intl.DateTimeFormat(document.documentElement.lang || undefined, o)));
  return f;
};
/** An hour's key ("2026-11-07T05") as the page's language writes its start: 05:00. */
const hourLabel = (key: string) => fmt("hm", { hour: "2-digit", minute: "2-digit" }).format(new Date(`${key}:00`));
/** A bar's key as the page's language writes it: a day ("2026-11-07") 11月7日周六, Sat, Nov 7; an
 *  hour ("2026-11-07T05") 11月7日 05:00. */
const dayLabel = (day: string, weekday = true) =>
  hourly(day)
    ? `${fmt("md", { month: "numeric", day: "numeric" }).format(new Date(`${day}:00`))} ${hourLabel(day)}`
    : (weekday ? fmt("mdw", { month: "numeric", day: "numeric", weekday: "short" }) : fmt("md", { month: "numeric", day: "numeric" })).format(new Date(`${day}T00:00`));
/** A day's weekday, one letter. */
const weekdayOf = (day: string) => fmt("w", { weekday: "narrow" }).format(new Date(`${day}T00:00`));
/** A weekday (1 Monday … 7 Sunday) as the page's language writes it, short (周一, Mon) or narrow. */
const weekdayName = (wd: number, narrow = false) => {
  const d = new Date(2026, 10, 8 + wd); // 2026-11-09 was a Monday
  return narrow ? fmt("w", { weekday: "narrow" }).format(d) : fmt("ws", { weekday: "short" }).format(d);
};

const usagePattern = (id: string, x?: { app?: string; type?: string }) => (id.includes("/") ? personPattern(id) : x && !x.type && x.app && x.app === selfNode() ? personPattern(`${x.app}/${id}`) : undefined);

/** A login in the usage: its avatar and name; "" (who began the turns not known) and removed
 *  ones said so. The avatar takes the login's colour as a tint, not a ring. Another Iridium
 *  linked: its face, its name's first letter where it gave none. */
function who(u: Usage | undefined, id: string): { name: string; mark: (size: number, tint?: string) => ReactNode } {
  const x = u?.terminals[id];
  const login = loginOf(id);
  if (x)
    return {
      name: x.name,
      mark: (n, tint) => (x.app === SystemID ? <SystemMark size={n} tint={tint} /> : x.type === "iridium" ? <PeerFace src={x.avatar} size={n} id={login} name={x.name} /> : <Avatar src={x.avatar} name={x.name} size={n} tint={tint} pattern={usagePattern(login, x)} />),
    };
  const Icon = login ? UserX : CircleHelp;
  return {
    name: login ? t("usage.removed") : t("usage.unknown"),
    mark: (n) => (
      <span className="grid shrink-0 place-items-center rounded-face g-disc text-ink-3" style={{ width: n, height: n }} aria-hidden>
        <Icon size={Math.round(n * 0.55)} strokeWidth={1.75} />
      </span>
    ),
  };
}

/** A figure that runs to its new value rather than jumping (eased, 420ms); at once with reduced
 *  motion, and when what it measures changes (jump: another key). */
function useGlide(to: number, jump: string) {
  const [v, setV] = useState(to);
  const from = useRef(to);
  const key = useRef(jump);
  useEffect(() => {
    const start = from.current;
    const other = key.current !== jump;
    key.current = jump;
    if (start === to || reduced() || other) {
      from.current = to;
      setV(to);
      return;
    }
    const t0 = performance.now();
    let raf = 0;
    const step = (now: number) => {
      const k = Math.min(1, (now - t0) / 420);
      const e = 1 - (1 - k) ** 3;
      from.current = start + (to - start) * e;
      setV(from.current);
      if (k < 1) raf = requestAnimationFrame(step);
    };
    raf = requestAnimationFrame(step);
    return () => cancelAnimationFrame(raf);
  }, [to, jump]);
  // Measured anew, the old figure is not drawn for a frame.
  return key.current === jump ? v : to;
}

/** A choice kept on this device: the page opens as it was left. */
function useKept<T extends string>(key: string, values: readonly T[], first: T) {
  const [v, setV] = useState<T>(() => {
    const k = kept(key) as T | null;
    return k && values.includes(k) ? k : first;
  });
  return [v, (n: T) => (setV(n), keep(key, n))] as const;
}

/** As wide as this, the page is laid out for the room (kumo, 2026-11-25): its keys on the title's
 *  line, the chart taller, the logins and their models side by side. */
const WIDE = 640;

/** Whether the element is at least WIDE across: measured before it is first drawn. */
function useWide() {
  const [el, setEl] = useState<HTMLDivElement | null>(null);
  const [wide, setWide] = useState(false);
  useLayoutEffect(() => {
    if (!el) return;
    setWide(el.clientWidth >= WIDE);
    const ro = new ResizeObserver(() => setWide(el.clientWidth >= WIDE));
    ro.observe(el);
    return () => ro.disconnect();
  }, [el]);
  return [setEl, wide] as const;
}

/** A window of its own over the whole page, as the file browser is (kumo, 2026-11-25): the whole
 *  screen in a portrait layout. Its content as it was in the panel; with the room, wider. */
export function UsagePage() {
  useLang();
  const [root, wide] = useWide();
  const chartH = wide ? CHART_WIDE : CHART_H;
  const [days, setDays] = useState<number>(FIRST_RANGE);
  const [day, setDay] = useState<string | null>(null);
  const [metric, setMetric] = useKept<Metric>("usage.metric", ["cost", "net", "tokens"], "cost");
  const [view, setView] = useKept<"bars" | "heat">("usage.view", ["bars", "heat"], "bars");
  const [dim, setDim] = useState<"people" | "channels">("people");
  const [chToggled, setChToggled] = useState<ReadonlySet<string>>(() => new Set());
  const [filter, setFilter] = useState(ALL_LOGINS);
  // The groups of sources folded (usagevia.ts): none at first.
  const [folded, setFolded] = useState<ReadonlySet<string>>(() => new Set());
  // Execution nodes start closed, including a node first seen after a range change.
  const [opened, setOpened] = useState<ReadonlySet<string>>(() => new Set());
  // The harnesses taken out of the whole page; none at first.
  const [hidden, setHidden] = useState<ReadonlySet<Agent>>(() => new Set());
  // The login whose models float out of its avatar: one at a time (the user, 2026-11-12: moved to
  // another, the last one stayed).
  const [peek, setPeek] = useState<string | null>(null);
  // Asked for at a session running elsewhere: where it runs, that computer's sessions only or
  // another Iridium's (asked of it), its name by the title.
  const where = useUsageAt();
  const placeID = usePlaceID(where);
  const apps = useApps().data;
  const place = placeID ? (apps?.apps.find((a) => a.id === placeID)?.name ?? placeID) : "";
  const [chosen, setScope] = useKept<UsageScope>("usage.scope", SCOPES, "used");
  const scope = scopeOf(where, apps, chosen);
  const nodes = scope === "used";
  // Two scopes to choose from: everyone's here, with another Iridium linked, or all of that one's.
  const scoped = scopeOf(where, apps, "used") === "used";
  const linkedNodes = useMemo(
    () =>
      (apps?.apps ?? [])
        .filter((a) => a.type === NODE_TYPE && a.usage)
        .map((a) => nodeIn(a.id, apps?.apps))
        .sort((a, b) => a.name.toLowerCase().localeCompare(b.name.toLowerCase())),
    [apps],
  );
  const q = useUsage(days, where, scope);
  const keyUsage = nodes ? byNode : byVia;
  const u = useMemo(() => keyUsage(q.data), [q.data, keyUsage]);
  const m = MEASURES[metric];
  // The range of what is shown: a range chosen shows only once its figures came, the page changing
  // all at once, the bars rising (the user, 2026-11-08: not half the old and half the new).
  const range = u ? (hourly(u.days[0] ?? "") ? 1 : u.days.length) : days;
  const canChannels = !where.session && (!where.peer || scoped);
  const byChannel = canChannels && dim === "channels";
  const heat = view === "heat" && range > 1;
  const hq = useQuery({ ...heatQ(range, where, scope), enabled: heat, placeholderData: withinTarget(where, scope) });
  const hu = useMemo(() => keyUsage(hq.data), [hq.data, keyUsage]);
  const cq = useQuery({ ...channelQ(range, where, scope), enabled: byChannel, placeholderData: withinTarget(where, scope) });
  // The other ranges, and this one in the other scope, asked for once this one is in: chosen,
  // they are at hand.
  const qc = useQueryClient();
  const came = !!u;
  useEffect(() => {
    if (!came) return;
    const id = setTimeout(() => {
      RANGES.forEach((n) => void qc.prefetchQuery(usageQ(n, where, scope)));
      if (view === "heat") RANGES.forEach((n) => n > 1 && void qc.prefetchQuery(heatQ(n, where, scope)));
      if (canChannels) (byChannel ? RANGES : [days]).forEach((n) => void qc.prefetchQuery(channelQ(n, where, scope)));
      if (!scoped) return;
      const other = scope === "used" ? "agents" : "used";
      void qc.prefetchQuery(usageQ(days, where, other));
      if (!where.peer && canUseHost(qc.getQueryData<Me>(["me"]))) {
        void quotaAhead(qc, where, other);
        void qc.prefetchQuery(usageQ(1, where, other));
        void qc.prefetchQuery(usageQ(7, where, other));
      }
      if (view === "heat" && days > 1) void qc.prefetchQuery(heatQ(days, where, other));
    }, 300);
    return () => clearTimeout(id);
  }, [came, qc, view, where, scope, scoped, days, canChannels, byChannel]);
  const rows = useMemo(() => (u?.rows ?? []).filter((r) => !hidden.has(r.agent)), [u, hidden]);
  // Attribute each quota window using usage in the same scope and on its execution node.
  const here = !where.node && !where.session && !where.peer;
  const quota = quotaRead(useUsageQuota(scope));
  // Opened, each agent's quota read again (refreshQuota: once a minute at most), drawn meanwhile
  // as last read (docs/前端设计规范.md "额度在打开时读").
  const refreshQuota = useRefreshQuota(apps?.apps.find((a) => a.host)?.computer?.agents);
  useEffect(() => void (here && refreshQuota()), [here]);
  const hourQ = useQuery({ ...usageQ(1, where, scope), enabled: here && quota.length > 0 }).data;
  const weekQ = useQuery({ ...usageQ(7, where, scope), enabled: here && quota.length > 0 }).data;
  const monthly = here && hasMonth(quota);
  const monthData = useQuery({ ...usageQ(MONTH_DAYS, where, scope), enabled: monthly }).data;
  const monthQ = monthly ? monthData : undefined;
  const hourU = useMemo(() => keyUsage(hourQ), [hourQ, keyUsage]);
  const weekU = useMemo(() => keyUsage(weekQ), [weekQ, keyUsage]);
  const monthU = useMemo(() => keyUsage(monthQ), [monthQ, keyUsage]);
  const s = useMemo(() => summarize(rows, day, m.value), [rows, day, m]);
  const groups = useMemo(() => grouped(u, s.byLogin, scope, where.peer), [u, s.byLogin, scope, where.peer]);
  const cRows = useMemo(() => (cq.data?.rows ?? []).filter((r) => !hidden.has(r.agent)), [cq.data, hidden]);
  const cs = useMemo(() => summarizeChannels(cRows, m.value), [cRows, m]);
  const channelColors = useMemo(() => paint(cs.order.map((id) => id || "\u0001none")), [cs.order]);
  const channelColor = (id: string) => channelColors.get(id || "\u0001none") ?? "var(--series-1)";
  const channelLabel = (id: string) => cq.data?.channels?.[id] || (id ? `#${id}` : t("usage.noChannel"));
  const chOn = (id: string) => !chToggled.has(id);
  const chShown = cs.order.filter(chOn);
  const chMany = cs.order.length > 1;
  const chAll = chShown.length === cs.order.length;
  const chSolo = chShown.length === 1 && chMany ? chShown[0] : undefined;
  const chEveryone = () => setChToggled(new Set());
  const chToggle = (id: string) => (chOn(id) && chShown.length === 1 ? chEveryone() : setChToggled((prev) => flip(prev, id)));
  const chOnly = (id: string) => (cs.order.every((k) => chOn(k) === (k === id)) ? chEveryone() : setChToggled(new Set(cs.order.filter((k) => k !== id))));
  // Colours from every login in the range, so a harness taken out recolours no one: each its
  // avatar's, apart from the others' (hues.ts).
  // Include logins seen only in a quota window. Node views share the raw login's hue across nodes.
  const ids = useMemo(() => {
    const avatars = new Map<string, string | undefined>();
    for (const snapshot of nodes ? [hourQ, weekQ, monthQ, q.data] : [hourU, weekU, monthU, u]) {
      if (!snapshot) continue;
      for (const { terminal } of snapshot.rows) avatars.set(terminal, snapshot.terminals[terminal]?.avatar);
    }
    return [...avatars];
  }, [nodes, hourQ, weekQ, monthQ, q.data, hourU, weekU, monthU, u]);
  // The rows in the measure's order: reordered, each slides from where it was to where it is.
  const listRef = useRef<HTMLElement>(null);
  const spots = useRef(new Map<string, number>());
  const orderKey = useRef("");
  useLayoutEffect(() => {
    const el = listRef.current;
    if (!el) return;
    const rows = [...el.querySelectorAll<HTMLElement>("[data-row]")];
    const next = new Map(rows.map((r) => [r.dataset.row!, r.getBoundingClientRect().top]));
    const key = rows.map((r) => r.dataset.row).join(",");
    if (key !== orderKey.current && !reduced()) {
      for (const r of rows) {
        const before = spots.current.get(r.dataset.row!);
        const after = next.get(r.dataset.row!);
        if (before === undefined || after === undefined || before === after) continue;
        r.animate([{ transform: `translateY(${before - after}px)` }, { transform: "none" }], { duration: motion.dur(3), easing: motion.ease("out") });
      }
    }
    orderKey.current = key;
    spots.current = next;
  });
  // The rows where they are now, before a change that may reorder them: the flip's start.
  const capture = () => {
    const el = listRef.current;
    if (!el) return;
    const rows = [...el.querySelectorAll<HTMLElement>("[data-row]")];
    spots.current = new Map(rows.map((r) => [r.dataset.row!, r.getBoundingClientRect().top]));
    orderKey.current = rows.map((r) => r.dataset.row).join(",");
  };
  const colors = useHues(ids);
  const loginColor = (id: string) => colors.get(nodes ? loginOf(id) : id)!;
  const groupName = (id: string) => {
    if (id === IRIDIUM && where.peer) return place;
    if (id === IRIDIUM) return (nodes && apps?.ownName) || "Iridium";
    return u?.terminals[id]?.name ?? (nodes ? nodeIn(id, apps?.apps).name : t("usage.removed"));
  };
  const harnesses = AGENTS.filter((a) => !hidden.has(a));
  const toggleHarness = (a: Agent) =>
    setHidden(harnesses.length === 1 && !hidden.has(a) ? new Set() : (o) => {
      const n = new Set(o);
      if (!n.delete(a)) n.add(a);
      return n;
    });
  // Right click or hold: only this harness in; when it already is, all back.
  const onlyHarness = (a: Agent) => setHidden(harnesses.length === 1 && harnesses[0] === a ? new Set() : new Set(AGENTS.filter((o) => o !== a)));
  const on = useMemo(() => (id: string) => {
    const included = !filter.only || matchesPick(id, filter.only, u, scope, where.peer);
    return filter.toggled.has(id) ? !included : included;
  }, [filter, u, scope, where.peer]);
  const shown = s.order.filter(on);
  const many = s.order.length > 1;
  const all = shown.length === s.order.length;
  const solo = shown.length === 1 && many ? shown[0] : undefined;
  const activeNodes = nodes ? groups.filter((g) => g.xs.some((x) => on(x.id))) : [];
  const singleNode = activeNodes.length === 1 ? activeNodes[0] : undefined;
  const fullNode = singleNode?.xs.length === shown.length ? singleNode : undefined;
  const pinnedNode = nodes && filter.only && "group" in filter.only && filter.toggled.size === 0 ? filter.only.group : undefined;
  const pickedGroup = fullNode?.id ?? pinnedNode;
  const nodeColors = useMemo(() => {
    const ids = new Set(nodes ? u?.rows.map((r) => r.machine || IRIDIUM) : []);
    if (pinnedNode !== undefined) ids.add(pinnedNode);
    return paint([...ids]);
  }, [nodes, u, pinnedNode]);
  const byModel = !!singleNode || shown.length === 1;
  const models = useMemo(() => byModel ? stacksBy(rows, on, modelKey, m.value) : undefined, [byModel, rows, on, m]);
  const base = useMemo(() => nodes ? stacksBy(rows, on, (r) => r.machine || IRIDIUM, m.value) : s, [nodes, rows, on, m, s]);
  const modelColors = useMemo(() => paint(models?.order ?? []), [models]);
  // One chart for both: the logins' parts and, with them, the models of the one login in (the one
  // last in, its parts at nothing, so they go as they came). Only one login in, its part goes down
  // as its models' come up under the same glide, the bar as high all the while: the same move as
  // a login taken out or put in, whichever key chose it (kumo, 2026-11-23: a right click had the
  // whole chart fall and rise again, a left click did not).
  const keptModels = useRef<{ m: NonNullable<typeof models>; c: typeof modelColors } | null>(null);
  if (models) keptModels.current = { m: models, c: modelColors };
  const km = keptModels.current;
  const isModel = (id: string) => id.includes("\u0000");
  const bothDays = useMemo(() => {
    if (!km) return base.perDay;
    const out = new Map<string, Map<string, Sum>>();
    for (const d of new Set([...base.perDay.keys(), ...km.m.perDay.keys()])) out.set(d, new Map([...(base.perDay.get(d) ?? []), ...(km.m.perDay.get(d) ?? [])]));
    return out;
  }, [base.perDay, km?.m]);
  const bothOrder = useMemo(() => [...(nodes ? groups.map((g) => g.id) : s.order), ...(km?.m.order ?? [])], [nodes, groups, s.order, km?.m]);
  const bothColors = useMemo(() => new Map([...(nodes ? nodeColors : colors), ...(km?.c ?? [])]), [nodes, nodeColors, colors, km?.c]);
  const parts = {
    perDay: bothDays,
    order: bothOrder,
    colors: bothColors,
    on: (id: string) => (isModel(id) ? !!models && models.order.includes(id) : !models && (nodes || on(id))),
    name: (id: string) => {
      if (!isModel(id)) return nodes ? groupName(id) : who(u, id).name;
      const [agent, model] = id.split("\u0000") as [Agent, string];
      // No logo beside it in the chart: an unknown model says whose agent's it is.
      const name = prettyModel(model, agent);
      return name === t("usage.unknownModel") ? `${agentName(agent)} ${name}` : name;
    },
  };
  const everyone = () => setFilter(ALL_LOGINS);
  const only = (pick: PickLogin) => {
    const match = (id: string) => matchesPick(id, pick, u, scope, where.peer);
    if (s.order.every((id) => on(id) === match(id))) return everyone();
    // Keep the node or its login selected across ranges and independent heat-map responses.
    // The sources view admits newly seen logins as before.
    setFilter(nodes ? { only: pick, toggled: new Set() } : { toggled: new Set(s.order.filter((id) => !match(id))) });
  };
  // The last one shown taken out: everyone back, never an empty chart.
  const toggle = (id: string) => on(id) && shown.length === 1 ? everyone() : setFilter((current) => ({ ...current, toggled: flip(current.toggled, id) }));
  const sum = zero();
  // What the figure counts, and with it the models: the channels left in once one is out, else
  // the logins.
  const picked = byChannel && !!cq.data && !chAll;
  const active = picked ? cs.byChannel.filter((x) => chOn(x.id)) : s.byLogin.filter((x) => on(x.id));
  for (const x of active) add(sum, x.sum);
  const whole = s.byLogin.reduce((a, x) => a + m.value(x.sum), 0);
  const chWhole = cs.byChannel.reduce((a, x) => a + m.value(x.sum), 0);
  const hit = hitRate(sum);
  const chip = (key: string, label: ReactNode, clear: () => void, mark?: ReactNode, className?: string) => (
    <button key={key} type="button" onClick={clear} className={cn("g-pop g-press flex h-5 min-w-0 items-center gap-1 rounded-full px-2 text-ink-2 hover:g-picked", className)}>
      {mark}
      <span className="truncate">{label}</span>
      <X size={11} className="shrink-0" />
    </button>
  );
  const otherParts =
    metric === "cost"
      ? sum.cacheRead > 0
        ? [t("usage.netShort", { n: tokens(netOf(sum)) }), t("usage.cacheShort", { n: tokens(sum.cacheRead) })]
        : [t("usage.tokens", { n: tokens(totalOf(sum)) })]
      : metric === "net"
        ? [sum.cost > 0 && dollars(sum.cost), sum.cacheRead > 0 && t("usage.cacheShort", { n: tokens(sum.cacheRead) })]
        : [sum.cost > 0 && dollars(sum.cost), t("usage.netShort", { n: tokens(netOf(sum)) })];
  const other = otherParts.filter(Boolean).join(" · ");
  const figures = [other, t("usage.turns", { n: sum.turns }), hit && t("usage.hit", { n: hit })].filter(Boolean).join(" · ");
  const localName = apps?.ownName || "Iridium";
  const pickerValue = placeID || "";
  const pickerOptions = useMemo<ChooseOption[]>(() => {
    const out: ChooseOption[] = [
      {
        value: "",
        label: (
          <span className="flex min-w-0 items-center gap-2">
            <ServerFace size={20} badge={false} />
            <span className="truncate">{localName}</span>
          </span>
        ),
      },
    ];
    for (const n of linkedNodes) {
      out.push({
        value: n.id,
        group: t("browse.linkedNodes"),
        label: <NodePlace node={n} />,
        hint: n.online ? undefined : t("status.offline"),
        disabled: !n.online && n.id !== placeID,
      });
    }
    if (placeID && !linkedNodes.some((n) => n.id === placeID)) {
      const info = nodeIn(placeID, apps?.apps);
      out.push({
        value: placeID,
        group: t("browse.linkedNodes"),
        label: <NodePlace node={info} />,
        hint: info.online ? undefined : t("status.offline"),
      });
    }
    return out;
  }, [localName, linkedNodes, placeID, apps]);
  const switcher = (linkedNodes.length > 0 || !!placeID) && (
    <Choose
      value={pickerValue}
      options={pickerOptions}
      onChange={(v) => {
        if (v === pickerValue) return;
        capture();
        keptModels.current = null;
        everyone();
        chEveryone();
        setDay(null);
        setUsageAt(v ? { peer: v } : {});
      }}
      label={t("usage.nodes")}
      align="start"
      className="-ml-1 max-w-56"
      popupClassName="min-w-52"
    />
  );
  const scopePills = scoped && (
    <Pills
      label={t("usage.scope")}
      value={scope}
      onChange={(v) => {
        if (v === scope) return;
        capture();
        keptModels.current = null;
        everyone();
        chEveryone();
        setDay(null);
        setScope(v);
      }}
      options={SCOPES.map((v) => ({ value: v, label: t(v === "used" ? "usage.usedHere" : "usage.hostedHere") }))}
    />
  );
  const metricPills = (
    <Pills
      label={t("usage.metric")}
      value={metric}
      onChange={(v) => (capture(), setMetric(v))}
      options={[
        { value: "cost", label: t("usage.cost") },
        { value: "net", label: t("usage.netMetric") },
        { value: "tokens", label: t("usage.tokensMetric") },
      ]}
    />
  );
  const dimPills = canChannels && (
    <Pills
      label={t("usage.dimension")}
      value={byChannel ? "channels" : "people"}
      onChange={(v) => {
        if ((v === "channels") === byChannel) return;
        capture();
        everyone();
        chEveryone();
        setPeek(null);
        setDim(v);
      }}
      options={[
        { value: "people", label: t(nodes ? "usage.nodes" : "usage.sources") },
        { value: "channels", label: t("usage.byChannel"), onAhead: () => void qc.prefetchQuery(channelQ(range, where, scope)) },
      ]}
    />
  );
  const viewPills = range > 1 && (
    <Pills
      label={t("usage.view")}
      value={view}
      onChange={setView}
      options={[
        { value: "bars", label: t("usage.bars"), icon: <BarsIcon /> },
        { value: "heat", label: t("usage.heat"), icon: <HeatIcon /> },
      ]}
    />
  );
  // What the page is narrowed to, as chips: the harnesses pressed out over the page (those left
  // in, each its mark: the user, 2026-11-12), the day, who is in.
  const pickedName = pickedGroup !== undefined ? groupName(pickedGroup) : solo !== undefined ? who(u, solo).name : t("usage.picked", { n: shown.length });
  const pickedColor = pickedGroup !== undefined ? nodeColors.get(pickedGroup) : solo !== undefined ? loginColor(solo) : undefined;
  const chips = u && [
    hidden.size > 0 &&
      chip(
        "agents",
        harnesses.map(agentName).join(" · "),
        () => (capture(), setHidden(new Set())),
        <span className="flex shrink-0 items-center gap-0.5">
          {harnesses.map((a) => (
            <Logo key={a} agent={a} size={11} />
          ))}
        </span>,
        "shrink-0",
      ),
    day && chip("day", dayLabel(day), () => setDay(null), undefined, "shrink-0"),
    byChannel
      ? !chAll && chip("channel", chSolo !== undefined ? channelLabel(chSolo) : t("usage.picked", { n: chShown.length }), chEveryone, chSolo !== undefined ? <Dot color={channelColor(chSolo)} on /> : undefined, "shrink-0")
      : (!all || filter.only) && chip("who", pickedName, everyone, pickedColor && <Dot color={pickedColor} on />, "shrink-0"),
  ];
  // Quota follows harness filters. Left-hand login and node selections apply to usage alone.
  const quotaShares = here && (
    <UsageQuota qs={quota} hidden={hidden} order={nodes ? [] : s.order}
      color={loginColor} name={(id) => who(u?.terminals[id] ? u : weekU?.terminals[id] ? weekU : hourU?.terminals[id] ? hourU : monthU, id).name}
      nodes={nodes ? { order: groups.map((g) => g.id), name: groupName, avatar: (id) => u?.terminals[id]?.avatar || nodeIn(id, apps?.apps).face } : undefined} />
  );
  const figure = u && <Figure value={m.value(sum)} k={metric} />;
  const chart = !u ? (
    <StacksWaiting days={days} h={chartH} />
  ) : heat ? (
    <Heat u={hu} hidden={hidden} on={on} m={m} color={pickedColor ?? "var(--series-1)"} h={chartH} />
  ) : (
    <StacksSwap k={String(range)} days={u.days} perDay={parts.perDay} order={parts.order} colors={parts.colors} on={parts.on} name={parts.name} sel={day} onSel={setDay} week={range === 7} m={m} h={chartH} wide={wide} />
  );
  const missingNodes = useMemo(() => (nodes ? (u?.missing ?? []).filter((id) => !groups.some((g) => g.id === id)) : []), [nodes, u?.missing, groups]);
  const listName = byChannel ? t("usage.channels") : t(nodes ? "usage.nodes" : "usage.sources");
  const list = (
    <section ref={listRef} className="flex flex-col" aria-label={listName}>
      {byChannel ? (
        <>
          {cq.data && cs.order.length === 0 && <p className="g-fade m-0 py-6 text-center text-sm text-ink-3">{t("usage.none")}</p>}
          {!cq.data && !cq.isError && (
            <div aria-hidden className="g-wait">
              {[0, 1].map((i) => (
                <div key={i} className="flex items-center gap-3 py-2">
                  <span className="block size-7 shrink-0 rounded-face bg-fill" />
                  <span className="flex min-w-0 flex-1 flex-col gap-1.5">
                    <span className="block h-3 rounded-full bg-fill" style={{ width: i ? "40%" : "55%" }} />
                    <span className="block h-1 rounded-full bg-fill" />
                  </span>
                </div>
              ))}
            </div>
          )}
          {cs.byChannel.length > 0 && <ChannelList xs={cs.byChannel} label={channelLabel} color={channelColor} whole={chWhole} on={chOn} metric={metric} onToggle={chToggle} onOnly={chOnly} />}
        </>
      ) : (
        <>
          {u && s.order.length === 0 && missingNodes.length === 0 && <p className="g-fade m-0 py-6 text-center text-sm text-ink-3">{t("usage.none")}</p>}
          {!u && !q.isError && (
            <div aria-hidden className="g-wait">
              {[0, 1].map((i) => (
                <div key={i} className="flex items-center gap-3 py-2">
                  <span className="block size-7 shrink-0 rounded-face bg-fill" />
                  <span className="flex min-w-0 flex-1 flex-col gap-1.5">
                    <span className="block h-3 rounded-full bg-fill" style={{ width: i ? "40%" : "55%" }} />
                    <span className="block h-1 rounded-full bg-fill" />
                  </span>
                </div>
              ))}
            </div>
          )}
          {/* Iridium's own first, then each app another's came by, whose under it (usagevia.ts);
              an app's own alone, its row with no head over it. */}
          {(() => {
            const row = (x: LoginSum) => (
              <LoginRow
                key={x.id}
                x={x}
                u={u}
                color={loginColor(x.id)}
                whole={whole}
                on={on(x.id)}
                many={many}
                metric={metric}
                peek={peek === x.id}
                onPeek={(o) => setPeek(o ? x.id : (c) => (c === x.id ? null : c))}
                onToggle={() => toggle(x.id)}
                onOnly={() => only({ login: x.id })}
              />
            );
            return groups.map((g) => {
              if (!nodes && g.id !== IRIDIUM && g.xs.length === 1 && g.xs[0]!.id === g.id) return row(g.xs[0]!);
              const open = nodes ? opened.has(g.id) : !folded.has(g.id);
              return (
                <div key={`g:${g.id}`} className="flex flex-col">
                  <GroupHead
                    group={g} u={u} home={where.peer ? nodeIn(where.peer, apps?.apps) : undefined} name={groupName(g.id)} metric={metric}
                    whole={whole} color={nodeColors.get(g.id)} on={g.xs.some((x) => on(x.id))} open={open}
                    onOpen={() => (nodes ? setOpened : setFolded)((prev) => flip(prev, g.id))}
                    onOnly={() => only({ group: g.id })}
                  />
                  {open && <div className="g-fade flex flex-col pl-5">{g.xs.map(row)}</div>}
                </div>
              );
            });
          })()}
          {missingNodes.map((id) => {
            const info = nodeIn(id, apps?.apps);
            const name = u?.terminals[id]?.name ?? info.name;
            const face = u?.terminals[id]?.avatar || info.face;
            return (
              <div key={`m:${id}`} className="g-fade -mx-1.5 flex min-w-0 items-center gap-2.5 px-1.5 py-1.5 opacity-50 grayscale">
                <PeerFace src={face} size={26} id={id} name={name} />
                <span className="min-w-0 flex-1 truncate text-sm font-medium">{name}</span>
                <span className="flex shrink-0 items-center gap-2 text-xs text-ink-3">
                  {!info.online && <span>{t("status.offline")}</span>}
                  <span>{t("usage.notIncluded")}</span>
                </span>
              </div>
            );
          })}
        </>
      )}
    </section>
  );
  // Only once it has been a moment: a quick answer shows no spinner flashing.
  const fetching = (q.isFetching || (heat && hq.isFetching) || (byChannel && cq.isFetching)) && u && <span className="g-fade mr-1.5 grid [animation-delay:200ms]"><LoaderCircle size={14} className="animate-spin text-ink-4" /></span>;
  return (
    <div ref={root} className="flex min-h-0 flex-1 flex-col">
      {/* The title's line as the file browser's; the page's two choices on it with the room, else
          on a line of their own under it, as plain words and marks (the user, 2026-11-08). */}
      <Dialog.Title className="sr-only">{place ? `${t("usage.title")} · ${place}` : t("usage.title")}</Dialog.Title>
      <header className="flex h-12 shrink-0 items-center gap-1 px-3 pr-12 pointer-coarse:h-13 pointer-coarse:pr-13">
          {/* No title at its top left (kumo, 2026-11-27): the window says what it is; with another
              Iridium linked or opened at one, the top-left switcher picks this node or a Link node,
              while 本机使用 | 本机 Agent sits as Pills beside the chart switch, there too
              with all of its usage to read.
              When narrow without one, the ranges take the top-left lane opposite the × close key. */}
          {!wide && !switcher ? (
            <>
              <Ranges value={days} onChange={(n) => (capture(), setDays(n), setDay(null))} />
              <span className="flex min-w-0 flex-1 justify-end">{fetching}</span>
            </>
          ) : (
            <>
              {switcher}
              <span className="min-w-0 flex-1" />
              {wide && fetching}
              {wide && (
                <div className="flex items-center gap-4">
                  <Ranges value={days} onChange={(n) => (capture(), setDays(n), setDay(null))} />
                  <Harnesses on={(a) => !hidden.has(a)} onToggle={(a) => (capture(), toggleHarness(a))} onOnly={(a) => (capture(), onlyHarness(a))} />
                </div>
              )}
            </>
          )}
        </header>
      {!wide && (
        <div className={cn("flex min-h-9 shrink-0 flex-wrap items-center gap-x-2 gap-y-1 px-3", !switcher && "-mt-1")}>
          {switcher && (
            <>
              <Ranges value={days} onChange={(n) => (capture(), setDays(n), setDay(null))} />
              <span className="flex min-w-0 flex-1 justify-center">{fetching}</span>
            </>
          )}
          <Harnesses on={(a) => !hidden.has(a)} onToggle={(a) => (capture(), toggleHarness(a))} onOnly={(a) => (capture(), onlyHarness(a))} />
        </div>
      )}
      <div data-pane="" className={cn("win-reach win-foot no-bar relative min-h-0 flex-1 overflow-y-auto pb-4", wide ? "pt-2" : "pt-3")}>
        <div className={cn("flex flex-col", wide ? "gap-5 px-5" : "gap-4 px-3")}>
          {q.isError && <p className={cn("m-0 text-sm text-ink-3", !u && "py-6 text-center")}>{errText(q.error)}</p>}
          {/* Refused with nothing read: the words alone, no blocks waiting for what will not come. */}
          {q.isError && !u ? null : wide ? (
            <>
              {/* With the room (kumo, 2026-11-25): the figures in a column of their own, the chart
                  beside them as tall as they are; under both, who and their models side by side,
                  each with its head. */}
              <section className="grid grid-cols-[13.5rem_minmax(0,1fr)] gap-8" aria-label={t("usage.title")}>
                <div className="flex min-w-0 flex-col">
                  <div className="self-start">{metricPills}</div>
                  {u ? (
                    <div className="g-fade mt-3 flex min-w-0 flex-col">
                      {figure}
                      <div className="mt-1 flex flex-col gap-0.5 text-xs text-ink-3 tabular-nums">
                        {[other, t("usage.turns", { n: sum.turns }), hit && t("usage.hit", { n: hit })].filter(Boolean).map((f) => (
                          <span key={String(f)} className="truncate">{f}</span>
                        ))}
                      </div>
                      <Mix sum={sum} column />
                      {/* One line, empty or not, more scrolling sideways: a chip coming moves nothing. */}
                      <div className="no-bar mt-3 flex h-6 items-center gap-1.5 overflow-x-auto text-xs tabular-nums">{chips}</div>
                    </div>
                  ) : (
                    <div aria-hidden className="g-wait mt-3 flex flex-col gap-2">
                      <span className="block h-9 w-28 rounded-md bg-fill" />
                      <span className="block h-2.5 w-24 rounded-full bg-fill" />
                      <span className="block h-2.5 w-20 rounded-full bg-fill" />
                      <span className="mt-2 block h-16 rounded-md bg-fill" />
                    </div>
                  )}
                </div>
                <div className="flex min-w-0 flex-col gap-2">
                  <div className="flex h-7 min-w-0 items-center justify-end gap-2">
                    {scopePills}
                    {viewPills}
                  </div>
                  {chart}
                </div>
              </section>
              <div className="grid grid-cols-2 items-start gap-8 border-t border-edge pt-3">
                <div className="flex min-w-0 flex-col gap-1">
                  <div className="flex min-h-6 items-center justify-between gap-2">
                    {dimPills || <span className="text-[length:calc(11px*var(--s))] leading-4 text-ink-4">{listName}</span>}
                  </div>
                  {list}
                </div>
                <div className="flex min-w-0 flex-col gap-6">
                  {u && active.length > 0 && <ModelTable logins={active} />}
                  {quotaShares}
                </div>
              </div>
            </>
          ) : (
            <>
              <section className="flex flex-col gap-3" aria-label={t("usage.title")}>
                {/* Till the first answer, the page as it will be, in faint blocks of the same size:
                    nothing moves as it comes, the figures fading in over them and the bars rising. */}
                {u ? (
                  <div className="g-fade flex flex-col">
                    <div className="flex items-end justify-between gap-2">
                      {figure}
                      {metricPills}
                    </div>
                    {/* The figures, the chart's switch at their right, under the measure's (the user,
                        2026-11-12: not side by side). On touch devices Pills is h-7 + p-0.5 (32px),
                        so the row needs h-8 and extra top gap to keep the two pills apart. */}
                    <div className="mt-1.5 flex h-6 min-w-0 items-center gap-1.5 text-xs text-ink-3 tabular-nums pointer-coarse:mt-2 pointer-coarse:h-8">
                      <span className="min-w-0 flex-1 truncate leading-6 whitespace-nowrap" title={figures}>{figures}</span>
                      {viewPills}
                    </div>
                    {/* What the page is narrowed to: a line kept for it, empty or not, so a chip coming
                        moves nothing; more than fit scroll sideways, with no bar (the user, 2026-11-12). */}
                    <div className="no-bar -mx-3 mt-1 flex h-6 items-center gap-1.5 overflow-x-auto px-3 text-xs tabular-nums">{chips}</div>
                    {/* Under either measure: switched, the page keeps its height. */}
                    <Mix sum={sum} />
                  </div>
                ) : (
                  <div aria-hidden className="g-wait">
                    <div className="flex h-9 items-center">
                      <span className="block h-7 w-24 rounded-md bg-fill" />
                    </div>
                    <div className="mt-1.5 flex h-6 items-center pointer-coarse:mt-2 pointer-coarse:h-8">
                      <span className="block h-2.5 w-40 rounded-full bg-fill" />
                    </div>
                    <div className="mt-1 h-6" />
                    <div className="mt-2 grid grid-cols-2 gap-x-4 gap-y-0.5">
                      {[0, 1, 2, 3].map((i) => (
                        <span key={i} className="block h-4 rounded-full bg-fill" />
                      ))}
                    </div>
                  </div>
                )}
                <div className="flex flex-col gap-1">
                  {scopePills && <div className="flex min-h-6 items-center justify-end">{scopePills}</div>}
                  {chart}
                </div>
              </section>
              {dimPills && <div className="flex min-h-6 items-center">{dimPills}</div>}
              {list}
              {quotaShares}
            </>
          )}
        </div>
      </div>
    </div>
  );
}

/** The avatar's tap and its hold: a right click, or a touch held still (phones, where a long press
 *  sends no context menu: iOS). The tap after a hold is no tap. */
function useHold(onTap: () => void, onHold: () => void) {
  const timer = useRef(0);
  const at = useRef<{ x: number; y: number } | null>(null);
  const held = useRef(false);
  const hold = () => {
    clearTimeout(timer.current);
    if (held.current) return;
    held.current = true;
    navigator.vibrate?.(10);
    onHold();
  };
  const cancel = () => {
    clearTimeout(timer.current);
    at.current = null;
  };
  useEffect(() => () => clearTimeout(timer.current), []);
  return {
    onPointerDown: (e: PointerEvent) => {
      held.current = false;
      cancel();
      if (e.pointerType === "mouse") return;
      at.current = { x: e.clientX, y: e.clientY };
      timer.current = window.setTimeout(hold, 450);
    },
    onPointerMove: (e: PointerEvent) => {
      if (at.current && Math.hypot(e.clientX - at.current.x, e.clientY - at.current.y) > 8) cancel();
    },
    onPointerUp: cancel,
    onPointerCancel: cancel,
    // A touch's own context menu (Android) is the hold; a mouse's right click is one at once.
    onContextMenu: (e: MouseEvent) => {
      e.preventDefault();
      if (at.current) hold();
      else if (!held.current) onHold();
    },
    onClick: () => {
      if (held.current) held.current = false;
      else onTap();
    },
  };
}

/** Pressed keys: no text selected, no callout over the avatar. */
const PRESS = "touch-manipulation select-none [-webkit-touch-callout:none]";

/** The ranges as words (Glide). */
function Ranges({ value, onChange }: { value: number; onChange: (n: number) => void }) {
  return <Glide label={t("usage.range")} value={value} onChange={onChange} options={RANGES.map((n) => ({ value: n, label: t("usage.days", { n }), name: rangeName(n) }))} />;
}

/** Words to choose one of (the ranges, the scopes), the one chosen in ink on a soft pill that
 *  glides to the next, each as wide as the widest. */
function Glide<T extends string | number>({ label, value, onChange, options }: { label: string; value: T; onChange: (v: T) => void; options: { value: T; label: string; name?: string }[] }) {
  const at = Math.max(0, options.findIndex((o) => o.value === value));
  return (
    <div role="radiogroup" aria-label={label} className="relative -ml-1 grid shrink-0" style={{ gridTemplateColumns: `repeat(${options.length}, minmax(0, 1fr))` }}>
      <span aria-hidden className="absolute inset-y-0 left-0 rounded-full g-picked transition-transform duration-(--dur-3) ease-(--ease-out)" style={{ width: `${100 / options.length}%`, transform: `translateX(${at * 100}%)` }} />
      {options.map((o) => (
        <button
          key={o.value}
          type="button"
          role="radio"
          aria-checked={o.value === value}
          aria-label={o.name}
          onClick={() => onChange(o.value)}
          className={cn("g-press relative h-7 px-2.5 text-xs whitespace-nowrap tabular-nums transition-colors duration-(--dur-2) pointer-coarse:h-9", o.value === value ? "font-medium text-ink" : "text-ink-3 hover:text-ink")}
        >
          {o.label}
        </button>
      ))}
    </div>
  );
}


function BarsIcon() {
  return (
    <svg width="12" height="12" viewBox="0 0 12 12" aria-hidden fill="currentColor">
      <rect x="0.5" y="5.5" width="3" height="6" rx="1" />
      <rect x="4.5" y="1.5" width="3" height="10" rx="1" />
      <rect x="8.5" y="3.5" width="3" height="8" rx="1" />
    </svg>
  );
}

function HeatIcon() {
  return (
    <svg width="12" height="12" viewBox="0 0 12 12" aria-hidden fill="currentColor">
      {[0, 1, 2].flatMap((r) => [0, 1, 2].map((c) => <rect key={`${r}${c}`} x={0.5 + c * 4} y={0.5 + r * 4} width="3" height="3" rx="0.8" opacity={(r + c) % 2 ? 0.45 : 1} />))}
    </svg>
  );
}

/** The harnesses as a row of their bare marks (no box: the user, 2026-11-08), each one pressed in
 *  or out of the whole page, faint and grey when out. */
function Harnesses({ on, onToggle, onOnly }: { on: (a: Agent) => boolean; onToggle: (a: Agent) => void; onOnly: (a: Agent) => void }) {
  return (
    <div role="group" aria-label={t("usage.harness")} className="-mr-1 flex items-center">
      {AGENTS.map((a) => (
        <HarnessKey key={a} a={a} on={on(a)} onToggle={() => onToggle(a)} onOnly={() => onOnly(a)} />
      ))}
    </div>
  );
}

function HarnessKey({ a, on, onToggle, onOnly }: { a: Agent; on: boolean; onToggle: () => void; onOnly: () => void }) {
  const hold = useHold(onToggle, onOnly);
  return (
    <Tip label={agentName(a)}>
      <button
        type="button"
        aria-pressed={on}
        aria-label={agentName(a)}
        {...hold}
        className={cn(
          "g-press grid size-7 place-items-center rounded-full transition-[opacity,filter,background-color] duration-(--dur-2) hover:g-picked pointer-coarse:size-9",
          PRESS,
          !on && "opacity-30 grayscale hover:opacity-60",
        )}
      >
        <Logo agent={a} size={15} />
      </button>
    </Tip>
  );
}

/** A login's colour as a dot: filled while it is in the chart, a ring of it when out. */
function Dot({ color, on }: { color: string; on: boolean }) {
  return (
    <span
      aria-hidden
      className="block size-2.5 shrink-0 rounded-full transition-[background-color] duration-(--dur-2) ease-(--ease-out)"
      style={{ color, background: on ? color : "transparent", boxShadow: "inset 0 0 0 1.5px currentColor" }}
    />
  );
}

const MIX = [
  { key: "usage.cacheRead", of: (s: Sum) => s.cacheRead, tone: "var(--ink-4)" },
  { key: "usage.cacheWrite", of: (s: Sum) => s.cacheWrite, tone: "var(--ink-3)" },
  { key: "usage.input", of: (s: Sum) => s.input, tone: "var(--ink-2)" },
  { key: "usage.output", of: (s: Sum) => s.output, tone: "var(--ink)" },
] as const;

/** The tokens' four parts, the cache's reads first, each one's figure (no bar of them: the user,
 *  2026-11-12). */
function Mix({ sum, column }: { sum: Sum; column?: boolean }) {
  return (
    <div className={cn("g-fade tabular-nums", column ? "mt-4" : "mt-2")}>
      <div className={cn("grid gap-x-4 text-xs text-ink-3", column ? "grid-cols-1 gap-y-1" : "grid-cols-2 gap-y-0.5")}>
        {MIX.map((p) => (
          <span key={p.key} className="flex min-w-0 items-center gap-1.5">
            <span aria-hidden className="block size-2 shrink-0 rounded-[calc(2px*var(--s))]" style={{ background: p.tone }} />
            <span className="min-w-0 flex-1 truncate">{t(p.key)}</span>
            <span className="text-ink-2">{tokens(p.of(sum))}</span>
          </span>
        ))}
      </div>
    </div>
  );
}

/** A round step for the scale's line under the highest bar: 1, 2 or 5 times a power of ten. */
function niceUnder(max: number) {
  const p = 10 ** Math.floor(Math.log10(max));
  return [5, 2, 1].map((k) => k * p).find((v) => v <= max * 0.92) ?? p / 2;
}

/** A bar a day, stacked by login from one baseline in the list's order (the most at the
 *  bottom), each part in its login's colour; the scale is the highest day of those shown, so
 *  taking someone out or putting them back, every part glides to its new height. One quiet line
 *  marks a round figure. Pressed, a day is chosen (pressed again, the range); its tip has the day's
 *  total and each one's. week: each day's weekday under it, else the range's ends. */
type StacksProps = { days: string[]; perDay: Map<string, Map<string, Sum>>; order: string[]; colors: Map<string, string>; on: (id: string) => boolean; name: (id: string) => string; sel: string | null; onSel: (d: string | null) => void; week: boolean; m: Measure; h: number; wide?: boolean };

function Stacks({ days, perDay, order, colors, on, name, sel, onSel, week, m, h: chartH, wide, fall }: StacksProps & { fall?: boolean }) {
  const hours = hourly(days[0] ?? "");
  // Drawn first at nothing, the bars rise to their figures (their height's glide); fall: down to
  // nothing again, quicker, as the chart goes (StacksSwap).
  const [risen, setUp] = useState(false);
  useEffect(() => {
    const f = requestAnimationFrame(() => setUp(true));
    return () => cancelAnimationFrame(f);
  }, []);
  // The parts keep one order whatever the measure: moved, they would lose their height's glide.
  // A login's models (their keys have a NUL) after the logins: come or gone, they move none of the
  // others in the page, which would end its glide.
  const stack = useMemo(() => [...order].sort((a, b) => Number(a.includes("\u0000")) - Number(b.includes("\u0000")) || (a < b ? -1 : a > b ? 1 : 0)), [order]);
  const room = chartH - 14; // the scale's label above the highest bar
  const sums = days.map((d) => {
    const all = zero();
    for (const [id, s] of perDay.get(d) ?? []) if (on(id)) add(all, s);
    return all;
  });
  const max = Math.max(...sums.map(m.value));
  const line = max > 0 ? niceUnder(max) : 0;
  const today = days[days.length - 1];
  return (
    <div className="flex flex-col gap-1">
      <div role="group" aria-label={t("usage.chart")} className="relative border-b border-fill-2" style={{ height: chartH }}>
        <div
          aria-hidden
          className={cn("pointer-events-none absolute inset-x-0 border-t border-dashed border-fill-2 transition-[bottom,opacity] duration-(--dur-3) ease-(--ease-out)", (!line || fall) && "opacity-0")}
          style={{ bottom: max ? (line / max) * room : 0 }}
        >
          <span className="absolute right-0 bottom-0.5 text-[length:calc(10px*var(--s))] leading-none text-ink-4 tabular-nums" aria-label={t("usage.scale", { n: m.fmt(line) })}>
            {m.fmt(line)}
          </span>
        </div>
        {/* With the room, the bars leave the scale's figure a lane of its own at the right: over the
            last bar it was hidden. */}
        <div className={cn("relative flex h-full items-end", week ? "gap-1.5" : "gap-0.5", wide && "mr-12")}>
          {days.map((d, i) => {
            const day = perDay.get(d);
            const all = sums[i]!;
            const chosen = sel === d;
            const label = `${dayLabel(d)} · ${t("usage.tokens", { n: tokens(totalOf(all)) })}${all.cost > 0 ? ` · ${dollars(all.cost)}` : ""}`;
            return (
              <Tip key={d} label={<BarTip label={label} day={day} order={order} colors={colors} on={on} name={name} m={m} />}>
                <button
                  type="button"
                  aria-label={label}
                  aria-pressed={chosen}
                  onClick={() => onSel(chosen ? null : d)}
                  className={cn("flex h-full min-w-0 flex-1 items-end justify-center outline-offset-1 transition-opacity duration-(--dur-2)", sel && !chosen ? "opacity-35 hover:opacity-60" : "hover:opacity-85")}
                >
                  <span className={cn("flex w-full flex-col-reverse overflow-hidden rounded-t-[calc(4px*var(--s))]", week ? (wide ? "max-w-16" : "max-w-9") : wide ? "max-w-8" : "max-w-6")}>
                    {(() => {
                      const hs = stack.map((id) => {
                        const x = day?.get(id);
                        return risen && !fall && x && on(id) && max ? (m.value(x) / max) * room : 0;
                      });
                      return stack.map((id, j) => {
                        const h = hs[j]!;
                        // A 1.5px gap (its top border, see-through) between two parts each tall
                        // enough to read as its own: a sliver sits flush on the one under it, the
                        // bar's round top theirs together (the user, 2026-11-12: a gap under a
                        // sliver left it a crooked cap). None over the top part.
                        const next = hs.findIndex((v, i) => i > j && v > 0);
                        const gap = h >= 6 && next >= 0 && hs[next]! >= 6;
                        return <Part key={id} h={h} gap={gap} color={colors.get(id)} fall={fall} />;
                      });
                    })()}
                  </span>
                </button>
              </Tip>
            );
          })}
        </div>
      </div>
      {week ? (
          <div className={cn("flex gap-1.5 text-[length:calc(11px*var(--s))] text-ink-3 tabular-nums", wide && "mr-12")}>
            {days.map((d) => (
              <span key={d} className={cn("min-w-0 flex-1 truncate text-center transition-colors duration-(--dur-2)", (d === sel || (!sel && d === today)) && "font-medium text-ink-2")}>
                {d === today ? t("usage.today") : weekdayOf(d)}
              </span>
            ))}
          </div>
        ) : wide ? (
          // With the room, a day a week (an hour in six) under its bar, counted back from the last.
          <div className="mr-12 flex gap-0.5 text-[length:calc(11px*var(--s))] text-ink-3 tabular-nums">
            {days.map((d, i) => {
              const back = days.length - 1 - i;
              const mark = back % (hours ? 6 : 7) === 0;
              return (
                <span key={d} className={cn("relative h-[16.5px] min-w-0 flex-1", (d === sel || (!sel && d === today)) && "font-medium text-ink-2")}>
                  {mark && <span className="absolute left-1/2 -translate-x-1/2 whitespace-nowrap">{d === today ? (hours ? t("usage.thisHour") : t("usage.today")) : hours ? hourLabel(d) : dayLabel(d, false)}</span>}
                </span>
              );
            })}
          </div>
        ) : (
          <div className="flex justify-between text-[length:calc(11px*var(--s))] text-ink-3 tabular-nums">
            <span>{hours ? hourLabel(days[0]!) : dayLabel(days[0]!, false)}</span>
            <span>{hours ? t("usage.thisHour") : t("usage.today")}</span>
          </div>
        )}
    </div>
  );
}

/** The chart, chosen anew (a range: the bars' count changes, so they cannot glide to their new
 *  heights): one chart at a time in its place (the user, 2026-11-12:
 *  two drawn over each other twitched). The one drawn falls to nothing as it was last drawn, then
 *  the next rises; chosen back while it falls, it rises again where it is. The same chart takes new
 *  figures in place, its bars gliding. */
type SwapProps = StacksProps & { k: string };

/** One part of a bar. A part new to the chart (a model's, as only its login is left in) is drawn
 *  first at nothing and rises to its figure, as the chart's own did. */
function Part({ h, gap, color, fall }: { h: number; gap: boolean; color: string | undefined; fall?: boolean }) {
  // In the frame it comes in, not the next: the login's part goes down from that frame, and the
  // bar dipped between the two (kumo, 2026-11-23: it bounced). Its style at nothing is read
  // first, so the height's glide begins from there.
  const [up, setUp] = useState(false);
  const ref = useRef<HTMLSpanElement>(null);
  useLayoutEffect(() => {
    void ref.current?.offsetHeight;
    setUp(true);
  }, []);
  const at = up ? h : 0;
  return (
    <span
      ref={ref}
      className={cn("block shrink-0 border-t-transparent bg-clip-content transition-[height,border-top-width]", fall ? "duration-(--dur-2) ease-(--ease-out)" : "duration-(--dur-3) ease-(--ease-out)")}
      style={{ height: at > 0 ? Math.max(2, at) : 0, borderTopWidth: gap && up ? 1.5 : 0, borderTopStyle: "solid", background: color, backgroundClip: "content-box" } as CSSProperties}
    />
  );
}
function StacksSwap(p: SwapProps) {
  // The chart drawn (its k), and what it was last drawn with: what falls.
  const [at, setAt] = useState(p.k);
  const [fall, setFall] = useState(false);
  const last = useRef<SwapProps>(p);
  const draw = at === p.k ? p : last.current;
  useLayoutEffect(() => {
    last.current = draw;
  });
  const latest = useRef(p.k);
  latest.current = p.k;
  useLayoutEffect(() => {
    if (at === p.k) {
      setFall(false);
      return;
    }
    if (reduced()) {
      setAt(p.k);
      return;
    }
    setFall(true);
    const t = setTimeout(() => {
      setFall(false);
      setAt(latest.current);
      // Eased out, not in: --ease-in ends straight down, the last third of the fall in one frame.
    }, motion.dur(2) + 20);
    return () => clearTimeout(t);
  }, [p.k, at]);
  return <Stacks key={draw.k} {...draw} fall={fall} />;
}

/** The chart's height, whatever the range or view: another changes no height; with the room, taller. */
const CHART_H = 136;
const CHART_WIDE = 232;

/** A bar's tip: the day's total, then each one's. Drawn only as it opens: 30 bars' lists made with
 *  every draw made a range chosen stutter. */
function BarTip({ label, day, order, colors, on, name, m }: { label: string; day: Map<string, Sum> | undefined; order: string[]; colors: Map<string, string>; on: (id: string) => boolean; name: (id: string) => string; m: Measure }) {
  const parts = order.filter((id) => on(id) && day?.get(id) && m.value(day.get(id)!) > 0);
  return (
    <span className="flex flex-col gap-0.5 tabular-nums">
      <span className="font-medium">{label}</span>
      {parts.length > 1 &&
        parts.slice(0, 6).map((id) => (
          <span key={id} className="flex items-center gap-1.5">
            <Dot color={colors.get(id)!} on />
            <span className="min-w-0 flex-1 truncate">{name(id)}</span>
            <span className="ml-3">{m.fmt(m.value(day!.get(id)!))}</span>
          </span>
        ))}
    </span>
  );
}

/** The heat map: a row a weekday (Monday first), a square an hour, the range's days added up (the
 *  user, 2026-11-10: when, not which day); five shades of one colour by the measure, the one
 *  login's when only one is in. The line over it says what the square under the pointer (or
 *  tapped) holds, else the busiest hour's, with the shades' key. */
function Heat({ u, hidden, on, m, color, h: chartH }: { u: Usage | undefined; hidden: ReadonlySet<Agent>; on: (id: string) => boolean; m: Measure; color: string; h: number }) {
  const [at, setAt] = useState<number | null>(null);
  const cells = useMemo(() => {
    const out = Array.from({ length: 7 * 24 }, zero);
    for (const r of u?.rows ?? []) {
      if (hidden.has(r.agent) || !on(r.terminal)) continue;
      const [wd, h] = r.day.split("T").map(Number) as [number, number];
      if (wd >= 1 && wd <= 7 && h >= 0 && h < 24) add(out[(wd - 1) * 24 + h]!, r);
    }
    return out;
  }, [u, hidden, on]);
  const values = cells.map(m.value);
  const max = Math.max(0, ...values);
  const level = (v: number) => (v <= 0 || !max ? 0 : Math.min(4, Math.max(1, Math.ceil((v / max) * 4))));
  const shade = (k: number) => (k === 0 ? "var(--fill)" : k === 4 ? color : `color-mix(in srgb, ${color} ${[0, 30, 55, 80][k]}%, var(--fill))`);
  // Over a square (or tapped) what it holds, else the busiest hour's.
  const peak = max > 0 ? values.indexOf(max) : null;
  const shown = at ?? peak;
  const c = shown !== null ? cells[shown] : undefined;
  return (
    // As wide as square squares fill the chart's height: its line over them (20px), the row gaps,
    // the weekdays' column.
    <div className="g-fade flex flex-col gap-1" style={{ maxWidth: Math.floor(((chartH - 30 - 18) / 7) * 24 + 23 * 3 + 22) }}>
      {/* The squares stay square (the user, 2026-11-12); the room over them has the hour they say
          and the shades' key, the squares at the bottom on the axis. */}
      <div role="group" aria-label={t("usage.heat")} className={cn("flex flex-col justify-between border-b border-fill-2 pb-1", !u && "g-wait")} style={{ height: chartH }} onPointerLeave={(e) => e.pointerType === "mouse" && setAt(null)}>
        <div className="flex h-5 min-w-0 items-center gap-2 text-[length:calc(11px*var(--s))] text-ink-3 tabular-nums">
          <span className="min-w-0 flex-1 truncate">
            {c && shown !== null ? (
              <>
                {at === null && <span className="text-ink-4">{t("usage.peak")} </span>}
                <span className="text-ink-2">
                  {t("usage.heatCell", { w: weekdayName(Math.floor(shown / 24) + 1), h: shown % 24, h2: (shown % 24) + 1 })}
                  {` · ${m.fmt(m.value(c))}`}
                </span>
                {m === MEASURES.cost ? ` · ${tokens(totalOf(c))}` : c.cost > 0 ? ` · ${dollars(c.cost)}` : ""}
              </>
            ) : (
              t("usage.none")
            )}
          </span>
          <span aria-hidden className="flex shrink-0 items-center gap-0.75 text-ink-4">
            <span className="mr-0.5">{t("usage.less")}</span>
            {[0, 1, 2, 3, 4].map((k) => (
              <span key={k} className="block size-2 rounded-[calc(2px*var(--s))] transition-[background-color] duration-(--dur-3)" style={{ background: shade(k) }} />
            ))}
            <span className="ml-0.5">{t("usage.more")}</span>
          </span>
        </div>
        <div className="grid grid-cols-[1rem_1fr] gap-1.5">
          <div className="grid grid-rows-7 gap-0.75 text-[length:calc(10px*var(--s))] leading-none text-ink-4">
            {[1, 2, 3, 4, 5, 6, 7].map((wd) => (
              <span key={wd} className="flex items-center justify-end">
                {wd % 2 ? weekdayName(wd, true) : ""}
              </span>
            ))}
          </div>
          <div className="grid grid-cols-24 gap-0.75">
            {values.map((v, i) => (
              <button
                key={i}
                type="button"
                tabIndex={-1}
                aria-hidden
                onPointerEnter={(e) => e.pointerType === "mouse" && setAt(i)}
                onClick={() => setAt(at === i ? null : i)}
                className={cn("aspect-square w-full rounded-[calc(3px*var(--s))] transition-[background-color] duration-(--dur-3) ease-(--ease-out)", at === i && "outline-[1.5px] outline-offset-0 outline-ink outline-solid")}
                style={{ background: shade(level(v)) }}
              />
            ))}
          </div>
        </div>
      </div>
      <div className="flex h-[16.5px] justify-between pl-[1.375rem] text-[length:calc(11px*var(--s))] text-ink-3 tabular-nums">
        {[0, 6, 12, 18, 24].map((h) => (
          <span key={h}>{h}</span>
        ))}
      </div>
    </div>
  );
}

/** The chart's place while the first answer comes: as tall as it will be, faint bars of no
 *  figure in it, and the line under it. */
function StacksWaiting({ days, h }: { days: number; h: number }) {
  const week = days === 7;
  const n = days === 1 ? 24 : days;
  return (
    <div aria-hidden className="g-wait flex flex-col gap-1">
      <div className={cn("flex items-end border-b border-fill-2", week ? "gap-1.5" : "gap-0.5")} style={{ height: h }}>
        {Array.from({ length: n }, (_, i) => (
          <span key={i} className="flex h-full min-w-0 flex-1 items-end justify-center">
            <span className={cn("block w-full rounded-t-[calc(4px*var(--s))] bg-fill", week ? "max-w-9" : "max-w-6")} style={{ height: `${18 + ((i * 37) % 45)}%` }} />
          </span>
        ))}
      </div>
      <div className="flex h-[16.5px] items-center">
        <span className="block h-2 w-full rounded-full bg-fill" />
      </div>
    </div>
  );
}

/** A hit rate as a figure, amber under LOW_HIT; a dash with no input. */
function Hit({ s }: { s: Sum }) {
  const h = hitOf(s);
  if (h === undefined) return <span className="text-ink-4">—</span>;
  return <span style={h < LOW_HIT ? { color: "var(--need)" } : undefined}>{hitRate(s)}</span>;
}

/** The figure: another measure is another figure, so it comes again rather than glide. It glides in
 *  here, not in the page: each frame of it draws these few words again and nothing else. Its digits
 *  are all as wide, so it holds still as it runs. */
function Figure({ value, k }: { value: number; k: Metric }) {
  const v = useGlide(value, k);
  const ref = useRef<HTMLDivElement>(null);
  const last = useRef(k);
  useLayoutEffect(() => {
    if (last.current === k) return;
    last.current = k;
    const el = ref.current;
    if (!el || reduced()) return;
    el.animate([{ opacity: 0.15 }, { opacity: 1 }], { duration: motion.dur(2), easing: motion.ease("out") });
  }, [k]);
  return (
    <div ref={ref} className="min-w-0 truncate text-[length:calc(30px*var(--s))] leading-9 font-semibold tracking-tight tabular-nums" aria-live="polite">
      {k === "cost" ? dollars(v) : tokens(Math.round(v))}
    </div>
  );
}

/** A login's part of everyone's, in its colour: slid in from the left, it glides to a new share with
 *  no layout. A row moved in the list would lose a CSS transition; this one is the element's own. */
function ShareBar({ value, whole, color }: { value: number; whole: number; color: string }) {
  const share = whole && value ? Math.max(1, (value / whole) * 100) : 0;
  const ref = useRef<HTMLSpanElement>(null);
  const last = useRef(share);
  useLayoutEffect(() => {
    const el = ref.current;
    const from = last.current;
    last.current = share;
    if (!el || reduced() || from === share) return;
    const a = el.animate([{ transform: `translateX(${from - 100}%)` }, { transform: `translateX(${share - 100}%)` }], { duration: motion.dur(3), easing: motion.ease("out") });
    return () => a.cancel();
  }, [share]);
  return (
    <span className="mt-1.5 block h-1 w-full overflow-hidden rounded-full bg-fill" aria-hidden>
      <span ref={ref} className="block h-full rounded-full" style={{ transform: `translateX(${share - 100}%)`, background: color }} />
    </span>
  );
}

/** A login: its avatar, its name, the other measure and the measure, its part of everyone's in its
 *  colour. The row pressed takes it out of the chart or puts it back; right-clicked or held, it is
 *  the only one in (the user, 2026-11-12: as before its models folded open under it); out, the whole row faint and grey. Its models
 *  float out of its avatar, in a panel over the page (no row grows). */
function rowMeasures(sum: Sum, metric: Metric): [string, string] {
  const cost = sum.cost > 0 ? dollars(sum.cost) : "";
  if (metric === "cost") return [cost || "—", tokens(totalOf(sum))];
  if (metric === "net") return [tokens(netOf(sum)), cost || (sum.cacheRead > 0 ? t("usage.cacheShort", { n: tokens(sum.cacheRead) }) : "")];
  return [tokens(totalOf(sum)), cost];
}

function SumRow({ x, row, name, mark, color, whole, on, many, metric, peek, onPeek, onToggle, onOnly }: { x: LoginSum; row: string; name: string; mark: (size: number) => ReactNode; color: string; whole: number; on: boolean; many: boolean; metric: Metric; peek: boolean; onPeek: (o: boolean) => void; onToggle: () => void; onOnly: () => void }) {
  const [main, second] = rowMeasures(x.sum, metric);
  const hold = useHold(onToggle, onOnly);
  const text = (
    // Out of the chart, the whole row fades and loses its colour, avatar and bar too (the user,
    // 2026-11-12: plainly, as at first; no 已移出 badge).
    <span className={cn("flex min-w-0 flex-1 flex-col py-0.5 transition-[opacity,filter] duration-(--dur-2)", !on && OUT)}>
      <span className="flex w-full items-baseline gap-2">
        <span className="min-w-0 flex-1 truncate text-sm font-medium">{name}</span>
        {second && <span className="shrink-0 text-xs text-ink-3 tabular-nums">{second}</span>}
        <span className="shrink-0 text-sm font-semibold tabular-nums">{main}</span>
      </span>
      <ShareBar value={MEASURES[metric].value(x.sum)} whole={whole} color={color} />
    </span>
  );
  return (
    <div data-row={row} className="-mx-1.5 flex min-w-0 items-center gap-1 rounded-md px-1.5 transition-colors duration-(--dur-2) hover:g-picked">
      <Models open={peek} onOpen={onPeek} x={x} name={name} mark={<span className={cn("grid transition-[opacity,filter] duration-(--dur-2)", !on && OUT)}>{mark(26)}</span>} small={mark(20)} />
      {many ? (
        <button type="button" aria-pressed={on} aria-label={name} {...hold} className={cn("g-press flex min-w-0 flex-1 items-center py-1.5 pl-1.5 text-left outline-offset-1", PRESS)}>
          {text}
        </button>
      ) : (
        <div className="flex min-w-0 flex-1 items-center py-1.5 pl-1.5">
          {text}
        </div>
      )}
    </div>
  );
}

function LoginRow({ u, ...p }: Omit<Parameters<typeof SumRow>[0], "row" | "name" | "mark"> & { u: Usage | undefined }) {
  const w = who(u, p.x.id);
  return (
    <div className="g-fade">
      <SumRow {...p} row={p.x.id} name={w.name} mark={(size) => w.mark(size, p.color)} />
    </div>
  );
}

type ChannelActs = { toggle: (id: string) => void; only: (id: string) => void; peek: (id: string, open: boolean) => void };

/** A channel's row in ChannelList: drawn again only as what it says changes, not as the list scrolls. */
const ChannelRow = memo(function ChannelRow({ acts, ...p }: Omit<Parameters<typeof SumRow>[0], "row" | "mark" | "onPeek" | "onToggle" | "onOnly"> & { acts: RefObject<ChannelActs> }) {
  const id = p.x.id;
  const mark = (size: number) => (
    <span className="grid shrink-0 place-items-center rounded-face g-disc" style={{ width: size, height: size, color: p.color }} aria-hidden>
      <Hash size={Math.round(size * 0.52)} strokeWidth={2} />
    </span>
  );
  return <SumRow {...p} row={`ch:${id}`} mark={mark} onPeek={(o) => acts.current.peek(id, o)} onToggle={() => acts.current.toggle(id)} onOnly={() => acts.current.only(id)} />;
});

/** The channels, the most first: hundreds in a month, so only the rows in the page's view are drawn
 *  (virtual.ts), with the one that has the focus and the one whose models are open. */
function ChannelList({ xs, label, color, whole, on, metric, onToggle, onOnly }: { xs: LoginSum[]; label: (id: string) => string; color: (id: string) => string; whole: number; on: (id: string) => boolean; metric: Metric; onToggle: (id: string) => void; onOnly: (id: string) => void }) {
  const list = useRef<HTMLDivElement>(null);
  const { box, view } = useViewport(list);
  const [rowHeight, observeRow] = useRowHeight(50);
  const [peek, setPeek] = useState<string | null>(null);
  const [focused, setFocused] = useState<string | null>(null);
  // It scrolls with the page: the pane it is in is the page's.
  const place = useCallback((el: HTMLDivElement | null) => {
    list.current = el;
    box.current = el?.closest<HTMLDivElement>("[data-pane]") ?? null;
  }, [box]);
  const acts = useRef<ChannelActs>(null!);
  acts.current = { toggle: onToggle, only: onOnly, peek: (id, open) => setPeek(open ? id : (c) => (c === id ? null : c)) };
  const kept = [peek, focused].map((id) => xs.findIndex((x) => x.id === id)).filter((i) => i >= 0);
  const { indices } = virtualRows(xs.length, Math.floor(view.top / rowHeight), Math.ceil((view.top + view.height) / rowHeight), kept);
  return (
    <div
      ref={place}
      role="list"
      className="g-fade relative"
      style={{ height: xs.length * rowHeight }}
      onBlur={() => setFocused(null)}
    >
      {indices.map((i, n) => {
        const x = xs[i]!;
        return (
          <div key={x.id} ref={n === 0 ? observeRow : undefined} role="listitem" aria-setsize={xs.length} aria-posinset={i + 1} className="absolute inset-x-0" style={{ top: i * rowHeight }} onFocus={() => setFocused(x.id)}>
            <ChannelRow x={x} name={label(x.id)} color={color(x.id)} whole={whole} on={on(x.id)} many={xs.length > 1} metric={metric} peek={peek === x.id} acts={acts} />
          </div>
        );
      })}
    </div>
  );
}

/** A set with id in it or out of it, the other way from before. */
const flip = (set: ReadonlySet<string>, id: string) => {
  const n = new Set(set);
  if (!n.delete(id)) n.add(id);
  return n;
};

/** A group of sources' head (usagevia.ts): Iridium's face, or the app's (a computer's, another
 *  Iridium's linked: PeerFace; home, the linked one looked at, in Iridium's place),
 *  its name, how many under it, their sum; pressed, they fold or open under it; right-clicked or
 *  held, they alone are in the chart. */
function GroupHead({ group: { id, xs }, u, home, name, metric, whole, color, on, open, onOpen, onOnly }: { group: { id: string; xs: LoginSum[] }; u: Usage | undefined; home?: NodeInfo; name: string; metric: Metric; whole: number; color?: string; on: boolean; open: boolean; onOpen: () => void; onOnly: () => void }) {
  const sum = zero();
  for (const x of xs) add(sum, x.sum);
  const w = id === IRIDIUM ? null : u?.terminals[id];
  const [main, second] = rowMeasures(sum, metric);
  const hold = useHold(onOpen, onOnly);
  return (
    <div data-row={`g:${id}`} className="g-fade -mx-1.5 flex min-w-0 items-center">
      <button type="button" aria-expanded={open} {...hold} className={cn("g-press flex min-w-0 flex-1 items-center gap-2.5 rounded-md px-1.5 py-1.5 text-left outline-offset-1 hover:g-picked", PRESS)}>
        <span className={cn("grid transition-[opacity,filter] duration-(--dur-2)", !on && OUT)}>{id === IRIDIUM ? home ? <PeerFace src={home.face} size={26} id={home.id} name={name} /> : <ServerFace size={26} /> : w?.type === "iridium" ? <PeerFace src={w.avatar} size={26} id={id} name={name} /> : <Avatar src={w?.avatar} name={name} size={26} pattern={usagePattern(id, w ?? undefined)} />}</span>
        <span className={cn("flex min-w-0 flex-1 flex-col transition-[opacity,filter] duration-(--dur-2)", !on && OUT)}>
          <span className="flex w-full items-baseline gap-2">
            <span className="flex min-w-0 flex-1 items-center gap-1">
              <span className="truncate text-sm font-medium">{name}</span>
              <span className="shrink-0 text-xs text-ink-4 tabular-nums">{xs.length}</span>
              <ChevronRight size={13} className={cn("shrink-0 self-center text-ink-4 transition-transform duration-(--dur-2)", open && "rotate-90")} />
            </span>
            <span className="shrink-0 text-xs text-ink-3 tabular-nums">{second}</span>
            <span className="shrink-0 text-sm font-semibold tabular-nums">{main}</span>
          </span>
          {color && <ShareBar value={MEASURES[metric].value(sum)} whole={whole} color={color} />}
        </span>
      </button>
    </div>
  );
}

/** A login out of the chart: faint and grey. */
const OUT = "opacity-35 grayscale";

/** A login's or channel's avatar, and its models in a panel floating out of it: opens on pointer
 *  hover on desktop and on tap, click, or keyboard activation on every device (WCAG 2.1.1, 1.4.13);
 *  each model's hit rate, tokens and cost, with the row's summary over them. */
/** top: what goes over it all (a computer's quota). */
function Models({ open, onOpen, x, name, mark, small, top }: { open: boolean; onOpen: (o: boolean) => void; x: LoginSum; name: string; mark: ReactNode; small: ReactNode; top?: ReactNode }) {
  const phone = useMedia(PHONE);
  const hit = hitRate(x.sum);
  const cost = x.sum.cost > 0 ? dollars(x.sum.cost) : "";
  return (
    <Popover.Root open={open} onOpenChange={onOpen}>
      <Popover.Trigger
        openOnHover
        delay={120}
        closeDelay={120}
        render={<button type="button" />}
        aria-label={t("usage.modelsOf", { name })}
        className="g-press grid size-8 shrink-0 place-items-center rounded-face outline-offset-1 transition-transform duration-(--dur-2) ease-(--ease-out) hover:scale-110 data-[popup-open]:scale-110 pointer-coarse:size-9"
      >
        {mark}
      </Popover.Trigger>
      <PopSurface side={phone ? "bottom" : "right"} align="start" sideOffset={8} className="w-[min(calc(320px*var(--s)),calc(100vw-16px))] p-3">
        {top}
        <div className="flex min-w-0 items-center gap-2 pb-2">
          {small}
          <span className="min-w-0 flex-1 truncate text-sm font-medium">{name}</span>
          <span className="shrink-0 text-xs text-ink-3 tabular-nums">{[hit && t("usage.hitShort", { n: hit }), tokens(totalOf(x.sum)), cost].filter(Boolean).join(" · ")}</span>
        </div>
        <div className="grid grid-cols-[0.875rem_minmax(0,1fr)_auto_auto_auto] items-center gap-x-2.5 gap-y-1 text-xs tabular-nums">
          <span />
          <span className="text-[length:calc(11px*var(--s))] text-ink-4">{t("usage.model")}</span>
          <span className="text-right text-[length:calc(11px*var(--s))] text-ink-4">{t("usage.colHit")}</span>
          <span className="text-right text-[length:calc(11px*var(--s))] text-ink-4">{t("usage.tokensMetric")}</span>
          <span className="text-right text-[length:calc(11px*var(--s))] text-ink-4">{t("usage.cost")}</span>
          {x.models.map((md) => (
            <ModelLine key={md.key} md={md} />
          ))}
        </div>
      </PopSurface>
    </Popover.Root>
  );
}

function ModelLine({ md }: { md: ModelSum }) {
  return (
    <div className="contents">
      {md.cli ? (
        <span className="relative inline-grid size-3.25 place-items-center">
          <Logo agent={md.agent} size={13} />
          {/* Counted from a CLI run in a web terminal: a terminal at the logo's corner. */}
          <span className="cli-mark" role="img" aria-label={t("usage.cli")}>
            <TerminalIcon size={8} strokeWidth={2.5} />
          </span>
        </span>
      ) : (
        <Logo agent={md.agent} size={13} />
      )}
      <span className="min-w-0 truncate text-ink-2" title={md.model}>
        {prettyModel(md.model, md.agent)}
      </span>
      <span className="text-right text-ink-3">
        <Hit s={md.sum} />
      </span>
      <span className="text-right text-ink-3">{tokens(totalOf(md.sum))}</span>
      <span className="text-right text-ink-2">{md.sum.cost > 0 ? dollars(md.sum.cost) : "—"}</span>
    </div>
  );
}

/** The models of the logins in the chart, the most first by cost, then tokens, one line a model
 *  (its key as the list's: one model under two routes is one line); the logins' own popovers say
 *  each one's. Beside the list with the room (kumo, 2026-11-25). */
export function ModelTable({ logins }: { logins: LoginSum[] }) {
  const all = new Map<string, ModelSum>();
  for (const x of logins)
    for (const md of x.models) {
      const m = all.get(md.key) ?? { key: md.key, agent: md.agent, model: md.model, sum: zero(), cli: md.cli };
      all.set(md.key, m);
      add(m.sum, md.sum);
    }
  const rows = withCLIUnder([...all.values()].filter((m) => totalOf(m.sum) > 0).sort((a, b) => b.sum.cost - a.sum.cost || totalOf(b.sum) - totalOf(a.sum)));
  return (
    <section aria-label={t("usage.model")} className="g-fade grid grid-cols-[0.875rem_minmax(0,1fr)_auto_auto_auto] items-center gap-x-3 gap-y-2 text-xs tabular-nums">
      {/* Its head on the list's head's line (as tall as its 来源 / 电脑 switch), the model's name first under it. */}
      <span className="col-span-2 text-[length:calc(11px*var(--s))] leading-6 pointer-coarse:leading-8 text-ink-4">{t("usage.model")}</span>
      <span className="text-right text-[length:calc(11px*var(--s))] leading-6 pointer-coarse:leading-8 text-ink-4">{t("usage.colHit")}</span>
      <span className="text-right text-[length:calc(11px*var(--s))] leading-6 pointer-coarse:leading-8 text-ink-4">{t("usage.tokensMetric")}</span>
      <span className="text-right text-[length:calc(11px*var(--s))] leading-6 pointer-coarse:leading-8 text-ink-4">{t("usage.cost")}</span>
      {rows.map((md) => (
        <ModelLine key={md.key} md={md} />
      ))}
    </section>
  );
}
