// 成员 (kumo #733, #736, #752, #755, #760, #766, #772, #897, #930, #971, #974, #994, #1008, #1022):
// one card a member, collapsed by default and unfolding downward on press: 设为管理员, then
// Harness and groups as chips. On a Link, 默认配置 over them is what one with no row of its own has; a row
// of its own may give more or less, there is no Link-level ceiling.
import { useQueryClient } from "@tanstack/react-query";
import { useServer } from "./at";
import { useQuery } from "./api/query";
import { useState, type ComponentProps, type ReactNode } from "react";
import { Plus } from "lucide-react";
import { useApi } from "./api/useapi";
import type { Invite, Login, MachineAccess, MachineMember, RunHolder, ServerLink } from "./api/types.gen";
import { useApps, useMe, isMaster } from "./data";
import { useOwn } from "./github";
import { GroupMark, useShownGroups, useAccessWrite } from "./guest";
import { t, useLang } from "./i18n";
import { AddItemRow } from "./itemrow";
import { ALL, BoundTag, DefaultCard, EMPTY_LINK_DEFAULT, HOST_DEFAULT, HUES, memberKit, MemberCard as Card, Part, ResetKey, Rights, rowOf, type Row } from "./memberparts";
import { LocalNodeHead, PeerMemberRights } from "./peermembers";
import { accessQ, isPersonLogin, peerLoginsQ } from "./machineroster";
import { Unfold } from "./rows";
import { showSecret, useSecret } from "./secrets";
import { errText, toast } from "./toast";
import { AGENTS, Avatar, cn, CopyKey, keep, kept, PeerFace, ServerFace } from "./ui";
import { useBinds } from "./who";

memberKit({ say: t, mark: (w) => <GroupMark w={w} /> });
export { Chips, FoldCard, KindChip, Rights, rowOf, Summary, type Row } from "./memberparts";

/** Live execution badge for a running Bot, channel script, or cron trigger (kumo #1006, #1008). */
export function RunPill({ holder, showChannel }: { holder?: RunHolder | null; showChannel?: boolean }) {
  if (!holder) return null;
  return (
    <span data-run-holder={holder.who} className="inline-flex h-6 shrink-0 items-center gap-1.5 rounded-full pr-2.5 pl-2 text-[11.5px] font-medium" style={{ color: "color-mix(in oklch, var(--run) 82%, var(--ink))", background: "color-mix(in oklch, var(--run) 13%, transparent)", boxShadow: "inset 0 0 0 0.5px color-mix(in oklch, var(--run) 38%, transparent)" }}>
      <span className="size-1.5 shrink-0 g-breathe rounded-full bg-run" aria-hidden />
      <span>{t("actors.running")}</span>
      <span className="opacity-45" aria-hidden>·</span>
      <Avatar src={holder.avatar} name={holder.name} size={15} pattern={holder.who} />
      <span className="max-w-28 truncate">{holder.name}</span>
      {showChannel && holder.channel && <span className="max-w-28 truncate text-ink-3">#{holder.channel}</span>}
    </span>
  );
}

/** The bound sets: each login here with the logins there bound to it, as this node sees them. */
function useBoundSets() {
  const binds = useBinds();
  const sets = new Map<string, string[]>();
  for (const b of binds) {
    if (b.state !== "bound") continue;
    const s = sets.get(b.here) ?? [b.here];
    if (!s.includes(b.there)) s.push(b.there);
    sets.set(b.here, s);
  }
  return [...sets.values()];
}

/** 已绑定 N: the accounts bound together, one colour a set (kumo #752, #760); pressed, the next of
 *  them shines where it is listed. */
export function BindTag({ who }: { who: string }) {
  const sets = useBoundSets();
  const i = sets.findIndex((s) => s.includes(who));
  if (i < 0) return null;
  const set = sets[i]!;
  const at = set.indexOf(who);
  return (
    <BoundTag
      n={set.length}
      hue={i}
      onClick={() => {
        let el: HTMLElement | null = null;
        for (let step = 1; step < set.length; step++) {
          const next = set[(at + step) % set.length]!;
          el = document.querySelector<HTMLElement>(`[data-member="${CSS.escape(next)}"]`);
          if (el) break;
        }
        if (!el) return;
        el.scrollIntoView({ block: "nearest", behavior: "smooth" });
        el.style.setProperty("--flash", HUES[i % HUES.length]!);
        el.classList.remove("member-flash");
        void el.offsetWidth;
        el.classList.add("member-flash");
      }}
    />
  );
}

/** A member's card with what this page knows of its accounts. */
export function MemberCard({ issue, ...p }: Omit<ComponentProps<typeof Card>, "tag" | "bound" | "issue"> & { issue?: { run: () => void; link?: Invite } }) {
  return <Card {...p} tag={<BindTag who={p.who} />} bound={<BoundList who={p.who} />} {...(issue ? { issue: { run: issue.run, shown: <IssuedLink link={issue.link} /> } } : {})} />;
}

/** The link just issued for a member, under its card's keys: shown once, with its copy key. */
function IssuedLink({ link }: { link?: Invite }) {
  const lang = useLang();
  return (
    <Unfold open={!!link}>
      {link && (
        <div className="flex flex-col gap-1 pt-2">
          <div className="flex h-8 items-center gap-1 rounded-md pr-0.5 pl-2.5 shadow-[inset_0_0_0_1px_var(--edge)]">
            <code data-secret className="no-bar min-w-0 flex-1 overflow-x-auto font-mono text-xs whitespace-nowrap text-ink select-all">
              {link.url}
            </code>
            <CopyKey text={link.url} />
          </div>
          <p className="m-0 text-xs text-ink-3">
            {t("secret.issuedHint", { time: new Date(link.expiresAt).toLocaleTimeString(lang === "zh" ? "zh-CN" : "en", { hour: "2-digit", minute: "2-digit" }) })}
          </p>
        </div>
      )}
    </Unfold>
  );
}

/** 签发链接 for a person here who lost their account: the Master's alone, never for itself (kumo,
 *  2026-12-22). */
function useIssue() {
  const api = useApi();
  const me = useMe().data;
  const qc = useQueryClient();
  const secret = useSecret();
  return (l: Login) => {
    if (!isMaster(me) || !me?.public || l.master || l.id === me.login) return {};
    const at = `member:${l.id}`;
    const link = secret && "invite" in secret && secret.at === at ? secret.invite : undefined;
    const run = () =>
      void api.issue(l.id).then(
        (invite) => (showSecret({ invite, at }), qc.invalidateQueries({ queryKey: ["devices", l.id] })),
        (e: unknown) => toast(t("devices.issue"), { error: true, description: errText(e) }),
      );
    return { issue: { run, ...(link ? { link } : {}) } };
  };
}

/** The accounts bound to who (kumo #862). */
function BoundList({ who }: { who: string }) {
  const sets = useBoundSets();
  const apps = useApps().data;
  const me = useMe().data;
  const binds = useBinds();
  const set = sets.find((s) => s.includes(who));
  if (!set || !me) return null;
  const nameOf = (id: string) => {
    const b = binds.find((x) => x.here === id || x.there === id);
    return (b?.here === id ? b.hereName : b?.thereName) || id.slice(id.indexOf("/") + 1);
  };
  return (
    <>
      <div className="mt-2.5 h-px bg-edge" />
      <Part title={t("members.boundAccounts")}>
        {set
          .filter((id) => id !== who)
          .map((id) => {
            const node = id.slice(0, id.indexOf("/"));
            const peer = apps?.apps.find((a) => a.id === node);
            const here = node === me.node;
            const off = !here && !peer?.online;
            return (
              <div key={id} className="flex h-8 items-center gap-2">
                <span className={cn("inline-flex shrink-0 rounded-full transition-[opacity,filter] duration-(--dur-2)", off && "opacity-50 grayscale")}>
                  {here ? <ServerFace size={18} /> : <PeerFace src={peer?.avatar} id={node} name={peer?.name ?? node} size={18} />}
                </span>
                <span className="shrink-0 text-xs text-ink-3">{here ? apps?.ownName || "Iridium" : (peer?.name ?? node)}</span>
                <span className={cn("min-w-0 truncate text-sm", off && "text-ink-3")}>{nameOf(id)}</span>
              </div>
            );
          })}
      </Part>
    </>
  );
}

type PendingEdit = { seq: number; member: MachineMember | null };
const pendingEdits = new Map<string, Map<string, PendingEdit>>();
let editSeq = 0;

function applyPending(old: MachineAccess | undefined, edits: Map<string, PendingEdit>): MachineAccess {
  let users = [...(old?.users ?? [])];
  for (const [who, { member }] of edits) {
    users = users.filter((u) => u.who !== who);
    if (member) users.push(member);
  }
  return { master: old?.master ?? "", users };
}

/** Writes rows of machine: overlays pending writes synchronously on click (0ms) and updates the
 *  shared query cache optimistically without waiting for the round-trip (kumo #950). */
function useRows(machine: string) {
  const api = useApi();
  const qc = useQueryClient();
  const key = accessQ(machine).queryKey;
  const { data, dataUpdatedAt, isFetching } = useQuery(accessQ(machine));
  const [, bump] = useState(0);
  const save = useAccessWrite(machine);
  // By server too: each has a "host" (at.ts).
  const place = `${useServer()}/${machine}`;
  const edits = pendingEdits.get(place);
  const merged = edits?.size ? applyPending(data, edits).users : (data?.users ?? []);
  const byWho = new Map(merged.map((u) => [u.who, u]));
  const stage = (who: string, member: MachineMember | null, op: () => Promise<unknown>) => {
    const prev = qc.getQueryData<MachineAccess>(key);
    let map = pendingEdits.get(place);
    if (!map) {
      map = new Map();
      pendingEdits.set(place, map);
    }
    const seq = ++editSeq;
    map.set(who, { seq, member });
    void qc.cancelQueries({ queryKey: key }, { revert: true });
    qc.setQueryData<MachineAccess>(key, (old) => applyPending(old, map!));
    bump((n) => n + 1);
    save.mutate(op, {
      onSuccess: () => {
        if (map!.get(who)?.seq !== seq) return;
        void qc.invalidateQueries({ queryKey: key }).finally(() => {
          if (map!.get(who)?.seq === seq) {
            map!.delete(who);
            bump((n) => n + 1);
          }
        });
      },
      onError: () => {
        if (map!.get(who)?.seq === seq) {
          map!.delete(who);
          if (prev !== undefined) qc.setQueryData(key, applyPending(prev, map!));
          bump((n) => n + 1);
        }
      },
    });
  };
  return {
    all: merged,
    get: (who: string) => byWho.get(who),
    // A row is written whole: not before it is known what it was (one that just joined, asked for;
    // this device's copy, never answered yet, says it of another time).
    known: (who: string) => dataUpdatedAt > 0 && (byWho.has(who) || !isFetching),
    put: (who: string, r: Row) => {
      const shareLink = machine === "host" && r.admin;
      return stage(
        who,
        {
          who,
          admin: r.admin,
          bash: machine === "host" ? r.admin || r.harness.length > 0 : r.admin,
          all: r.all,
          guilds: r.all ? [] : r.guilds,
          harness: r.harness,
          shareLink,
        },
        () => api.setAccess(machine, who, { ...r, shareLink }),
      );
    },
    drop: (who: string) => stage(who, null, () => api.revokeAccess(machine, who)),
  };
}

/** Who may change rows here: the Master and 管理员; on host, never their own. */
function useEditor(link = false) {
  const me = useMe().data;
  const may = isMaster(me) || !!me?.admin;
  const self = me?.id ?? "";
  return (who: string, master?: boolean) => may && !master && (link || who !== self);
}

/** 本机: pure human members of this node, collapsed by default, with inline removal (kumo #971, #994, #995).
 *  own: what one's own card has more (its passkeys, devices, GitHub). */
export function LocalMembers({ logins, onRemove, own }: { logins: Login[]; onRemove?: (l: Login) => void; own?: (l: Login) => ReactNode }) {
  const self = useOwn();
  const groups = useShownGroups();
  const rows = useRows("host");
  const may = useEditor();
  const issue = useIssue();
  const ordered = [...logins.filter((l) => l.master), ...logins.filter((l) => !l.master)];
  return (
    <div className="flex flex-col gap-1">
      {ordered.map((l) => {
        const who = `${l.app}/${l.id}`;
        const editable = may(who, l.master) && rows.known(who);
        return (
          <MemberCard
            key={who}
            who={who}
            kind="person"
            face={<Avatar src={l.avatar} name={l.name} size={32} />}
            name={l.name}
            master={!!l.master}
            row={rowOf(rows.get(who))}
            deflt={HOST_DEFAULT}
            kinds={AGENTS}
            groups={groups}
            {...(editable ? { write: (r: Row) => rows.put(who, r) } : {})}
            {...(editable && onRemove ? { onRemove: () => onRemove(l) } : {})}
            {...(!l.master ? { first: <LocalNodeHead who={who} />, extra: <PeerMemberRights who={who} /> } : {})}
            {...issue(l)}
            {...(own && who === self ? { own: own(l) } : {})}
          />
        );
      })}
    </div>
  );
}

/** who's rights on machine ("host" or "link:<id>"), in a page of its own or a person's card: the
 *  row its member card has, by the same Rights. On a Link, under them 恢复默认, or 默认 where it has
 *  no row of its own. */
export function AccessRights({ machine, who }: { machine: string; who: string }) {
  const rows = useRows(machine);
  const groups = useShownGroups();
  const link = machine !== "host";
  const own = rowOf(rows.get(who));
  const row = own ?? (link ? (rowOf(rows.get(everyoneOf(who))) ?? EMPTY_LINK_DEFAULT) : HOST_DEFAULT);
  const known = rows.known(who);
  return (
    <>
      <Rights kind="person" row={row} {...(known ? { put: (p: Partial<Row>) => rows.put(who, { ...row, ...p }) } : {})} kinds={AGENTS} groups={groups} groupIds={groups.map((g) => g.id)} />
      {link && known && <div className="mt-2.5 flex h-7 items-center text-xs text-ink-3">{own ? <ResetKey onClick={() => rows.drop(who)} /> : t("members.default")}</div>}
    </>
  );
}

/** The row of 默认配置 for who, "<node>/<login>": "<node>/*". */
const everyoneOf = (who: string) => `${who.slice(0, who.indexOf("/"))}/*`;

const INVITE_HARNESS = "ir:invite-harness";
/** What an invite gives at first: the Harness the last one made here gave, nothing else. */
export function inviteRow(): Row {
  let harness: string[] = [];
  try {
    const was: unknown = JSON.parse(kept(INVITE_HARNESS) ?? "[]");
    if (Array.isArray(was)) harness = was.filter((k) => k === ALL || AGENTS.includes(k));
  } catch {}
  return { admin: false, all: false, guilds: [], harness, shareLink: false };
}
export const keepInviteRow = (r: Row) => keep(INVITE_HARNESS, JSON.stringify(r.harness));
/** A row as an invite says it. */
export const grantOfRow = (r: Row) => ({ admin: r.admin, all: r.all, guilds: r.all ? [] : r.guilds, harness: r.harness });

/** Merges cached peer logins, live peer logins (when online), and explicit roster rows
 *  for a Link into one deduplicated person list so card header counts match expanded rows. */
export function useLinkPeople(l: ServerLink, peerLogins: Login[], online = true) {
  const machine = "link:" + l.id;
  const rows = useRows(machine);
  const peerNode = l.app ?? "";
  const { data: livePeerLogins } = useQuery({ ...peerLoginsQ(peerNode), enabled: !!peerNode && online });

  const byWho = new Map<string, { who: string; name: string; avatar?: string }>();
  for (const p of peerLogins) {
    if (!peerNode || !isPersonLogin(peerNode, p.id)) continue;
    const who = `${peerNode}/${p.id}`;
    byWho.set(who, { who, name: p.name || p.id, ...(p.avatar ? { avatar: p.avatar } : {}) });
  }
  for (const p of livePeerLogins ?? []) {
    if (!peerNode || !isPersonLogin(peerNode, p.id)) continue;
    const who = `${peerNode}/${p.id}`;
    byWho.set(who, { who, name: p.name || p.id, ...(p.avatar ? { avatar: p.avatar } : {}) });
  }
  for (const u of rows.all) {
    if (!u.who || u.who.endsWith("/*") || byWho.has(u.who)) continue;
    const slash = u.who.indexOf("/");
    const login = slash > 0 ? u.who.slice(slash + 1) : u.who;
    byWho.set(u.who, { who: u.who, name: login });
  }
  return { people: [...byWho.values()], byWho, rows };
}

/** A Link's member page: 默认配置, then a card a login; lists all peer logins
 *  (fetched live from the peer when online, merged with cached logins and explicit roster rows)
 *  plus an inline add control for offline or 3-hop logins. */
export function LinkMembers({
  l,
  peerLogins,
  manage = false,
}: {
  l: ServerLink;
  peerLogins: Login[];
  manage?: boolean;
}) {
  const meNode = useMe().data?.node ?? "";
  const allGroups = useShownGroups();
  const may = useEditor(true);
  const peerNode = l.app ?? "";
  const { people, byWho, rows } = useLinkPeople(l, peerLogins);
  const [adding, setAdding] = useState(false);
  const [input, setInput] = useState("");

  const everyone = peerNode ? `${peerNode}/*` : "";
  const deflt = rowOf(rows.get(everyone)) ?? EMPTY_LINK_DEFAULT;

  const typed = input.trim();
  const addTarget = typed ? (typed.includes("/") ? typed : peerNode ? `${peerNode}/${typed}` : "") : "";
  const slash = addTarget.indexOf("/");
  const addNode = slash > 0 ? addTarget.slice(0, slash) : "";
  const addLogin = slash > 0 ? addTarget.slice(slash + 1) : "";
  const canAdd =
    !!addTarget &&
    (addNode === peerNode || (/^[a-z2-7]{16}$/.test(addNode) && addNode !== meNode)) &&
    !addTarget.endsWith("/*") &&
    !byWho.has(addTarget) &&
    isPersonLogin(addNode, addLogin);

  const submitAdd = () => {
    if (!canAdd) return;
    // A row of its own from the start, or it would not be listed: what 默认配置 gives it, which
    // reaches the other Iridium's own logins alone.
    rows.put(addTarget, addNode === peerNode ? deflt : EMPTY_LINK_DEFAULT);
    setInput("");
    setAdding(false);
  };

  return (
    <div className="flex flex-col gap-1">
      {everyone && <DefaultCard who={everyone} row={deflt} kinds={AGENTS} groups={allGroups} {...(manage && may(everyone) && rows.known(everyone) ? { write: (r: Row) => rows.put(everyone, r) } : {})} />}
      {people.length === 0 ? (
        <p className="m-0 px-2.5 py-2 text-xs text-ink-3">{t("manage.none")}</p>
      ) : (
        people.map((p) => {
          const editable = manage && may(p.who) && rows.known(p.who);
          return (
            <MemberCard
              key={p.who}
              who={p.who}
              kind="peer"
              face={<Avatar src={p.avatar} name={p.name} size={32} />}
              name={p.name}
              row={rowOf(rows.get(p.who))}
              deflt={p.who.startsWith(`${peerNode}/`) ? deflt : EMPTY_LINK_DEFAULT}
              kinds={AGENTS}
              groups={allGroups}
              {...(editable ? { write: (r: Row) => rows.put(p.who, r), reset: () => rows.drop(p.who) } : {})}
            />
          );
        })
      )}
      {manage && peerNode && (
        <>
          <AddItemRow id={`link-member-add:${l.id}`} label={t("machines.addUser")} compact onClick={() => setAdding((v) => !v)} />
          <Unfold open={adding}>
            <div className="flex items-center gap-2 px-2 py-1">
              <input
                className="g-field no-ring h-9 min-w-0 flex-1 rounded-md px-2 text-sm"
                aria-label={t("machines.login")}
                placeholder={t("machines.login")}
                value={input}
                onChange={(e) => setInput(e.target.value)}
                onKeyDown={(e) => {
                  if (e.key === "Enter" && canAdd) {
                    e.preventDefault();
                    submitAdd();
                  }
                }}
                autoCapitalize="none"
                autoCorrect="off"
                autoComplete="off"
                spellCheck={false}
              />
              <button
                type="button"
                disabled={!canAdd}
                onClick={submitAdd}
                aria-label={t("machines.addUser")}
                className="g-press g-picked grid size-9 shrink-0 place-items-center rounded-md text-ink disabled:opacity-40"
              >
                <Plus size={15} aria-hidden />
              </button>
            </div>
          </Unfold>
        </>
      )}
    </div>
  );
}
