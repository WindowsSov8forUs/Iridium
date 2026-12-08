// The chat pane: a channel (0, 1, or several agents) is drawn by ChannelPage, backed by its log
// alone. A session is no chat: its address (a subagent's, one elsewhere, ?record=1, an old link)
// is its record, read-only (TranscriptView).
import { Menu } from "@base-ui/react/menu";
import { Popover } from "@base-ui/react/popover";
import { ArrowLeft, BarChart3, Ellipsis, Gamepad2, House, IdCard, Plus, Settings } from "lucide-react";
import { lazy, memo, Suspense, useRef, useState, type ComponentProps } from "react";
import { AppKey, WinKeys } from "../appkey";
import { AssembledChip } from "../assembled";
import { chatOf } from "../chats";
import type { Session } from "../api/types.gen";
import { useManages } from "../data";
import { t, useLang } from "../i18n";
import { LinkDot } from "../link";
import { back as goBack, go, openChat, openUsage } from "../route";
import { openRoles } from "../rolesopen";
import { allReadItem, MenuItems, Rename, sessionActions, sessionTags, SideKey } from "../sidebar";
import { useList, useSession } from "../store";
import { isFar } from "../node";
import { useNodeRow } from "../noderows";
import { jeb } from "../fun";
import { agentName, Bars, cn, IrMark, lampOf, LogoLamp, PopSurface, sessionStatusText, Tip, titleOf, untitled, MenuPortal } from "../ui";
import { VoiceDock } from "../voice/dock";
import { openGame } from "../game/open";
import { ChannelCard } from "./channel/channelcard";
import { EditBody } from "./channel/edit";
import { closeEdit, useEditing } from "./channel/editing";
import { Face, FaceStack } from "./channel/face";
import { isMulti } from "./channel/lib";
import { ChannelPage } from "./channel/page";
import { CARD_POP } from "./channel/profilecard";
import { pressAdd } from "./channel/adding";
import { RecordBody, useRecord } from "./record";
import { showRecord } from "./recordopen";
import { usePx } from "./size";

// Top bar's channel controls, loaded lazily: the viewers/members keys at the bar's right
// (TopRight). ⋯ has no 编辑资料 (kumo, 2026-12-08).
const TopRight = lazy(() => import("./channel/top").then((m) => ({ default: m.TopRight })));

/** sheet: on a phone, the sidebar's sheet is out this tall (sheet.tsx): the bottom stack sinks out
 *  under it. record: true opens the read-only TranscriptView for this session (its address,
 *  ?record=1; its keys in the chat open the record's window, recordwindow.tsx). */
export function ChatPage({ id, record, sheet = 0, onSheet, onMe, onSide }: { id: string; record?: boolean; sheet?: number; onSheet?: () => void; onMe?: () => void; onSide?: () => void }) {
  const list = useList();
  const farRow = useNodeRow(id);
  const row = list?.find((x) => x.id === id) ?? farRow;
  const real = useSession(id);
  const s = real ?? row;
  // Only a channel is a chat (kumo, 2026-12-06): a session's address (one kept from before,
  // ir:session/<id>), a subagent's, one running elsewhere is its record, read-only.
  if (record || (s && !s.channel)) {
    return <TranscriptView key="record" id={id} sheet={sheet} onSheet={onSheet} onMe={onMe} onSide={onSide} onBack={record ? goBack : undefined} />;
  }
  return <ChannelPage key="channel" id={id} sheet={sheet} record={showRecord} bar={(cur) => <Bar s={cur} onSheet={onSheet} onMe={onMe} onSide={onSide} />} />;
}

/** Minimal read-only transcript viewer for subagents, external (elsewhere) sessions, and inspecting
 *  an agent's raw session record (?record=1). Never touches channelLog or merging. Its record as
 *  the record's window draws it (record.tsx). */
function TranscriptView({ id, sheet = 0, onSheet, onMe, onSide, onBack }: { id: string; sheet?: number; onSheet?: () => void; onMe?: () => void; onSide?: () => void; onBack?: () => void }) {
  useLang();
  const [chat] = useState(() => chatOf(id));
  const r = useRecord(id, chat);
  const { s, row, list, lost } = r;

  if (!s) {
    const gone = lost && list !== undefined && !row;
    return (
      <div className="relative h-full">
        <Bar s={row} onSheet={onSheet} onMe={onMe} onSide={onSide} onBack={onBack} recordOnly />
        {gone && <p className="g-fade m-0 pt-24 text-center text-sm text-ink-3">{t("chat.gone")}</p>}
      </div>
    );
  }

  const elsewhere = s.status === "elsewhere";
  const hasFooter = s.subagent || elsewhere;
  const bottomH = hasFooter ? 72 : 24;

  return (
    <div className="relative h-full">
      <RecordBody id={id} r={{ ...r, s }} top={64} bottom={bottomH} onJump={openChat} />
      <Bar s={s} onSheet={onSheet} onMe={onMe} onSide={onSide} onBack={onBack} recordOnly />
      {hasFooter && (
        <div inert={sheet > 0} className="g-turn-stay g-sink vt-stack absolute inset-x-0 bottom-0 z-10 px-2.5 pb-[max(14px,calc(env(safe-area-inset-bottom)+6px))] sm:px-5">
          <div data-pick-host className="chat-scope relative mx-auto max-w-(--chat-w)">
            {s.subagent ? (
              <div className="glass float rest flex h-12 items-center justify-center gap-1 rounded-[calc(20px*var(--s))] text-sm text-ink-3">
                {t("chat.subagent")}
                {s.parent && (
                  <button type="button" className="cursor-pointer text-ink-2 underline-offset-2 hover:underline" onClick={() => openChat(s.parent!)}>
                    {t("chat.subagentParent")}
                  </button>
                )}
              </div>
            ) : (
              <div className="glass float rest flex h-12 items-center justify-center rounded-[calc(20px*var(--s))] text-sm text-ink-3">{t("chat.elsewhere")}</div>
            )}
            <div data-pick-slot />
          </div>
        </div>
      )}
    </div>
  );
}

/** The top bar: optional back button (TranscriptView), the channel/agent face, the name, members
 *  and more. */
const Bar = memo(function Bar({ s, onSheet, onMe, onSide, onBack, recordOnly }: { s?: Session; onSheet?: () => void; onMe?: () => void; onSide?: () => void; onBack?: () => void; recordOnly?: boolean }) {
  const list = useList();
  // A node's channel: its agents are sessions there, no faces of this Iridium's for them.
  const of = s && !isFar(s.id) ? (list?.find((x) => x.id === s.id) ?? s) : undefined;
  const stack = s && of && isMulti(of) ? of.agents!.map((a) => ({ id: a.session, nick: a.nick, agent: list?.find((x) => x.id === a.session)?.agent ?? a.agent ?? s.agent })) : undefined;
  const oneRow = s && of?.agents?.length === 1 ? of.agents[0] : undefined;
  const oneAgent = oneRow ? (list?.find((x) => x.id === oneRow.session)?.agent ?? oneRow.agent ?? s?.agent) : undefined;
  const one = oneRow && oneAgent ? { id: oneRow.session, agent: oneAgent } : undefined;
  const [renaming, setRenaming] = useState(false);
  const late = useRef(!s).current ? "g-fade" : "";
  const more = useRef<HTMLButtonElement>(null);
  const usageHere = () => openUsage({ node: s?.computer });
  // A guest sees only the channels it is in, where it adds agents and renames as a member does
  // (docs/api.md "身份"); its row's menu is its own (sessionActions).
  const full = useManages();
  // 返回首页 first (kumo, 2026-12-08); no 新建会话 here (kumo, 2026-12-05).
  // A node's channel: no agent added, no name changed here (docs/node.md "目标").
  const far = isFar(s?.id);
  const make = onSheet && !far ? [{ icon: <Plus size={15} />, label: t("channel.addAgent"), run: () => s && requestAnimationFrame(() => pressAdd(s.id)) }] : [];
  const lead = [{ icon: <House size={15} />, label: t("nav.home"), run: () => go({ name: "home" }) }, ...make, ...(onSheet ? [{ icon: <Bars size={15} />, label: t("nav.sidebar"), run: onSheet }] : []), ...(onMe ? [{ icon: <Settings size={15} />, label: t("nav.me"), run: onMe }] : []), { icon: <BarChart3 size={15} />, label: t("usage.title"), run: usageHere }, ...(full ? [{ icon: <IdCard size={15} />, label: t("role.title"), run: () => openRoles() }] : []), allReadItem(), { icon: <Gamepad2 size={15} />, label: t("game.open"), run: openGame }];
  const acts = s ? [...sessionActions(s, () => setRenaming(true), full)] : [];
  return (
    <header data-app-drag className="g-turn-stay vt-bar glass absolute inset-x-0 top-0 z-20 shadow-[0_0.5px_0_var(--edge)]">
      <div className="flex h-12 items-center gap-1 pr-2 pl-2 pointer-coarse:h-13">
        <div className="flex min-w-0 flex-1 items-center gap-2.5 pl-2">
          {onBack && (
            <button type="button" aria-label={t("nav.back")} onClick={onBack} className="g-press -ml-1 grid size-8 shrink-0 place-items-center rounded-md text-ink-2 hover:g-picked hover:text-ink pointer-coarse:size-10">
              <ArrowLeft size={17} />
            </button>
          )}
          {s && (
            <>
              {onSheet && !onBack && (
                <button type="button" aria-label={t("nav.sidebar")} onClick={onSheet} className={cn("g-press -m-2 grid place-items-center rounded-md p-2 hover:g-picked", late)}>
                  <IrMark size={18} className="text-ink" />
                </button>
              )}
              {/* A computer's with the sidebar shut (kumo, 2026-11-26): [Ir] as on a phone, where the
                  sidebar's head has it (both 16px in, a 48px strip), so it stays put as it is pressed. */}
              {!onSheet && !onBack && onSide && <SideKey label={t("nav.unshut")} onClick={onSide} />}
              <Tip label={stack ? stack.map((a) => a.nick).join(" · ") : `${agentName(one?.agent ?? s.agent)} · ${sessionStatusText(s)}`} side="bottom">
                <FaceKey s={s} stack={stack} one={one} className={late} />
              </Tip>
              {renaming ? (
                <span className="min-w-0 flex-1">
                  <Rename s={s} done={() => setRenaming(false)} className="h-7 font-semibold" />
                </span>
              ) : (
                <h1 className={cn("m-0 min-w-0 truncate text-base font-semibold", late, untitled(s) ? "text-ink-3" : jeb(titleOf(s)))} onDoubleClick={() => !far && setRenaming(true)}>
                  {titleOf(s)}
                </h1>
              )}
              <AssembledChip />
            </>
          )}
          {/* A phone's link, after the name (kumo, 2026-11-25): its round trip grows and shrinks
              out of the name's room, the keys at the right staying where they are. */}
          {onSheet && <LinkDot className="shrink-0" />}
          {onSide && (
            <span className="flex shrink-0">
              <LinkDot className="shrink-0" />
            </span>
          )}
        </div>
        {s && !recordOnly && (
          <Suspense fallback={null}>
            <TopRight id={s.id} />
          </Suspense>
        )}
        {!s && <span aria-hidden className="size-8 shrink-0 pointer-coarse:size-10" />}
        {onSheet && <VoiceDock side="bottom" />}
        {s && (
          <span className="relative grid">
            <Menu.Root>
              <Tip label={t("top.more")} side="bottom">
                <Menu.Trigger
                  render={
                    <button ref={more} type="button" aria-label={t("top.more")} className={cn("g-press grid size-8 place-items-center rounded-md text-ink-2 hover:g-picked hover:text-ink data-popup-open:g-picked pointer-coarse:size-10", late)}>
                      <Ellipsis size={17} />
                    </button>
                  }
                />
              </Tip>
              <MenuPortal>
                <Menu.Positioner side="bottom" align="end" sideOffset={6} collisionPadding={8} className="z-50">
                  <MenuItems lead={lead} items={acts} tags={sessionTags(s, full)} className="min-w-56" paged />
                </Menu.Positioner>
              </MenuPortal>
            </Menu.Root>
            <EditAt id={s.id} anchor={more} />
          </span>
        )}
        <AppKey />
        <WinKeys />
      </div>
    </header>
  );
});

/** 编辑资料 asked from a menu with no face to open out of (⋯ on a phone; editing.ts). */
function EditAt({ id, anchor }: { id: string; anchor: React.RefObject<HTMLElement | null> }) {
  const editing = useEditing(id);
  const last = useRef(editing);
  if (editing) last.current = editing;
  return (
    <Popover.Root open={!!editing} onOpenChange={(o) => !o && closeEdit()}>
      <PopSurface anchor={anchor.current} align="end" className={CARD_POP}>
        {last.current && <EditBody key={last.current.agent ?? ""} editing={last.current} done={closeEdit} />}
      </PopSurface>
    </Popover.Root>
  );
}

/** The channel's face before the title, pressed: its card in a popover out of the face. Without
 *  a face of its own, its agents' (one's, or several stacked). */
function FaceKey({ s, stack, one, className, ...rest }: { s: Session; stack?: { id: string; agent: Session["agent"] }[]; one?: { id: string; agent: Session["agent"] } } & ComponentProps<"button">) {
  const px = usePx("ui");
  const [open, setOpen] = useState(false);
  const fallback = stack ? <FaceStack members={stack} size={px(18)} /> : one ? <Face id={one.id} agent={one.agent} size={px(18)} /> : undefined;
  const face = <LogoLamp agent={one?.agent ?? s.agent} status={lampOf(s)} size={px(18)} mark={<Face key={s.id} id={s.id} agent={one?.agent ?? s.agent} size={px(18)} channel none={fallback} />} />;
  return (
    <Popover.Root open={open} onOpenChange={setOpen}>
      <Popover.Trigger
        render={
          <button {...rest} type="button" aria-label={titleOf(s)} className={cn("g-press -m-1 grid place-items-center rounded-full p-1 hover:g-picked data-popup-open:g-picked", className)}>
            {face}
          </button>
        }
      />
      <PopSurface className={CARD_POP}>
        <ChannelCard id={s.id} agent={one?.agent ?? s.agent} done={() => setOpen(false)} />
      </PopSurface>
    </Popover.Root>
  );
}
