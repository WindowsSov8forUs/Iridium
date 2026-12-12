// The chat pane: a channel (0, 1, or several agents) is drawn by ChannelPage, backed by its log
// alone. A session is no chat: its address (a subagent's, one elsewhere, ?record=1, an old link)
// is its record, read-only (TranscriptView).
import { Menu } from "@base-ui/react/menu";
import { Popover } from "@base-ui/react/popover";
import { ArrowLeft, BarChart3, Ellipsis, Gamepad2, House, IdCard, Plus, Settings } from "lucide-react";
import { lazy, memo, Suspense, useRef, useState, type ComponentProps, type ReactNode } from "react";
import { AppKey, WinKeys } from "../appkey";
import { chatOf } from "../chats";
import type { Session } from "../api/types.gen";
import { useManages } from "../data";
import { t, useLang } from "../i18n";
import { LinkDot } from "../link";
import { back as goBack, go, openChat, openUsage } from "../route";
import { openRoles } from "../rolesopen";
import { agentsItem } from "../agentsopen";
import { allReadItem, MenuItems, Rename, sessionActions, SideKey } from "../sidebar";
import { sessionTags } from "../colors";
import { PhoneIrKey } from "../irkey";
import { useList, useSession } from "../store";
import { isFar } from "../node";
import { useNodeRow } from "../noderows";
import { jeb } from "../fun";
import { agentName, Bars, cn, lampOf, LogoLamp, PopSurface, sessionStatusText, Tip, titleOf, untitled, MenuPortal } from "../ui";
import { VoiceDock } from "../voice/dock";
import { openGame } from "../game/open";
import { ChannelCard } from "./channel/channelcard";
import { profileQ } from "./channel/gate";
import { useAhead } from "../prefetch";
import { useQueryClient } from "@tanstack/react-query";
import { EditBody } from "./channel/edit";
import { closeEdit, useEditing } from "./channel/editing";
import { Face, FaceStack, type StackMember } from "./channel/face";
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
export function ChatPage({ id, record, sheet = 0, onSheet, onMe, onSide, inbox }: { id: string; record?: boolean; sheet?: number; onSheet?: () => void; onMe?: () => void; onSide?: () => void; inbox?: ReactNode }) {
  const list = useList();
  const farRow = useNodeRow(id);
  const row = list?.find((x) => x.id === id) ?? farRow;
  const real = useSession(id);
  const s = real ?? row;
  // Only a channel is a chat (kumo, 2026-12-06): a session's address (one kept from before,
  // ir:session/<id>), a subagent's, one running elsewhere is its record, read-only.
  if (record || (s && !s.channel)) {
    return <TranscriptView key="record" id={id} sheet={sheet} onSheet={onSheet} onMe={onMe} onSide={onSide} onBack={record ? goBack : undefined} inbox={inbox} />;
  }
  return <ChannelPage key="channel" id={id} sheet={sheet} record={showRecord} bar={(cur) => <Bar s={cur} onSheet={onSheet} onMe={onMe} onSide={onSide} inbox={inbox} />} />;
}

/** Minimal read-only transcript viewer for subagents, external (elsewhere) sessions, and inspecting
 *  an agent's raw session record (?record=1). Never touches channelLog or merging. Its record as
 *  the record's window draws it (record.tsx). */
function TranscriptView({ id, sheet = 0, onSheet, onMe, onSide, onBack, inbox }: { id: string; sheet?: number; onSheet?: () => void; onMe?: () => void; onSide?: () => void; onBack?: () => void; inbox?: ReactNode }) {
  useLang();
  const [chat] = useState(() => chatOf(id));
  const r = useRecord(id, chat);
  const { s, row, list, lost } = r;

  if (!s) {
    const gone = lost && list !== undefined && !row;
    return (
      <div className="relative h-full">
        <Bar s={row} onSheet={onSheet} onMe={onMe} onSide={onSide} onBack={onBack} inbox={inbox} recordOnly />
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
      <Bar s={s} onSheet={onSheet} onMe={onMe} onSide={onSide} onBack={onBack} inbox={inbox} recordOnly />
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
export const Bar = memo(function Bar({ s, onSheet, onMe, onSide, onBack, recordOnly, inbox }: { s?: Session; onSheet?: () => void; onMe?: () => void; onSide?: () => void; onBack?: () => void; recordOnly?: boolean; inbox?: ReactNode }) {
  const list = useList();
  const far = !!s && isFar(s.id);
  // A node's channel: its agents' faces come from its row (ChannelAgent.avatar), never local list IDs.
  const of = s ? (far ? s : (list?.find((x) => x.id === s.id) ?? s)) : undefined;
  const faceOf = (a: NonNullable<Session["agents"]>[number]): StackMember & { nick?: string } => ({
    id: a.session,
    nick: a.nick,
    agent: (far ? undefined : list?.find((x) => x.id === a.session)?.agent) ?? a.agent ?? s!.agent,
    ...(far || a.avatar ? { src: a.avatar ?? "" } : {}),
  });
  const stack = s && of && isMulti(of) ? of.agents!.map(faceOf) : undefined;
  const one = s && of?.agents?.length === 1 ? faceOf(of.agents[0]!) : undefined;
  const [renaming, setRenaming] = useState(false);
  const late = useRef(!s).current ? "g-fade" : "";
  const more = useRef<HTMLButtonElement>(null);
  const usageHere = () => openUsage();
  // A guest sees only the channels it is in, where it adds agents and renames as a member does
  // (docs/api.md "身份"); its row's menu is its own (sessionActions).
  const full = useManages();
  // 返回首页 first (kumo, 2026-12-08); no 新建会话 here (kumo, 2026-12-05).
  // A node's channel too: an agent added, its name changed there (docs/link.md "对方 agent 的操作").
  const make = onSheet ? [{ icon: <Plus size={15} />, label: t("channel.addAgent"), run: () => s && requestAnimationFrame(() => pressAdd(s.id)) }] : [];
  const lead = [{ icon: <House size={15} />, label: t("nav.home"), run: () => go({ name: "home" }) }, ...make, ...(onSheet ? [{ icon: <Bars size={15} />, label: t("nav.sidebar"), run: onSheet }] : []), ...(onMe ? [{ icon: <Settings size={15} />, label: t("nav.me"), run: onMe }] : []), { icon: <BarChart3 size={15} />, label: t("usage.title"), run: usageHere }, agentsItem(), ...(full ? [{ icon: <IdCard size={15} />, label: t("role.title"), run: () => openRoles() }] : []), allReadItem(), { icon: <Gamepad2 size={15} />, label: t("game.open"), run: openGame }];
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
              {/* A phone's [Ir]: home, as 返回首页 (kumo, 2026-12-08; irkey.tsx). */}
              {onSheet && !onBack && <PhoneIrKey home={false} className={cn("-m-2 grid place-items-center p-2", late)} />}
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
                <h1 className={cn("m-0 min-w-0 truncate text-base font-semibold", late, untitled(s) ? "text-ink-3" : jeb(titleOf(s)))} onDoubleClick={() => setRenaming(true)}>
                  {titleOf(s)}
                </h1>
              )}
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
        {/* A phone's 待办 (otae-c, 2026-12-08): its popover from the chat's bar, the sheet left shut. */}
        {inbox && <span className={cn("grid", late)}>{inbox}</span>}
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
export function FaceKey({ s, stack, one, className, ...rest }: { s: Session; stack?: StackMember[]; one?: StackMember } & ComponentProps<"button">) {
  const px = usePx("ui");
  const [open, setOpen] = useState(false);
  // Its card's profile asked ahead (idle, pointed at, pressed): the card whole as it opens.
  const qc = useQueryClient();
  const get = () => void qc.prefetchQuery({ ...profileQ(s.id), staleTime: 5_000 });
  useAhead(get, [s.id]);
  const fallback = stack ? <FaceStack members={stack} size={px(18)} /> : one ? <Face id={one.id} agent={one.agent} src={one.src} size={px(18)} /> : undefined;
  const face = <LogoLamp agent={one?.agent ?? s.agent} status={lampOf(s)} size={px(18)} mark={<Face key={s.id} id={s.id} agent={one?.agent ?? s.agent} size={px(18)} channel none={fallback} />} />;
  return (
    <Popover.Root open={open} onOpenChange={setOpen}>
      <Popover.Trigger
        render={
          <button
            {...rest}
            onPointerEnter={(e) => (get(), rest.onPointerEnter?.(e))}
            onPointerDown={(e) => (get(), rest.onPointerDown?.(e))}
            onFocus={(e) => (get(), rest.onFocus?.(e))}
            type="button"
            aria-label={titleOf(s)}
            className={cn("face-c g-press -m-1 grid place-items-center rounded-face p-1 hover:g-picked data-popup-open:g-picked", className)}>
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
