// A quota window's names: its key, for hiding it in the settings (agent, account, window), and its
// name in the page's language.
import { useSyncExternalStore } from "react";
import { useQuery } from "./api/query";
import { sessionQuotaQ } from "./chats";
import { api, queryClient } from "./api/client";
import type { Agent, AgentInfo, AgentQuota, Quota, QuotaWindow } from "./api/types.gen";
import { useAgents, useHostAccess } from "./data";
import { t } from "./i18n";
import type { Key } from "./i18n/zh";
import { agentName, AGENTS } from "./ui";
import type { UsageScope } from "./usagevia";

/** Each agent's account (GET /v1/internal/quota), asked again each minute while shown, not carried
 *  (kumo, 2026-11-24); one that fails keeps the last, and its read time says how old. */
export const quotaQ = { queryKey: ["quota"], queryFn: () => api.quota(), staleTime: 30_000, refetchInterval: 60_000 } as const;
export const usageQuotaQ = (scope: UsageScope) => {
  const offset = -new Date().getTimezoneOffset() * 60 || 0;
  return { ...quotaQ, queryKey: scope === "used" ? ["quota", "used", offset] : quotaQ.queryKey, queryFn: () => api.quota(scope, offset) };
};
export const useUsageQuota = (scope: UsageScope) => {
  const full = useHostAccess();
  const q = useQuery({ ...usageQuotaQ(scope), enabled: full }).data;
  return full ? q : undefined;
};
const quotaAt = (session?: string, model?: string) => (session ? sessionQuotaQ(session, model) : quotaQ);

/** Read a session's account independently of this node's accounts.
 *  Keep both behind the same permission check, including cached data. */
export const useQuota = (session?: string, model?: string): Quota | undefined => {
  const full = useHostAccess();
  const q = useQuery<AgentQuota | Quota | null, Error, Quota>({
    ...(quotaAt(session, model) as { queryKey: readonly string[]; queryFn: () => Promise<AgentQuota | Quota | null>; select?: (q: AgentQuota | Quota | null) => Quota; staleTime: number }),
    enabled: full,
    refetchInterval: quotaQ.refetchInterval,
  }).data;
  return full ? q : undefined;
};

/** A session's read is independent of this node's and of other nodes'. */
const readKey = (agent: Agent, session?: string, model?: string) => (session ? `session:${session}\u0000${model ?? ""}` : agent);
const reads = new Map<string, { at: number; out: boolean; slow: boolean }>();
const readSubs = new Set<() => void>();
const told = () => readSubs.forEach((f) => f());
/** A read asked for again within this is not asked: the server's own limit too (docs/api.md). */
export const REFRESH_EVERY = 60_000;
/** Out longer than this, a read says so (a quick one shows nothing). */
const SLOW = 400;

/** Pointing at, pressing and opening the bars share one refresh for the
 *  selected account. Keep the last read on failure. */
export function refreshQuota(agent: Agent, session?: string, client = queryClient, model?: string) {
  const key = readKey(agent, session, model);
  const now = Date.now();
  for (const [k, r] of reads) if (!r.out && now - r.at >= REFRESH_EVERY) reads.delete(k);
  if (reads.has(key)) return;
  const at = { at: now, out: true, slow: false };
  reads.set(key, at);
  told();
  const slow = setTimeout(() => at.out && ((at.slow = true), told()), SLOW);
  const { queryKey } = quotaAt(session, model);
  const request = session ? api.sessionQuota(session, true) : api.quotaRefresh(agent);
  void request
    .then(async (q) => {
      // Supersede only a read of the same account, never all session queries.
      await client.cancelQueries({ queryKey, exact: true });
      client.setQueryData(queryKey, q);
      if (!session) void client.invalidateQueries({ queryKey: ["quota", "used"] });
    })
    .catch(() => {})
    .finally(() => {
      clearTimeout(slow);
      at.out = at.slow = false;
      told();
    });
}

/** Whether agent's quota is being read for a while now (refreshQuota): its read time says 读取中
 *  meanwhile. */
export function useReading(agent: Agent, session?: string, model?: string): boolean {
  return useSyncExternalStore(
    (f) => (readSubs.add(f), () => readSubs.delete(f)),
    () => !!reads.get(readKey(agent, session, model))?.slow,
  );
}

/** The agents whose quota may be read: those Iridium's computer has (its ExecAgents) that report
 *  a quota (AgentInfo.quota), and any read before (dsh's balance). */
export function quotaAgents(has: readonly { agent: string }[], infos: readonly AgentInfo[] | undefined, q: Quota | undefined): Agent[] {
  const on = has.map((x) => x.agent as Agent);
  const read = quotaRead(q).map((x) => x.agent);
  return AGENTS.filter((a) => read.includes(a) || (on.includes(a) && !!infos?.find((i) => i.agent === a)?.quota));
}

/** Iridium's quota read again (refreshQuota, each agent of quotaAgents): the usage window opened
 *  on everyone's here (usage.tsx). A guest's: nothing. */
export function useRefreshQuota(has: readonly { agent: string }[] | undefined) {
  const full = useHostAccess();
  const infos = useAgents().data ?? undefined;
  const q = useQuota();
  return () => full && quotaAgents(has ?? [], infos, q).forEach((a) => refreshQuota(a));
}

/** Forgets what was asked (tests). */
export const forgetRefreshes = () => reads.clear();

/** A cached response can cross a reset while the next read is pending. Apply
 *  the same reset as SettleQuota without changing the query cache. */
export function currentWindows(q: AgentQuota, now = Date.now()): QuotaWindow[] {
  const windows = q.windows ?? [];
  if (!windows.some((w) => w.resetsAt && w.resetsAt <= now)) return windows;
  return windows.flatMap((w) => {
    if (!w.resetsAt || w.resetsAt > now) return [w];
    return q.planType || q.plan ? [{ ...w, percent: 0 }] : [];
  });
}

/** The accounts read with something to show, in the agents' order (AGENTS), the newest read of
 *  one agent's accounts first. */
export const quotaRead = (q: Quota | undefined): AgentQuota[] =>
  (q?.agents ?? [])
    .map((a) => ({ ...a, windows: currentWindows(a) }))
    .filter((a) => a.windows.length > 0 || (a.balance?.length ?? 0) > 0)
    .sort((a, b) => AGENTS.indexOf(a.agent) - AGENTS.indexOf(b.agent) || b.at - a.at);

/** Quota rows are separate for every provider on the same login. */
export const quotaAccountKey = (q: Pick<AgentQuota, "agent" | "provider" | "account">) => [q.agent, q.provider ?? "", q.account ?? ""].join(":");
export const quotaKey = (q: Pick<AgentQuota, "agent" | "provider" | "account">, w: QuotaWindow) => [quotaAccountKey(q), w.group, w.model ?? ""].join(":");

const bare = (s: string) => s.toLowerCase().replace(/[^a-z0-9]/g, "");
/** Whether window w is this session's: one of all its models (no model), Claude's Fable window
 *  (always, the user, 2026-11-15), or of the models it uses (one of a window shared by several,
 *  Antigravity's "Claude · GPT-OSS", the user, 2026-11-16). using: what the
 *  session names the model it uses (its id, its pick, its name in the menu); none known, no
 *  model's window. Matched loosely, the model's name holding the window's: "Fable" is
 *  claude-fable-5-1's, "GPT-5.3-Codex-Spark" gpt-5.3-codex-spark's (not gpt-5.3-codex's). */
export function windowFor(w: QuotaWindow, using: (string | undefined)[]): boolean {
  if (!w.model) return true;
  if (bare(w.model) === "fable") return true;
  return w.model.split(" · ").some((name) => {
    const m = bare(name);
    return !!m && using.some((u) => {
      const b = u ? bare(u) : "";
      return !!b && b.includes(m);
    });
  });
}

/** Each window group's name, and its span in hours where its usage is split by tokens (others are all 其他). */
export const QUOTA_GROUPS: Record<string, { label: Key; span?: number }> = {
  session: { label: "quota.session", span: 5 },
  daily: { label: "quota.daily" },
  weekly: { label: "quota.weekly", span: 7 * 24 },
  monthly: { label: "quota.monthly" },
  vibe: { label: "quota.vibe" },
  api: { label: "quota.api" },
};

/** A window's name: the agent's, its span, the models it is for ("Claude 7 天 Fable"); Antigravity's
 *  windows are its models' families' own, by them and the span ("Gemini 5 小时", the user, 2026-11-16). */
export function windowName(agent: Agent, w: QuotaWindow, provider?: string): string {
  const label = QUOTA_GROUPS[w.group]?.label;
  const base = label ? t(label) : w.group;
  if (agent === "agy" && w.model) return `${w.model} ${base}`;
  return `${provider || agentName(agent)} ${base}${w.model ? ` ${w.model}` : ""}`;
}

/** An agent's plan as its quota read says it (Claude, Antigravity), in a word: Max, Pro; none known, "". */
export const planName = (q?: { plan?: string; planType?: string }) => {
  const p = (q?.planType || q?.plan || "").trim();
  return p ? p.charAt(0).toUpperCase() + p.slice(1) : "";
};
