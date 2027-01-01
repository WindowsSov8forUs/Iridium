// Clickable channel avatar in the sidebar (kumo, 2026-12-17): mirrors GroupKey (groupcard.tsx)
// and FaceKey (chat.tsx) so clicking a channel's avatar in either grouped or recent mode pops
// the unified ChannelCard (loaded lazily via lazyAhead so chat code stays out of the first screen).
import { Popover } from "@base-ui/react/popover";
import { useQueryClient } from "@tanstack/react-query";
import { Suspense, useRef, useState, type ReactNode } from "react";
import { api } from "./api/client";
import type { Profile, Session, Status } from "./api/types.gen";
import type { StackMember } from "./chat/channel/face";
import { CARD_POP } from "./chat/channel/profilecard";
import { openWindows } from "./file-window";
import { t } from "./i18n";
import { isFar } from "./node";
import { lazyAhead } from "./prefetch";
import type { WsNode } from "./tree";
import { PopSurface, titleOf } from "./ui";

const ChannelCard = lazyAhead(() => import("./chat/channel/channelcard").then((m) => m.ChannelCard));

export type ChannelFaceProps = {
  s: Session;
  groupOf?: (s: Session) => WsNode | undefined;
  status: Status;
  statusLabel: string;
  asked: boolean;
  kidsAt: boolean;
  away: boolean;
  whenAt: number;
  selected: boolean;
  disabled?: boolean;
  members?: StackMember[];
  one?: StackMember;
  onOpen: () => void;
  children: ReactNode;
};

/** Wraps a sidebar channel row's face in a standalone button that pops the unified ChannelCard
 *  out of the avatar (never selecting or opening the channel on press). */
export function ChannelFaceKey(p: ChannelFaceProps) {
  const [open, setOpen] = useState(false);
  const key = useRef<HTMLButtonElement>(null);
  const qc = useQueryClient();
  if (p.disabled) return <>{p.children}</>;
  const stop = (e: { stopPropagation: () => void }) => e.stopPropagation();
  const title = titleOf(p.s);
  const warm = () => {
    ChannelCard.ahead();
    if (!p.s.channel) return;
    void qc.prefetchQuery({
      queryKey: ["profile", p.s.id, ""],
      queryFn: () => api.channelProfile(p.s.id) as unknown as Promise<Profile>,
      staleTime: 5_000,
      retry: false,
    });
    void qc.prefetchQuery({
      queryKey: ["members", p.s.id],
      queryFn: () => api.members(p.s.id),
      staleTime: 5_000,
      retry: false,
      structuralSharing: !isFar(p.s.id),
    });
  };
  return (
    <span className="grid" onClick={stop} onKeyDown={stop} onPointerDown={stop} onContextMenu={stop} onDoubleClick={stop}>
      <Popover.Root
        open={open}
        onOpenChange={(o) => {
          if (!o && openWindows().length > 0) return;
          if (o) warm();
          setOpen(o);
        }}
      >
        <Popover.Trigger
          render={
            <button
              ref={key}
              type="button"
              data-channel-face=""
              aria-label={t("channel.infoOf", { name: title })}
              onPointerEnter={warm}
              onPointerDown={warm}
              onFocus={warm}
              className="face-c g-press -m-0.5 grid cursor-pointer place-items-center rounded-face p-0.5 outline-none hover:g-picked focus-visible:g-picked data-popup-open:g-picked focus-visible:ring-2 focus-visible:ring-ink/25"
            />
          }
        >
          {p.children}
        </Popover.Trigger>
        <PopSurface anchor={key.current} className={CARD_POP}>
          <Suspense fallback={null}>
            <ChannelCard
              id={p.s.id}
              agent={p.one?.agent ?? p.s.agent}
              session={p.s}
              groupOf={p.groupOf}
              asked={p.asked}
              kidsAt={p.kidsAt}
              selected={p.selected}
              onOpen={p.onOpen}
              done={() => setOpen(false)}
            />
          </Suspense>
        </PopSurface>
      </Popover.Root>
    </span>
  );
}
