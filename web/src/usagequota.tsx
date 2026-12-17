// The usage window's 额度 (kumo, 2026-12-08; docs/前端设计规范.md "用量里的额度"): under the 模型
// table, each agent's quota windows, one slim bar each (its logo and name, the percent used), the
// used part split by who used it: the 来源 list's sources in their colours. A window's span (5 小时:
// the last five hours, 7 天: the last seven days; from its reset time back when it has one) is
// read in the usage: that agent's tokens (of the window's models, for one of some models) by
// source, the percent split in those shares; 来源不明 as the list has it. What the list has no
// colour for is 其他. Pure attribution (shares) for tests; the rows for the page (usage.tsx).
import type { Agent, AgentQuota, QuotaWindow, Usage, UsageRow } from "./api/types.gen";
import { t, useLang } from "./i18n";
import { windowNote } from "./chat/meters";
import { QUOTA_GROUPS, quotaKey, windowName } from "./quota";
import { AGENTS, cn, Logo, PeerFace, ServerFace, Tip } from "./ui";

/** The 其他 part's key: turns no source is known for. */
export const OTHER = "\u0002other";

const HOUR = 3_600_000;

/** When a window's span began: its reset time less its length, else now less it; a span of a
 *  group not known, none. */
export function spanStart(w: QuotaWindow, now = Date.now()): number | undefined {
  const span = QUOTA_GROUPS[w.group]?.span;
  if (!span) return undefined;
  return (w.resetsAt && w.resetsAt > now ? w.resetsAt : now) - span * HOUR;
}

/** Node usage and its anonymous share both use the viewer's fixed UTC offset, including across a clock change. */
const bucketStart = (key: string, offset?: number) => {
  const stamp = key.includes("T") ? `${key}:00` : `${key}T00:00`;
  return offset === undefined ? Date.parse(stamp) : Date.parse(stamp + "Z") - offset;
};

const bare = (s: string) => s.toLowerCase().replace(/[^a-z0-9]/g, "");
/** Whether a row's model is the window's: a window of all models, or one whose model (any of
 *  "Claude · GPT") the row's model holds. */
const ofModel = (w: QuotaWindow, model: string, provider?: string) => {
  if (provider) {
    if (!model.startsWith(provider + "/")) return false;
    model = model.slice(provider.length + 1);
  }
  return !w.model || w.model.split(" · ").some((m) => !!bare(m) && bare(model).includes(bare(m)));
};

const rowTokens = (r: UsageRow) => r.input + r.output + r.cacheRead + r.cacheWrite;

/** A window's used percent split by source: [source, percent] in the sources' order (order: the
 *  来源 list's), 其他 last; its parts add up to its percent. u: the hourly usage for a 5 小时 window,
 *  the daily for a 7 天 one (each bucket from its start counted whole). known: a source that has a
 *  name and colour; the rest are 其他. Nothing used in the span: all of it 其他. */
export function shares(agent: Agent, w: QuotaWindow, u: Usage | undefined, known: (id: string) => boolean, order: readonly string[], now = Date.now(), node?: string, provider?: string): [string, number][] {
  const pct = Math.max(0, Math.min(100, w.percent));
  if (pct <= 0) return [];
  const start = spanStart(w, now);
  if (start === undefined || !u) return [[OTHER, pct]];
  // A bucket that began before the span but ends in it counts too: a day or hour is not split.
  const step = u.days[0]?.includes("T") ? HOUR : 24 * HOUR;
  const offset = node === undefined ? undefined : -new Date(now).getTimezoneOffset() * 60_000;
  const by = new Map<string, number>();
  let all = Math.max(0, w.otherTokens ?? 0);
  if (all) by.set(OTHER, all);
  for (const r of u.rows) {
    if (node !== undefined && (r.machine ?? "") !== node) continue;
    if (r.agent !== agent || !ofModel(w, r.model, provider) || bucketStart(r.day, offset) + step <= start) continue;
    const n = rowTokens(r);
    if (n <= 0) continue;
    const id = known(r.terminal) ? r.terminal : OTHER;
    by.set(id, (by.get(id) ?? 0) + n);
    all += n;
  }
  if (all <= 0) return [[OTHER, pct]];
  const rank = (id: string) => (id === OTHER ? Infinity : order.indexOf(id) < 0 ? order.length : order.indexOf(id));
  return [...by].sort((a, b) => rank(a[0]) - rank(b[0]) || b[1] - a[1]).map(([id, n]) => [id, (n / all) * pct]);
}

/** A row's tone at its end: the percent's text, amber from 80%, red from 95% (as the bars elsewhere). */
const toneText = (pct: number) => (pct >= 95 ? "text-err" : pct >= 80 ? "text-need" : "text-ink");

/** One window: its agent's logo and name, the percent used; under it the bar, its used part in
 *  its sources' colours, gliding as they change. */
function ShareRow({ agent, w, label, parts, color, name }: { agent: Agent; w: QuotaWindow; label: string; parts: [string, number][]; color: (id: string) => string; name: (id: string) => string }) {
  const pct = Math.max(0, Math.round(w.percent));
  // When it resets, as the bars' popover says it (otae, 2026-12-09).
  const note = windowNote(w, useLang());
  return (
    <li className="flex flex-col gap-1.5">
      <span className="flex h-4 min-w-0 items-center gap-2 text-xs">
        <Logo agent={agent} size={12} />
        <span className="min-w-0 flex-1 truncate text-ink-2" title={label}>
          {label}
        </span>
        {note && <span className="shrink-0 text-ink-4 tabular-nums">{note}</span>}
        <span className={cn("shrink-0 tabular-nums transition-colors duration-(--dur-2)", toneText(pct))}>{pct}%</span>
      </span>
      <span role="meter" aria-label={label} aria-valuenow={pct} aria-valuemin={0} aria-valuemax={100} className="flex h-1.5 w-full overflow-hidden rounded-full bg-fill">
        {/* Keep separators inside each share so their widths do not add to the total. */}
        {parts.map(([id, p]) => (
          <Tip key={id} label={`${name(id)} · ${Math.round(p)}%`}>
            <span className="block h-full shrink-0 not-first:[clip-path:inset(0_0_0_min(1px,25%))] transition-[width] duration-(--dur-4) ease-(--ease-out)" style={{ width: `${p}%`, background: color(id) }} />
          </Tip>
        ))}
      </span>
    </li>
  );
}

type QuotaNodes = { order: readonly string[]; name: (id: string) => string; avatar: (id: string) => string | undefined };

/** Quota windows for the visible harnesses. The used scope groups them by execution node;
 *  hour and week carry the matching scope's login keys. */
export function UsageQuota({ qs, hour, week, hidden, order, color, name, nodes }: { qs: AgentQuota[]; hour: Usage | undefined; week: Usage | undefined; hidden: ReadonlySet<Agent>; order: readonly string[]; color: (id: string) => string | undefined; name: (id: string) => string; nodes?: QuotaNodes }) {
  useLang();
  const shown = AGENTS.flatMap((a) => (hidden.has(a) ? [] : qs.filter((q) => q.agent === a && q.windows.length > 0)));
  if (!shown.length) return null;
  const known = (id: string) => !!color(id);
  const paint = (id: string) => (id === OTHER ? "var(--ink-4)" : (color(id) ?? "var(--ink-4)"));
  const named = (id: string) => (id === OTHER ? t("usage.other") : name(id));
  const groups = new Map<string, AgentQuota[]>();
  for (const q of shown) {
    const id = q.node ?? "";
    const group = groups.get(id) ?? [];
    group.push(q);
    groups.set(id, group);
  }
  const ids = [...groups.keys()];
  if (nodes) {
    const rank = new Map(nodes.order.map((id, i) => [id, i]));
    rank.set("", -1);
    ids.sort((a, b) => (rank.get(a) ?? rank.size) - (rank.get(b) ?? rank.size) || nodes.name(a).localeCompare(nodes.name(b)) || a.localeCompare(b));
  }
  const now = Date.now();
  const usageFor = (w: QuotaWindow) => {
    const span = QUOTA_GROUPS[w.group]?.span;
    return span && span <= 24 ? hour : week;
  };
  return (
    <section aria-label={t("quota.title")} className="g-fade flex flex-col gap-2">
      <span className="text-[length:calc(11px*var(--s))] leading-6 text-ink-4">{t("quota.title")}</span>
      {ids.map((id) => {
        const title = nodes && (ids.length > 1 || id !== "") ? nodes.name(id) : undefined;
        return (
          <div key={id} role={title ? "group" : undefined} aria-label={title} className="flex flex-col gap-2">
            {title && (
              <span className="flex min-w-0 items-center gap-1.5 text-xs text-ink-3">
                {id ? <PeerFace id={id} src={nodes?.avatar(id)} name={title} size={14} /> : <ServerFace size={14} />}
                <span className="truncate">{title}</span>
              </span>
            )}
            <ul className="m-0 flex list-none flex-col gap-3 p-0">
              {groups.get(id)!.flatMap((q) => q.windows.map((w) => (
                <ShareRow key={`${id}\u0000${quotaKey(q, w)}`} agent={q.agent} w={w} label={windowName(q.agent, w, q.provider)}
                  parts={shares(q.agent, w, usageFor(w), known, order, now, nodes ? id : undefined, q.provider)}
                  color={paint} name={named} />
              )))}
            </ul>
          </div>
        );
      })}
    </section>
  );
}
