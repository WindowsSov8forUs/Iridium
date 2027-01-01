// What a new agent of a kind may be started with where it would run (its models, the one it
// runs when given none, its efforts, dsh's presets): for the invite menu (channel/pick.tsx) and
// a session whose agent has not said its models yet (meters.tsx ModelKey). They pop at once
// (kumo, 2026-11-15: not looked up as the menu opens): kept in this browser for the next visit,
// and the server answers with what it kept.
import { type Query, type QueryClient } from "@tanstack/react-query";
import { useQuery } from "../api/query";
import { useSyncExternalStore, type ReactElement } from "react";
import { apiOf, catalogScope, serverOf } from "../api/client";
import type { Agent, AgentChoices, Model } from "../api/types.gen";
import { agentName } from "../ui";

/** Who asks: one who sees that channel (a guest's way to them); none: one who may ask of any.
 *  node, login: of another Iridium's agent, the login node shares here (a kind or a role): asked
 *  of that Iridium (docs/link.md "会话接口"), whatever kind it is drawn as. */
export type At = { channel?: string; node?: string; login?: string };
/** The agent asked: the shared login for another Iridium's. */
const askOf = (agent: Agent, at: At) => (at.node ? ((at.login ?? agent) as Agent) : agent);
/** Asked by no channel. */
export const HERE: At = {};

// 2: no model called "default" in them (the user, 2026-11-16). 3: no more than KEPT of them, the
// latest asked (kumo, 2026-12-18: one per channel and kind, a pi's 64 KB, had filled the
// browser's 5 MB, and nothing else it keeps was written any more: a chat read was unread again
// as the page was loaded again); the 2s let go.
const PREFIX = "ir:choices3:";
const ORDER = "ir:choices3";
const KEPT = 12;
const keyOf = (agent: Agent, at: At) => `${PREFIX}${askOf(agent, at)}::${catalogScope(at.channel)}${at.node ? `::${at.node}/${at.login ?? ""}` : ""}`;
try {
  for (const k of Object.keys(localStorage)) if (k.startsWith("ir:choices2:")) localStorage.removeItem(k);
} catch {}

/** Keeps got as key's, the latest; those past KEPT let go. */
function keepChoices(key: string, got: AgentChoices) {
  try {
    const order = (JSON.parse(localStorage.getItem(ORDER) ?? "[]") as string[]).filter((k) => k !== key);
    order.push(key);
    for (const k of order.splice(0, Math.max(0, order.length - KEPT))) localStorage.removeItem(k);
    localStorage.setItem(ORDER, JSON.stringify(order));
    localStorage.setItem(key, JSON.stringify(got));
  } catch {
    // A full or closed store: asked again next time.
  }
}
/** model's entry among asked's models: by its value, else the id it resolves to; "": the one a
 *  new one given none runs (draftDefault). */
const entryOf = (asked: AgentChoices, model: string) => (model ? (asked.models.find((x) => x.value === model) ?? asked.models.find((x) => x.resolved === model)) : draftDefault(asked).def);

// A deliberate model pick per agent kind (and remote node/login when linked), kept across visits
// so picking e.g. Gemini 4 Neon sticks on the next invite instead of reverting to a catalog default.
const modelKey = (agent: Agent, at: At = HERE) => `ir:model:${askOf(agent, at)}${at.node ? `::${at.node}/${at.login ?? ""}` : ""}`;
const modelListeners = new Set<() => void>();
const subscribeModel = (fn: () => void) => (modelListeners.add(fn), () => void modelListeners.delete(fn));

export function rememberedModel(agent: Agent, at: At = HERE): string {
  try {
    const v = localStorage.getItem(modelKey(agent, at)) || "";
    return knownModel(v) ? v : "";
  } catch {
    return "";
  }
}

export function useRememberedModel(agent: Agent, at: At = HERE): string {
  return useSyncExternalStore(
    subscribeModel,
    () => rememberedModel(agent, at),
    () => "",
  );
}

export function notePickedModel(agent: Agent, at: At, model: string, source?: AgentChoices) {
  const entry = model && source ? (source.models.find((x) => x.value === model) ?? source.models.find((x) => x.resolved === model)) : undefined;
  const id = entry?.value || model;
  try {
    if (knownModel(id)) localStorage.setItem(modelKey(agent, at), id);
    else localStorage.removeItem(modelKey(agent, at));
  } catch {
    // Ignore storage quota / private-mode failures.
  }
  for (const fn of modelListeners) fn();
}

// A deliberate pick follows the resolved model across cards, roles and nodes.
// The agent's reported running level and the role's defaults never write here.
const effortKey = (model: string) => "ir:effort:" + model;
export function rememberedLevel(model: string): string {
  try {
    return knownModel(model) ? localStorage.getItem(effortKey(model)) || "" : "";
  } catch {
    return "";
  }
}

export function pickedEffort(asked: AgentChoices | undefined, model: string): string {
  const m = asked && entryOf(asked, model);
  const level = rememberedLevel(m?.resolved || m?.value || model) || (m && asked.picked?.[m.value]) || "";
  return draftEffort(asked, model, level);
}

export function notePicked(qc: QueryClient, agent: Agent, model: string, level: string, source?: AgentChoices) {
  if (!level) return;
  const entry = source && entryOf(source, model);
  const id = entry?.resolved || entry?.value || model;
  if (knownModel(id)) {
    try {
      localStorage.setItem(effortKey(id), level);
    } catch {
      // The current page's query cache still carries the pick.
    }
  }
  qc.setQueriesData<AgentChoices>({ queryKey: ["agent-choices", agent] }, (old) => {
    const m = old && entryOf(old, id);
    if (!old || !m || !draftEffort(old, m.value, level)) return old;
    return { ...old, picked: { ...old.picked, [m.value]: level } };
  });
}

/** Effort to send for model ("" = the agent's default) given its kind's choices: level when the
 *  model takes it (or choices are not known yet), else "". */
export function draftEffort(asked: AgentChoices | undefined, model: string, level: string): string {
  if (!level) return "";
  if (!asked) return level;
  const m = entryOf(asked, model);
  if (m?.noEffort) return "";
  const levels = m?.efforts?.length ? m.efforts : (asked.efforts ?? []);
  return !levels.length || levels.includes(level) ? level : "";
}

/** Whether m names a model: not a placeholder an agent says while it knows none (pi's
 *  "unknown/unknown"; api.KnownModel). */
export const knownModel = (m?: string) => !!m && m !== "default" && m.split("/").some((p) => p && p !== "unknown");

/** A model's name as shown, never the words an agent gave in its place (Claude Code against
 *  another provider: "Use the default model (currently deepseek-v4)", its model; another sentence,
 *  none), whatever was kept (kumo, 2026-12-08); none: its id, if it names a model. */
export function modelName(m: Model): string {
  const now = /\(currently ([^)]+)\)/.exec(m.name)?.[1]?.trim();
  const name = now ?? (/^use\b/i.test(m.name.trim()) ? "" : m.name.trim());
  return knownModel(name) ? name : knownModel(m.value) ? m.value : "";
}

/** What an agent runs as (satori.SessionName: "Codex GPT-6.3-Astra Low"), its model alone where there
 *  is little room: no harness, no maker, no effort ("6.3-Astra"; "Gemini Helium Xhigh": "Helium";
 *  kumo, 2027-01-02). harness: its harness's name; a name of nothing else stays as it is. */
export function bareModel(runs: string, harness: string, effort = ""): string {
  const ends = effort ? ` ${effort.toLowerCase()}` : /\s(minimal|low|medium|high|xhigh)$/i.exec(runs)?.[0].toLowerCase() ?? "";
  const model = ends && runs.toLowerCase().endsWith(ends) ? runs.slice(0, -ends.length) : runs;
  const own = harness && model.toLowerCase().startsWith(`${harness.toLowerCase()} `) ? model.slice(harness.length + 1) : model;
  return own.replace(/^(claude|gemini|gpt)[\s-]+(?=\S)/i, "");
}

/** asked with every model named as it is shown (modelName). */
const named = (asked: AgentChoices): AgentChoices => ({ ...asked, models: asked.models.map((m) => (modelName(m) === m.name ? m : { ...m, name: modelName(m) })) });

/** What this browser kept of agent's choices at at, from the last time. */
function stored(agent: Agent, at: At): AgentChoices | undefined {
  try {
    const v = localStorage.getItem(keyOf(agent, at));
    return v ? named(JSON.parse(v) as AgentChoices) : undefined;
  } catch {
    return undefined;
  }
}

/** The query of agent's choices at at: answered at once with what was kept here, then fresh.
 *  probe: its fetch asks the agent there when nothing is known (intendChoices alone). */
export const choicesQ = (agent: Agent, at: At, probe = false) => ({
  queryKey: ["agent-choices", askOf(agent, at), catalogScope(at.channel), ...(at.node ? [at.node, at.login ?? ""] : [])],
  queryFn: async ({ client }: { client: QueryClient }) => {
    const got = named(await apiOf(client).agentChoices(askOf(agent, at), { channel: at.channel, node: at.node }, probe));
    // A linked Iridium's, in its settings (at.ts): not kept as this one's.
    if (got.models.length && !serverOf(client)) keepChoices(keyOf(agent, at), got);
    return got;
  },
  initialData: () => stored(agent, at),
  initialDataUpdatedAt: 0,
  // None known yet (kumo, 2026-12-01: the agent is asked for them the first time, which takes a
  // while), or being asked anew (its login changed): asked again at each look till they are.
  staleTime: (q: Query<AgentChoices>) => (q.state.data?.models.length && !q.state.data.refreshing ? 60_000 : 0),
  // Asked anew behind what was kept (otae-c, 2026-12-05: a login changed since has other
  // models): an open menu takes them as they come; each 5 s while a reading fails, and no more
  // a minute after the last answer (the server's asking ends sooner).
  refetchInterval: (q: Query<AgentChoices>) => {
    const s = q.state;
    if (!s.data?.refreshing || Date.now() - s.dataUpdatedAt > 60_000) return false;
    return s.errorUpdatedAt > s.dataUpdatedAt ? 5_000 : 1_000;
  },
});

/** Each kind's choices asked for ahead, as the menu that leads to them opens: what is known, the
 *  agent never started for it. */
export function prefetchChoices(qc: QueryClient, kinds: Agent[], at: At) {
  for (const k of kinds) void qc.prefetchQuery(choicesQ(k, at));
}

const AUTO_PROBE_COOLDOWN_MS = 30_000;
const inFlightIntents = new WeakMap<QueryClient, Map<string, Promise<AgentChoices | undefined>>>();
const autoProbeCooldowns = new WeakMap<QueryClient, Map<string, number>>();
const watchedClients = new WeakSet<QueryClient>();

function keyFromQueryKey(k: readonly unknown[]): string | undefined {
  if (k[0] !== "agent-choices" || typeof k[1] !== "string") return undefined;
  const scope = typeof k[2] === "string" ? k[2] : "";
  const far = k.length > 3 ? `::${String(k[3] ?? "")}/${String(k[4] ?? "")}` : "";
  return `${PREFIX}${k[1]}::${scope}${far}`;
}

function clientCooldowns(qc: QueryClient): Map<string, number> {
  let map = autoProbeCooldowns.get(qc);
  if (!map) {
    map = new Map();
    autoProbeCooldowns.set(qc, map);
  }
  if (!watchedClients.has(qc)) {
    watchedClients.add(qc);
    qc.getQueryCache().subscribe((ev) => {
      if (ev.type !== "removed") return;
      const ck = keyFromQueryKey(ev.query.queryKey);
      if (ck) map!.delete(ck);
    });
  }
  return map;
}

/** Each kind's choices as one is about to be added (kumo, 2026-12-01: the + pointed at or
 *  pressed): those not known, or said under a login or settings changed since (stale; otae-c,
 *  2026-12-05), are asked of the agent, which starts it once (the server: a probe, kept after;
 *  after a failure, not again for a while). A reading under way is let end first. */
export function intendChoices(qc: QueryClient, kinds: Agent[], at: At) {
  let inflight = inFlightIntents.get(qc);
  if (!inflight) {
    inflight = new Map();
    inFlightIntents.set(qc, inflight);
  }
  const cooldowns = clientCooldowns(qc);
  for (const k of kinds) {
    const key = keyOf(k, at);
    if (inflight.has(key)) continue;
    cooldowns.set(key, Date.now());
    const run = (async () => {
      try {
        const q = choicesQ(k, at);
        const read = await qc.fetchQuery(q).catch(() => undefined);
        if (!read?.models.length || (read.stale && !read.refreshing)) {
          const got = named(await apiOf(qc).agentChoices(askOf(k, at), { channel: at.channel, node: at.node }, true));
          if (got.models.length && !serverOf(qc)) keepChoices(key, got);
          await qc.cancelQueries({ queryKey: q.queryKey });
          qc.setQueryData<AgentChoices>(q.queryKey, got);
          return got;
        }
        return read;
      } catch {
        return undefined;
      } finally {
        inflight.delete(key);
      }
    })();
    inflight.set(key, run);
  }
}

/** Auto-probe agent's choices once per cooldown window when an invite card or role picker mounts
 *  with an empty or stale catalog. */
export function autoIntendChoices(qc: QueryClient, agent: Agent, at: At) {
  const key = keyOf(agent, at);
  const cooldowns = clientCooldowns(qc);
  const last = cooldowns.get(key) ?? 0;
  if (Date.now() - last < AUTO_PROBE_COOLDOWN_MS) return;
  intendChoices(qc, [agent], at);
}

/** Drop cached browser choices and cooldowns for agent after CLI install, upgrade or removal. */
export async function forgetAgentChoices(qc: QueryClient, agent: Agent) {
  const prefix = `${PREFIX}${agent}::`;
  if (!serverOf(qc)) try {
    for (const k of Object.keys(localStorage)) {
      if (k.startsWith(prefix)) localStorage.removeItem(k);
    }
    const order = (JSON.parse(localStorage.getItem(ORDER) ?? "[]") as string[]).filter((k) => !k.startsWith(prefix));
    localStorage.setItem(ORDER, JSON.stringify(order));
  } catch {
    // Ignore closed/private localStorage.
  }
  const cooldowns = clientCooldowns(qc);
  for (const ck of [...cooldowns.keys()]) {
    if (ck.startsWith(prefix)) cooldowns.delete(ck);
  }
  await qc.resetQueries({ queryKey: ["agent-choices", agent] });
  await qc.invalidateQueries({ queryKey: ["agent-choices"] });
}

/** Send the model shown on the invite. Prefers a model deliberately picked for this kind (when
 *  present in the catalog), else the catalog default, else the model last run. */
export function draftDefault(asked?: AgentChoices, picked?: string): { def?: Model; send: string } {
  const own = picked && asked ? (asked.models.find((m) => m.value === picked) ?? asked.models.find((m) => m.resolved === picked)) : undefined;
  const def = own ?? asked?.models.find((m) => m.default) ?? (asked?.ran ? asked.models.find((m) => m.value === asked.ran) : undefined);
  return { def, send: def && knownModel(def.value) ? def.value : "" };
}

/** A kind by its name and the model a new one of it will run ("Claude · Opus 5.5"); the name
 *  alone while that is not known. */
export const draftName = (agent: Agent, asked?: AgentChoices, at: At = HERE) => {
  const { def } = draftDefault(asked, rememberedModel(agent, at));
  return def ? `${agentName(agent)} · ${def.name}` : agentName(agent);
};

/** A kind's draftName at at, its choices asked for, given to what it draws (one of a list: each
 *  asks for its own). */
export function DraftNamed({ agent, at, children }: { agent: Agent; at: At; children: (name: string) => ReactElement }) {
  useRememberedModel(agent, at);
  return children(draftName(agent, useQuery(choicesQ(agent, at)).data, at));
}
