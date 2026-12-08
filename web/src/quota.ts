// A quota window's names: its key, for hiding it in the settings (agent, account, window), and its
// name in the page's language.
import { useSyncExternalStore } from "react";
import { useQuery } from "./api/query";
import { api, queryClient } from "./api/client";
import type { Agent, AgentInfo, AgentQuota, Quota, QuotaWindow } from "./api/types.gen";
import { useAgents, useManages } from "./data";
import { t } from "./i18n";
import { agentName, AGENTS } from "./ui";

/** Each agent's account (GET /v1/internal/quota), asked again each minute while shown, not carried
 *  (kumo, 2026-11-24); one that fails keeps the last, and its read time says how old. */
export const quotaQ = { queryKey: ["quota"], queryFn: api.quota, staleTime: 30_000, refetchInterval: 60_000 } as const;
/** The accounts' quota: a non-guest's (docs/api.md "身份"); a guest is shown none. */
export const useQuota = () => {
  const full = useManages();
  const q = useQuery({ ...quotaQ, enabled: full }).data;
  return full ? q : undefined;
};

/** Each agent's last read asked for: when, and whether its answer is out. */
const reads = new Map<Agent, { at: number; out: boolean; slow: boolean }>();
const readSubs = new Set<() => void>();
const told = () => readSubs.forEach((f) => f());
/** A read asked for again within this is not asked: the server's own limit too (docs/api.md). */
export const REFRESH_EVERY = 60_000;
/** Out longer than this, a read says so (a quick one shows nothing). */
const SLOW = 400;

/** agent's quota read now (POST internal/quota/refresh, kumo, 2026-12-04: the bars were as old
 *  as its last process), its answer the ["quota"] query's: as its bars are pointed at, pressed or
 *  opened. One out at a time an agent, none again within a minute of the last; a failed one
 *  leaves the last read as it was. */
export function refreshQuota(agent: Agent, now = Date.now()) {
  const p = reads.get(agent);
  if (p && (p.out || now - p.at < REFRESH_EVERY)) return;
  const at = { at: now, out: true, slow: false };
  reads.set(agent, at);
  told();
  const slow = setTimeout(() => at.out && ((at.slow = true), told()), SLOW);
  void api
    .quotaRefresh(agent)
    .then(async (q) => {
      // One asked before this answer was made would come after it with less.
      await queryClient.cancelQueries({ queryKey: quotaQ.queryKey });
      queryClient.setQueryData<Quota>(quotaQ.queryKey, q);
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
export function useReading(agent: Agent): boolean {
  return useSyncExternalStore(
    (f) => (readSubs.add(f), () => readSubs.delete(f)),
    () => !!reads.get(agent)?.slow,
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
  const full = useManages();
  const infos = useAgents().data ?? undefined;
  const q = useQuota();
  return () => full && quotaAgents(has ?? [], infos, q).forEach((a) => refreshQuota(a));
}

/** Forgets what was asked (tests). */
export const forgetRefreshes = () => reads.clear();

/** The accounts read with something to show, in the agents' order (AGENTS), the newest read of
 *  one agent's accounts first. */
export const quotaRead = (q: Quota | undefined): AgentQuota[] =>
  (q?.agents ?? [])
    // One with a balance alone (dsh) has no windows at all: none, not null.
    .map((a) => (a.windows ? a : { ...a, windows: [] }))
    .filter((a) => a.windows.length > 0 || (a.balance?.length ?? 0) > 0)
    .sort((a, b) => AGENTS.indexOf(a.agent) - AGENTS.indexOf(b.agent) || b.at - a.at);

/** A quota window's key, for hiding it in the settings: agent, account, window. */
export const quotaKey = (q: { agent: Agent; account?: string }, w: QuotaWindow) => [q.agent, q.account ?? "", w.group, w.model ?? ""].join(":");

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

/** A window's name: the agent's, its span, the models it is for ("Claude 7 天 Fable"); Antigravity's
 *  windows are its models' families' own, by them and the span ("Gemini 5 小时", the user, 2026-11-16). */
export function windowName(agent: Agent, w: QuotaWindow): string {
  const base = w.group === "session" ? t("quota.session") : w.group === "weekly" ? t("quota.weekly") : w.group;
  if (agent === "agy" && w.model) return `${w.model} ${base}`;
  return `${agentName(agent)} ${base}${w.model ? ` ${w.model}` : ""}`;
}
