// A channel's members as the page asks for them (docs/channels.md), apart from what draws them:
// a chat needs them to know whether the one looking is of its people.
import { useQueryClient, type QueryClient } from "@tanstack/react-query";
import { refreshQuery, useQuery } from "../../api/query";
import { useEffect, useMemo, useState } from "react";
import { api, farPeopleOf, setFarPeople } from "../../api/client";
import type { ChannelMembers, MemberPatch, Profile, SessionState, Trigger } from "../../api/types.gen";
import { firstPending } from "../../chats";
import { t } from "../../i18n";
import { hostPersonasQ } from "../../persona";
import { prefetchRoles } from "../../libraries";
import { getCarried, onCarried, useCarried, useItems } from "../../store";
import { errText, toast } from "../../toast";
import { useMe } from "../../data";
import { farAgentRow, userOf, type AgentRow } from "./lib";
import { farNode, isFar } from "../../node";
import { agentOfRecord, isAgent, localSession, noteMounted, oneID, recordID, selfNode, who as whoIs } from "../../who";

type PendingMemberPatch = { seq: number; on?: Trigger[]; approvers?: string[]; until?: number };
const pendingMemberPatches = new Map<string, Map<string, PendingMemberPatch>>();
let memberPatchSeq = 0;

function sameJson(a: unknown, b: unknown): boolean {
  return JSON.stringify(a) === JSON.stringify(b);
}

function applyPendingMembers(channel: string, data: ChannelMembers | undefined): ChannelMembers | undefined {
  if (!data) return data;
  const map = pendingMemberPatches.get(channel);
  if (!map?.size) return data;
  const now = Date.now();
  let changed = false;
  const members = data.members.map((m) => {
    const p = map.get(m.member);
    if (!p) return m;
    const matches =
      (p.on === undefined || sameJson(m.on ?? [], p.on)) &&
      (p.approvers === undefined || sameJson(m.approvers ?? [], p.approvers));
    if (p.until !== undefined && (matches || now > p.until)) {
      map.delete(m.member);
      return m;
    }
    if (matches) return m;
    changed = true;
    return {
      ...m,
      ...(p.on !== undefined ? { on: p.on } : {}),
      ...(p.approvers !== undefined ? { approvers: p.approvers } : {}),
    };
  });
  if (!map.size) pendingMemberPatches.delete(channel);
  if (!changed) return data;
  const next: ChannelMembers = { ...data, members };
  const fp = farPeopleOf(data);
  return fp ? setFarPeople(next, fp) : next;
}

/** Updates a channel agent's wake triggers or approvers at 0ms, cancelling stale in-flight
 *  member refetches and holding a short optimistic overlay across concurrent / far-channel
 *  invalidations so switches never flicker back before the server state settles. */
export function patchChannelMember(qc: QueryClient, channel: string, member: string, patch: Pick<MemberPatch, "on" | "approvers">) {
  const key = ["members", channel] as const;
  const was = qc.getQueryData<ChannelMembers>(key);
  let map = pendingMemberPatches.get(channel);
  if (!map) {
    map = new Map();
    pendingMemberPatches.set(channel, map);
  }
  const prevEntry = map.get(member);
  const seq = ++memberPatchSeq;
  const entry: PendingMemberPatch = {
    seq,
    on: patch.on !== undefined ? patch.on : prevEntry?.on,
    approvers: patch.approvers !== undefined ? patch.approvers : prevEntry?.approvers,
  };
  map.set(member, entry);
  void qc.cancelQueries({ queryKey: key }, { revert: true });
  if (was) qc.setQueryData<ChannelMembers>(key, (old) => applyPendingMembers(channel, old ?? was));
  void api.patchMember(channel, member, patch).then(
    (ms) => {
      if (map!.get(member)?.seq !== seq) return;
      entry.until = Date.now() + 10_000;
      if (!isFar(channel)) qc.setQueryData<ChannelMembers>(key, applyPendingMembers(channel, ms));
      void refreshQuery(qc, key).finally(() => {
        if (map?.get(member)?.seq === seq) entry.until = Date.now() + 2500;
      });
      if (ms.warn?.length) toast(t("on.loop"), { description: ms.warn.join("\n") });
    },
    (e) => {
      if (map!.get(member)?.seq === seq) {
        map!.delete(member);
        if (!map!.size) pendingMemberPatches.delete(channel);
        if (was) qc.setQueryData<ChannelMembers>(key, applyPendingMembers(channel, was));
      }
      toast(t("err.action"), { error: true, description: errText(e) });
    },
  );
}

/** Remote rosters also carry Satori identities. Refresh that merged view after saving. */
export async function saveNickname(qc: QueryClient, channel: string, member: string, nick: string) {
  const ms = await api.patchMember(channel, member, { nick });
  const queryKey = ["members", channel];
  await qc.cancelQueries({ queryKey });
  if (isFar(channel)) {
    await qc.fetchQuery({ queryKey, queryFn: () => api.members(channel), staleTime: 0, structuralSharing: false });
  } else qc.setQueryData(queryKey, applyPendingMembers(channel, ms));
}

/** A member's card as the daemon has it (GET members/{who}), the one query of it for whoever
 *  reads it or asks it ahead: who, its ID (an agent's "<node>/agent:<session>", a person's
 *  "<node>/<login>", a bot's); a bound pair's either login, the one here (who.ts oneID). None for a
 *  node's agent or bot (its ID another node's: who.ts; docs/node.md "目标"): its card is the node's, drawn
 *  from what the channel gave (enabled false; cardAhead skips it). A node's person has one here
 *  (their rights over the Link). */
export const cardQ = (who: string, far = false) => {
  const id = oneID(who);
  const w = whoIs(id);
  return { queryKey: ["card", id], queryFn: () => api.memberCard(id), staleTime: 5_000, retry: false, enabled: !!id && (!w.node || w.kind === "person" || !!localSession(id) || far) };
};
/** who's card asked ahead, as cardQ says (a mounted far agent's locally; a peer channel's via its channel node). */
export function cardAhead(qc: QueryClient, who: string, far = false) {
  const q = cardQ(who, far);
  if (q.enabled) void qc.prefetchQuery(q);
}

/** The states of these sessions, as carried; drawn again as any of them changes, the same array till then. */
export function useStates(ids: string[]): (SessionState | undefined)[] {
  const [, redraw] = useState(0);
  const key = ids.join(" ");
  useEffect(() => onCarried((k) => k.startsWith("session:") && ids.includes(k.slice(8)) && redraw((n) => n + 1)), [key]);
  return useItems(ids.map((id) => getCarried<SessionState>(`session:${id}`)));
}

/** A node's channel's agents (its members that are agents: who.ts) and their states as their node
 *  gave them, by where their records are (who.ts recordOf, "<node>/<session>", as chats.ts
 *  nodeStateAhead carries them): rows, each as a row of this one's agents (lib.ts farAgentRow),
 *  its state at the same place in states. None in a channel of this Iridium's. */
export function useFarAgents(id: string, members?: ChannelMembers): { rows: AgentRow[]; recs: string[]; states: (SessionState | undefined)[] } {
  const chNode = farNode(id);
  const ms = useMemo(() => (chNode ? (members?.members ?? []).filter((m) => isAgent(m.member)) : []), [chNode, members]);
  const recs = useMemo(() => ms.map((m) => recordID(whoIs(m.member).session ?? "", chNode)), [ms, chNode]);
  const states = useStates(recs);
  const rows = useMemo(() => ms.map((m, i) => farAgentRow(m, states[i], chNode)), [ms, states, chNode]);
  return { rows, recs, states };
}

type MemberSeen = { seq?: number; terminals?: number; sig?: string; subs: number };
const memberSeen = /* @__PURE__ */ new WeakMap<QueryClient, Map<string, MemberSeen>>();

function seenOf(qc: QueryClient, id: string): MemberSeen {
  let byId = memberSeen.get(qc);
  if (!byId) memberSeen.set(qc, (byId = new Map()));
  let seen = byId.get(id);
  if (!seen) byId.set(id, (seen = { subs: 0 }));
  return seen;
}

/** A channel's members (GET …/members), asked again whenever any channel's members change (the
 *  carried "channels") or sig does (what its agents run as). */
export function useMembers(id: string, sig = "", enabled = true) {
  const seq = useCarried<number>("channels");
  // An app or a login come, gone or renamed (data.ts useApps): the apps and logins among its
  // people are read with its members.
  const terminals = useCarried<number>("terminals");
  const qc = useQueryClient();
  // Those just asked for (by another part of the page, or come with the first screen) are not
  // asked for again as each part that reads them is drawn. On a far channel, keep the exact object
  // reference so WeakMap metadata (farPeopleOf) is not discarded by structural sharing.
  const q = useQuery({
    queryKey: ["members", id],
    queryFn: async () => {
      const pending = firstPending(id);
      if (pending) {
        await pending;
        const members = qc.getQueryData<ChannelMembers>(["members", id]);
        if (members) return members;
      }
      return api.members(id);
    },
    staleTime: 5_000,
    retry: false,
    structuralSharing: !isFar(id),
    enabled: enabled && !!id,
  });
  useEffect(() => {
    if (!enabled || !id) return;
    const seen = seenOf(qc, id);
    const waking = seen.subs === 0;
    seen.subs++;
    if (waking && qc.isFetching({ queryKey: ["members", id] }) > 0) {
      if (seq !== undefined) seen.seq = seq;
      if (terminals !== undefined) seen.terminals = terminals;
      if (sig !== "") seen.sig = sig;
    }
    return () => {
      seen.subs = Math.max(0, seen.subs - 1);
    };
  }, [id, enabled, qc]);
  useEffect(() => {
    if (!enabled || !id) return;
    const seen = seenOf(qc, id);
    let changed = false;
    if (seq !== undefined) {
      if (seen.seq !== undefined && seen.seq !== seq) changed = true;
      seen.seq = seq;
    }
    if (terminals !== undefined) {
      if (seen.terminals !== undefined && seen.terminals !== terminals) changed = true;
      seen.terminals = terminals;
    }
    if (sig !== "") {
      if (seen.sig !== undefined && seen.sig !== sig) changed = true;
      seen.sig = sig;
    }
    if (changed) void refreshQuery(qc, ["members", id]);
  }, [seq, terminals, sig, id, enabled, qc]);
  // Its members' cards asked ahead, its agents' and its people's (and the one looking's, the
  // face of what is said from here): a card pressed open at a face is drawn whole, its intro,
  // background and keys not come a moment after, the card grown (docs/前端设计规范.md "弹窗、页面
  // 打开时就是完整的").
  const data = applyPendingMembers(id, q.data as ChannelMembers | undefined);
  if (data && !isFar(id)) noteMounted(data.members);
  const self = useMe().data?.id;
  // A node's channel: its members' cards are the node's, none asked here.
  const who = data ? [...(self ? [self] : []), ...(isFar(id) ? [] : data.members.map((m) => (m.session ? m.member : userOf(m.member))))].join(" ") : "";
  useEffect(() => {
    // The local "everyone" entry is not a member card.
    for (const w of who ? new Set(who.split(" ")) : []) {
      if (w !== "*" && w !== selfNode()) cardAhead(qc, w);
    }
  }, [who, qc]);
  return data;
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

/** What 编辑资料 draws (edit.tsx EditBody), asked before it is pressed: as the card it is a key of
 *  opens, and as that key is pointed at (prefetch.ts useAhead). session: the agent's, or the
 *  session the channel is. */
export function prefetchEdit(qc: QueryClient, channel: string, session?: string, agent?: boolean) {
  const card = agent && session ? qc.getQueryData<Profile>(cardQ(agentOfRecord(session)).queryKey) : undefined;
  if (card && !qc.getQueryData(profileQ(channel, session).queryKey)) qc.setQueryData(profileQ(channel, session).queryKey, card);
  void qc.prefetchQuery({ ...profileQ(channel, agent ? session : undefined), staleTime: 5_000 });
  prefetchRoles();
  if (agent) void qc.prefetchQuery(hostPersonasQ);
}
