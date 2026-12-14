import { ArrowUp } from "lucide-react";
import { useEffect, useLayoutEffect, useRef, useState, type RefObject } from "react";
import { sat, type ChannelMessage } from "../../api/client";
import type { ChannelAts, ChannelUnreads } from "../../api/types.gen";
import { t } from "../../i18n";
import { useCarried } from "../../store";
import { ServerFace, useMedia } from "../../ui";
import { unreadOf } from "../../unread";
import { MemberFace } from "./face";
import { msgOf, type Msg } from "./lib";
import type { Group } from "./rows";

/** Each stream state may arrive separately on a cold launch. Retain the first value
 *  from each, including an empty one, before the bottom of the chat reports a read. */
export function useEntryUnread(id: string) {
  const [entry] = useState<{
    unread?: ChannelUnreads[string] | null;
    at?: number;
    local: number;
  }>(() => ({ local: unreadOf(id) }));
  const unreads = useCarried<ChannelUnreads>(entry.unread === undefined ? "unread" : null);
  const ats = useCarried<ChannelAts>(entry.at === undefined ? "ats" : null);
  if (entry.unread === undefined && unreads) entry.unread = unreads[id] ?? null;
  if (entry.at === undefined && ats) entry.at = ats[id]?.seq ?? 0;
  return entry;
}

type Target = { seq: number; mention: boolean; count: number };

type Props = {
  id: string;
  entry: ReturnType<typeof useEntryUnread>;
  msgs: Msg[];
  groups: Group<unknown>[];
  mine: (msg: Msg) => boolean;
  scroller: RefObject<HTMLDivElement | null>;
  jump: (seq: number) => void;
  preview: (m: Msg) => string;
  nameOf: (m: Msg) => string;
};

export function EntryJump({ id, entry, msgs, groups, mine, scroller, jump, preview, nameOf }: Props) {
  const [targets] = useState(() => {
    const list: Target[] = [];
    const { unread, at } = entry;
    if (at && at > (unread?.read ?? 0)) list.push({ seq: at, mention: true, count: 1 });
    const count = unread?.n ?? entry.local;
    if (count > 0) {
      const spoken = (m: Msg) => (m.kind === "user" || m.kind === "said") && !mine(m);
      const first = (unread ? msgs.find((m) => m.n > unread.read && spoken(m)) : msgs.filter(spoken).at(-count))?.n;
      if (first && first !== at) list.push({ seq: first, mention: false, count });
    }
    return list;
  });
  const [picked, setPicked] = useState<Target | null>(null);
  const choice = useRef<Target | null | undefined>(undefined);
  const wide = useMedia("(min-width: 640px)");
  const [remote, setRemote] = useState<Msg>();
  const message = picked && (msgs.find((m) => m.n === picked.seq) ?? remote);
  const dismiss = () => {
    choice.current = null;
    setPicked(null);
  };

  useLayoutEffect(() => {
    const el = scroller.current;
    if (!el || !targets.length || choice.current === null) return;
    const groupOf = new Map<number, string>();
    for (const target of targets) {
      const group = groups.find((g) => g.lines.some((l) => l.m?.n === target.seq));
      if (group) groupOf.set(target.seq, group.key);
    }
    const above = ({ seq }: Target) => {
      const group = groupOf.get(seq);
      const row = el.querySelector(`[data-seq="${seq}"]`) ?? (group ? el.querySelector(`[data-group="${CSS.escape(group)}"]`) : null);
      return row ? row.getBoundingClientRect().bottom <= el.getBoundingClientRect().top + 48 : seq < (msgs[0]?.n ?? 0);
    };
    const measure = () => {
      if (choice.current === undefined) {
        choice.current = targets.find(above) ?? null;
        setPicked(choice.current);
      } else if (choice.current && !above(choice.current)) dismiss();
    };
    measure();
    el.addEventListener("scroll", measure, { passive: true });
    const observer = new ResizeObserver(measure);
    observer.observe(el);
    if (el.firstElementChild) observer.observe(el.firstElementChild);
    return () => {
      observer.disconnect();
      el.removeEventListener("scroll", measure);
    };
  }, [scroller, targets, groups, msgs]);

  const missing = wide && picked && !message ? picked.seq : 0;
  useEffect(() => {
    if (!missing) return;
    let live = true;
    void sat<ChannelMessage>("message.get", { channel_id: id, message_id: String(missing) }).then(
      (m) => {
        if (live) setRemote(msgOf(m));
      },
      () => {},
    );
    return () => {
      live = false;
    };
  }, [id, missing]);

  if (!picked) return null;
  const a = message?.author;
  const label = picked.mention ? t("chat.entryMention") : t("chat.entryUnread", { n: picked.count });
  return (
    <button
      type="button"
      aria-label={label}
      onClick={() => {
        dismiss();
        jump(picked.seq);
      }}
      className="glass thick float g-press absolute top-14 right-3 z-10 flex h-[32px] max-w-[calc(100%-24px)] items-center gap-2 rounded-full px-3 text-left text-sm text-ink sm:h-[52px] sm:w-56 sm:rounded-xl"
    >
      {wide &&
        (a?.kind === "agent" || a?.kind === "person" ? (
          <MemberFace
            size={32}
            member={a.kind === "agent" ? `agent:${a.session}` : a.id}
            name={nameOf(message!)}
            agent={a.kind === "agent" ? a.agent : undefined}
            node={a.node}
            avatar={a.avatar}
          />
        ) : message ? (
          <ServerFace size={32} />
        ) : (
          <span aria-hidden className="size-8 shrink-0 rounded-full g-disc" />
        ))}
      <span className="min-w-0">
        <span className="flex items-center gap-1 font-medium">
          <ArrowUp size={14} aria-hidden />
          {label}
        </span>
        {wide && message && <span className="block truncate text-xs text-ink-3">{preview(message) || nameOf(message)}</span>}
      </span>
    </button>
  );
}
