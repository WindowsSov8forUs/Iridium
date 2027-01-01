// Cross-node member rights inside a single person card and invite form (kumo #1, #14, #114, #178):
// each linked Iridium where the caller is a Member (Admin+Bash) is edited in place, writing to
// that peer's incoming Link roster for this node while keeping each node autonomous.
import { useEffect, useMemo, useState } from "react";
import { useQueryClient, type QueryClient } from "@tanstack/react-query";
import { api, apiAt, clientAt } from "./api/client";
import { useQuery } from "./api/query";
import type { Agent, AgentInfo, App, Apps, Guilds, MachineAccess, Me, PeerGrant, PendingPeerGrant } from "./api/types.gen";
import { agentsQ, appsQ, farGuildsQ, meQ, settingsQ, useApps, useMe, useSettings } from "./data";
import { shownGroup, type Shown } from "./guest";
import { t } from "./i18n";
import { orderByLink } from "./linkorder";
import { accessQ } from "./machineroster";
import { EMPTY_LINK_DEFAULT, ResetKey, Rights, rowOf, type Row } from "./memberparts";
import { NODE_TYPE } from "./node";
import { isMember, serverAhead } from "./server";
import { errText, toast } from "./toast";
import { agentName, AGENTS, cn, PeerFace, ServerFace } from "./ui";

export type ManageablePeer = {
  id: string;
  name: string;
  avatar?: string;
  online: boolean;
  app: App;
};

function manageablePeersFrom(apps: App[], order?: string[]): ManageablePeer[] {
  const raw = apps.filter((a) => a.type === NODE_TYPE && isMember(a) && !a.inOnly);
  const ordered = orderByLink(raw, order, (a) => a.id).map((a) => ({
    id: a.id,
    name: a.name,
    ...(a.avatar ? { avatar: a.avatar } : {}),
    online: !!a.online,
    app: a,
  }));
  // Online peers first, offline peers second (preserving linkOrder within each group).
  return [...ordered.filter((p) => p.online), ...ordered.filter((p) => !p.online)];
}

/** Linked nodes where the current login has Member (Admin+Bash) rights and can edit Link rosters. */
export function useManageablePeers(): ManageablePeer[] {
  const apps = useApps().data?.apps ?? [];
  const order = useSettings().data?.linkOrder;
  return useMemo(() => manageablePeersFrom(apps, order), [apps, order]);
}

/** Prefetch manageable peers' Link metadata and incoming Link rosters ahead of opening a member card
 *  or invite form (AGENTS.md UI rule: data warm before unfolding, never flashing empty then jumping). */
export function peerMembersAhead(qc: QueryClient): void {
  const me = qc.getQueryData<Me | null>(meQ.queryKey);
  const selfNode = me?.node;
  const apps = qc.getQueryData<Apps | null>(appsQ.queryKey)?.apps ?? [];
  const order = qc.getQueryData<{ linkOrder?: string[] }>(settingsQ.queryKey)?.linkOrder;
  if (!selfNode) return;
  for (const p of manageablePeersFrom(apps, order)) {
    if (!p.online) continue;
    void serverAhead(p.id);
    const peerClient = clientAt(p.id);
    const cached = peerClient.getQueryData<Apps | null>(appsQ.queryKey);
    const prefetchRoster = (peerApps: Apps | null | undefined) => {
      const peerLink = peerApps?.links?.find((l) => l.app === selfNode);
      if (peerLink) void peerClient.prefetchQuery(accessQ(`link:${peerLink.id}`));
    };
    if (cached) {
      prefetchRoster(cached);
    } else {
      void peerClient.fetchQuery(appsQ).then(prefetchRoster, () => {});
    }
  }
}

function peerShownGroups(g: Guilds | undefined): Shown[] {
  const ws = g?.guilds;
  if (!ws) return [];
  return ws
    .filter((w) => w.id !== 0 && !w.node)
    .map((w) => shownGroup({ ...w, root: w.path }));
}

function peerKinds(peer: ManageablePeer, peerAgents?: AgentInfo[] | null): string[] {
  const fromAgents = (peerAgents ?? []).filter((a) => !a.missing).map((a) => a.agent);
  if (fromAgents.length > 0) return fromAgents;
  const offered = peer.app.received?.offered ?? [];
  return offered.length > 0 ? offered : AGENTS;
}

function sortedStrings(list: string[]): string[] {
  return [...list].sort();
}
function sortedNums(list: number[]): number[] {
  return [...list].sort((a, b) => a - b);
}
function rowsEqual(a: Row, b: Row): boolean {
  if (a.admin !== b.admin || a.all !== b.all) return false;
  const ag = a.all ? [] : sortedNums(a.guilds);
  const bg = b.all ? [] : sortedNums(b.guilds);
  if (ag.length !== bg.length || ag.some((v, i) => v !== bg[i])) return false;
  const ah = sortedStrings(a.harness);
  const bh = sortedStrings(b.harness);
  return ah.length === bh.length && ah.every((v, i) => v === bh[i]);
}

function peerSyncErrorText(code?: string): string {
  if (!code) return "";
  if (code === "no_admin") return t("members.peerSyncErr.no_admin");
  if (code === "no_link") return t("members.peerSyncErr.no_link");
  if (code === "inviter_gone") return t("members.peerSyncErr.inviter_gone");
  return code;
}

function peerGrantSummary(g: PeerGrant): string {
  const parts: string[] = [];
  if (g.admin) parts.push(t("members.adminTag"));
  const h = g.harness ?? [];
  if (h.includes("*")) {
    parts.push(`${t("members.all")} Harness`);
  } else if (h.length > 0) {
    parts.push(h.map((k) => agentName(k as Agent)).join("、"));
  }
  if (g.all) {
    parts.push(t("members.allGroups"));
  } else if ((g.guilds?.length ?? 0) > 0) {
    parts.push(t("members.groupCount", { n: g.guilds!.length }));
  }
  if (parts.length === 0) parts.push(t("members.noHarness"));
  return parts.join(" · ");
}

function PendingPeerGrantBanner({ pending, onCancel }: { pending: PendingPeerGrant; onCancel: () => void }) {
  const failed = pending.state === "failed";
  const reason = failed ? peerSyncErrorText(pending.error) : "";
  const summary = peerGrantSummary(pending.grant);
  return (
    <div
      data-pending-peer-grant={pending.node}
      data-pending-state={pending.state}
      className={cn(
        "mt-1.5 flex items-start gap-2 rounded-md px-2 py-1 text-xs",
        failed ? "bg-err/10 text-err" : "bg-need/10 text-need",
      )}
    >
      <span className="min-w-0 flex-1 break-words leading-4">
        {failed ? t("members.peerSyncFailed") : t("members.peerSyncPending")}
        {reason ? ` · ${reason}` : ""}
        {summary ? ` · ${summary}` : ""}
      </span>
      <button
        type="button"
        onClick={onCancel}
        className="g-press shrink-0 rounded px-1.5 py-0.5 text-xs font-medium text-ink-2 hover:g-picked hover:text-ink"
      >
        {failed ? t("members.peerSyncDismiss") : t("members.peerSyncCancel")}
      </button>
    </div>
  );
}

/** One manageable peer's Link roster row for `who` ("<self>/<login>"), edited in place. */
function PeerMemberBlock({ peer, who, selfNode }: { peer: ManageablePeer; who: string; selfNode: string }) {
  const qc = useQueryClient();
  const peerClient = clientAt(peer.id);
  const peerApi = apiAt(peer.id);
  const pending = useApps().data?.pendingPeerGrants?.find((g) => g.who === who && g.node === peer.id);
  const login = who.includes("/") ? who.slice(who.indexOf("/") + 1) : who;

  useEffect(() => {
    if (peer.online) void serverAhead(peer.id);
  }, [peer.id, peer.online]);

  const peerApps = useQuery({ ...appsQ, enabled: peer.online, meta: { inside: true } }, peerClient).data;
  const peerAgents = useQuery({ ...agentsQ, enabled: peer.online, meta: { inside: true } }, peerClient).data;
  const peerGuilds = useQuery({ ...farGuildsQ, enabled: peer.online, meta: { inside: true } }, peerClient).data;

  const peerLink = peerApps?.links?.find((l) => l.app === selfNode);
  const machine = peerLink ? `link:${peerLink.id}` : "";
  const access = useQuery({ ...accessQ(machine), enabled: peer.online && !!machine }, peerClient);

  const [draft, setDraft] = useState<Row | null | undefined>(undefined);
  const own = draft !== undefined ? (draft ?? undefined) : rowOf(access.data?.users?.find((u) => u.who === who));
  const deflt = rowOf(access.data?.users?.find((u) => u.who === `${selfNode}/*`)) ?? EMPTY_LINK_DEFAULT;
  const shown = own ?? deflt;
  const groups = useMemo(() => peerShownGroups(peerGuilds), [peerGuilds]);
  const kinds = useMemo(() => peerKinds(peer, peerAgents), [peer, peerAgents]);

  const cancelPending = () => {
    if (!login) return;
    void api.cancelPeerGrant(peer.id, login).then(
      () => void qc.invalidateQueries({ queryKey: ["apps"] }),
      (e) => toast(t("guest.failed"), { error: true, description: errText(e) }),
    );
  };

  if (!peer.online) {
    return (
      <div data-peer-rights={peer.id} className="mt-2.5 border-t border-edge pt-2.5">
        <div className="flex items-center gap-2 text-xs text-ink-3 opacity-60">
          <PeerFace src={peer.avatar} id={peer.id} name={peer.name} size={18} />
          <span className="truncate font-medium text-ink-2">{peer.name}</span>
          <span className="ml-auto shrink-0">{t("server.offline")}</span>
        </div>
        {pending && <PendingPeerGrantBanner pending={pending} onCancel={cancelPending} />}
      </div>
    );
  }

  if (!machine) {
    if (!pending) return null;
    return (
      <div data-peer-rights={peer.id} className="mt-2.5 border-t border-edge pt-2.5">
        <div className="flex items-center gap-2 text-xs text-ink-3">
          <PeerFace src={peer.avatar} id={peer.id} name={peer.name} size={18} />
          <span className="truncate font-medium text-ink-2">{peer.name}</span>
        </div>
        <PendingPeerGrantBanner pending={pending} onCancel={cancelPending} />
      </div>
    );
  }

  const save = (patch: Partial<Row>) => {
    const next: Row = { ...shown, ...patch };
    setDraft(next);
    const body = {
      admin: next.admin,
      bash: next.admin,
      all: next.all,
      guilds: next.all ? [] : next.guilds,
      harness: next.harness,
    };
    void peerApi
      .setAccess(machine, who, body)
      .then(
        async (saved) => {
          // Update peer cache immediately so clearing draft never flashes back to stale values.
          peerClient.setQueryData<MachineAccess>(accessQ(machine).queryKey, (prev) => {
            if (!prev) return prev;
            const entry = { ...body, ...saved, who };
            const exists = prev.users.some((u) => u.who === who);
            return { ...prev, users: exists ? prev.users.map((u) => (u.who === who ? entry : u)) : [...prev.users, entry] };
          });
          setDraft(undefined);
          if (pending && login) {
            void api.cancelPeerGrant(peer.id, login).then(() => qc.invalidateQueries({ queryKey: ["apps"] }), () => {});
          }
          await peerClient.invalidateQueries({ queryKey: accessQ(machine).queryKey });
        },
        (e) => {
          setDraft(undefined);
          toast(t("guest.failed"), { error: true, description: errText(e) });
        },
      );
  };

  const reset = () => {
    setDraft(null);
    void peerApi.revokeAccess(machine, who).then(
      async () => {
        peerClient.setQueryData<MachineAccess>(accessQ(machine).queryKey, (prev) =>
          prev ? { ...prev, users: prev.users.filter((u) => u.who !== who) } : prev,
        );
        setDraft(undefined);
        if (pending && login) {
          void api.cancelPeerGrant(peer.id, login).then(() => qc.invalidateQueries({ queryKey: ["apps"] }), () => {});
        }
        await peerClient.invalidateQueries({ queryKey: accessQ(machine).queryKey });
      },
      (e) => {
        setDraft(undefined);
        toast(t("guest.failed"), { error: true, description: errText(e) });
      },
    );
  };

  return (
    <div data-peer-rights={peer.id} className="mt-2.5 border-t border-edge pt-2.5">
      <div className="mb-1 flex items-center gap-2">
        <PeerFace src={peer.avatar} id={peer.id} name={peer.name} size={18} />
        <span className="min-w-0 flex-1 truncate text-xs font-medium text-ink">{peer.name}</span>
        {access.data !== undefined && (own ? <ResetKey onClick={reset} /> : <span className="shrink-0 text-[11px] text-ink-3">{t("members.default")}</span>)}
      </div>
      {pending && <PendingPeerGrantBanner pending={pending} onCancel={cancelPending} />}
      {access.data !== undefined && (
        <Rights
          kind="peer"
          row={shown}
          put={save}
          kinds={kinds}
          groups={groups}
          groupIds={groups.map((g) => g.id)}
        />
      )}
    </div>
  );
}

/** Local node label rendered above the local Rights section whenever cross-node peers or pending grants are shown. */
export function LocalNodeHead({ who }: { who?: string } = {}) {
  const peers = useManageablePeers();
  const data = useApps().data;
  const ownName = data?.ownName || t("settings.local");
  const hasOrphan = !!who && (data?.pendingPeerGrants ?? []).some((g) => g.who === who && !peers.some((p) => p.id === g.node));
  if (peers.length === 0 && !hasOrphan) return null;
  return (
    <div data-local-rights-head="" className="mb-1 flex items-center gap-2">
      <ServerFace here size={18} />
      <span className="min-w-0 flex-1 truncate text-xs font-medium text-ink">{ownName}</span>
    </div>
  );
}

/** Orphaned pending/failed peer grant (e.g. caller lost admin permission on that peer after inviting). */
function OrphanPeerGrantBlock({ pending, who }: { pending: PendingPeerGrant; who: string }) {
  const qc = useQueryClient();
  const apps = useApps().data?.apps ?? [];
  const peer = apps.find((a) => a.id === pending.node);
  const name = peer?.name || pending.node;
  const login = who.includes("/") ? who.slice(who.indexOf("/") + 1) : who;
  const cancelPending = () => {
    if (!login) return;
    void api.cancelPeerGrant(pending.node, login).then(
      () => void qc.invalidateQueries({ queryKey: ["apps"] }),
      (e) => toast(t("guest.failed"), { error: true, description: errText(e) }),
    );
  };
  return (
    <div data-peer-rights={pending.node} className="mt-2.5 border-t border-edge pt-2.5">
      <div className="flex items-center gap-2 text-xs text-ink-3">
        <PeerFace src={peer?.avatar} id={pending.node} name={name} size={18} />
        <span className="truncate font-medium text-ink-2">{name}</span>
      </div>
      <PendingPeerGrantBanner pending={pending} onCancel={cancelPending} />
    </div>
  );
}

/** Cross-node rights section rendered inside a local member's card. */
export function PeerMemberRights({ who }: { who: string }) {
  const me = useMe().data;
  const selfNode = me?.node ?? "";
  const peers = useManageablePeers();
  const pendingAll = useApps().data?.pendingPeerGrants ?? [];
  const orphaned = pendingAll.filter((g) => g.who === who && !peers.some((p) => p.id === g.node));

  if (!selfNode || (peers.length === 0 && orphaned.length === 0)) return null;

  return (
    <div data-peer-member-rights="">
      {peers.map((p) => (
        <PeerMemberBlock key={p.id} peer={p} who={who} selfNode={selfNode} />
      ))}
      {orphaned.map((g) => (
        <OrphanPeerGrantBlock key={g.node} pending={g} who={who} />
      ))}
    </div>
  );
}

function rowFromPeerGrant(g: PeerGrant): Row {
  return {
    admin: !!g.admin,
    all: !!g.all,
    guilds: g.guilds ?? [],
    harness: g.harness ?? [],
    shareLink: false,
  };
}

function peerGrantFromRow(node: string, r: Row): PeerGrant {
  return {
    node,
    admin: r.admin,
    bash: r.admin,
    all: r.all,
    guilds: r.all ? [] : r.guilds,
    harness: r.harness,
  };
}

function InvitePeerBlock({ peer, selfNode, grant, onChange }: { peer: ManageablePeer; selfNode: string; grant?: PeerGrant; onChange: (next: PeerGrant | null) => void }) {
  const peerClient = clientAt(peer.id);

  useEffect(() => {
    if (peer.online) void serverAhead(peer.id);
  }, [peer.id, peer.online]);

  const peerApps = useQuery({ ...appsQ, enabled: peer.online, meta: { inside: true } }, peerClient).data;
  const peerAgents = useQuery({ ...agentsQ, enabled: peer.online, meta: { inside: true } }, peerClient).data;
  const peerGuilds = useQuery({ ...farGuildsQ, enabled: peer.online, meta: { inside: true } }, peerClient).data;
  const peerLink = peerApps?.links?.find((l) => l.app === selfNode);
  const machine = peerLink ? `link:${peerLink.id}` : "";
  const access = useQuery({ ...accessQ(machine), enabled: peer.online && !!machine }, peerClient);

  const deflt = rowOf(access.data?.users?.find((u) => u.who === `${selfNode}/*`)) ?? EMPTY_LINK_DEFAULT;
  const shown = grant ? rowFromPeerGrant(grant) : deflt;
  const groups = useMemo(() => peerShownGroups(peerGuilds), [peerGuilds]);
  const kinds = useMemo(() => peerKinds(peer, peerAgents), [peer, peerAgents]);

  if (!peer.online) {
    return (
      <div data-invite-peer={peer.id} className="mt-2.5 border-t border-edge pt-2.5 opacity-60">
        <div className="mb-1 flex items-center gap-2">
          <PeerFace src={peer.avatar} id={peer.id} name={peer.name} size={18} />
          <span className="min-w-0 flex-1 truncate text-xs font-medium text-ink">{peer.name}</span>
          <span className="shrink-0 text-[11px] text-ink-3">{t("server.offline")}</span>
        </div>
        {grant && <Rights kind="peer" row={shown} kinds={kinds} groups={groups} groupIds={groups.map((g) => g.id)} />}
      </div>
    );
  }

  if (!machine) return null;

  return (
    <div data-invite-peer={peer.id} className="mt-2.5 border-t border-edge pt-2.5">
      <div className="mb-1 flex items-center gap-2">
        <PeerFace src={peer.avatar} id={peer.id} name={peer.name} size={18} />
        <span className="min-w-0 flex-1 truncate text-xs font-medium text-ink">{peer.name}</span>
        {access.data !== undefined && (grant ? <ResetKey onClick={() => onChange(null)} /> : <span className="shrink-0 text-[11px] text-ink-3">{t("members.default")}</span>)}
      </div>
      {access.data !== undefined && (
        <Rights
          kind="peer"
          row={shown}
          put={(patch: Partial<Row>) => {
            const next: Row = { ...shown, ...patch };
            onChange(rowsEqual(next, deflt) ? null : peerGrantFromRow(peer.id, next));
          }}
          kinds={kinds}
          groups={groups}
          groupIds={groups.map((g) => g.id)}
        />
      )}
    </div>
  );
}

/** Cross-node pending grant pickers rendered inside NewInvite and InviteDetail. */
export function InvitePeerRights({ peers: value, setPeers }: { peers: PeerGrant[]; setPeers: (next: PeerGrant[]) => void }) {
  const me = useMe().data;
  const selfNode = me?.node ?? "";
  const manageable = useManageablePeers();
  if (!selfNode || manageable.length === 0) return null;

  const update = (node: string, next: PeerGrant | null) => {
    const rest = value.filter((g) => g.node !== node);
    setPeers(next ? [...rest, next] : rest);
  };

  return (
    <div data-invite-peers="">
      {manageable.map((p) => (
        <InvitePeerBlock
          key={p.id}
          peer={p}
          selfNode={selfNode}
          grant={value.find((g) => g.node === p.id)}
          onChange={(next) => update(p.id, next)}
        />
      ))}
    </div>
  );
}
