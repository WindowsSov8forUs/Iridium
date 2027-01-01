// Cross-node member rights inside a single person card and invite form (kumo #1, #14, #114):
// each linked Iridium where the caller is a Member (Admin+Bash) is edited in place, writing to
// that peer's incoming Link roster for this node while keeping each node autonomous.
import { useEffect, useMemo, useState } from "react";
import { ChevronDown } from "lucide-react";
import { apiAt, clientAt } from "./api/client";
import { useQuery } from "./api/query";
import type { AgentInfo, App, Guilds, PeerGrant } from "./api/types.gen";
import { agentsQ, appsQ, farGuildsQ, useApps, useMe, useSettings } from "./data";
import { shownGroup, type Shown } from "./guest";
import { t } from "./i18n";
import { orderByLink } from "./linkorder";
import { accessQ } from "./machineroster";
import { EMPTY_LINK_DEFAULT, ResetKey, Rights, rowOf, type Row } from "./memberparts";
import { NODE_TYPE } from "./node";
import { isMember, serverAhead } from "./server";
import { errText, toast } from "./toast";
import { AGENTS, cn, PeerFace } from "./ui";

export type ManageablePeer = {
  id: string;
  name: string;
  avatar?: string;
  online: boolean;
  app: App;
};

/** Linked nodes where the current login has Member (Admin+Bash) rights and can edit Link rosters. */
export function useManageablePeers(): ManageablePeer[] {
  const apps = useApps().data?.apps ?? [];
  const order = useSettings().data?.linkOrder;
  return useMemo(() => {
    const raw = apps.filter((a) => a.type === NODE_TYPE && isMember(a) && !a.inOnly);
    return orderByLink(raw, order, (a) => a.id).map((a) => ({
      id: a.id,
      name: a.name,
      ...(a.avatar ? { avatar: a.avatar } : {}),
      online: !!a.online,
      app: a,
    }));
  }, [apps, order]);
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

/** One manageable peer's Link roster row for `who` ("<self>/<login>"), edited in place. */
function PeerMemberBlock({ peer, who, selfNode }: { peer: ManageablePeer; who: string; selfNode: string }) {
  const peerClient = clientAt(peer.id);
  const peerApi = apiAt(peer.id);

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

  if (!peer.online) {
    return (
      <div data-peer-rights={peer.id} className="mt-2.5 border-t border-edge pt-2.5 opacity-60">
        <div className="flex items-center gap-2 text-xs text-ink-3">
          <PeerFace src={peer.avatar} id={peer.id} name={peer.name} size={18} />
          <span className="truncate font-medium text-ink-2">{peer.name}</span>
          <span className="ml-auto shrink-0">{t("server.offline")}</span>
        </div>
      </div>
    );
  }

  if (!machine) return null;

  const save = (patch: Partial<Row>) => {
    const next: Row = { ...shown, ...patch };
    setDraft(next);
    void peerApi
      .setAccess(machine, who, {
        admin: next.admin,
        bash: next.admin,
        all: next.all,
        guilds: next.all ? [] : next.guilds,
        harness: next.harness,
      })
      .then(
        () => {
          void peerClient.invalidateQueries({ queryKey: accessQ(machine).queryKey });
          setDraft(undefined);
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
      () => {
        void peerClient.invalidateQueries({ queryKey: accessQ(machine).queryKey });
        setDraft(undefined);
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
        {own ? <ResetKey onClick={reset} /> : <span className="shrink-0 text-[11px] text-ink-3">{t("members.default")}</span>}
      </div>
      <Rights
        kind="peer"
        row={shown}
        {...(access.isSuccess ? { put: save } : {})}
        kinds={kinds}
        groups={groups}
        groupIds={groups.map((g) => g.id)}
      />
    </div>
  );
}

/** Cross-node rights section rendered inside a local member's card. */
export function PeerMemberRights({ who }: { who: string }) {
  const me = useMe().data;
  const selfNode = me?.node ?? "";
  const peers = useManageablePeers();
  const [showMore, setShowMore] = useState(false);

  if (!selfNode || peers.length === 0) return null;

  // Keep up to 2 peers expanded inline; collapse extras behind a compact toggle so cards stay light.
  const primary = peers.length <= 2 || showMore ? peers : peers.slice(0, 2);
  const rest = peers.length > 2 && !showMore ? peers.length - 2 : 0;

  return (
    <div data-peer-member-rights="">
      {primary.map((p) => (
        <PeerMemberBlock key={p.id} peer={p} who={who} selfNode={selfNode} />
      ))}
      {rest > 0 && (
        <button
          type="button"
          onClick={() => setShowMore(true)}
          className="g-press mt-2.5 flex h-7 items-center gap-1 rounded-md px-2 text-xs text-ink-3 hover:g-picked hover:text-ink"
        >
          <ChevronDown size={13} aria-hidden />
          <span>{t("members.moreNodes", { n: rest })}</span>
        </button>
      )}
    </div>
  );
}

function rowFromPeerGrant(g?: PeerGrant): Row {
  if (!g) return EMPTY_LINK_DEFAULT;
  return {
    admin: !!g.admin,
    all: !!g.all,
    guilds: g.guilds ?? [],
    harness: g.harness ?? [],
    shareLink: false,
  };
}

function peerGrantFromRow(node: string, r: Row): PeerGrant | null {
  const guilds = r.all ? [] : r.guilds;
  if (!r.admin && !r.all && guilds.length === 0 && r.harness.length === 0) return null;
  return {
    node,
    admin: r.admin,
    bash: r.admin,
    all: r.all,
    guilds,
    harness: r.harness,
  };
}

function InvitePeerBlock({ peer, grant, onChange }: { peer: ManageablePeer; grant?: PeerGrant; onChange: (next: PeerGrant | null) => void }) {
  const peerClient = clientAt(peer.id);

  useEffect(() => {
    if (peer.online) void serverAhead(peer.id);
  }, [peer.id, peer.online]);

  const peerAgents = useQuery({ ...agentsQ, enabled: peer.online, meta: { inside: true } }, peerClient).data;
  const peerGuilds = useQuery({ ...farGuildsQ, enabled: peer.online, meta: { inside: true } }, peerClient).data;
  const groups = useMemo(() => peerShownGroups(peerGuilds), [peerGuilds]);
  const kinds = useMemo(() => peerKinds(peer, peerAgents), [peer, peerAgents]);
  const row = rowFromPeerGrant(grant);

  return (
    <div data-invite-peer={peer.id} className={cn("mt-2.5 border-t border-edge pt-2.5", !peer.online && "opacity-60")}>
      <div className="mb-1 flex items-center gap-2">
        <PeerFace src={peer.avatar} id={peer.id} name={peer.name} size={18} />
        <span className="min-w-0 flex-1 truncate text-xs font-medium text-ink">{peer.name}</span>
        {!peer.online && <span className="shrink-0 text-[11px] text-ink-3">{t("server.offline")}</span>}
      </div>
      <Rights
        kind="peer"
        row={row}
        {...(peer.online
          ? {
              put: (patch: Partial<Row>) => {
                const next: Row = { ...row, ...patch };
                onChange(peerGrantFromRow(peer.id, next));
              },
            }
          : {})}
        kinds={kinds}
        groups={groups}
        groupIds={groups.map((g) => g.id)}
      />
    </div>
  );
}

/** Cross-node pending grant pickers rendered inside NewInvite and InviteDetail. */
export function InvitePeerRights({ peers: value, setPeers }: { peers: PeerGrant[]; setPeers: (next: PeerGrant[]) => void }) {
  const manageable = useManageablePeers();
  if (manageable.length === 0) return null;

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
          grant={value.find((g) => g.node === p.id)}
          onChange={(next) => update(p.id, next)}
        />
      ))}
    </div>
  );
}
