// A group's folder mark, and its card (kumo, 2026-12-08; docs/前端设计规范.md "组的卡片"): the small
// folder at the left of a group's row is a key of its own; pressed, its card pops out of it, as a
// face pops its profile card (the same card, profilecard.tsx): the folder large in the group's
// colour (its computer's owner's face on its corner at another computer), its name, where it is
// (that computer, connected or not, its system; 本机 here), its path written as a place
// (电脑名:路径) to copy, how many channels are in it and at work, and 打开文件夹 / 新频道.
import { Popover } from "@base-ui/react/popover";
import { Copy, Folder, FolderOpen, Plus } from "lucide-react";
import { useRef, useState, type ReactNode } from "react";
import type { Color, Session } from "./api/types.gen";
import { systems } from "./apps";
import { channelLamp } from "./chat/channel/lib";
import { CARD_POP, ProfileCard, type CardKey } from "./chat/channel/profilecard";
import { colorVar } from "./colors";
import { useNewHere } from "./create";
import { warmFileBrowser } from "./filebrowser-trigger";
import { t } from "./i18n";
import { LINK_COLOR, MachineFace, OwnerBadge, shownPath, useLink, type Machine } from "./machines";
import { atNode, createAt, formatPlace } from "./places";
import { openChat } from "./route";
import { errText, toast } from "./toast";
import { cn, lampOf, PopSurface, Tip } from "./ui";

/** A folder shut or open: both drawn, cross-faded (motion.css "swap"); tagged, in its colour and
 *  faintly filled with it. At another computer (remote), its owner's face on its lower right
 *  (OwnerBadge; m: that computer, none when it is no more known), greyed while it is off. */
export function FolderMark({ open, color, remote, m, off, size = 15, className }: { open: boolean; color?: Color; remote?: boolean; m?: Machine; off?: boolean; size?: number; className?: string }) {
  const mark = (
    <span
      data-on={open || undefined}
      className={cn("g-swap transition-colors duration-(--dur-2)", color ? "[&_svg]:[fill:color-mix(in_oklch,currentColor_24%,transparent)]" : (className ?? "text-ink-3"))}
      style={color ? { color: colorVar(color) } : undefined}
      aria-hidden
    >
      <Folder size={size} />
      <FolderOpen size={size} />
    </span>
  );
  if (!remote) return mark;
  return (
    <span className="relative grid">
      {mark}
      <OwnerBadge m={m} size={9} off={off} />
    </span>
  );
}

/** A group as its card needs it: id, name, its folder as stored (root: "<computer>:<path>" at
 *  another), its computer (m, none here), its sessions, its folder gone. */
export type CardGroup = { id: number; name: string; root: string; m?: Machine; host?: Machine; sessions: Session[]; gone?: boolean; color?: Color; makes: boolean; browses: boolean };

/** At work: a channel's own lamp or any of its agents' (sidebar.tsx SessionRow's). */
const BUSY = new Set(["running", "compacting", "starting"]);

/** The group's mark as a key (a real button, its own; the row's press still folds the row): its
 *  card pops out of it (PopSurface, as a face's card). Nothing it shows is fetched: it is all the
 *  list's; what its keys open (the file browser) is warmed as the key is pointed at or pressed. */
export function GroupKey({ g, children }: { g: CardGroup; children: ReactNode }) {
  const [open, setOpen] = useState(false);
  const key = useRef<HTMLButtonElement>(null);
  // What its + does (create.tsx), kept here: a channel being made stays so as the card shuts.
  const made = useNewHere({ id: g.id, path: g.root }, (id) => openChat(id), createAt);
  const warm = () => g.browses && warmFileBrowser(made.place());
  // Its computer's link, watched as long as the row is there (a computer gone a moment is not
  // said gone, machines.tsx useLate): the card says it as it opens. This server's always on.
  const link = useLink(g.m ?? HERE);
  // Its popover is a portal, but React events bubble through it: nothing in it, nor the key's own
  // press, reaches the row (which would fold the group, open its menu or start a drag).
  const stop = (e: { stopPropagation: () => void }) => e.stopPropagation();
  return (
    <span className="grid" onClick={stop} onKeyDown={stop} onPointerDown={stop} onContextMenu={stop} onDoubleClick={stop}>
      <Popover.Root open={open} onOpenChange={setOpen}>
        <Popover.Trigger
          render={
            <button ref={key} type="button" aria-label={t("group.infoOf", { name: g.name })} onPointerEnter={warm} onFocus={warm} onPointerDown={warm} className="g-press -m-1 grid place-items-center rounded-sm p-1 outline-none focus-visible:g-picked">
              {children}
            </button>
          }
        />
        <PopSurface anchor={key.current} className={CARD_POP}>
          <GroupCard g={g} made={made} link={link} done={() => setOpen(false)} />
        </PopSurface>
      </Popover.Root>
    </span>
  );
}

/** The group's card (ProfileCard). */
export function GroupCard({ g, made, link, done }: { g: CardGroup; made: ReturnType<typeof useNewHere>; link: ReturnType<typeof useLink>; done: () => void }) {
  const { busy, here, place } = made;
  const away = link === "away";
  // Each agent's lamp as the row carries it (ChannelAgent.status: lit for this channel alone).
  const working = g.sessions.filter((s) => BUSY.has(channelLamp(lampOf(s), (s.agents ?? []).flatMap((a) => (a.status ? [a.status] : []))))).length;
  const at = g.m ?? g.host;
  // The path as a place is written (places.ts formatPlace): "<computer>@<node>:<path>".
  const sp = shownPath(g.root, g.m ? [g.m] : []);
  const path = formatPlace({ machine: g.m?.id, path: sp.real }, (id) => (id && g.m?.name ? atNode(g.m.name) : undefined));
  const copy = () => void navigator.clipboard.writeText(path).then(() => toast(t("toast.copied")), (e: unknown) => toast(t("err.action"), { error: true, description: errText(e) }));
  const keys: CardKey[] = [
    // The file browser at its folder (not kept in it, as 新建子文件夹 is); a channel made there in it.
    ...(g.browses ? [{ key: "open", icon: <FolderOpen size={15} />, label: t("group.openFolder"), run: () => (done(), createAt({ ...place(), within: undefined })), ahead: () => warmFileBrowser(place()) }] : []),
    ...(g.makes ? [{ key: "new", icon: <Plus size={15} />, label: t("group.newChannel"), run: () => (done(), void here()), disabled: busy || away || g.gone, solid: true }] : []),
  ];
  return (
    <ProfileCard
      channel
      face={<GroupFace color={g.color} m={g.m} off={away} />}
      name={g.name}
      sub={
        g.m ? (
          <span className="inline-flex max-w-full items-center gap-1.5 align-top">
            <MachineFace m={g.m} size={14} className={cn(away && "opacity-50 grayscale")} />
            <span className="truncate">{g.m.name}</span>
          </span>
        ) : (
          t("group.here")
        )
      }
      state={
        <>
          {g.m && (
            <>
              <span className="size-1.5 shrink-0 rounded-full" style={{ background: LINK_COLOR[link] }} aria-hidden />
              <span>{away ? t("status.offline") : g.m.online ? t("group.connected") : t("machine.reconnecting")}</span>
            </>
          )}
          {at?.os && <span className={cn(g.m && "ml-1")}>{systems[at.os] ?? at.os}</span>}
        </>
      }
      more={
        <div className="flex flex-col gap-1 px-2 pt-2">
          <p className="m-0 font-mono text-xs leading-5 text-ink-2 select-text [overflow-wrap:anywhere]">
            {path}
            {/* At its end, on its last line, quiet (kumo, 2026-12-08). */}
            <Tip label={t("menu.copyPath")}>
              <button type="button" aria-label={t("menu.copyPath")} onClick={copy} className="g-press ml-1 inline-grid size-5 translate-y-[3px] place-items-center rounded-sm align-baseline text-ink-4 hover:text-ink-2 pointer-coarse:size-7">
                <Copy size={12} />
              </button>
            </Tip>
            {g.gone && <>{" "}<span className="inline-block font-sans whitespace-nowrap text-ink-4">{t("row.gone")}</span></>}
          </p>
          <span className="flex gap-3 text-xs leading-5 text-ink-3">
            <span>{t("group.channels", { n: g.sessions.length })}</span>
            {working > 0 && <span>{t("group.working", { n: working })}</span>}
          </span>
        </div>
      }
      keys={keys}
    />
  );
}

const HERE = { id: "", name: "", online: true, os: "", home: "", sep: "/", agents: [], seenAt: 0 } satisfies Machine;

/** The card's face: the folder large, in the group's colour, faintly filled (as FolderMark draws a
 *  tagged one; untagged, in ink); at another computer its owner's face on its lower right, ringed
 *  in the card's ground. */
function GroupFace({ color, m, off }: { color?: Color; m?: Machine; off?: boolean }) {
  return (
    <span className="relative grid" style={{ color: color ? colorVar(color) : "var(--ink-2)" }}>
      <Folder size={44} strokeWidth={1.5} className="[fill:color-mix(in_oklch,currentColor_18%,transparent)]" aria-hidden />
      {m && <OwnerBadge m={m} size={20} off={off} />}
    </span>
  );
}
