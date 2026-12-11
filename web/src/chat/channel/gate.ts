// A channel's members as the page asks for them (docs/channels.md), apart from what draws them:
// a chat needs them to know whether the one looking is of its people.
import { useQueryClient, type QueryClient } from "@tanstack/react-query";
import { useQuery } from "../../api/query";
import { useEffect, useMemo, useRef, useState } from "react";
import { api } from "../../api/client";
import type { ChannelMembers, Memory, Profile, SessionState } from "../../api/types.gen";
import { hostPersonasQ } from "../../persona";
import { prefetchRoles } from "../../roles";
import { getCarried, onCarried, useCarried } from "../../store";
import { useMe } from "../../data";
import { farAgentRow, userOf, type AgentRow } from "./lib";
import { isFar } from "../../node";
import { agentOfRecord, isAgent, recordOf, who as whoIs } from "../../who";

/** A member's card as the daemon has it (GET members/{who}), the one query of it for whoever
 *  reads it or asks it ahead: who, its ID (an agent's "<node>/agent:<session>", a person's
 *  "<node>/<login>", a bot's). None for a node's user or agent (its ID another node's: who.ts;
 *  docs/node.md "目标"): its card is the node's, drawn from what the channel gave (enabled false;
 *  cardAhead skips it). */
export const cardQ = (who: string) => ({ queryKey: ["card", who], queryFn: () => api.memberCard(who), staleTime: 5_000, retry: false, enabled: !!who && !whoIs(who).node });
/** who's card asked ahead, as cardQ says (not a node's member's). */
export function cardAhead(qc: QueryClient, who: string) {
  const q = cardQ(who);
  if (q.enabled) void qc.prefetchQuery(q);
}

/** The states of these sessions, as carried; drawn again as any of them changes. */
export function useStates(ids: string[]): (SessionState | undefined)[] {
  const [, redraw] = useState(0);
  const key = ids.join(" ");
  useEffect(() => onCarried((k) => k.startsWith("session:") && ids.includes(k.slice(8)) && redraw((n) => n + 1)), [key]);
  return ids.map((id) => getCarried<SessionState>(`session:${id}`));
}

/** A node's channel's agents (its members that are agents: who.ts) and their states as their node
 *  gave them, by where their records are (who.ts recordOf, "<node>/<session>", as chats.ts
 *  nodeStateAhead carries them): rows, each as a row of this one's agents (lib.ts farAgentRow),
 *  its state at the same place in states. None in a channel of this Iridium's. */
export function useFarAgents(id: string, members?: ChannelMembers): { rows: AgentRow[]; recs: string[]; states: (SessionState | undefined)[] } {
  const ms = useMemo(() => (isFar(id) ? (members?.members ?? []).filter((m) => isAgent(m.member)) : []), [id, members]);
  const recs = ms.map(recordOf);
  const states = useStates(recs);
  return { rows: ms.map((m, i) => farAgentRow(m, states[i])), recs, states };
}

/** A channel's members (GET …/members), asked again whenever any channel's members change (the
 *  carried "channels") or sig does (what its agents run as). */
export function useMembers(id: string, sig = "") {
  const seq = useCarried<number>("channels");
  // An app or a login come, gone or renamed (data.ts useApps): the apps and logins among its
  // people are read with its members.
  const terminals = useCarried<number>("terminals");
  const qc = useQueryClient();
  // Those just asked for (by another part of the page, or come with the first screen) are not
  // asked for again as each part that reads them is drawn. On a far channel, keep the exact object
  // reference so WeakMap metadata (farPeopleOf) is not discarded by structural sharing.
  const q = useQuery({ queryKey: ["members", id], queryFn: () => api.members(id), staleTime: 5_000, retry: false, structuralSharing: !isFar(id) });
  const first = useRef(true);
  useEffect(() => {
    if (first.current) return void (first.current = false);
    void qc.invalidateQueries({ queryKey: ["members", id] });
  }, [seq, terminals, sig, id, qc]);
  // Its members' cards asked ahead, its agents' and its people's (and the one looking's, the
  // face of what is said from here): a card pressed open at a face is drawn whole, its intro,
  // background and keys not come a moment after, the card grown (docs/前端设计规范.md "弹窗、页面
  // 打开时就是完整的").
  const data = q.data as ChannelMembers | undefined;
  const self = useMe().data?.id;
  // A node's channel: its members' cards are the node's, none asked here.
  const who = data ? [...(self ? [self] : []), ...(isFar(id) ? [] : data.members.map((m) => (m.session ? m.member : userOf(m.member))))].join(" ") : "";
  useEffect(() => {
    for (const w of who ? new Set(who.split(" ")) : []) cardAhead(qc, w);
  }, [who, qc]);
  return q.data as ChannelMembers | undefined;
}

/** Whether the one looking may speak, answer and change the members: not while the members say it
 *  is not one of the people. Not known yet: it may (the server refuses what it may not). */
export const mayAct = (m?: Pick<ChannelMembers, "joined">) => m?.joined !== false;

/** 编辑资料's profile of a channel (agent: of its agent there, where its record is, who.ts
 *  recordID): an agent's is its card, the one its face opens (["card", "<node>/agent:<session>"]),
 *  had already. */
export const profileQ = (channel: string, agent?: string) => ({
  queryKey: ["profile", channel, agent ?? ""],
  queryFn: () => (agent ? api.memberCard(agentOfRecord(agent)).then((c): Profile => c) : (api.channelProfile(channel) as unknown as Promise<Profile>)),
  retry: false,
});
export const memoryQ = (session: string) => ({ queryKey: ["memory", session], queryFn: (): Promise<Memory[]> => api.memory(session), retry: false });

/** What 编辑资料 draws (edit.tsx EditBody), asked before it is pressed: as the card it is a key of
 *  opens, and as that key is pointed at (prefetch.ts useAhead). session: the agent's, or the
 *  session the channel is. */
export function prefetchEdit(qc: QueryClient, channel: string, session?: string, agent?: boolean) {
  const card = agent && session ? qc.getQueryData<Profile>(cardQ(agentOfRecord(session)).queryKey) : undefined;
  if (card && !qc.getQueryData(profileQ(channel, session).queryKey)) qc.setQueryData(profileQ(channel, session).queryKey, card);
  void qc.prefetchQuery({ ...profileQ(channel, agent ? session : undefined), staleTime: 5_000 });
  if (session) void qc.prefetchQuery({ ...memoryQ(session), staleTime: 5_000 });
  prefetchRoles();
  if (agent) void qc.prefetchQuery(hostPersonasQ);
}
