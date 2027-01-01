// 权限配置 of 应用设置 (internal/desktop/members.go): each Iridium this computer is given to, folded;
// in it its members, the member page's own cards (memberparts.tsx). 电脑: the terminal and Computer
// Use, each its own, Link or no Link; with Link the rest of a member's rights on this computer.
import { Popover } from "@base-ui/react/popover";
import { Folder, Laptop, Monitor, Plus, Users } from "lucide-react";
import { useEffect, useRef, useState, type ReactNode } from "react";
import type { Color } from "../api/types.gen";
import type { Shown } from "../guest";
import { GroupChip } from "../groupchip";
import { BoundTag, DefaultCard, EMPTY_LINK_DEFAULT, FoldCard, HOST_DEFAULT, memberKit, MemberCard, Part, Summary, type Row } from "../memberparts";
import { colorVar } from "../tagcolor";
import { AGENTS, IconKey, PopSurface, Switch, TerminalIcon, cn } from "../ui";
import { ask } from "./bridge";
import { ServerCorner } from "./sideface";
import type { ConsoleMods, ConsolePeer, ConsoleState, Roster, RosterMember, RosterPlace, RosterRow } from "./state";
import { Lamp } from "./telemetry";
import { w } from "./words";

const WORDS: Record<string, string> = {
  "members.bound": "已绑定 {n}",
  "members.adminTag": "管理员",
  "members.manage": "设为管理员",
  "members.groups": "群组",
  "members.all": "全部",
  "members.noHarness": "无 Harness",
  "members.allGroups": "全部群组",
  "members.groupCount": "{n} 个群组",
  "members.noGroups": "无群组",
  "members.default": "默认",
  "members.reset": "恢复默认",
  "members.defaultAccess": "默认配置",
  "top.more": "更多",
  "group.search": "搜索群组",
  "members.search": "搜索",
  "managed.noMatch": "无匹配项",
  "nav.close": "关闭",
};
memberKit({
  say: (key, vars) => w(WORDS[key] ?? key, vars),
  mark: (g) =>
    g.avatar ? (
      <img src={g.avatar} alt="" draggable={false} className="face-c size-4.5 object-cover" />
    ) : (
      <Folder size={15} className={g.color ? "fill-current/25" : "text-ink-3"} style={g.color ? { color: colorVar(g.color) } : undefined} />
    ),
});

/** A row to write: of the Link with nothing in it but who, it is taken back (恢复默认). */
type Write = { who: string; shell?: boolean } & RosterRow;
/** Sends rows and shows them at once. */
export type Grant = (url: string, pc: boolean, rows: Write[]) => void;

const rowOf = (r?: RosterRow): Row | undefined => r && { admin: !!r.admin, all: !!r.all, guilds: r.guilds ?? [], harness: r.harness ?? [], shareLink: false };
const rosterRow = (r: Row): RosterRow => ({ admin: r.admin, all: r.all, guilds: r.guilds, harness: r.harness });

/** The cards with rows as they are asked to be, before the app has read them again. */
export function granted(r: Roster, url: string, pc: boolean, rows: Write[]): Roster {
  const put = (m: RosterMember): RosterMember => {
    const x = rows.find((y) => y.who === m.who);
    if (!x) return m;
    const { who: _, shell, ...row } = x;
    const none = pc ? !shell && !row.icu : !row.harness;
    const { [pc ? "pc" : "node"]: __, ...rest } = m;
    return none ? rest : { ...rest, [pc ? "pc" : "node"]: row };
  };
  return { ...r, places: (r.places ?? []).map((p) => (p.url === url ? { ...p, members: p.members.map(put) } : p)) };
}

const PC = [
  { k: "shell", name: "终端与文件", icon: (n: number) => <TerminalIcon size={n} /> },
  { k: "icu", name: "Computer Use", icon: (n: number) => <Monitor size={n} strokeWidth={2} /> },
] as const;

function Member({ p, name, m, mods, groups, grant }: { p: RosterPlace; name: string; m: RosterMember; mods: ConsoleMods; groups: Shown[]; grant: Grant }) {
  const here = p.url === "";
  const everyone = p.members.find((x) => x.every);
  // Another Iridium's has a row at the Link only where the Link's own page gave it one.
  const node = p.hasNode && !m.every && (!m.of || !!m.node);
  // Bound to a login there: that one's rights at the computer, changed at its row.
  const one = m.as ? p.members.find((x) => x.who === m.as) : undefined;
  const as = m.pc ? undefined : one;
  const row = rowOf(m.node);
  // What one with no row has (docs/access.md "默认配置").
  const deflt = here ? HOST_DEFAULT : ((m.of ? undefined : rowOf(everyone?.node)) ?? EMPTY_LINK_DEFAULT);

  // Its Master and one who runs the computer there have both, whatever is written; what everyone
  // has, each has.
  const at = as ?? m;
  const whole = !!at.owner || !!at.pc?.admin;
  const wide = m.every || (m.of && !as) ? undefined : everyone?.pc;
  const has = { shell: whole || !!at.pc || !!wide, icu: whole || !!at.pc?.icu || !!wide?.icu };
  const flip = (k: "shell" | "icu") => {
    const on = !has[k];
    grant(p.url, true, [{ who: m.who, shell: k === "icu" || on, icu: k === "icu" && on }]);
  };
  const lent = PC.filter((x) => mods[x.k].on);
  const marks = p.hasPc ? lent.filter((x) => has[x.k]) : [];

  const pc = p.hasPc && (
    <Part title={w("电脑")}>
      <div role="group" aria-label={w("电脑")} className="flex flex-wrap gap-1.5">
        {lent.map((x) => {
          const held = !p.editPc || !!as || whole || !!(x.k === "shell" ? wide || (has.icu && mods.icu.on) : wide?.icu);
          return <GroupChip key={x.k} on={has[x.k]} face={x.icon(14)} name={w(x.name)} {...(held ? { disabled: true } : { onClick: () => flip(x.k) })} />;
        })}
      </div>
      {node && <div className="mt-3 mb-1 h-px bg-edge" />}
    </Part>
  );
  const icons = marks.length > 0 && (
    <span className="flex items-center gap-1 text-ink-2">
      {marks.map((x) => (
        <span key={x.k} className="grid" aria-label={w(x.name)}>
          {x.icon(13)}
        </span>
      ))}
    </span>
  );
  const rank = m.master || (at.owner && !node) ? "Master" : (node ? row?.admin : at.pc?.admin) ? w("管理员") : "";
  const lead = (rank || icons) && (
    <span className="flex items-center gap-2">
      {rank && <span>{rank}</span>}
      {icons}
    </span>
  );
  const summary = node ? (
    <Summary row={m.master ? { ...HOST_DEFAULT, all: true } : (row ?? deflt)} kinds={AGENTS} groups={groups} deflt={!here && !row} lead={lead || undefined} />
  ) : (
    <span className="flex h-[18px] items-center text-[11.5px] text-ink-3">{lead || (p.hasPc && !p.waiting && w("无权限"))}</span>
  );
  const bound = m.bound ?? (one ? [{ node: name, name: one.name }] : []);
  return (
    <MemberCard
      who={m.who}
      kind="person"
      face={m.every ? <span className="g-disc grid size-8 place-items-center rounded-full text-ink-2"><Users size={16} /></span> : <ServerCorner srv={{ title: m.name, ...(m.avatar ? { face: m.avatar } : {}) }} size={32} />}
      name={m.every ? w("全体成员") : m.name}
      master={!!m.master}
      row={row}
      deflt={deflt}
      kinds={AGENTS}
      groups={groups}
      write={(next) => grant(p.url, false, [{ who: m.who, ...rosterRow(next) }])}
      {...(here || !node ? {} : { reset: () => grant(p.url, false, [{ who: m.who }]) })}
      summary={summary}
      first={pc}
      {...(here ? {} : { noRights: !node })}
      {...(node ? {} : { admin: whole })}
      {...(bound.length ? { tag: <BoundTag n={bound.length} hue={Math.max(0, p.members.filter((x) => x.bound?.length).indexOf(one ?? m))} /> } : {})}
      bound={
        bound.length > 0 && (
          <Part title={w("已绑定的账号")}>
            {bound.map((b) => (
              <div key={b.node + b.name} className="flex h-8 items-center gap-2">
                <span className="shrink-0 text-xs text-ink-3">{b.node}</span>
                <span className="min-w-0 truncate text-sm">{b.name}</span>
              </div>
            ))}
          </Part>
        )
      }
    />
  );
}

function PlaceCard({ p, peer, st, groups, grant, open }: { p: RosterPlace | undefined; peer?: ConsolePeer; st: ConsoleState; groups: Shown[]; grant: Grant; open: boolean }) {
  const [on, setOn] = useState(open);
  const box = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (!open) return;
    setOn(true);
    box.current?.scrollIntoView?.({ block: "nearest" });
  }, [open]);
  const members = p?.members.filter((m) => !m.of && (!m.every || m.pc)) ?? [];
  // Those of other Iridiums, a card each: linked there, or named by a row alone.
  const others = p?.members.filter((m) => m.of) ?? [];
  const peers = [...(p?.peers ?? []), ...[...new Set(others.map((m) => m.of!))].filter((id) => !p?.peers?.some((x) => x.id === id)).map((id) => ({ id, name: id, avatar: undefined }))]
    .map((x) => ({ ...x, members: others.filter((m) => m.of === x.id) }))
    .filter((x) => x.members.length > 0);
  const everyone = p?.hasNode ? p.members.find((m) => m.every) : undefined;
  const name = peer?.name ?? w("本机");
  // It opens on what is in it, whole: pressed before that is read, it opens as it comes.
  const bare = members.length === 0 && !p?.invite;
  const busy = !p || (bare && !!p.waiting);
  return (
    <div ref={box}>
      <FoldCard
        open={on && !bare}
        onOpenChange={() => setOn(!on)}
        busy={busy}
        bare={bare}
        ariaLabel={name}
        bodyClass="pr-2 pb-2 pl-11 @max-[600px]:pl-1.5"
        head={
          <>
            {peer ? <ServerCorner srv={{ title: peer.name, ...(peer.face ? { face: peer.face } : {}) }} size={36} /> : <span className="g-disc grid size-9 shrink-0 place-items-center rounded-full text-ink-2"><Laptop size={18} /></span>}
            <span className="flex min-w-0 flex-1 flex-col">
              <span className="truncate text-sm leading-5 font-medium">{peer ? w("来自 {name} 的成员", { name }) : name}</span>
              <span className={cn("h-[18px] truncate text-[11.5px] text-ink-3", p?.error && "text-err")}>{p ? (p.error ? w(p.error) : p.waiting ? w("连接中") : w("{n} 个", { n: members.length })) : w("读取中")}</span>
            </span>
            {peer && <Lamp tone={peer.online ? "on" : "off"} />}
          </>
        }
      >
        <div className="flex flex-col gap-1">
          {p && everyone && <DefaultCard who={`default:${everyone.who}`} row={rowOf(everyone.node) ?? EMPTY_LINK_DEFAULT} kinds={AGENTS} groups={groups} write={(next) => grant(p.url, false, [{ who: everyone.who, ...rosterRow(next) }])} />}
          {p && members.map((m) => <Member key={m.who} p={p} name={name} m={m} mods={st.mod} groups={groups} grant={grant} />)}
          {p?.invite && (
            <button type="button" onClick={() => ask("ir:console:people:" + p.url)} className="g-press flex h-[52px] w-full items-center gap-2.5 rounded-xl px-2.5 text-left text-sm text-ink-3 hover:g-picked hover:text-ink">
              <span className="g-disc grid size-8 shrink-0 place-items-center rounded-full">
                <Plus size={18} />
              </span>
              {p.url ? w("添加成员") : w("邀请")}
            </button>
          )}
          {p && peers.map((x) => (
            <FoldCard
              key={x.id}
              who={`of:${x.id}`}
              defaultOpen={x.members.some((m) => m.pc || m.node)}
              bodyClass="pr-1 pb-2 pl-[42px] @max-[600px]:pl-1.5"
              head={
                <>
                  <ServerCorner srv={{ title: x.name, ...(x.avatar ? { face: x.avatar } : {}) }} size={32} />
                  <span className="flex min-w-0 flex-1 flex-col">
                    <span className="truncate text-sm leading-5">{w("来自 {name} 的成员", { name: x.name })}</span>
                    <span className="h-[18px] truncate text-[11.5px] text-ink-3">{w("{n} 个", { n: x.members.length })}</span>
                  </span>
                </>
              }
            >
              <div className="flex flex-col gap-1">
                {x.members.map((m) => <Member key={m.who} p={p} name={name} m={m} mods={st.mod} groups={groups} grant={grant} />)}
              </div>
            </FoldCard>
          ))}
        </div>
      </FoldCard>
    </div>
  );
}

/** + of 权限配置: which of the rail's this computer is given to, and a new one. open: as it comes
 *  (asked for by one this computer is not given to). */
export function GiveKey({ peers, give, open }: { peers: ConsolePeer[]; give: (url: string, on: boolean) => void; open?: boolean }) {
  if (peers.length === 0)
    return (
      <IconKey label={w("添加服务器")} onClick={() => ask("ir:add")}>
        <Plus size={17} />
      </IconKey>
    );
  return (
    <Popover.Root defaultOpen={!!open}>
      <Popover.Trigger render={<IconKey label={w("开放的服务器")} />}>
        <Plus size={17} />
      </Popover.Trigger>
      <PopSurface side="bottom" align="end" className="flex max-h-[var(--available-height)] w-64 flex-col overflow-y-auto p-1.5">
        {peers.map((p) => (
          <div key={p.url} className="flex h-10 shrink-0 items-center gap-2 rounded-md px-2 text-sm hover:g-picked-in">
            <ServerCorner srv={{ title: p.name, ...(p.face ? { face: p.face } : {}) }} size={22} />
            <span className="min-w-0 flex-1 truncate">{p.name}</span>
            {!p.given && p.standby && (
              <button
                type="button"
                onClick={() => give(p.url, false)}
                className="g-press shrink-0 rounded px-1.5 py-0.5 text-xs text-ink-2 hover:g-picked hover:text-ink"
              >
                {w("断开")}
              </button>
            )}
            <Switch label={p.name} on={!!p.given} onChange={(on) => give(p.url, on)} />
          </div>
        ))}
        <button type="button" onClick={() => ask("ir:add")} className="g-press flex h-10 shrink-0 items-center gap-2.5 rounded-md px-2 text-left text-sm text-ink-2 hover:g-picked-in hover:text-ink">
          <span className="grid size-[22px] place-items-center">
            <Plus size={16} />
          </span>
          {w("添加服务器")}
        </button>
      </PopSurface>
    </Popover.Root>
  );
}

/** The cards. open: the one asked for (the rail's menu, a found row). */
export function Places({ st, roster, grant, give, open, error }: { st: ConsoleState; roster: Roster; grant: Grant; give?: (url: string, on: boolean) => void; open?: string; error?: ReactNode }) {
  const { shell, icu, agent, web } = st.mod;
  const at = (url: string) => roster.places?.find((p) => p.url === url);
  const groups: Shown[] = (roster.node.groups ?? []).map((g) => ({ id: g.id, name: g.name, ...(g.avatar ? { avatar: g.avatar } : {}), ...(g.color ? { color: g.color as Color } : {}) }));
  const lent = shell.on || icu.on || agent.on;
  const peers = lent ? st.peers.filter((p) => p.given) : [];
  const standbyPeers = st.peers.filter((p) => !p.given && p.standby);
  const own = agent.on || web.on;
  return (
    <div className="flex flex-col gap-1">
      {error}
      {own && <PlaceCard p={at("")} st={st} groups={groups} grant={grant} open={false} />}
      {peers.map((p) => (
        <PlaceCard key={p.url} p={at(p.url)} peer={p} st={st} groups={groups} grant={grant} open={open === p.url} />
      ))}
      {standbyPeers.map((p) => (
        <div key={p.url} data-standby-peer={p.url} className="flex min-h-[52px] items-center gap-2.5 rounded-xl px-2.5 py-[7px]">
          <ServerCorner srv={{ title: p.name, ...(p.face ? { face: p.face } : {}) }} size={30} />
          <div className="min-w-0 flex-1">
            <div className="truncate text-sm leading-5 font-medium text-ink">{p.name}</div>
            <div className="truncate text-xs text-ink-3">{w("待命（未开权限）")}</div>
          </div>
          {give && (
            <button
              type="button"
              onClick={() => give(p.url, false)}
              className="g-press h-7 shrink-0 rounded-md px-2.5 text-xs text-ink-2 hover:g-picked hover:text-ink"
            >
              {w("断开")}
            </button>
          )}
        </div>
      ))}
      {!own && peers.length === 0 && standbyPeers.length === 0 && <p className="m-0 px-2.5 py-3 text-[13px] text-ink-3">{w("未开放")}</p>}
    </div>
  );
}

