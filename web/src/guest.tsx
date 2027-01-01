import { Popover } from "@base-ui/react/popover";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { ArrowLeftRight, Check, ChevronDown, ChevronLeft, ChevronRight } from "lucide-react";
import { useEffect, useMemo, useRef, useState, type ReactElement, type ReactNode, type RefObject } from "react";
import { type Api } from "./api/client";
import { useApi } from "./api/useapi";
import type { Color, MachineGrant, Me, Session, Workspace } from "./api/types.gen";
import { Face } from "./chat/channel/face";
import { useFolderColors } from "./colors";
import { canUseAll, isMaster, useApps, useMachines, useMe, useWorkspaces } from "./data";
import { MainKey } from "./card";
import { FolderMark } from "./groupcard";
import { GroupChip } from "./groupchip";
import type { FolderColors } from "./guilds";
import { t } from "./i18n";
import type { Machine } from "./machines";
import { PICK_ROW, PickList, PickPop, PickRow } from "./pickpop";
import { usePlaces } from "./reorder";
import { FIELD_LINE } from "./rows";
import { colorVar } from "./tagcolor";
import { rowIn, useList } from "./store";
import { errText, toast } from "./toast";
import { buildTree, machineOf } from "./tree";
import { Avatar, cn, Logo, MENU_ITEM, MENU_PICK_ROW, PopSurface, titleOf } from "./ui";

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


/** Unified access model (Master on host meta; three grantable options: Admin, User, User[Guild]). */
export type AccessTier = "admin" | "user" | "guilds";

export const hasGrant = (g?: { admin?: boolean; bash?: boolean; all?: boolean; guilds?: number[] }) =>
  !!(g?.admin || g?.bash || g?.all || g?.guilds?.length);

/** Shared write path for every access editor: an empty grant revokes access. */
export async function writeAccess(api: Api, machine: string, who: string, grant: MachineGrant) {
  if (hasGrant(grant)) await api.setAccess(machine, who, grant);
  else await api.revokeAccess(machine, who);
}

/** Shared access mutation for a machine (host or link:<id>): serializes server writes per machine,
 *  triggers non-blocking cache invalidation, and surfaces errors as toasts. */
export function useAccessWrite(machine: string, onSaved?: () => void) {
  const qc = useQueryClient();
  const mutationKey = ["accessWrite", machine] as const;
  return useMutation({
    mutationKey,
    scope: { id: "machine:" + machine },
    mutationFn: async (op: () => Promise<unknown>) => {
      await op();
    },
    onSuccess: () => {
      onSaved?.();
      if (qc.isMutating({ mutationKey }) > 1) return;
      void Promise.all([
        qc.invalidateQueries({ queryKey: ["apps"] }),
        qc.invalidateQueries({ queryKey: ["card"] }),
        qc.invalidateQueries({ queryKey: ["machineAccess", machine] }),
        qc.invalidateQueries({ queryKey: ["actors"] }),
        ...(machine.startsWith("phone:") ? [qc.invalidateQueries({ queryKey: ["phones"] })] : []),
      ]);
    },
    onError: (error) => toast(t("guest.failed"), { error: true, description: errText(error) }),
  });
}

/** A member's tier never transfers ownership. */
export function useAccessActions(machine: string, who: string, onSaved?: () => void) {
  const api = useApi();
  const save = useAccessWrite(machine, onSaved);
  const onPick = (grant: MachineGrant) => save.mutate(() => writeAccess(api, machine, who, grant));
  return { onPick, busy: save.isPending };
}

export function tierOf(g?: { admin?: boolean; bash?: boolean; all?: boolean }): AccessTier {
  if (g?.admin) return "admin";
  if (g?.all) return "user";
  return "guilds";
}

export function grantOfTier(tier: AccessTier, guilds?: number[]): MachineGrant {
  switch (tier) {
    case "admin":
      return { admin: true, bash: true, all: true };
    case "user":
      return { admin: false, bash: false, all: true };
    case "guilds":
      return { admin: false, bash: false, all: false, guilds: guilds ?? [] };
  }
}

export function tierLabel(g?: { master?: boolean; admin?: boolean; bash?: boolean; all?: boolean; guilds?: number[] }): string {
  if (!g) return t("access.none");
  if (g.master) return t("access.owner");
  if (g.admin) return t("access.admin");
  // bash alone: it has a Harness (roster.go checkGrant).
  if (g.guilds?.length) return `${t("access.user")} ${g.guilds.length}`;
  if (g.all || g.bash) return t("access.user");
  return t("access.none");
}

/** A use roster: whose it is. */
export type UseRoster = "computer" | "secret" | "phone";

/** A use roster's tiers (docs/access.md): each row uses it (a computer's: its files and terminals,
 *  or Computer Use with them); 管理 manages its roster too. Its wildcard row (<本机>/*) uses it alone. */
export const useTiers = (use: UseRoster, wildcard?: boolean) =>
  use === "phone"
    ? [{ label: t("access.use"), cap: t("access.useCap"), admin: false, icu: false }]
    : [
        ...(use === "computer"
          ? [
              { label: t("access.shell"), cap: t("access.shellCap"), admin: false, icu: false },
              { label: "Computer Use", cap: t("access.icuCap"), admin: false, icu: true },
            ]
          : [{ label: t("access.use"), cap: t("access.useCap"), admin: false, icu: false }]),
        ...(wildcard ? [] : [{ label: t("access.manage"), cap: t("access.manageCap"), admin: true, icu: use === "computer" }]),
      ];

/** A row of such a roster, in a word: Master, 管理 or 使用. */
export const useLabel = (g?: { master?: boolean; admin?: boolean; bash?: boolean; icu?: boolean }, use?: UseRoster) =>
  !g ? t("access.none") : g.master ? t("access.owner") : g.admin ? t("access.manage") : g.bash ? (use === "computer" ? (g.icu ? "Computer Use" : t("access.shell")) : t("access.use")) : t("access.none");

export function tierDesc(tier: AccessTier | "master", isLink = false): string {
  switch (tier) {
    case "master":
    case "admin":
      return t(isLink ? "access.capLinkAdmin" : "access.capAdmin");
    case "user":
      return t(isLink ? "access.capLinkAll" : "access.capAll");
    case "guilds":
      return t(isLink ? "access.capLinkGroups" : "access.capGroups");
  }
}

export function tierCaps(g?: { master?: boolean; admin?: boolean; bash?: boolean; all?: boolean; guilds?: number[] }, isLink = false): string {
  if (!g) return "";
  if (g.master) return tierDesc("master", isLink);
  if (!g.admin && !g.all && !g.guilds?.length) return "";
  return tierDesc(tierOf(g), isLink);
}

export function canEditAccess(me: Me | null | undefined, who: string, target: { master?: boolean; admin?: boolean; bash?: boolean }, isLink = false) {
  if (!me || (!isLink && who === me.id) || target.master) return false;
  return !!me.admin;
}

function accessTierOptions(
  me: Me | undefined,
  current: AccessTier | undefined,
  { wildcard, groups }: { wildcard?: boolean; groups?: Shown[] },
): { value: AccessTier; label: string }[] {
  const allowAdmin = !wildcard && (isMaster(me) || !!me?.admin);
  const allowUser = canUseAll(me);
  const options: { value: AccessTier; label: string }[] = [];
  if (allowAdmin) options.push({ value: "admin", label: t("access.admin") });
  if (allowUser || current === "user") options.push({ value: "user", label: t("access.user") });
  if (!groups || groups.length > 0 || current === "guilds") options.push({ value: "guilds", label: t("access.groupsOnly") });
  return options;
}

/** Immediate-apply tier menu shared by AccessPopover and PersonCard: clicking a tier applies it
 *  right away; picking User[Guild] slides in-place to a live group checklist where clearing the
 *  last group revokes access (empty grant). */
export function AccessMenu({
  value,
  onPick,
  onDone,
  onBack,
  title,
  wildcard,
  isLink,
  groups,
  busy,
  tiers = true,
  bind,
  use,
  dropOnly,
}: {
  value?: MachineGrant;
  onPick: (g: MachineGrant) => void;
  onDone?: () => void;
  onBack?: () => void;
  title?: string;
  wildcard?: boolean;
  isLink?: boolean;
  groups?: Shown[];
  busy?: boolean;
  /** Whether the tiers are offered (the caller may set them). */
  tiers?: boolean;
  /** A person of a linked node this login may be bound to: 这是我, last, after a line. */
  bind?: BindTo;
  /** A computer's or a credential's roster (docs/access.md): 使用, or 管理 its roster too; its
   *  wildcard row, 使用 alone. */
  use?: UseRoster;
  /** A row that may only be taken off: another node's everyone, which is no longer given. */
  dropOnly?: boolean;
}) {
  const me = useMe().data;
  const list = useList() ?? [];
  const allGroups = useShownGroups();
  const [view, setView] = useState<"tiers" | "guilds" | "bind">("tiers");
  const granted = hasGrant(value);
  const current = granted ? tierOf(value) : undefined;
  const resolvedGroups = groups ?? allGroups;
  const options = accessTierOptions(me, current, { wildcard, groups });
  const pickedGuilds = current === "guilds" ? (value?.guilds ?? []) : [];
  const groupRows = folderGrants(resolvedGroups, list, { guilds: [...pickedGuilds], channels: [] });

  const pickTier = (tier: AccessTier) => {
    if (tier === "guilds") {
      if (resolvedGroups.length === 1 && current !== "guilds") {
        onPick(grantOfTier("guilds", [resolvedGroups[0]!.id]));
        onDone?.();
        return;
      }
      setView("guilds");
      return;
    }
    onPick(grantOfTier(tier));
    onDone?.();
  };

  const toggleGuild = (id: number) => {
    const next = pickedGuilds.includes(id) ? pickedGuilds.filter((g) => g !== id) : [...pickedGuilds, id];
    onPick(grantOfTier("guilds", next));
    if (next.length === 0) onDone?.();
  };

  if (view === "bind" && bind) return <BindPage to={bind} onBack={() => setView("tiers")} onDone={onDone} />;

  if (view === "guilds") {
    return (
      <div className="g-slide flex min-h-0 flex-1 flex-col">
        <div className="flex items-center gap-1 pb-1">
          <button
            type="button"
            onClick={() => setView("tiers")}
            className="g-press flex h-7 items-center gap-0.5 rounded-md pr-2 pl-1 text-xs text-ink-3 hover:g-picked-in hover:text-ink pointer-coarse:h-9"
          >
            <ChevronLeft size={14} />
            {t("nav.back")}
          </button>
          <span className="min-w-0 flex-1 truncate pr-2 text-right text-xs font-medium text-ink-2">{t("access.groupsOnly")}</span>
        </div>
        <div role="group" aria-label={t("guest.folders")} className="no-bar min-h-0 flex-1 overflow-y-auto">
          {groupRows.length ? (
            groupRows.map((o) => {
              const gid = Number(o.id.slice(2));
              const on = current === "guilds" && pickedGuilds.includes(gid);
              return (
                <button
                  key={o.id}
                  type="button"
                  role="checkbox"
                  aria-checked={on}
                  disabled={busy}
                  onClick={() => toggleGuild(gid)}
                  className={cn(MENU_ITEM, "w-full text-left hover:g-picked-in focus-visible:g-picked-in")}
                >
                  {check(on)}
                  {o.face}
                  <span className={cn("min-w-0 flex-1 truncate", o.gone && "text-ink-3")}>{o.name}</span>
                </button>
              );
            })
          ) : (
            <p className="m-0 flex h-8 items-center px-2.5 text-sm text-ink-3">{t("guest.noFolders")}</p>
          )}
        </div>
      </div>
    );
  }

  return (
    <div className="flex min-h-0 flex-1 flex-col">
      {onBack && (
        <div className="flex items-center gap-1 pb-1">
          <button
            type="button"
            onClick={onBack}
            className="g-press flex h-7 items-center gap-0.5 rounded-md pr-2 pl-1 text-xs text-ink-3 hover:g-picked-in hover:text-ink pointer-coarse:h-9"
          >
            <ChevronLeft size={14} />
            {t("nav.back")}
          </button>
          {title && <span className="min-w-0 flex-1 truncate pr-2 text-right text-xs text-ink-3">{title}</span>}
        </div>
      )}
      <div role="menu" aria-label={t("access.tier")} className="flex flex-col">
        {tiers && use && !dropOnly && useTiers(use, wildcard).map((opt) => {
          const selected = granted && !!value?.admin === opt.admin && (opt.admin || !!value?.icu === opt.icu);
          return (
            <button
              key={opt.label}
              type="button"
              role="menuitemradio"
              aria-checked={selected}
              disabled={busy}
              onClick={() => (onPick({ admin: opt.admin, bash: true, ...(use === "computer" ? { icu: opt.icu } : {}) }), onDone?.())}
              className={cn(MENU_PICK_ROW, "w-full text-left hover:g-picked-in focus-visible:g-picked-in")}
            >
              <span className="flex min-w-0 flex-1 flex-col">
                <span className={cn("truncate", selected && "font-medium")}>{opt.label}</span>
                <span className="text-xs text-ink-3">{opt.cap}</span>
              </span>
              {selected && <Check size={14} className="shrink-0 text-ink" aria-hidden />}
            </button>
          );
        })}
        {tiers && !use && options.map((opt) => {
          const selected = current === opt.value;
          const cap = tierDesc(opt.value, isLink);
          return (
            <button
              key={opt.value}
              type="button"
              role="menuitemradio"
              aria-checked={selected}
              disabled={busy}
              onClick={() => pickTier(opt.value)}
              className={cn(MENU_PICK_ROW, "w-full text-left hover:g-picked-in focus-visible:g-picked-in")}
            >
              <span className="flex min-w-0 flex-1 flex-col">
                <span className={cn("truncate", selected && "font-medium")}>{opt.label}</span>
                {cap && <span className="text-xs text-ink-3">{cap}</span>}
              </span>
              {selected && <Check size={14} className="shrink-0 text-ink" aria-hidden />}
              {opt.value === "guilds" && <ChevronRight size={14} className="shrink-0 text-ink-4" aria-hidden />}
            </button>
          );
        })}
        {tiers && granted && (
          <button
            type="button"
            role="menuitem"
            disabled={busy}
            onClick={() => {
              onPick(grantOfTier("guilds", []));
              onDone?.();
            }}
            className={cn(MENU_ITEM, "mt-1 w-full text-left text-err hover:g-picked-in focus-visible:g-picked-in")}
          >
            <span>{t("machines.remove")}</span>
          </button>
        )}
        {bind && (
          <>
            {tiers && <div role="separator" className="mx-2.5 my-1 border-t border-(--edge)" />}
            <button type="button" role="menuitem" onClick={() => setView("bind")} className={cn(MENU_ITEM, "w-full text-left hover:g-picked-in focus-visible:g-picked-in")}>
              <ArrowLeftRight size={14} className="shrink-0 text-ink-3" aria-hidden />
              <span className="min-w-0 flex-1 truncate">{t("bind.me")}</span>
              <ChevronRight size={14} className="shrink-0 text-ink-4" aria-hidden />
            </button>
          </>
        )}
      </div>
    </div>
  );
}

/** A person of a linked node one may be (docs/link.md "账号绑定"): its whole ID, name and face,
 *  its node's name. */
export type BindTo = { there: string; name: string; avatar?: string; node: string };

/** 这是我's page (the menu's next page, as 仅限组 is): the two faces, this login's and that one's,
 *  each its node's name under it; one line of what it does; 发送 asks that login there. */
function BindPage({ to, onBack, onDone }: { to: BindTo; onBack: () => void; onDone?: () => void }) {
  const api = useApi();
  const me = useMe().data;
  const own = useApps().data?.ownName ?? "";
  const [busy, setBusy] = useState(false);
  const send = async () => {
    setBusy(true);
    try {
      await api.askBind(to.there);
      onDone?.();
    } catch (e) {
      toast(t("guest.failed"), { error: true, description: errText(e) });
    } finally {
      setBusy(false);
    }
  };
  const side = (name: string, node: string, avatar?: string, pattern?: string) => (
    <div className="flex min-w-0 flex-col items-center gap-1 px-1 py-2 text-center">
      <Avatar src={avatar} name={name} size={40} {...(pattern ? { pattern } : {})} />
      <span className="max-w-full truncate text-sm font-medium">{name}</span>
      <span className="max-w-full truncate text-xs text-ink-3">{node}</span>
    </div>
  );
  return (
    <div className="g-slide flex min-h-0 flex-1 flex-col">
      <div className="flex items-center gap-1 pb-1">
        <button
          type="button"
          onClick={onBack}
          className="g-press flex h-7 items-center gap-0.5 rounded-md pr-2 pl-1 text-xs text-ink-3 hover:g-picked-in hover:text-ink pointer-coarse:h-9"
        >
          <ChevronLeft size={14} />
          {t("nav.back")}
        </button>
        <span className="min-w-0 flex-1 truncate pr-2 text-right text-xs font-medium text-ink-2">{t("bind.me")}</span>
      </div>
      <div className="grid grid-cols-2 gap-1">
        {side(me?.name ?? "", own, me?.avatar, me?.id)}
        {side(to.name, to.node, to.avatar, to.there)}
      </div>
      <p className="m-0 px-2 py-1 text-xs text-ink-3">{t("bind.note")}</p>
      <div className="flex justify-end px-1 pt-1 pb-0.5">
        <MainKey busy={busy} disabled={busy} onClick={() => void send()}>
          {t("bind.send")}
        </MainKey>
      </div>
    </div>
  );
}

/** 我的账号's 绑定 (kumo #460): the people of the linked node, one pressed going to 这是我's page
 *  (BindPage), as a roster row's menu does; in place, the page not moved. */
export function BindPicker({ people, children }: { people: BindTo[]; children: (triggerProps: Record<string, unknown>) => ReactElement }) {
  const [open, setOpen] = useState(false);
  const [to, setTo] = useState<BindTo>();
  return (
    <Popover.Root open={open} onOpenChange={(o) => (setOpen(o), o || setTo(undefined))}>
      <Popover.Trigger render={(props) => children(props as Record<string, unknown>)} />
      <PopSurface
        align="end"
        className="flex max-h-[min(calc(420px*var(--s)),var(--available-height))] w-[min(calc(300px*var(--s)),calc(100vw-16px))] flex-col p-1"
      >
        {to ? (
          <BindPage to={to} onBack={() => setTo(undefined)} onDone={() => setOpen(false)} />
        ) : (
          <div role="menu" aria-label={t("bind.start")} className="no-bar flex min-h-0 flex-col overflow-y-auto">
            {people.map((p) => (
              <button key={p.there} type="button" role="menuitem" onClick={() => setTo(p)} className={cn(MENU_ITEM, "w-full gap-2 text-left hover:g-picked-in focus-visible:g-picked-in")}>
                <Avatar src={p.avatar} name={p.name} size={20} pattern={p.there} />
                <span className="min-w-0 flex-1 truncate">{p.name}</span>
                <ChevronRight size={14} className="shrink-0 text-ink-4" aria-hidden />
              </button>
            ))}
          </div>
        )}
      </PopSurface>
    </Popover.Root>
  );
}

/** Immediate-apply tier selector popover (PopSurface + Popover.Trigger) owning access write,
 *  cache invalidation, and error toasts. Using Base UI's Popover.Trigger keeps
 *  open/close toggle and anchor positioning consistent across desktop and touch. */
export function AccessPopover({
  machine,
  who,
  value,
  wildcard,
  isLink,
  groups,
  disabled,
  nativeButton = true,
  defaultOpen,
  onOpenChange,
  onSaved,
  tiers,
  bind,
  use,
  dropOnly,
  children,
}: {
  machine: string;
  who: string;
  tiers?: boolean;
  use?: UseRoster;
  dropOnly?: boolean;
  bind?: BindTo;
  value?: MachineGrant;
  wildcard?: boolean;
  isLink?: boolean;
  groups?: Shown[];
  disabled?: boolean;
  nativeButton?: boolean;
  defaultOpen?: boolean;
  onOpenChange?: (open: boolean) => void;
  onSaved?: () => void;
  children: (props: { open: boolean; busy: boolean; triggerProps: Record<string, unknown> }) => ReactElement;
}) {
  const { onPick, busy } = useAccessActions(machine, who, onSaved);
  const [open, setOpen] = useState(!!defaultOpen);
  const updateOpen = (next: boolean) => {
    setOpen(next);
    onOpenChange?.(next);
  };
  return (
    <Popover.Root open={open} onOpenChange={updateOpen}>
      <Popover.Trigger
        disabled={disabled}
        nativeButton={nativeButton}
        render={(props) => children({ open, busy, triggerProps: props as Record<string, unknown> })}
      />
      <PopSurface
        align="end"
        className="flex max-h-[min(calc(420px*var(--s)),var(--available-height))] w-[min(calc(300px*var(--s)),calc(100vw-16px))] flex-col p-1"
      >
        <div className="flex min-h-0 flex-1 flex-col" onClick={(e) => e.stopPropagation()}>
          {open && (
            <AccessMenu
              value={value}
              onPick={onPick}
              onDone={() => updateOpen(false)}
              wildcard={wildcard}
              isLink={isLink}
              groups={groups}
              busy={busy}
              {...(tiers !== undefined ? { tiers } : {})}
              {...(bind ? { bind } : {})}
              {...(use ? { use } : {})}
              {...(dropOnly ? { dropOnly } : {})}
            />
          )}
        </div>
      </PopSurface>
    </Popover.Root>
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
export type Grant = { id: string; name: string; face: ReactNode; hue?: string; gone?: boolean };

/** A folder group's mark, reusing the sidebar's FolderMark (custom avatar, folder colour, remote badge). */
export function GroupMark({ w }: { w?: Pick<Shown, "avatar" | "name" | "color" | "remote" | "m" | "off"> }) {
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
  const gs = [...groups.map((w) => ({ id: `g:${w.id}`, name: w.name, face: <GroupMark w={w} />, ...(w.color ? { hue: colorVar(w.color) } : {}) })), ...gone];
  const chs = given.channels.map((id) => {
    const s = rowIn(list, id);
    return { id: `c:${id}`, name: s ? titleOf(s) : id, face: s ? <ChannelMark s={s} size={18} /> : <GroupMark />, gone: !s || !grantable(s) || !!s.archived };
  });
  return [...gs, ...chs];
}

/** A folder group as the sidebar draws it: its id, name, avatar, folder colour and remote computer badge. */
export { GroupChip };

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

export function useShownGroups(): Shown[] {
  const list = useList();
  const ws = useWorkspaces().data ?? [];
  const places = usePlaces();
  const colors = useFolderColors();
  const machines = useMachines();
  return useMemo(() => shownGroups(list ?? [], ws, places, colors, machines), [list, ws, places, colors, machines]);
}

/** Picked rows' ids, from what is given and back. */

const givenOf = (ids: string[]): Given => ({ guilds: ids.filter((x) => x.startsWith("g:")).map((x) => Number(x.slice(2))), channels: ids.filter((x) => x.startsWith("c:")).map((x) => x.slice(2)) });

/** A machine grant only selects groups. Individual channels name their members directly. */
export function GroupPicker({ picked, set, options }: { options?: Shown[]; picked: readonly number[]; set: (gs: number[]) => void }) {
  const list = useList() ?? [];
  const groups = useShownGroups();
  return <GrantPicker label={t("guest.folders")} none={t("guest.noFolders")} options={folderGrants(options ?? groups, list, { guilds: [...picked], channels: [] })} picked={picked.map((g) => `g:${g}`)} set={(ids) => set(givenOf(ids).guilds)} />;
}

/** Count children overflowing a single-row flex container's right edge without layout thrash. */
function useOverflowCount(ref: RefObject<HTMLDivElement | null>, count: number): number {
  const [hidden, setHidden] = useState(0);
  useEffect(() => {
    const el = ref.current;
    if (!el) return;
    let raf = 0;
    const measure = () => {
      raf = 0;
      const right = el.getBoundingClientRect().right;
      if (right <= 0) {
        setHidden((p) => (p === 0 ? p : 0));
        return;
      }
      let n = 0;
      for (const child of el.children) {
        if (child.getBoundingClientRect().right > right - 2) n++;
      }
      setHidden((p) => (p === n ? p : n));
    };
    const schedule = () => {
      if (!raf) raf = requestAnimationFrame(measure);
    };
    schedule();
    if (typeof ResizeObserver === "undefined") {
      return () => {
        if (raf) cancelAnimationFrame(raf);
      };
    }
    const ro = new ResizeObserver(schedule);
    ro.observe(el);
    return () => {
      if (raf) cancelAnimationFrame(raf);
      ro.disconnect();
    };
  }, [ref, count]);
  return hidden;
}

/** The folder groups a Link shares: single ordered row of chips (no wrap, no scrollbar) with a
 *  right-side "More" trigger opening a vertical searchable checklist with a stable frame height. */
export function LinkGroupPicker({
  all,
  picked,
  declined = [],
  onChange,
  onTake,
}: {
  all: boolean;
  picked: readonly number[];
  /** Sharing all, those the other Iridium declined (不接受此共享, kumo #440, #484): unlit, the
   *  rest lit; pressed, shared again (onTake). */
  declined?: readonly number[];
  onChange?: (next: { all: boolean; groups: number[] }) => void;
  onTake?: (declined: number[]) => void;
}) {
  const list = useList() ?? [];
  const groups = useShownGroups();
  const options = useMemo(() => folderGrants(groups, list, { guilds: [...picked], channels: [] }), [groups, list, picked]);
  const visible = useMemo(() => options.filter((o) => !all || !o.gone), [options, all]);
  const items = useMemo(() => visible.map((o) => ({ key: o.id, find: o.name, it: o })), [visible]);
  const trackRef = useRef<HTMLDivElement>(null);
  const moreKey = useRef<HTMLButtonElement>(null);
  const [open, setOpen] = useState(false);
  const hidden = useOverflowCount(trackRef, visible.length + 1);

  const ids = (o: Grant) => Number(o.id.slice(2));
  const flip = (id: number) => onChange?.({ all: false, groups: picked.includes(id) ? picked.filter((g) => g !== id) : [...picked, id] });
  const toggleAll = () => onChange?.({ all: !all, groups: all ? [...picked] : [] });


  return (
    <div className="mx-2.5 my-1 flex min-w-0 items-center gap-1.5 rounded-full bg-(--tray) px-2 py-1">
      <div
        ref={trackRef}
        role="group"
        aria-label={t("link.groups")}
        className={cn(
          "no-bar flex min-w-0 flex-1 flex-nowrap items-center gap-1 overflow-hidden",
          hidden > 0 && "[mask-image:linear-gradient(to_right,#000_calc(100%-24px),transparent)]",
        )}
      >
        <GroupChip name={t("link.groupsAll")} on={all} {...(onChange ? { onClick: toggleAll } : {})} />
        {visible.map((o) =>
          all ? (
            <GroupChip key={o.id} face={o.face} name={o.name} {...(o.hue ? { hue: o.hue } : {})} on={!declined.includes(ids(o))} disabled={!declined.includes(ids(o))} {...(onTake && declined.includes(ids(o)) ? { onClick: () => onTake(declined.filter((g) => g !== ids(o))) } : {})} />
          ) : (
            <GroupChip key={o.id} face={o.face} name={o.name} {...(o.hue ? { hue: o.hue } : {})} on={picked.includes(ids(o))} {...(onChange ? { onClick: () => flip(ids(o)) } : {})} />
          ),
        )}
      </div>
      {visible.length > 0 && (
        <Popover.Root open={open} onOpenChange={setOpen}>
          <Popover.Trigger
            render={
              <button
                ref={moreKey}
                type="button"
                data-link-groups-more=""
                aria-label={t("top.more")}
                className="g-press g-dock-on group flex h-6.5 shrink-0 items-center gap-1 rounded-full px-2.5 text-xs font-medium text-ink-2 whitespace-nowrap transition-[color,background-color,box-shadow] duration-(--dur-2) hover:text-ink data-popup-open:text-ink"
              >
                <span>{t("top.more")}</span>
                {hidden > 0 && <span className="text-[11px] font-normal text-ink-3 tabular-nums">+{hidden}</span>}
                <ChevronDown size={12} aria-hidden className="shrink-0 text-ink-3 transition-transform duration-(--dur-2) group-data-popup-open:rotate-z-180" />
              </button>
            }
          />
          <PickPop anchor={moreKey.current} align="end">
            <PickList
              label={t("link.groups")}
              search={t("group.search")}
              clearLabel={t("nav.close")}
              emptyLabel={t("managed.noMatch")}
              items={items}
              lead={
                <PickRow role="checkbox" aria-checked={all} disabled={!onChange} onPick={toggleAll}>
                  <span className="min-w-0 flex-1 truncate font-medium">{t("link.groupsAll")}</span>
                  {check(all)}
                </PickRow>
              }
            >
              {(o) => {
                const id = ids(o);
                const isDeclined = declined.includes(id);
                const on = all ? !isDeclined : picked.includes(id);
                const act = () => (all ? onTake?.(declined.filter((g) => g !== id)) : flip(id));
                return (
                  <PickRow key={o.id} role="checkbox" aria-checked={on} disabled={!(all ? onTake && isDeclined : onChange)} onPick={act}>
                    {o.face}
                    <span className={cn("min-w-0 flex-1 truncate", o.gone && "text-ink-3")}>{o.name}</span>
                    {check(on)}
                  </PickRow>
                );
              }}
            </PickList>
          </PickPop>
        </Popover.Root>
      )}
    </div>
  );
}

/** Read-only single-row strip of received Link groups with right-side "More" vertical search view. */
export function LinkGroupStrip({
  all,
  folders = [],
}: {
  all?: boolean;
  folders?: readonly { id: number; name: string; avatar?: string; color?: Color }[];
}) {
  const trackRef = useRef<HTMLDivElement>(null);
  const moreKey = useRef<HTMLButtonElement>(null);
  const [open, setOpen] = useState(false);
  const hidden = useOverflowCount(trackRef, all ? 1 : folders.length);
  const items = useMemo(() => folders.map((g) => ({ key: String(g.id), find: g.name, it: g })), [folders]);

  if (all) {
    return (
      <div className="flex items-center gap-1 px-2.5 py-1">
        <GroupChip name={t("link.groupsAll")} on />
      </div>
    );
  }
  if (!folders.length) {
    return (
      <div className="flex items-center gap-1 px-2.5 py-1">
        <span className="flex h-7 items-center text-xs text-ink-3">{t("link.groupsNone")}</span>
      </div>
    );
  }

  return (
    <div className="flex min-w-0 items-center gap-1.5 px-2.5 py-1">
      <div
        ref={trackRef}
        className={cn(
          "no-bar flex min-w-0 flex-1 flex-nowrap items-center gap-1 overflow-hidden py-0.5",
          hidden > 0 && "[mask-image:linear-gradient(to_right,#000_calc(100%-24px),transparent)]",
        )}
      >
        {folders.map((g) => (
          <GroupChip key={g.id} face={<GroupMark w={{ name: g.name, ...(g.avatar ? { avatar: g.avatar } : {}), ...(g.color ? { color: g.color } : {}) }} />} name={g.name} on />
        ))}
      </div>
      {(hidden > 0 || folders.length > 3) && (
        <Popover.Root open={open} onOpenChange={setOpen}>
          <Popover.Trigger
            render={
              <button
                ref={moreKey}
                type="button"
                aria-label={t("top.more")}
                className="g-press g-tag group flex h-7 shrink-0 items-center gap-1 rounded-full px-2.5 text-xs font-medium text-ink-2 whitespace-nowrap transition-[color,background-color,box-shadow] duration-(--dur-2) hover:text-ink data-popup-open:g-picked data-popup-open:text-ink"
              >
                <span>{t("top.more")}</span>
                {hidden > 0 && <span className="text-[11px] font-normal text-ink-3 tabular-nums">+{hidden}</span>}
                <ChevronDown size={12} aria-hidden className="shrink-0 text-ink-3 transition-transform duration-(--dur-2) group-data-popup-open:rotate-z-180" />
              </button>
            }
          />
          <PickPop anchor={moreKey.current} align="end">
            <PickList label={t("link.groups")} search={t("group.search")} clearLabel={t("nav.close")} emptyLabel={t("managed.noMatch")} items={items}>
              {(g) => (
                <div key={g.id} className={PICK_ROW}>
                  <GroupMark w={{ name: g.name, ...(g.avatar ? { avatar: g.avatar } : {}), ...(g.color ? { color: g.color } : {}) }} />
                  <span className="min-w-0 flex-1 truncate">{g.name}</span>
                </div>
              )}
            </PickList>
          </PickPop>
        </Popover.Root>
      )}
    </div>
  );
}

/** The channels offered (offered), as the picker's rows. */
export const channelGrants = (list: Session[], picked: readonly string[]): Grant[] => offered(list, picked).map((s) => ({ id: s.id, name: titleOf(s), face: <ChannelMark s={s} size={18} />, gone: !grantable(s) || !!s.archived }));

/** The channels a guest may be given, or a Bot joins (label; ChannelPicker over the list as carried). */
export function ChannelPicker({ label = t("guest.channels"), picked, set }: { label?: string; picked: readonly string[]; set: (ids: string[]) => void }) {
  const list = useList() ?? [];
  return <GrantPicker label={label} none={t("guest.noChannels")} options={channelGrants(list, picked)} picked={picked} set={set} />;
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
