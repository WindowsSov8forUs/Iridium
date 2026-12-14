import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useQuery } from "./api/query";
import { Menu } from "@base-ui/react/menu";
import { ChevronDown, Crown, Trash2 } from "lucide-react";
import { useState } from "react";
import { api } from "./api/client";
import type { Agent, Login, MachineGrant, ServerLink } from "./api/types.gen";
import { ofWeb } from "./apps";
import { isSeat } from "./chat/channel/setup";
import { who } from "./who";
import { MainKey, SecondKey } from "./card";
import { useFolderColors } from "./colors";
import { useApps, useMachines, useMe } from "./data";
import { AccessFields, GroupPicker, shownGroup } from "./guest";
import { useGuilds } from "./guilds";
import { t } from "./i18n";
import { Pills } from "./pills";
import { FIELD_LINE, Field, Unfold } from "./rows";
import { errText, toast } from "./toast";
import { AGENTS, cn, MENU_ITEM, MenuPortal, SureKey, Switch } from "./ui";

const box = "g-field no-ring h-9 min-w-0 flex-1 rounded-md px-2 text-sm";

function useAccessWrite(machine: string) {
  const qc = useQueryClient();
  return useMutation({
    scope: { id: "machine:" + machine },
    mutationFn: async (op: () => Promise<unknown>) => {
      await op();
    },
    onSuccess: () => Promise.all([qc.invalidateQueries({ queryKey: ["apps"] }), qc.invalidateQueries({ queryKey: ["machineAccess", machine] })]),
    onError: (error) => toast(t("guest.failed"), { error: true, description: errText(error) }),
  });
}

type Choice = { id: string; name: string };

function LoginMenu({ label, choices, pick, value }: { label: string; choices: Choice[]; pick: (id: string) => void; value?: string }) {
  return (
    <Menu.Root>
      <Menu.Trigger aria-label={value ? label + " · " + value : label} className={cn(FIELD_LINE, "data-popup-open:g-picked-row", value === undefined ? "size-10 shrink-0 justify-center" : "w-full")}>
        {value ? (
          <span className="min-w-0 flex-1 py-1 text-sm break-words">{value}</span>
        ) : (
          value !== undefined && (
            <>
              <span className="min-w-0 max-w-[60%] truncate text-sm">{label}</span>
              <span className="min-w-0 flex-1 truncate text-right text-sm text-ink-3">{t("manage.none")}</span>
            </>
          )
        )}
        <ChevronDown size={15} aria-hidden="true" className="shrink-0 text-ink-3" />
      </Menu.Trigger>
      <MenuPortal>
        <Menu.Positioner side="bottom" align="end" sideOffset={4} collisionPadding={8} className="z-50">
          <Menu.Popup
            aria-label={label}
            className="g-unfold glass thick float no-bar max-h-[min(24rem,var(--available-height))] w-[min(17rem,var(--available-width))] overflow-y-auto rounded-lg p-1.5 text-ink outline-none"
          >
            {choices.map(({ id, name }) => (
              <Menu.Item key={id} nativeButton render={<button type="button" />} className={cn(MENU_ITEM, "w-full text-left")} onClick={() => pick(id)}>
                <span className="min-w-0 truncate">{name}</span>
              </Menu.Item>
            ))}
          </Menu.Popup>
        </Menu.Positioner>
      </MenuPortal>
    </Menu.Root>
  );
}

function isPersonLogin(node: string, id: string) {
  return !!id && !isSeat(id) && who(node + "/" + id).kind === "person" && !AGENTS.includes(id as Agent);
}

/** The provider appoints a login on the receiving node. It may not have spoken here yet. */
export function MachineMaster({ machine, node, current, name, candidates, clear }: { clear?: () => void; machine: string; node: string; current?: string; name?: string; candidates: Login[] }) {
  const [open, setOpen] = useState(false);
  const [input, setInput] = useState("");
  const choices = candidates.filter((l) => node + "/" + l.id !== current && isPersonLogin(node, l.id));
  const save = useAccessWrite(machine);
  const login = input.trim();
  const who = login.includes("/") ? login : node + "/" + login;
  const valid = login && who !== current && who.startsWith(node + "/") && isPersonLogin(node, who.slice(node.length + 1));
  return (
    <>
      <div className="flex items-center gap-2">
        <div className="flex min-w-0 flex-1 flex-col">
          <Field label={clear ? t("manage.owner") : t("access.owner")} open={open} onClick={() => setOpen(!open)}>
            <span className="truncate">{name || candidates.find((l) => node + "/" + l.id === current)?.name || current || t("manage.none")}</span>
          </Field>
        </div>
        {clear && <SecondKey onClick={clear}>{t("apps.notMine")}</SecondKey>}
      </div>
      <Unfold open={open}>
        <div className="flex items-center gap-2 px-2 py-1">
          <input
            className={box}
            aria-label={t("machines.login")}
            placeholder={t("machines.login")}
            value={input}
            onChange={(e) => setInput(e.target.value)}
            autoCapitalize="none"
            autoCorrect="off"
            autoComplete="off"
            spellCheck={false}
          />
          {choices.length > 0 && <LoginMenu label={t("machines.login")} choices={choices} pick={setInput} />}
          {valid && (
            <SureKey
              key={who}
              className="size-9"
              label={t("access.master")}
              sure={t("access.confirm")}
              run={() =>
                save.mutate(() => api.setMaster(machine, who), {
                  onSuccess: () => {
                    setOpen(false);
                    setInput("");
                  },
                })
              }
            >
              <Crown size={16} />
            </SureKey>
          )}
        </div>
      </Unfold>
    </>
  );
}

/** Concise human-readable rights summary for host machine rosters. */
export function grantSummary(r: MachineGrant) {
  return [r.admin ? t("access.admin") : "", r.bash ? t("access.bash") : r.guilds?.length ? t("guest.folders") + " · " + r.guilds.length : ""].filter(Boolean).join(" · ");
}

/** Human-readable two-tier rights summary for Link rosters: Full share vs Groups only. */
export function linkGrantSummary(r: MachineGrant) {
  if (r.bash) return t("link.grantFull");
  if (r.guilds?.length) return `${t("link.grantGroups")} · ${r.guilds.length}`;
  return "";
}

function LinkGrantEditor({
  who,
  existing,
  draft,
  setDraft,
  canBash,
  groups,
  busy,
  onSave,
  onRemove,
}: {
  who: string;
  existing: boolean;
  draft: MachineGrant;
  setDraft: (g: MachineGrant) => void;
  canBash: boolean;
  groups: { id: number; name: string }[];
  busy: boolean;
  onSave: () => void;
  onRemove: () => void;
}) {
  const tier: "full" | "groups" = draft.bash ? "full" : "groups";
  const pickTier = (next: "full" | "groups") => {
    if (next === "full") {
      setDraft({ bash: true, guilds: undefined });
    } else {
      const initial = draft.guilds?.length ? draft.guilds : groups.length === 1 ? [groups[0]!.id] : [];
      setDraft({ bash: false, guilds: initial });
    }
  };
  const hasRight = !!(draft.bash || draft.guilds?.length);
  return (
    <div className="px-2">
      {canBash && (
        <Field label={t("link.grantScope")}>
          <Pills
            label={t("link.grantScope")}
            value={tier}
            onChange={pickTier}
            options={[
              { value: "full", label: t("link.grantFull") },
              ...(groups.length > 0 || !canBash ? [{ value: "groups" as const, label: t("link.grantGroups") }] : []),
            ]}
          />
        </Field>
      )}
      {tier === "groups" && (
        <GroupPicker
          options={groups}
          picked={draft.guilds ?? []}
          set={(guilds) => setDraft({ bash: false, guilds })}
        />
      )}
      <div className="flex min-h-12 items-center justify-end gap-2">
        {existing && (
          <SureKey className="size-9" label={t("machines.remove")} sure={t("term.revokeSure")} run={onRemove}>
            <Trash2 size={15} />
          </SureKey>
        )}
        <MainKey busy={busy} disabled={!who || !hasRight} onClick={onSave}>
          {t("manage.save")}
        </MainKey>
      </div>
    </div>
  );
}

function GrantEditor({
  who,
  existing,
  draft,
  setDraft,
  canAdmin,
  canBash,
  groups,
  busy,
  onSave,
  onRemove,
}: {
  who: string;
  existing: boolean;
  draft: MachineGrant;
  setDraft: (g: MachineGrant) => void;
  canAdmin: boolean;
  canBash: boolean;
  groups?: { id: number; name: string }[];
  busy: boolean;
  onSave: () => void;
  onRemove: () => void;
}) {
  const hasRight = !!(draft.admin || draft.bash || draft.guilds?.length);
  return (
    <div className="px-2">
      <AccessFields value={draft} set={setDraft} canAdmin={canAdmin} canBash={canBash} groups={groups} />
      <div className="flex min-h-12 items-center justify-end gap-2">
        {existing && (
          <SureKey className="size-9" label={t("machines.remove")} sure={t("term.revokeSure")} run={onRemove}>
            <Trash2 size={15} />
          </SureKey>
        )}
        <MainKey busy={busy} disabled={!who || !hasRight} onClick={onSave}>
          {t("manage.save")}
        </MainKey>
      </div>
    </div>
  );
}

/** Access roster for the host machine; host logins come from the apps query. */
export function MachineRoster({ machine }: { machine: string }) {
  const me = useMe().data;
  const people = (useApps().data?.logins ?? []).filter(ofWeb);
  const [editing, setEditing] = useState("");
  const [draft, setDraft] = useState<MachineGrant>({});
  const [candidate, setCandidate] = useState("");
  const save = useAccessWrite(machine);
  if (!me) return null;
  const full = (l: Login) => me.node + "/" + l.id;
  const master = people.find((l) => l.master)?.id;
  const owns = !!me.master;
  const manages = owns || !!me.admin;
  const mayBash = owns || !!me.bash;
  const label = (id: string) => people.find((l) => full(l) === id)?.name ?? id;
  const rows = people.filter((l) => !l.master && (l.admin || l.bash || l.guilds?.length)).map((l) => ({ who: full(l), admin: !!l.admin, bash: !!l.bash, guilds: l.guilds }));
  const masterID = master ? me.node + "/" + master : "";
  const choices = people.map(full).filter((who) => who !== masterID && !rows.some((r) => r.who === who));
  const change = (who: string, g: MachineGrant = {}) => {
    setEditing(who);
    setDraft({ admin: g.admin, bash: g.bash, guilds: g.guilds });
  };
  const editor = (who: string, existing: boolean) => (
    <GrantEditor
      who={who}
      existing={existing}
      draft={draft}
      setDraft={setDraft}
      canAdmin={owns}
      canBash={mayBash}
      busy={save.isPending}
      onRemove={() => save.mutate(() => api.revokeAccess(machine, who), { onSuccess: () => setEditing("") })}
      onSave={() =>
        save.mutate(() => api.setAccess(machine, who, draft), {
          onSuccess: () => {
            setEditing("");
            setCandidate("");
          },
        })
      }
    />
  );
  return (
    <section className="py-2" aria-label={t("machines.roster")}>
      <div className="px-2 py-1 text-xs text-ink-3">{t("machines.roster")}</div>
      {!me.local && masterID && (
        <Field label={t("access.owner")}>
          <span className="truncate">{label(masterID)}</span>
        </Field>
      )}
      {me.local && <MachineMaster machine="host" node={me.node} current={masterID} candidates={people} />}
      {rows.map((r) => {
        const editable = manages && (owns || !r.admin) && r.who !== me.id;
        const selected = editing === r.who;
        return (
          <div key={r.who}>
            <Field label={label(r.who)} onClick={editable ? () => change(selected ? "" : r.who, r) : undefined} open={selected}>
              <span className="truncate text-ink-3">{grantSummary(r)}</span>
            </Field>
            {selected && editable && editor(r.who, true)}
          </div>
        );
      })}
      {manages && choices.length > 0 && (
        <>
          <LoginMenu
            label={t("machines.addUser")}
            choices={choices.map((id) => ({ id, name: label(id) }))}
            value={editing === "+" && choices.includes(candidate) ? label(candidate) : ""}
            pick={(id) => {
              setCandidate(id);
              change("+");
            }}
          />
          {editing === "+" && choices.includes(candidate) && editor(candidate, false)}
        </>
      )}
    </section>
  );
}

export const linkAccessQ = (id: string) => ({
  queryKey: ["machineAccess", "link:" + id] as const,
  queryFn: () => api.access("link:" + id),
  meta: { inside: true },
});

/** Provider-side roster for an outgoing Link (link:<id>): toggle wildcard access for everyone on
 *  the peer node, or add/edit/remove individual peer logins directly in the provider access table. */
export function LinkRoster({ link, peerName, candidates, headless }: { link: ServerLink; peerName: string; candidates: Login[]; headless?: boolean }) {
  const me = useMe().data;
  const machine = "link:" + link.id;
  const node = link.app ?? "";
  const { data } = useQuery({ ...linkAccessQ(link.id), enabled: !!node && !link.pairing });
  const guilds = useGuilds();
  const colors = useFolderColors();
  const machines = useMachines();
  const [editing, setEditing] = useState("");
  const [draft, setDraft] = useState<MachineGrant>({});
  const [input, setInput] = useState("");
  const save = useAccessWrite(machine);
  if (!me || !node || link.pairing) return null;

  const owns = !!me.local || !!me.master;
  const manages = owns || !!me.admin;
  const mayBash = owns || !!me.bash;
  const allGuilds = (guilds?.guilds ?? []).map((g) => shownGroup({ ...g, root: g.path }, colors, machines));
  const allowedGroups = (link.all ? allGuilds : allGuilds.filter((g) => link.groups?.includes(g.id))).filter((g) => mayBash || me.guilds?.includes(g.id));
  const users = data?.users ?? [];
  const wildcard = node + "/*";
  const wild = users.find((u) => u.who === wildcard);
  const memberRows = users.filter((u) => u.who !== wildcard);
  const full = (l: Login) => node + "/" + l.id;
  const personCandidates = candidates.filter((l) => isPersonLogin(node, l.id));
  const label = (id: string) => (id === wildcard ? t("link.peerEveryone", { node: peerName }) : (personCandidates.find((l) => full(l) === id)?.name ?? id));
  const menuChoices = personCandidates.filter((l) => !memberRows.some((r) => r.who === full(l))).map((l) => ({ id: l.id, name: l.name }));

  const openEditor = (who: string, g: MachineGrant = {}) => {
    setEditing(who);
    setDraft({ bash: !!g.bash, guilds: g.bash ? undefined : g.guilds });
  };
  const toggleWildcard = (on: boolean) => {
    if (!manages) return;
    if (!on) {
      save.mutate(() => api.revokeAccess(machine, wildcard), { onSuccess: () => editing === wildcard && setEditing("") });
      return;
    }
    if (mayBash) {
      save.mutate(() => api.setAccess(machine, wildcard, { bash: true }));
    } else if (allowedGroups.length) {
      save.mutate(() => api.setAccess(machine, wildcard, { guilds: allowedGroups.map((g) => g.id) }));
    } else {
      openEditor(wildcard, {});
    }
  };

  const typed = input.trim();
  const targetWho = typed ? (typed.includes("/") ? typed : node + "/" + typed) : "";
  const validNew = !!targetWho && targetWho.startsWith(node + "/") && targetWho !== wildcard && !memberRows.some((r) => r.who === targetWho) && isPersonLogin(node, targetWho.slice(node.length + 1));

  const renderEditor = (who: string, existing: boolean) => (
    <LinkGrantEditor
      who={who}
      existing={existing}
      draft={draft}
      setDraft={setDraft}
      canBash={mayBash}
      groups={allowedGroups}
      busy={save.isPending}
      onRemove={() => save.mutate(() => api.revokeAccess(machine, who), { onSuccess: () => setEditing("") })}
      onSave={() =>
        save.mutate(
          () => api.setAccess(machine, who, draft.bash ? { bash: true } : { bash: false, guilds: draft.guilds }),
          {
            onSuccess: () => {
              setEditing("");
              setInput("");
            },
          },
        )
      }
    />
  );

  return (
    <section className={headless ? undefined : "py-2"} aria-label={t("link.whoUses")}>
      {!headless && <div className="px-2 py-1 text-xs text-ink-3">{t("link.whoUses")}</div>}
      <Field label={t("link.peerEveryone", { node: peerName })}>
        {wild && manages && (allowedGroups.length > 0 || !mayBash) ? (
          <button
            type="button"
            onClick={() => openEditor(editing === wildcard ? "" : wildcard, wild)}
            aria-expanded={editing === wildcard}
            className="g-press truncate rounded-md px-1.5 py-0.5 text-xs text-ink-3 outline-none hover:g-picked hover:text-ink"
          >
            {linkGrantSummary(wild)}
          </button>
        ) : (
          wild && <span className="truncate text-ink-3">{linkGrantSummary(wild)}</span>
        )}
        {manages ? (
          <Switch label={t("link.peerEveryone", { node: peerName })} on={!!wild} onChange={toggleWildcard} />
        ) : (
          !wild && <span className="text-ink-3">{t("manage.off")}</span>
        )}
      </Field>
      {wild && manages && (
        <Unfold open={editing === wildcard}>{renderEditor(wildcard, true)}</Unfold>
      )}
      {memberRows.map((r) => {
        const editable = manages;
        const selected = editing === r.who;
        return (
          <div key={r.who}>
            <Field label={label(r.who)} onClick={editable ? () => openEditor(selected ? "" : r.who, r) : undefined} open={selected}>
              <span className="truncate text-ink-3">{linkGrantSummary(r)}</span>
            </Field>
            {selected && editable && renderEditor(r.who, true)}
          </div>
        );
      })}
      {manages && (
        <>
          <Field label={t("machines.addUser")} open={editing === "+"} onClick={() => (editing === "+" ? setEditing("") : openEditor("+", { bash: mayBash }))}>
            {null}
          </Field>
          <Unfold open={editing === "+"}>
            <div className="flex items-center gap-2 px-2 py-1">
              <input
                className={box}
                aria-label={t("machines.login")}
                placeholder={t("machines.login")}
                value={input}
                onChange={(e) => setInput(e.target.value)}
                autoCapitalize="none"
                autoCorrect="off"
                autoComplete="off"
                spellCheck={false}
              />
              {menuChoices.length > 0 && <LoginMenu label={t("machines.login")} choices={menuChoices} pick={setInput} />}
            </div>
            {renderEditor(validNew ? targetWho : "", false)}
          </Unfold>
        </>
      )}
    </section>
  );
}
