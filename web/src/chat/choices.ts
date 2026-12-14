// What a new agent of a kind may be started with where it would run (its models, the one it
// runs when given none, its efforts, dsh's presets): for the invite menu (channel/pick.tsx) and
// a session whose agent has not said its models yet (meters.tsx ModelKey). They pop at once
// (kumo, 2026-11-15: not looked up as the menu opens): kept in this browser for the next visit,
// and the server answers with what it kept.
import { type Query, type QueryClient } from "@tanstack/react-query";
import { useQuery } from "../api/query";
import type { ReactElement } from "react";
import { api } from "../api/client";
import type { Agent, AgentChoices, Model } from "../api/types.gen";
import { agentName } from "../ui";

/** Who asks: one who sees that channel (a guest's way to them); none: one who may ask of any.
 *  node, login: of another Iridium's agent, the login node shares here (a kind or a role): asked
 *  of that Iridium (docs/link.md "会话接口"), whatever kind it is drawn as. */
export type At = { channel?: string; node?: string; login?: string };
/** The agent asked: the shared login for another Iridium's. */
const askOf = (agent: Agent, at: At) => (at.node ? ((at.login ?? "") as Agent) : agent);
/** Asked by no channel. */
export const HERE: At = {};

// 2: no model called "default" in them (the user, 2026-11-16); what was kept before is not read.
const keyOf = (agent: Agent, at: At) => `ir:choices2:${askOf(agent, at)}::${at.channel ?? ""}${at.node ? `::${at.node}/${at.login ?? ""}` : ""}`;
/** model's entry among asked's models: by its value, else the id it resolves to; "": the one a
 *  new one given none runs (draftDefault). */
const entryOf = (asked: AgentChoices, model: string) => (model ? (asked.models.find((x) => x.value === model) ?? asked.models.find((x) => x.resolved === model)) : draftDefault(asked).def);

/** The level last picked for model where asked was asked (AgentChoices.picked: per model, otae,
 *  2026-11-30: Fable set to medium made every later Opus start at medium); "" none, the agent's
 *  own goes. */
export function pickedEffort(asked: AgentChoices | undefined, model: string): string {
  const m = asked && entryOf(asked, model);
  return (m && asked.picked?.[m.value]) || "";
}

/** level picked for agent's model (a session's, one added with it): its kind's choices say it at
 *  once, whoever asked them; the server keeps it as the session runs it. */
export function notePicked(qc: QueryClient, agent: Agent, model: string, level: string) {
  if (!level) return;
  qc.setQueriesData<AgentChoices>({ queryKey: ["agent-choices", agent] }, (old) => {
    const m = old && entryOf(old, model);
    return old && m && old.picked?.[m.value] !== level ? { ...old, picked: { ...old.picked, [m.value]: level } } : old;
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
  queryKey: ["agent-choices", askOf(agent, at), at.channel ?? "", ...(at.node ? [at.node, at.login ?? ""] : [])],
  queryFn: async () => {
    const got = named(await api.agentChoices(askOf(agent, at), { channel: at.channel, node: at.node }, probe));
    try {
      if (got.models.length) localStorage.setItem(keyOf(agent, at), JSON.stringify(got));
    } catch {
      // A full or closed store: asked again next time.
    }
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

/** Each kind's choices as one is about to be added (kumo, 2026-12-01: the + pointed at or
 *  pressed): those not known, or said under a login or settings changed since (stale; otae-c,
 *  2026-12-05), are asked of the agent, which starts it once (the server: a probe, kept after;
 *  after a failure, not again for a while). A reading under way is let end first. */
export function intendChoices(qc: QueryClient, kinds: Agent[], at: At) {
  for (const k of kinds)
    void (async () => {
      const read = await qc.fetchQuery(choicesQ(k, at)).catch(() => undefined);
      if (!read?.models.length || (read.stale && !read.refreshing)) await qc.fetchQuery({ ...choicesQ(k, at, true), staleTime: 0 }).catch(() => undefined);
    })();
}

/** Send the model shown on the invite. A catalog default can differ from the local
 *  configuration the agent uses when no model is supplied. */
export function draftDefault(asked?: AgentChoices): { def?: Model; send: string } {
  const def = asked?.models.find((m) => m.default) ?? (asked?.ran ? asked.models.find((m) => m.value === asked.ran) : undefined);
  return { def, send: def && knownModel(def.value) ? def.value : "" };
}

/** A kind by its name and the model a new one of it will run ("Claude · Opus 5.5"); the name
 *  alone while that is not known. */
export const draftName = (agent: Agent, asked?: AgentChoices) => {
  const { def } = draftDefault(asked);
  return def ? `${agentName(agent)} · ${def.name}` : agentName(agent);
};

/** A kind's draftName at at, its choices asked for, given to what it draws (one of a list: each
 *  asks for its own). */
export function DraftNamed({ agent, at, children }: { agent: Agent; at: At; children: (name: string) => ReactElement }) {
  return children(draftName(agent, useQuery(choicesQ(agent, at)).data));
}
