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

/** Each place's (agent at a computer) last read asked for: when, and whether its answer is out. */
const places = new Map<string, { at: number; out: boolean; slow: boolean }>();
const placeSubs = new Set<() => void>();
const told = () => placeSubs.forEach((f) => f());
const placeKey = (agent: Agent, machine = "") => `${agent}\u0000${machine}`;
/** A read asked for again within this is not asked: the server's own limit too (docs/api.md). */
export const REFRESH_EVERY = 60_000;
/** Out longer than this, a read says so (a quick one shows nothing). */
const SLOW = 400;

/** agent's quota at machine ("" this computer) read now (POST internal/quota/refresh, kumo,
 *  2026-12-04: the bars were as old as the last process there), its answer the ["quota"] query's:
 *  as its bars are pointed at, pressed or opened. One out at a time a place, none again within a
 *  minute of the last; a failed one leaves the last read as it was. */
export function refreshQuota(agent: Agent, machine = "", now = Date.now()) {
  const k = placeKey(agent, machine);
  const p = places.get(k);
  if (p && (p.out || now - p.at < REFRESH_EVERY)) return;
  const at = { at: now, out: true, slow: false };
  places.set(k, at);
  told();
  const slow = setTimeout(() => at.out && ((at.slow = true), told()), SLOW);
  void api
    .quotaRefresh(agent, machine)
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

/** refreshQuota for each of agents at machine. */
export const refreshAt = (machine: string, agents: readonly Agent[]) => agents.forEach((a) => refreshQuota(a, machine));

/** Whether agent's quota at machine is being read for a while now (refreshQuota): its read time
 *  says 读取中 meanwhile. */
export function useReading(agent: Agent, machine = ""): boolean {
  return useSyncExternalStore(
    (f) => (placeSubs.add(f), () => placeSubs.delete(f)),
    () => !!places.get(placeKey(agent, machine))?.slow,
  );
}

/** The agents whose quota may be read at a computer: those on there (its ExecAgents) that report a
 *  quota (AgentInfo.quota), and any read there before (dsh's balance). */
export function quotaAgents(there: readonly { agent: string; off?: boolean }[], infos: readonly AgentInfo[] | undefined, q: Quota | undefined, machine = ""): Agent[] {
  const on = there.filter((x) => !x.off).map((x) => x.agent as Agent);
  const read = quotaAt(q, machine).map((x) => x.agent);
  return AGENTS.filter((a) => read.includes(a) || (on.includes(a) && !!infos?.find((i) => i.agent === a)?.quota));
}

/** A computer's quota read again (refreshQuota, each agent of quotaAgents): its card's key pointed
 *  at or pressed, the card or the usage opened for it. A guest's: nothing. */
export function useRefreshAt(machine: string, there: readonly { agent: string; off?: boolean }[] | undefined) {
  const full = useManages();
  const infos = useAgents().data ?? undefined;
  const q = useQuota();
  return () => full && refreshAt(machine, quotaAgents(there ?? [], infos, q, machine));
}

/** Forgets what was asked (tests). */
export const forgetRefreshes = () => places.clear();

/** The accounts read at machine ("" this computer) with something to show, in the agents' order
 *  (AGENTS), the newest read of one agent's accounts first. */
export const quotaAt = (q: Quota | undefined, machine = ""): AgentQuota[] =>
  (q?.agents ?? [])
    // One with a balance alone (dsh) has no windows at all: none, not null.
    .map((a) => (a.windows ? a : { ...a, windows: [] }))
    .filter((a) => (a.machine ?? "") === machine && (a.windows.length > 0 || (a.balance?.length ?? 0) > 0)).sort((a, b) => AGENTS.indexOf(a.agent) - AGENTS.indexOf(b.agent) || b.at - a.at);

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
