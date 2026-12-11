// 访客模式 (docs/api.md "身份"; kumo, 2026-11-30, 2026-12-02): a person of this node a guest (only the
// folder groups chosen for it, and channels given by themselves before, and its own computers)
// or not (everything), what an invite, a login's detail in 管理 and an agent's invite need (its
// one channel) choose with, one switch; a Bot's warning where one is paired or set up. One
// implementation for each, wherever it is drawn.
import { Popover } from "@base-ui/react/popover";
import { useQueryClient } from "@tanstack/react-query";
import { Check, ChevronRight, FolderOpen } from "lucide-react";
import { useMemo, useRef, useState, type ReactNode } from "react";
import { ApiError, api } from "./api/client";
import type { Login, Session, Workspace } from "./api/types.gen";
import { Face } from "./chat/channel/face";
import { t } from "./i18n";
import { Field } from "./rows";
import { useList } from "./store";
import { useWorkspaces } from "./data";
import { usePlaces } from "./reorder";
import { buildTree } from "./tree";
import { FIELD_LINE } from "./rows";
import { errText } from "./toast";
import { cn, Logo, MENU_ITEM, PopSurface, Switch, titleOf } from "./ui";

/** A channel a guest may be given: as the server's list marks it (Session.grantable, the guest
 *  route's own test: a channel of its own, not an agent's session). */
export const grantable = (s: Session) => !!s.grantable;

/** The channels offered: those grantable, by name; and any of picked the list has that no
 *  longer is, so that what was given still shows, to be taken off. */
export function offered(list: Session[], picked: readonly string[]): Session[] {
  const name = (s: Session) => titleOf(s).toLowerCase();
  const ok = list.filter(grantable).sort((a, b) => name(a).localeCompare(name(b)) || a.id.localeCompare(b.id));
  const kept = list.filter((s) => picked.includes(s.id) && !grantable(s));
  return [...ok, ...kept];
}

/** What a guest is given: folder groups (each channel of its own in them), and channels by
 *  themselves (given before 2026-12-02, or by an agent's invite, or named among a channel's
 *  people). */
export type Given = { guilds: number[]; channels: string[] };
export const NOTHING: Given = { guilds: [], channels: [] };

/** Whether a form, a guest or not, and what it gives may be sent: not a guest, or a guest given
 *  something. */
export const sendable = (guest: boolean, g: Given) => !guest || g.guilds.length + g.channels.length > 0;

/** 访客模式, one switch (kumo, 2026-12-02: in place of 信任 / 基本). */
export function GuestField({ on, onChange }: { on: boolean; onChange: (on: boolean) => void }) {
  return (
    <Field label={t("guest.mode")}>
      <span className="flex-1" />
      <Switch label={t("guest.mode")} on={on} onChange={onChange} />
    </Field>
  );
}

/** A channel's face, small, as its row in the list has it (sidebar.tsx RowFace): its own, else
 *  its one agent's, else its logo on a disc. */
function ChannelMark({ s, size }: { s: Session; size: number }) {
  const one = s.agents?.length === 1 ? s.agents[0] : undefined;
  const logo = Math.round(size * 0.55);
  const none = one ? <Face id={one.session} agent={one.agent ?? s.agent} size={size} logo={logo} low /> : <Logo agent={s.agent} size={logo} />;
  return (
    <span className="face-c g-disc grid shrink-0 place-items-center overflow-hidden rounded-face" style={{ width: size, height: size }}>
      <Face id={s.id} agent={one?.agent ?? s.agent} size={size} channel none={none} className="place-items-center" low />
    </span>
  );
}

/** One thing a guest may be given, as the picker lists it: a folder group, or a channel:
 *  its id, its name, its face; gone, one given that no longer may be (drawn faint, there to be
 *  taken off). */
export type Grant = { id: string; name: string; face: ReactNode; gone?: boolean };

/** A folder group's mark, as the sidebar's group row has it. */
function FolderMark() {
  return (
    <span className="grid size-4.5 shrink-0 place-items-center text-ink-2">
      <FolderOpen size={15} />
    </span>
  );
}

/** The picker's rows of what a guest is given (kumo, 2026-12-02): every folder group, in
 *  the sidebar's order ("g:<id>"); then the channels it was given by themselves ("c:<id>"),
 *  only while given: taken off, they are not offered again. */
export function folderGrants(groups: Shown[], list: Session[], given: Given): Grant[] {
  // A group given before and not drawn now (emptied, gone): still there, to be taken off.
  const gone = given.guilds.filter((g) => !groups.some((w) => w.id === g)).map((g) => ({ id: `g:${g}`, name: String(g), face: <FolderMark />, gone: true }));
  const gs = [...groups.map((w) => ({ id: `g:${w.id}`, name: w.name, face: <FolderMark /> })), ...gone];
  const chs = given.channels.map((id) => {
    const s = list.find((x) => x.id === id);
    return { id: `c:${id}`, name: s ? titleOf(s) : id, face: s ? <ChannelMark s={s} size={18} /> : <FolderMark />, gone: !s || !grantable(s) || !!s.archived };
  });
  return [...gs, ...chs];
}

/** A folder group as the sidebar draws it: its id and its name there. */
export type Shown = { id: number; name: string };

/** The folder groups the sidebar lists, in its order and by its names (kumo, 2026-12-07: not
 *  every group ever made); the pickers offer these. */
export function shownGroups(list: Session[], ws: Workspace[], places: ReturnType<typeof usePlaces>): Shown[] {
  return buildTree(list, ws, "", Date.now(), new Map(), places).workspaces.flatMap((n) => (n.id !== 0 ? [{ id: n.id, name: n.name }] : []));
}

function useShownGroups(): Shown[] {
  const list = useList() ?? [];
  const ws = useWorkspaces().data ?? [];
  const places = usePlaces();
  return useMemo(() => shownGroups(list, ws, places), [list, ws, places]);
}

/** Picked rows' ids, from what is given and back. */
const idsOf = (g: Given) => [...g.guilds.map((x) => `g:${x}`), ...g.channels.map((x) => `c:${x}`)];
const givenOf = (ids: string[]): Given => ({ guilds: ids.filter((x) => x.startsWith("g:")).map((x) => Number(x.slice(2))), channels: ids.filter((x) => x.startsWith("c:")).map((x) => x.slice(2)) });

/** The folder groups a guest may be given, and the channels it keeps (FolderPicker over the
 *  groups and the list as carried: whole as it opens). */
export function FolderPicker({ given, set }: { given: Given; set: (g: Given) => void }) {
  const list = useList() ?? [];
  const groups = useShownGroups();
  return <GrantPicker label={t("guest.folders")} none={t("guest.noFolders")} options={folderGrants(groups, list, given)} picked={idsOf(given)} set={(ids) => set(givenOf(ids))} />;
}

/** The folder groups a Link shares with the other Iridium (docs/link.md "共享"): the guest's
 *  picker (FolderPicker), its groups alone, none at first. */
export function GroupPicker({ picked, set }: { picked: readonly number[]; set: (gs: number[]) => void }) {
  const list = useList() ?? [];
  const groups = useShownGroups();
  return <GrantPicker label={t("guest.folders")} none={t("guest.noFolders")} options={folderGrants(groups, list, { guilds: [...picked], channels: [] })} picked={picked.map((g) => `g:${g}`)} set={(ids) => set(givenOf(ids).guilds)} />;
}

/** The channels offered (offered), as the picker's rows. */
export const channelGrants = (list: Session[], picked: readonly string[]): Grant[] => offered(list, picked).map((s) => ({ id: s.id, name: titleOf(s), face: <ChannelMark s={s} size={18} />, gone: !grantable(s) || !!s.archived }));

/** The channels a guest may be given (ChannelPicker over the list as carried). */
export function ChannelPicker({ picked, set }: { picked: readonly string[]; set: (ids: string[]) => void }) {
  const list = useList() ?? [];
  return <GrantPicker label={t("guest.channels")} none={t("guest.noChannels")} options={channelGrants(list, picked)} picked={picked} set={set} />;
}

const check = (on: boolean) => <span className="grid size-3.5 shrink-0 place-items-center text-ink">{on && <Check size={14} />}</span>;

/** What a guest is given, a line (kumo, 2026-12-02: not a list taking over the page): its
 *  name, what is picked now; pressed, a popover from it (PopSurface) of the rows offered, a menu's
 *  items with their checks, scrolling, and 确定 at its foot, which sets what was checked; pressed
 *  outside or Esc, as it was. Its rows are what it is given (Grant): their data comes with the
 *  page (the carried list), so it is whole as it opens. */
export function GrantPicker({ label, none, options, picked, set }: { label: string; none: string; options: Grant[]; picked: readonly string[]; set: (ids: string[]) => void }) {
  const [open, setOpen] = useState(false);
  const [now, setNow] = useState<string[]>([]);
  const key = useRef<HTMLButtonElement>(null);
  const names = options.filter((o) => picked.includes(o.id)).map((o) => o.name);
  const flip = (id: string) => setNow((n) => (n.includes(id) ? n.filter((x) => x !== id) : [...n, id]));
  return (
    <Popover.Root open={open} onOpenChange={(o) => (o && setNow([...picked]), setOpen(o))}>
      <Popover.Trigger
        render={
          <button ref={key} type="button" className={cn(FIELD_LINE, "data-popup-open:g-picked-row")}>
            <span className="min-w-0 max-w-[60%] shrink-0 truncate text-sm">{label}</span>
            <span className={cn("min-w-0 flex-1 truncate text-right text-sm", names.length ? "text-ink-2" : "text-ink-3")}>{names.length ? names.join("  ") : t("manage.none")}</span>
            <ChevronRight size={15} className="shrink-0 text-ink-4" />
          </button>
        }
      />
      <PopSurface anchor={key.current} align="end" className="flex max-h-[min(calc(420px*var(--s)),var(--available-height))] w-[min(calc(300px*var(--s)),calc(100vw-16px))] flex-col p-1">
        {options.length ? (
          <div role="group" aria-label={label} className="no-bar min-h-0 flex-1 overflow-y-auto">
            {options.map((o) => {
              const on = now.includes(o.id);
              return (
                <button key={o.id} type="button" role="checkbox" aria-checked={on} onClick={() => flip(o.id)} className={cn(MENU_ITEM, "w-full text-left hover:g-picked-in focus-visible:g-picked-in")}>
                  {check(on)}
                  {o.face}
                  <span className={cn("min-w-0 flex-1 truncate", o.gone && "text-ink-3")}>{o.name}</span>
                </button>
              );
            })}
          </div>
        ) : (
          <p className="m-0 flex h-8 items-center px-2.5 text-sm text-ink-3">{none}</p>
        )}
        <div className="flex shrink-0 justify-end border-t border-edge pt-1 mt-1">
          <button type="button" onClick={() => (set(now), setOpen(false))} className={cn(MENU_ITEM, "w-fit font-medium hover:g-picked-in focus-visible:g-picked-in")}>
            {t("guest.pick")}
          </button>
        </div>
      </PopSurface>
    </Popover.Root>
  );
}

/** What a change of 访客模式 said back: the server's lines on agents run unattended in the
 *  channels given, shown as they are; or why it was not made. */
export type GuestNote = { error?: string };

/** A login's 访客模式 and what a guest is given in 管理, changed at once (PUT …/guest): drawn
 *  changed as it is pressed, put back if refused (one making itself a guest: 409). The answer to the last change is the one kept, whatever order they come back in. */
export type GuestNow = { guest: boolean } & Given;
export function useGuest(l: Login) {
  const qc = useQueryClient();
  const was: GuestNow = { guest: !!l.guest, guilds: l.guilds ?? [], channels: l.channels ?? [] };
  const [now, setNow] = useState<GuestNow>(was);
  const [note, setNote] = useState<GuestNote>({});
  const seq = useRef(0);
  // What the list says changed elsewhere (another page, ir): taken, unless a change is on its way.
  const said = `${was.guest} ${was.guilds.join(",")} ${was.channels.join(",")}`;
  const [seen, setSeen] = useState(said);
  if (said !== seen && seq.current === 0) (setSeen(said), setNow(was));
  const put = async (next: GuestNow) => {
    const before = now;
    const n = ++seq.current;
    setNow(next);
    try {
      const r = await api.setGuest(l.id, next.guest, next.guilds, next.channels);
      if (n !== seq.current) return;
      setNow({ guest: r.guest, guilds: r.guilds ?? [], channels: r.channels ?? [] });
      setNote({});
      await qc.invalidateQueries({ queryKey: ["apps"] });
    } catch (e) {
      if (n !== seq.current) return;
      setNow(before);
      setNote({ error: e instanceof ApiError && e.status === 409 ? t("guest.ownGuest") : `${t("guest.failed")}：${errText(e)}` });
    } finally {
      if (n === seq.current) seq.current = 0;
    }
  };
  return { now, note, put };
}

/** What changing it went wrong with, a faint line; nothing when it went (kumo, 2026-12-03: no
 *  list of the agents run unattended in the channels given, in red). */
export function GuestLines({ note }: { note: GuestNote }) {
  if (!note.error) return null;
  return (
    <p role="status" className="g-fade m-0 pb-2 text-xs leading-5 text-ink-3">
      {note.error}
    </p>
  );
}

