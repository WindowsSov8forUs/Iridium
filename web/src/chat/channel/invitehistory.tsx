// Recent launch history tab inside the + invite panel (invite.tsx).
import { Menu } from "@base-ui/react/menu";
import { useQueryClient } from "@tanstack/react-query";
import { useQuery } from "../../api/query";
import { ChevronRight, LoaderCircle, X } from "lucide-react";
import { useId, useRef, useState } from "react";
import { api } from "../../api/client";
import type { Agent, App, Apps, KindUse, Login, NewMember } from "../../api/types.gen";
import { useApps, useHostAccess, useMe } from "../../data";
import { t, useLang } from "../../i18n";
import { findCard, recentKindsQ, useChannelAppearances, useChannelTemplates } from "../../libraries";
import { farNode, isFar, nodeIn } from "../../node";
import { NodeBadge, NodeChip } from "../../nodebadge";
import { sharedKinds, farKind } from "../../agentkinds";
import { nodeArg } from "../../places";
import { useCarried } from "../../store";
import { errText, toast } from "../../toast";
import { agentName, ago, Avatar, cn, Logo, MenuPortal, useLongPress, useMinute } from "../../ui";
import { levelName } from "../effort";
import { choicesQ, type At } from "../choices";
import {
  addingAt,
  HISTORY_TAB,
  inviteHistoryScope,
  rememberInviteTab,
  setInviteHistoryScope,
  useInviteDir,
  type InviteHistoryScope,
} from "./adding";
import { farAt, KindConfirm, useAdd, type InviteSubpage, type Wake } from "./invite";
import { PageOf, POPUP, usePages } from "./pages";
import type { Selection } from "./cardchoices";
import type { Draft } from "./pick";

export function kindUseId(u: Pick<KindUse, "node" | "agent" | "model" | "template" | "templateNode" | "appearance" | "appearanceNode">): string {
  return JSON.stringify([u.node ?? "", u.agent, u.model ?? "", u.template ?? "", u.templateNode ?? "", u.appearance ?? "", u.appearanceNode ?? ""]);
}

/** History tab body: recent launch configurations (model + optional template/appearance),
 *  one click to invite directly, right-side buttons to tweak or remove, and a Personal/All scope switch. */
export function HistoryRows({
  id,
  kinds,
  peers,
  logins,
  apps,
  wake,
  setWake,
  done,
}: {
  id: string;
  kinds: Agent[];
  peers: App[];
  logins: Login[];
  apps?: Apps;
  wake: Wake;
  setWake: (w: Wake) => void;
  done?: () => void;
}) {
  useLang();
  const [savedScope, setScope] = useState<InviteHistoryScope>(inviteHistoryScope);
  const via = isFar(id) ? id : undefined;
  const farHost = farNode(id);
  const revision = useCarried<number>("modeluses") ?? 0;
  const full = useHostAccess();
  const me = useMe().data;
  const canGlobal = full;
  const scope: InviteHistoryScope = canGlobal ? savedScope : "me";
  const enabled = via ? full : !!me;
  const { data: rawUses } = useQuery({ ...recentKindsQ(via, revision, scope), enabled });
  const localApps = useApps().data;
  const templates = useChannelTemplates(id);
  const appearances = useChannelAppearances(id);
  const { busy, put } = useAdd(id, wake, done);
  const now = useMinute();
  const qc = useQueryClient();

  const changeScope = (next: InviteHistoryScope) => {
    setScope(next);
    setInviteHistoryScope(next);
  };

  const localHostName = farHost
    ? nodeIn(farHost, localApps?.apps).name
    : apps?.ownName || apps?.apps?.find((a) => a.host)?.name || t("term.local");

  const cardSource = (node?: string) => (farHost ? (node ? `${farHost}/${node}` : farHost) : (node ?? ""));

  type Resolved = {
    key: string;
    use: KindUse;
    far?: { app: App; login: Login };
    at: At;
    hostName: string;
    nodeInfo?: ReturnType<typeof nodeIn>;
    tpl?: ReturnType<typeof findCard<(typeof templates)[number]>>;
    appCard?: ReturnType<typeof findCard<(typeof appearances)[number]>>;
    tplSource: string;
    appSource: string;
  };

  const items: Resolved[] = [];
  for (const u of rawUses ?? []) {
    if (u.hidden || !u.agent) continue;
    let far: { app: App; login: Login } | undefined;
    let at: At;
    let hostName: string;
    let nodeInfo: ReturnType<typeof nodeIn> | undefined;
    if (u.node) {
      const peer = peers.find((a) => a.id === u.node && a.far);
      if (!peer) continue;
      const login = sharedKinds(peer, logins).find((l) => l.id === u.agent);
      if (!login) continue;
      far = { app: peer, login };
      at = farAt(peer.id, login.id, via);
      hostName = peer.name;
      nodeInfo = nodeIn(peer.id, apps?.apps);
    } else {
      if (!kinds.includes(u.agent)) continue;
      at = { channel: id };
      hostName = localHostName;
    }
    const tplSource = u.template ? cardSource(u.templateNode) : "";
    const appSource = u.appearance ? cardSource(u.appearanceNode) : "";
    const tpl = u.template ? findCard(templates, u.template, tplSource) : undefined;
    const appCard = u.appearance ? findCard(appearances, u.appearance, appSource) : undefined;
    // Skip entries whose referenced template/appearance was deleted from the library.
    if (u.template && templates.length > 0 && !tpl) continue;
    if (u.appearance && appearances.length > 0 && !appCard) continue;
    items.push({ key: kindUseId(u), use: u, far, at, hostName, nodeInfo, tpl, appCard, tplSource, appSource });
  }

  const remove = async (u: KindUse) => {
    try {
      await api.deleteKindUse({
        channel: via,
        node: u.node,
        agent: u.agent,
        model: u.model,
        template: u.template,
        templateNode: u.templateNode,
        appearance: u.appearance,
        appearanceNode: u.appearanceNode,
      });
      await qc.invalidateQueries({ queryKey: ["modeluses"] });
    } catch (e) {
      toast(t("err.action"), { error: true, description: errText(e) });
    }
  };

  return (
    <div className="flex min-w-0 flex-col" data-invite-history="">
      <div className="flex min-h-7 items-center justify-between gap-2 px-2.5 py-1 text-xs text-ink-3 select-none">
        <span className="truncate">{t("invite.recentUsed")}</span>
        {canGlobal && (
          <div role="group" aria-label={t("invite.history")} className="inline-flex shrink-0 items-center gap-0.5 rounded-md bg-ink/[0.045] p-0.5">
            {(["me", "all"] as const).map((s) => (
              <button
                key={s}
                type="button"
                aria-pressed={scope === s}
                data-history-scope={s}
                onClick={() => changeScope(s)}
                className={cn(
                  "g-press h-5 cursor-pointer rounded-[5px] px-1.5 text-[11px] font-medium outline-none transition-colors",
                  scope === s ? "bg-picked text-ink shadow-[0_0.5px_1.5px_oklch(0_0_0/0.12),0_0_0_0.5px_oklch(0_0_0/0.06)]" : "text-ink-3 hover:text-ink",
                )}
              >
                {t(s === "me" ? "invite.scopeMe" : "invite.scopeAll")}
              </button>
            ))}
          </div>
        )}
      </div>
      {items.length === 0 ? (
        <div className="px-2.5 py-5 text-center text-xs text-ink-3 select-none">{t("invite.noHistory")}</div>
      ) : (
        <div className="no-bar flex max-h-[min(calc(320px*var(--s)),50vh)] flex-col gap-0.5 overflow-y-auto overscroll-contain">
          {items.map((item) => (
            <HistoryRow
              key={item.key}
              id={id}
              item={item}
              now={now}
              off={busy !== null}
              busy={busy === `hist:${item.key}`}
              put={put}
              onRemove={() => void remove(item.use)}
              wake={wake}
              setWake={setWake}
            />
          ))}
        </div>
      )}
    </div>
  );
}

function HistoryRow({
  id,
  item,
  now,
  off,
  busy,
  put,
  onRemove,
  wake,
  setWake,
}: {
  id: string;
  item: {
    key: string;
    use: KindUse;
    far?: { app: App; login: Login };
    at: At;
    hostName: string;
    nodeInfo?: ReturnType<typeof nodeIn>;
    tpl?: { id: string; name: string; avatar?: string; origin: { source: string; info?: ReturnType<typeof nodeIn> } };
    appCard?: { id: string; name: string; avatar?: string; origin: { source: string; info?: ReturnType<typeof nodeIn> } };
    tplSource: string;
    appSource: string;
  };
  now: number;
  off: boolean;
  busy: boolean;
  put: ReturnType<typeof useAdd>["put"];
  onRemove: () => void;
  wake: Wake;
  setWake: (w: Wake) => void;
}) {
  const { use: u, far, at, hostName, nodeInfo, tpl, appCard, tplSource, appSource } = item;
  const pages = usePages();
  const pageId = useId();
  const rowRef = useRef<HTMLDivElement>(null);
  const [tweakOpen, setTweakOpen] = useState(false);
  const [subpage, setSubpage] = useState<InviteSubpage>("");
  const lp = useLongPress(() => setTweakOpen(true), { suppressTouchClick: true });
  const dir = useInviteDir(id, far?.app.id ?? "");
  const { data: asked } = useQuery({ ...choicesQ(u.agent, at), enabled: !far || !!far.app.far });

  const kind = far ? farKind(far.login) : u.agent;
  const harnessLabel = far && !kind ? far.login.name : agentName(kind || u.agent);
  const matchedModel = u.model ? asked?.models.find((m) => m.value === u.model || m.resolved === u.model) : asked?.models.find((m) => m.default);
  const modelLabel = matchedModel?.name || u.model || harnessLabel;
  const effortText = u.effort ? levelName(u.effort) : "";
  const hasCard = !!(tpl || appCard);
  const title = tpl?.name || appCard?.name || modelLabel;
  const avatarSrc = appCard?.avatar || tpl?.avatar || matchedModel?.avatar || u.avatar;
  const chipNode = nodeInfo ?? appCard?.origin.info ?? tpl?.origin.info;

  const subParts = hasCard
    ? [modelLabel, effortText, u.by].filter(Boolean)
    : [!chipNode ? hostName : "", harnessLabel !== modelLabel ? harnessLabel : "", effortText, u.by].filter(Boolean);

  const buildFolder = () => {
    const prior = addingAt(id);
    return dir?.place ?? (far && prior?.node === far.app.id ? nodeArg(far.app.id, prior.cwd) : undefined);
  };

  const submit = (draft: Draft, cards: Selection) => {
    const folder = buildFolder();
    rememberInviteTab(HISTORY_TAB);
    const body: NewMember = {
      agent: u.agent,
      ...draft,
      ...cards,
      ...(far ? { node: far.app.id } : {}),
      ...(folder ? { cwd: folder } : {}),
    };
    void put(title, `hist:${item.key}`, body);
    setTweakOpen(false);
    pages?.pop();
  };

  const inviteDirect = () => {
    if (off || busy) return;
    submit(
      {
        ...(u.model ? { model: u.model } : {}),
        ...(u.effort ? { effort: u.effort } : {}),
        ...(u.preset ? { preset: u.preset } : {}),
        ...(u.attach ? { attach: u.attach } : {}),
      },
      {
        ...(u.template ? { template: u.template, ...(tplSource ? { templateNode: tplSource } : {}) } : {}),
        ...(u.appearance ? { appearance: u.appearance, ...(appSource ? { appearanceNode: appSource } : {}) } : {}),
      },
    );
  };

  const initialDraft: Draft = {
    ...(u.model ? { model: u.model } : {}),
    ...(u.effort ? { effort: u.effort } : {}),
    ...(u.preset ? { preset: u.preset } : {}),
    ...(u.attach ? { attach: u.attach } : {}),
  };
  const initialCards: Selection = {
    ...(u.template ? { template: u.template, ...(tplSource ? { templateNode: tplSource } : {}) } : {}),
    ...(u.appearance ? { appearance: u.appearance, ...(appSource ? { appearanceNode: appSource } : {}) } : {}),
  };

  const confirmBody = (
    <KindConfirm
      subpage={subpage}
      setSubpage={setSubpage}
      k={u.agent}
      at={at}
      asked={asked}
      remember={!far || !!kind}
      initialDraft={initialDraft}
      initialCards={initialCards}
      add={submit}
      channel={id}
      off={off || busy}
      wake={wake}
      setWake={setWake}
    />
  );

  const face = busy ? (
    <LoaderCircle size={15} className="animate-spin text-ink-3" />
  ) : avatarSrc ? (
    <img src={avatarSrc} alt="" draggable={false} className="size-full object-cover" />
  ) : far && !kind ? (
    <Avatar src={far.login.avatar} name={far.login.name} size={28} />
  ) : (
    <Logo agent={kind || u.agent} size={16} />
  );

  const rowContent = (
    <>
      <span className="relative grid size-7 shrink-0 place-items-center">
        <span className="grid size-full place-items-center overflow-hidden rounded-face bg-paper shadow-[0_0_0_0.5px_var(--edge)]">{face}</span>
        {chipNode && <NodeBadge node={chipNode} size={11} />}
      </span>
      <span className="min-w-0 flex-1">
        <span className="flex min-w-0 items-center gap-1 text-sm font-medium text-ink">
          <span dir="auto" className="truncate">
            {title}
          </span>
          {chipNode && <NodeChip node={chipNode} compact className="max-w-20" />}
        </span>
        <span className="flex min-w-0 items-center gap-1 text-xs text-ink-3">
          {hasCard && (kind || !far) && <Logo agent={kind || u.agent} size={11} />}
          <span dir="auto" className="truncate">
            {subParts.join(" · ")}
          </span>
        </span>
      </span>
      {u.used > 0 && !tweakOpen && (
        <span className="shrink-0 text-[11px] tabular-nums text-ink-4 group-hover/hist:hidden pointer-coarse:hidden">
          {ago(u.used, now, true)}
        </span>
      )}
    </>
  );

  const removeButton = (
    <button
      type="button"
      aria-label={t("invite.removeHistory")}
      title={t("invite.removeHistory")}
      data-history-remove=""
      onClick={(e) => {
        e.stopPropagation();
        onRemove();
      }}
      className="g-press grid size-6 shrink-0 cursor-pointer place-items-center rounded-md text-ink-3 outline-none hover:bg-ink/[0.07] hover:text-ink focus-visible:bg-ink/[0.07] focus-visible:text-ink pointer-coarse:size-8"
    >
      <X size={13} />
    </button>
  );

  if (pages) {
    return (
      <>
        <div
          ref={rowRef}
          data-history-row=""
          className={cn(
            "group/hist relative flex min-h-11 w-full items-center gap-2 rounded-lg px-2 py-1.5 text-left outline-none transition-[transform,background] hover:g-picked-in focus-within:g-picked-in",
            off && "pointer-events-none opacity-40",
          )}
        >
          <button
            type="button"
            disabled={off}
            data-history-invite=""
            onClick={inviteDirect}
            className="flex min-w-0 flex-1 cursor-pointer items-center gap-2 text-left outline-none"
          >
            {rowContent}
          </button>
          <span className="flex shrink-0 items-center gap-0.5">
            <button
              type="button"
              aria-label={t("invite.tweak")}
              title={t("invite.tweak")}
              data-history-tweak=""
              onClick={(e) => {
                e.stopPropagation();
                pages.push({ id: pageId, title });
              }}
              className="g-press grid size-7 shrink-0 cursor-pointer place-items-center rounded-md text-ink-3 outline-none hover:bg-ink/[0.07] hover:text-ink"
            >
              <ChevronRight size={14} />
            </button>
            {removeButton}
          </span>
        </div>
        <PageOf pages={pages} id={pageId} title={title} bare={!!subpage} bounded>
          {confirmBody}
        </PageOf>
      </>
    );
  }

  return (
    <Menu.SubmenuRoot
      open={tweakOpen}
      onOpenChange={(next) => {
        if (!next) setTweakOpen(false);
      }}
    >
      <div
        ref={rowRef}
        data-history-row=""
        className={cn(
          "group/hist relative flex min-h-11 w-full items-center gap-2 rounded-lg px-2 py-1.5 text-left outline-none transition-[transform,background] hover:g-picked-in focus-within:g-picked-in",
          tweakOpen && "g-picked-in",
          off && "pointer-events-none opacity-40",
        )}
      >
        <button
          type="button"
          disabled={off}
          data-history-invite=""
          onClick={inviteDirect}
          {...lp}
          onContextMenu={(e) => {
            if (lp.onContextMenu(e)) return;
            e.preventDefault();
            setTweakOpen(true);
          }}
          className="flex min-w-0 flex-1 cursor-pointer items-center gap-2 text-left outline-none"
        >
          {rowContent}
        </button>
        <span className={cn("hidden shrink-0 items-center gap-0.5 group-hover/hist:flex pointer-coarse:flex", tweakOpen && "flex")}>
          <Menu.SubmenuTrigger
            render={
              <button
                type="button"
                aria-label={t("invite.tweak")}
                title={t("invite.tweak")}
                data-history-tweak=""
                onClick={(e) => {
                  e.stopPropagation();
                  setTweakOpen((v) => !v);
                }}
                className="g-press grid size-6 shrink-0 cursor-pointer place-items-center rounded-md text-ink-3 outline-none hover:bg-ink/[0.07] hover:text-ink focus-visible:bg-ink/[0.07] focus-visible:text-ink"
              >
                <ChevronRight size={14} />
              </button>
            }
          />
          {removeButton}
        </span>
      </div>
      <MenuPortal>
        <Menu.Positioner anchor={rowRef} className="z-50" sideOffset={4} collisionPadding={8}>
          <Menu.Popup
            className={cn(
              POPUP,
              "flex max-h-[min(calc(560px*var(--s)),var(--available-height))] w-[min(calc(300px*var(--s)),calc(100vw-16px))] flex-col p-1.5",
            )}
          >
            {confirmBody}
          </Menu.Popup>
        </Menu.Positioner>
      </MenuPortal>
    </Menu.SubmenuRoot>
  );
}
