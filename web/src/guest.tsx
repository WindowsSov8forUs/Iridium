import { Popover } from "@base-ui/react/popover";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Check, ChevronRight } from "lucide-react";
import { useMemo, useRef, useState, type ReactNode } from "react";
import { api } from "./api/client";
import type { Color, Login, MachineGrant, Session, Workspace } from "./api/types.gen";
import { Face } from "./chat/channel/face";
import { useFolderColors } from "./colors";
import { useMachines, useMe, useWorkspaces } from "./data";
import { FolderMark } from "./groupcard";
import type { FolderColors } from "./guilds";
import { t } from "./i18n";
import type { Machine } from "./machines";
import { usePlaces } from "./reorder";
import { Field, FIELD_LINE, Unfold } from "./rows";
import { useList } from "./store";
import { errText, toast } from "./toast";
import { buildTree, machineOf } from "./tree";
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


/** Whether a form, a guest or not, and what it gives may be sent: not a guest, or a guest given
 *  something. */
export const sendable = (guest: boolean, g: Given) => !guest || g.guilds.length + g.channels.length > 0;

/** The same grant controls are used for an invite and an existing login. */
export function AccessFields({ value, set, canAdmin, canBash, groups }: { canAdmin?: boolean; canBash?: boolean; groups?: Shown[]; value: MachineGrant; set: (g: MachineGrant) => void }) {
  const me = useMe().data;
  return (
    <>
      {(canAdmin ?? me?.master) && (
        <Field label={t("access.admin")}>
          <Switch label={t("access.admin")} on={!!value.admin} onChange={(admin) => set({ ...value, admin })} />
        </Field>
      )}
      {((canBash ?? me?.bash) || value.bash) && (
        <Field label={t("access.bash")}>
          <Switch label={t("access.bash")} on={!!value.bash} onChange={(bash) => set({ admin: value.admin, bash })} />
        </Field>
      )}
      <Unfold open={!value.bash} bleed>
        <GroupPicker options={groups} picked={value.guilds ?? []} set={(guilds) => set({ ...value, guilds })} />
      </Unfold>
    </>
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

/** A folder group's mark, reusing the sidebar's FolderMark (custom avatar, folder colour, remote badge). */
function GroupMark({ w }: { w?: Pick<Shown, "avatar" | "name" | "color" | "remote" | "m" | "off"> }) {
  return (
    <span className="grid size-4.5 shrink-0 place-items-center">
      <FolderMark open={false} avatar={w?.avatar} name={w?.name} color={w?.color} remote={w?.remote} m={w?.m} off={w?.off} className="text-ink-2" />
    </span>
  );
}

/** The picker's rows of what a guest is given (kumo, 2026-12-02): every folder group, in
 *  the sidebar's order ("g:<id>"); then the channels it was given by themselves ("c:<id>"),
 *  only while given: taken off, they are not offered again. */
export function folderGrants(groups: Shown[], list: Session[], given: Given): Grant[] {
  // A group given before and not drawn now (emptied, gone): still there, to be taken off.
  const gone = given.guilds.filter((g) => !groups.some((w) => w.id === g)).map((g) => ({ id: `g:${g}`, name: String(g), face: <GroupMark />, gone: true }));
  const gs = [...groups.map((w) => ({ id: `g:${w.id}`, name: w.name, face: <GroupMark w={w} /> })), ...gone];
  const chs = given.channels.map((id) => {
    const s = list.find((x) => x.id === id);
    return { id: `c:${id}`, name: s ? titleOf(s) : id, face: s ? <ChannelMark s={s} size={18} /> : <GroupMark />, gone: !s || !grantable(s) || !!s.archived };
  });
  return [...gs, ...chs];
}

/** A folder group as the sidebar draws it: its id, name, avatar, folder colour and remote computer badge. */
export type Shown = { id: number; name: string; avatar?: string; color?: Color; remote?: boolean; m?: Machine; off?: boolean };

/** Map a group (sidebar WsNode or carried Workspace) into the picker's Shown shape. */
export function shownGroup(
  g: { id: number; name: string; root?: string; avatar?: string; color?: Color; machine?: string; offline?: boolean },
  colors: FolderColors = {},
  machines: readonly Machine[] = [],
): Shown {
  const root = g.root ?? "";
  const color = g.color || (root ? colors[root] : undefined);
  const machine = g.machine ?? (root ? machineOf(root) : undefined);
  const m = machine ? machines.find((x) => x.id === machine) : undefined;
  const off = !!machine && (!!g.offline || (!!m && !m.online));
  return {
    id: g.id,
    name: g.name,
    ...(g.avatar ? { avatar: g.avatar } : {}),
    ...(color ? { color } : {}),
    ...(machine ? { remote: true, m, off } : {}),
  };
}

/** The folder groups the sidebar lists, in its order and by its names (kumo, 2026-12-07: not
 *  every group ever made); the pickers offer these. */
export function shownGroups(
  list: Session[],
  ws: Workspace[],
  places: ReturnType<typeof usePlaces>,
  colors: FolderColors = {},
  machines: readonly Machine[] = [],
): Shown[] {
  return buildTree(list, ws, "", Date.now(), new Map(), places).workspaces.flatMap((n) => (n.id !== 0 ? [shownGroup(n, colors, machines)] : []));
}

function useShownGroups(): Shown[] {
  const list = useList() ?? [];
  const ws = useWorkspaces().data ?? [];
  const places = usePlaces();
  const colors = useFolderColors();
  const machines = useMachines();
  return useMemo(() => shownGroups(list, ws, places, colors, machines), [list, ws, places, colors, machines]);
}

/** Picked rows' ids, from what is given and back. */

const givenOf = (ids: string[]): Given => ({ guilds: ids.filter((x) => x.startsWith("g:")).map((x) => Number(x.slice(2))), channels: ids.filter((x) => x.startsWith("c:")).map((x) => x.slice(2)) });

/** A machine grant only selects groups. Individual channels name their members directly. */
export function GroupPicker({ picked, set, options }: { options?: Shown[]; picked: readonly number[]; set: (gs: number[]) => void }) {
  const list = useList() ?? [];
  const groups = useShownGroups();
  return <GrantPicker label={t("guest.folders")} none={t("guest.noFolders")} options={folderGrants(options ?? groups, list, { guilds: [...picked], channels: [] })} picked={picked.map((g) => `g:${g}`)} set={(ids) => set(givenOf(ids).guilds)} />;
}

/** Single-row Link group scope picker combining All / Specific / None into one clean row. */
export function LinkGroupPicker({
  all,
  picked,
  onChange,
}: {
  all: boolean;
  picked: readonly number[];
  onChange: (next: { all: boolean; groups: number[] }) => void;
}) {
  const list = useList() ?? [];
  const groups = useShownGroups();
  const options = folderGrants(groups, list, { guilds: [...picked], channels: [] });
  const [open, setOpen] = useState(false);
  const [draftAll, setDraftAll] = useState(all);
  const [draftIds, setDraftIds] = useState<string[]>([]);
  const key = useRef<HTMLButtonElement>(null);

  const pickedIds = picked.map((g) => `g:${g}`);
  const names = options.filter((o) => pickedIds.includes(o.id)).map((o) => o.name);
  const summary = all ? t("link.groupsAll") : names.length ? names.join("  ") : t("link.groupsNone");
  const muted = !all && !names.length;

  const flip = (id: string) => {
    setDraftAll(false);
    setDraftIds((prev) => (prev.includes(id) ? prev.filter((x) => x !== id) : [...prev, id]));
  };

  return (
    <Popover.Root
      open={open}
      onOpenChange={(o) => {
        if (o) {
          setDraftAll(all);
          setDraftIds(pickedIds);
        }
        setOpen(o);
      }}
    >
      <Popover.Trigger
        render={
          <button ref={key} type="button" aria-label={t("link.groups")} className={cn(FIELD_LINE, "data-popup-open:g-picked-row")}>
            <span className="min-w-0 max-w-[60%] shrink-0 truncate text-sm">{t("link.groups")}</span>
            <span className={cn("min-w-0 flex-1 truncate text-right text-sm", muted ? "text-ink-3" : "text-ink-2")}>{summary}</span>
            <ChevronRight size={15} className="shrink-0 text-ink-4" />
          </button>
        }
      />
      <PopSurface anchor={key.current} align="end" className="flex max-h-[min(calc(420px*var(--s)),var(--available-height))] w-[min(calc(300px*var(--s)),calc(100vw-16px))] flex-col p-1">
        <div role="group" aria-label={t("link.groups")} className="no-bar min-h-0 flex-1 overflow-y-auto">
          <button
            type="button"
            role="checkbox"
            aria-checked={draftAll}
            onClick={() => setDraftAll((v) => !v)}
            className={cn(MENU_ITEM, "w-full text-left font-medium hover:g-picked-in focus-visible:g-picked-in")}
          >
            {check(draftAll)}
            <span className="min-w-0 flex-1 truncate">{t("link.all")}</span>
          </button>
          {options.length > 0 && <div className="my-1 border-t border-edge" />}
          {options.length ? (
            options.map((o) => {
              const on = !draftAll && draftIds.includes(o.id);
              return (
                <button
                  key={o.id}
                  type="button"
                  role="checkbox"
                  aria-checked={draftAll || on}
                  onClick={() => flip(o.id)}
                  className={cn(MENU_ITEM, "w-full text-left hover:g-picked-in focus-visible:g-picked-in", draftAll && "text-ink-3")}
                >
                  {check(draftAll || on)}
                  {o.face}
                  <span className={cn("min-w-0 flex-1 truncate", o.gone && "text-ink-3")}>{o.name}</span>
                </button>
              );
            })
          ) : (
            <p className="m-0 flex h-8 items-center px-2.5 text-sm text-ink-3">{t("guest.noFolders")}</p>
          )}
        </div>
        <div className="mt-1 flex shrink-0 items-center justify-between border-t border-edge pt-1">
          <button
            type="button"
            onClick={() => {
              onChange({ all: false, groups: [] });
              setOpen(false);
            }}
            className={cn(MENU_ITEM, "w-fit text-ink-3 hover:g-picked-in hover:text-ink focus-visible:g-picked-in")}
          >
            {t("link.groupsNone")}
          </button>
          <button
            type="button"
            onClick={() => {
              onChange(draftAll ? { all: true, groups: [] } : { all: false, groups: givenOf(draftIds).guilds });
              setOpen(false);
            }}
            className={cn(MENU_ITEM, "w-fit font-medium hover:g-picked-in focus-visible:g-picked-in")}
          >
            {t("guest.pick")}
          </button>
        </div>
      </PopSurface>
    </Popover.Root>
  );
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

/** Serialize edits for the same login. While saving, show the last choice. */
export function LoginAccess({ login }: { login: Login }) {
  const qc = useQueryClient();
  const who = `${login.app}/${login.id}`;
  const save = useMutation({
    scope: { id: `host-access:${who}` },
    mutationFn: async (grant: MachineGrant) => {
      if (grant.admin || grant.bash || grant.guilds?.length) await api.setAccess("host", who, grant);
      else await api.revokeAccess("host", who);
    },
    onSuccess: () => qc.invalidateQueries({ queryKey: ["apps"] }),
    onError: (error) => toast(t("guest.failed"), { error: true, description: errText(error) }),
  });
  const grant = { admin: login.admin, bash: login.bash, guilds: login.guilds };
  return <AccessFields value={save.isPending ? save.variables : grant} set={(next) => save.mutate(next)} />;
}
