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

export type At = { channel?: string; machine?: string };

// 2: no model called "default" in them (the user, 2026-11-16); what was kept before is not read.
const keyOf = (agent: Agent, at: At) => `ir:choices2:${agent}:${at.machine ?? ""}:${at.channel ?? ""}`;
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
 *  once; the server keeps it as the session runs it, each computer's apart (#102). at: where it
 *  runs: the choices asked there (by its machine; "" this one), and its channel's; none: every
 *  place's. */
export function notePicked(qc: QueryClient, agent: Agent, model: string, level: string, at?: At) {
  if (!level) return;
  const there = (key: readonly unknown[]) => !at || key[3] === (at.machine ?? "") || (!!at.channel && key[2] === at.channel);
  qc.setQueriesData<AgentChoices>({ queryKey: ["agent-choices", agent], predicate: (q) => there(q.queryKey) }, (old) => {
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

/** What this browser kept of agent's choices at at, from the last time. */
function stored(agent: Agent, at: At): AgentChoices | undefined {
  try {
    const v = localStorage.getItem(keyOf(agent, at));
    return v ? (JSON.parse(v) as AgentChoices) : undefined;
  } catch {
    return undefined;
  }
}

/** The query of agent's choices at at: answered at once with what was kept here, then fresh.
 *  probe: its fetch asks the agent there when nothing is known (intendChoices alone). */
export const choicesQ = (agent: Agent, at: At, probe = false) => ({
  queryKey: ["agent-choices", agent, at.channel ?? "", at.machine ?? ""],
  queryFn: async () => {
    const got = await api.agentChoices(agent, at, probe);
    try {
      if (got.models.length) localStorage.setItem(keyOf(agent, at), JSON.stringify(got));
    } catch {
      // A full or closed store: asked again next time.
    }
    return got;
  },
  initialData: () => stored(agent, at),
  initialDataUpdatedAt: 0,
  // None known yet (kumo, 2026-12-01: the agent at another computer is asked for them the first
  // time, which takes a while): asked again at each look till they are.
  staleTime: (q: Query<AgentChoices>) => (q.state.data?.models.length ? 60_000 : 0),
});

/** Each kind's choices asked for ahead, as the menu that leads to them opens: what is known, the
 *  agent never started for it. */
export function prefetchChoices(qc: QueryClient, kinds: Agent[], at: At) {
  for (const k of kinds) void qc.prefetchQuery(choicesQ(k, at));
}

/** Each kind's choices where one is about to be added (kumo, 2026-12-01: the + pointed at or
 *  pressed, for the computer it opens on; a computer's key, for that one's): those not known are
 *  asked of the agent there, which starts it there once (the server: a probe, kept after; after a
 *  failure, not again for a while). A reading under way is let end first. */
export function intendChoices(qc: QueryClient, kinds: Agent[], at: At) {
  for (const k of kinds)
    void (async () => {
      const read = await qc.fetchQuery(choicesQ(k, at)).catch(() => undefined);
      if (!read?.models.length) await qc.fetchQuery({ ...choicesQ(k, at, true), staleTime: 0 }).catch(() => undefined);
    })();
}

/** What a new agent of a kind is started with when given no model, from its kind's choices: def,
 *  the model it will run (the agent's own default, else the one its kind last ran there; none:
 *  not known till it starts); send, what is sent for it: "" for the agent's own, which stays the
 *  agent's to resolve. No model is called "default" (the user, 2026-11-16). */
export function draftDefault(asked?: AgentChoices): { def?: Model; send: string } {
  const def = asked?.models.find((m) => m.default) ?? (asked?.ran ? asked.models.find((m) => m.value === asked.ran) : undefined);
  return { def, send: def && !def.default ? def.value : "" };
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
