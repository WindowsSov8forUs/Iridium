// 身份 (docs/api.md "身份"; kumo, 2026-11-30): a login of ir_web trusted (everything) or basic
// (only the channels chosen for it), what an invite, a login's detail in 管理 and an agent's
// invite need choose with; the channels a basic one may be given; a Bot's warning where one is
// paired or set up. One implementation for each, wherever it is drawn.
import { useQueryClient } from "@tanstack/react-query";
import { Check } from "lucide-react";
import { useRef, useState } from "react";
import { ApiError, api } from "./api/client";
import type { Class, ClassWarn, Login, Session } from "./api/types.gen";
import { modeName } from "./modes";
import { Face } from "./chat/channel/face";
import { t } from "./i18n";
import { Pills } from "./pills";
import { useList } from "./store";
import { errText } from "./toast";
import { cn, Logo, titleOf } from "./ui";

/** A channel a basic login may be given: as the server's list marks it (Session.grantable, the
 *  class route's own test: a channel of its own, not an agent's session, not two people's). */
export const grantable = (s: Session) => !!s.grantable;

/** The channels offered: those grantable, by name; and any of picked the list has that no
 *  longer is, so that what was given still shows, to be taken off. */
export function offered(list: Session[], picked: readonly string[]): Session[] {
  const name = (s: Session) => titleOf(s).toLowerCase();
  const ok = list.filter(grantable).sort((a, b) => name(a).localeCompare(name(b)) || a.id.localeCompare(b.id));
  const kept = list.filter((s) => picked.includes(s.id) && !grantable(s));
  return [...ok, ...kept];
}

/** Whether a form of class and channels may be sent: trusted, or basic with a channel. */
export const sendable = (c: Class, channels: readonly string[]) => c === "trusted" || channels.length > 0;

/** 信任 / 基本, a two-way choice as 管理's others are (Pills). */
export function ClassPills({ value, onChange }: { value: Class; onChange: (c: Class) => void }) {
  return <Pills<Class> label={t("class.title")} value={value} onChange={onChange} options={[{ value: "trusted", label: t("class.trusted") }, { value: "basic", label: t("class.basic") }]} />;
}

/** A channel's face, small, as its row in the list has it (sidebar.tsx RowFace): its own, else
 *  its one agent's, else its logo on a disc. */
function ChannelMark({ s, size }: { s: Session; size: number }) {
  const solo = s.bare && s.agents?.length === 1 ? s.agents[0] : undefined;
  const logo = Math.round(size * 0.55);
  const none = solo ? <Face id={solo.session} agent={solo.agent ?? s.agent} size={size} logo={logo} low /> : <Logo agent={s.agent} size={logo} />;
  return (
    <span className="g-disc grid shrink-0 place-items-center overflow-hidden rounded-full" style={{ width: size, height: size }}>
      <Face id={s.id} agent={solo?.agent ?? s.agent} size={size} channel none={none} className="place-items-center" low />
    </span>
  );
}

/** The channels a basic login may be given, a row each, the ones picked checked (as a menu's
 *  people are, top.tsx): a press picks or drops one. dense: in a card (rows a menu's height). */
export function ChannelPicker({ picked, set, dense }: { picked: readonly string[]; set: (ids: string[]) => void; dense?: boolean }) {
  const list = useList() ?? [];
  const rows = offered(list, picked);
  if (!rows.length) return <p className="m-0 flex min-h-10 items-center text-sm text-ink-3">{t("class.noChannels")}</p>;
  return (
    <div role="group" aria-label={t("class.channels")} className="flex flex-col">
      {rows.map((s) => {
        const on = picked.includes(s.id);
        return (
          <button
            key={s.id}
            type="button"
            role="checkbox"
            aria-checked={on}
            onClick={() => set(on ? picked.filter((x) => x !== s.id) : [...picked, s.id])}
            className={cn("g-press -mx-2 flex shrink-0 items-center gap-2.5 rounded-md px-2 text-left hover:g-picked", dense ? "h-8 pointer-coarse:h-10" : "h-10 pointer-coarse:h-11")}
          >
            <span className="grid size-3.5 shrink-0 place-items-center text-ink">{on && <Check size={14} />}</span>
            <ChannelMark s={s} size={dense ? 18 : 22} />
            <span className={cn("min-w-0 flex-1 truncate text-sm", s.archived && "text-ink-3")}>{titleOf(s)}</span>
          </button>
        );
      })}
    </div>
  );
}

/** What a change of class said back: the server's lines on agents run unattended in the channels
 *  given, shown as they are; or why it was not made. */
export type ClassNote = { warn?: ClassWarn[]; error?: string };

/** A login's class and channels in 管理, changed at once (PUT …/class): drawn changed as it is
 *  pressed, put back if refused (the last trusted login making itself basic: 409). The answer to
 *  the last change is the one kept, whatever order they come back in. */
export function useClass(l: Login) {
  const qc = useQueryClient();
  const was = { class: l.class ?? "trusted", channels: l.channels ?? [] };
  const [now, setNow] = useState<{ class: Class; channels: string[] }>(was);
  const [note, setNote] = useState<ClassNote>({});
  const seq = useRef(0);
  // What the list says changed elsewhere (another page, ir): taken, unless a change is on its way.
  const said = `${was.class} ${was.channels.join(",")}`;
  const [seen, setSeen] = useState(said);
  if (said !== seen && seq.current === 0) (setSeen(said), setNow(was));
  const put = async (next: { class: Class; channels: string[] }) => {
    const before = now;
    const n = ++seq.current;
    setNow(next);
    try {
      const r = await api.setClass(l.id, next.class, next.channels);
      if (n !== seq.current) return;
      setNow({ class: r.class, channels: r.channels ?? [] });
      setNote(r.warn?.length ? { warn: r.warn } : {});
      await qc.invalidateQueries({ queryKey: ["apps"] });
    } catch (e) {
      if (n !== seq.current) return;
      setNow(before);
      setNote({ error: e instanceof ApiError && e.status === 409 ? t("class.lastTrusted") : `${t("class.failed")}：${errText(e)}` });
    } finally {
      if (n === seq.current) seq.current = 0;
    }
  };
  return { now, note, put };
}

/** The warn lines and a refusal of useClass, under where the change was made. */
export function ClassLines({ note }: { note: ClassNote }) {
  if (!note.warn?.length && !note.error) return null;
  return (
    <div role="status" className="g-fade flex flex-col gap-0.5 pb-2 text-xs leading-5">
      {note.error && <p className="m-0 text-ink-3">{note.error}</p>}
      {note.warn?.map((w) => (
        <WarnLine key={`${w.channel} ${w.nick}`} w={w} />
      ))}
    </div>
  );
}

/** An agent run unattended in a channel given (ClassWarn): the channel, the agent as a name is
 *  drawn inline (@nick and its logo), its mode by the product's name for it. */
export function WarnLine({ w }: { w: ClassWarn }) {
  const [before, after = ""] = t("class.warn", { channel: w.name || w.channel, mode: modeName({ id: w.mode }), agent: "\u0000" }).split("\u0000");
  return (
    <p className="m-0 text-err">
      {before}
      <span className="inline-flex items-baseline gap-1 align-baseline">
        <span>@{w.nick}</span>
        <Logo agent={w.agent} size={12} className="self-center" />
      </span>
      {after}
    </p>
  );
}

/** Where a Bot or an app is paired or set up (kumo, 2026-11-30): one run on Iridium's computer as
 *  its system user reads Iridium's database and key files. Always there; red when it says it is
 *  on Iridium's machine with Iridium's home folder (hostHome: as it reports, likely the same user,
 *  not proof). */
export function BotWarning({ here, className }: { here?: boolean; className?: string }) {
  return <p className={cn("m-0 text-xs leading-5", here ? "text-err" : "text-ink-3", className)}>{t(here ? "bot.sameUserHere" : "bot.sameUser")}</p>;
}
