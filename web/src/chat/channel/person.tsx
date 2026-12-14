// A person's card in a channel (the user, 2026-11-13: people, apps and agents are peers): their
// face pressed opens it, as an agent's does (members.tsx Card). Their face and name; and 提及,
// "@name" in the composer.
import { Menu } from "@base-ui/react/menu";
import { useQueryClient } from "@tanstack/react-query";
import { AtSign } from "lucide-react";
import { useEffect, useMemo, useRef, useState, type CSSProperties } from "react";
import { ApiError, api } from "../../api/client";
import { t } from "../../i18n";
import { isComputer, useApps, useMe } from "../../data";
import type { ChannelMembers, Me } from "../../api/types.gen";
import { Crop } from "../../profile";
import { errText, toast } from "../../toast";
import { Avatar, cn, usePointAnchor, ROOM_SIDE, MenuPortal } from "../../ui";
import { appPrefix, personPattern, who } from "../../who";
import { ITEM, POPUP } from "./invite";
import { AgentCard } from "./members";
import { userOf, type AgentRow } from "./lib";
import { lendActs } from "./menu";
import { namesOf, type Named } from "./nick";
import { InlineName, ProfileCard, useCard, type CardKey } from "./profilecard";
import { hasApp, hasLogin, peopleOf } from "./setup";
import { isFar } from "../../node";
import { NodeLine, nodeName, useNode } from "../../nodebadge";

const selfNameError = (e: unknown) => {
  if (e instanceof ApiError) {
    const code = (e.body as { nameError?: string } | undefined)?.nameError;
    if (code) return code === "taken" ? t("me.nameTaken") : t("me.nameBad");
    if ((e.body as { code?: string } | undefined)?.code === "built_in") return t("me.localOnly");
  }
  return errText(e);
};

/** user: their Satori user id (a login's, an app's login's); app: the app they came by. The one card (profilecard.tsx): their
 *  background, face, name, signature. Your own card supports inline avatar and name editing. */
export function PersonCard({ user, name, avatar, app, call }: { user: string; name: string; avatar?: string; app?: string; call?: (name: string) => void }) {
  const qc = useQueryClient();
  const me = useMe().data;
  const card = useCard(user);
  const node = useNode(user);
  const editable = !!me && !node && user === me.id && (!me.local || !!me.login);
  const [picture, setPicture] = useState<string>();
  const file = useRef<HTMLInputElement>(null);
  useEffect(
    () => () => {
      if (picture) URL.revokeObjectURL(picture);
    },
    [picture],
  );
  const saveSelf = async (p: { name?: string; avatar?: Blob }) => {
    const next = await api.profile(p);
    if (me) qc.setQueryData(["me"], { ...me, name: next.name, avatar: next.avatar } satisfies Me);
    void qc.invalidateQueries({ queryKey: ["apps"] });
    void qc.invalidateQueries({ queryKey: ["card"] });
  };
  const keys: CardKey[] = [];
  if (call) keys.push({ icon: <AtSign size={14} />, label: t("channel.call"), run: () => call(name) });
  const currentName = editable ? me.name : name;
  const shown = nodeName(currentName, node);
  const faceSrc = editable ? (me.avatar ?? avatar ?? card?.avatar) : (avatar ?? card?.avatar);

  if (editable && picture) {
    return (
      <div className="g-slide p-3.5">
        <Crop
          src={picture}
          onCancel={() => setPicture(undefined)}
          onDone={(blob) =>
            void saveSelf({ avatar: blob }).then(
              () => setPicture(undefined),
              (e) => toast(t("me.avatar"), { error: true, description: selfNameError(e) }),
            )
          }
        />
      </div>
    );
  }
  return (
    <>
      {editable && (
        <input
          hidden
          ref={file}
          type="file"
          accept="image/png,image/jpeg,image/webp"
          onChange={(e) => {
            const f = e.target.files?.[0];
            e.target.value = "";
            if (f) setPicture(URL.createObjectURL(f));
          }}
        />
      )}
      <ProfileCard
        face={<Avatar src={faceSrc} name={currentName} size={56} pattern={personPattern(user)} />}
        faceEdit={editable ? { label: t("profile.avatarChange"), onClick: () => file.current?.click() } : undefined}
        name={shown}
        title={
          editable ? (
            <InlineName
              value={currentName}
              label={t("profile.name")}
              max={12}
              save={(next) => saveSelf({ name: next })}
              explain={selfNameError}
            />
          ) : undefined
        }
        sub={node ? undefined : app}
        more={<NodeLine node={node} />}
        keys={keys}
      />
    </>
  );
}

/** What may be done to a person from a menu (their face's, the members' list): 提及, as their
 *  card has it. One implementation for every menu that has them. */
export function usePersonActs(name: string, call?: (name: string) => void) {
  // After a frame: the menu shuts first, and what opens is not shut with it.
  const later = (f: () => void) => () => requestAnimationFrame(f);
  return [
    call && { icon: <AtSign size={15} />, label: t("channel.call"), run: later(() => call(name)) },
  ].filter((x) => !!x);
}

/** usePersonActs as a menu's items. */
export function PersonItems({ name, call }: { name: string; call?: (name: string) => void }) {
  const items = usePersonActs(name, call);
  return (
    <>
      {items.map((x, i) => (
        <Menu.Item key={x.label} onClick={x.run} style={{ "--i": i } as CSSProperties} className={ITEM}>
          <span className="text-ink-2">{x.icon}</span>
          <span className="flex-1">{x.label}</span>
        </Menu.Item>
      ))}
    </>
  );
}

/** A person's face's menu, the right button or a finger held down (kumo, 2026-11-16: an agent's
 *  face has one, a person's had none): 提及, as their card has it. */
export function PersonMenu({ name, call, at, close }: { name: string; call?: (name: string) => void; at: { x: number; y: number } | null; close: () => void }) {
  const anchor = usePointAnchor(at);
  const items = usePersonActs(name, call);
  if (!items.length) return null;
  return (
    <Menu.Root open={at !== null} onOpenChange={(o) => !o && close()}>
      <MenuPortal>
        <Menu.Positioner anchor={anchor} {...ROOM_SIDE} align="start" collisionPadding={8} className="z-50">
          <Menu.Popup finalFocus={false} className={cn(POPUP, "no-bar max-h-(--available-height) min-w-52 overflow-y-auto p-1.5")}>
            <div className="g-stagger flex flex-col">
              <PersonItems name={name} call={call} />
            </div>
          </Menu.Popup>
        </Menu.Positioner>
      </MenuPortal>
    </Menu.Root>
  );
}

/** A member of a channel's people and apps as a row: an agent (who.ts) an agent's, one of a
 *  node's as this one's are (its session there: AgentFace, AgentCard, what may be done with it
 *  done there), its kind where said; anyone else a person's row. */
function rowOf({ member, agent, nick, name, avatar, node }: { member: string; agent?: AgentRow["agent"]; nick: string; name: string; avatar?: string; node?: string }): AgentRow {
  const w = who(member);
  const row: AgentRow = { session: "", member, agent: agent ?? ("" as AgentRow["agent"]), nick, name, status: "idle", on: [], ...(avatar ? { avatar } : {}), ...(node ? { node } : {}) };
  return w.kind === "agent" ? { ...row, session: w.session! } : { ...row, person: true };
}

/** A channel's people and apps as an @ names them (peers of its agents): each login among its
 *  people, each app whose all are, each by its ID (who.ts loginID; an app's all "<prefix>/*", appPrefix); no computer (not
 *  invited, the owner, 2026-11-14). A login of this page's own app has no app named beside it
 *  (kumo, 2026-12-07: Ir-Web on every row). A node's agents among them are agents' rows (rowOf;
 *  kumo, 2026-12-08: Kaede was a person). */
export function usePeople(members?: ChannelMembers): AgentRow[] {
  const apps = useApps().data;
  return useMemo(() => {
    // A node's channel (api.ts farMembers): its members as they are, its node said.
    if (members && isFar(members.channel)) return members.members.map((m) => rowOf({ member: m.member, agent: m.agent, nick: m.name || m.member, name: "", avatar: m.avatar, node: m.node }));
    const ps = peopleOf(members);
    const out: AgentRow[] = [];
    for (const a of apps?.apps ?? []) {
      if (isComputer(a)) continue;
      // All of this page's logins are no one to name: each of them is here (kumo, 2026-12-08:
      // never Ir-Web).
      const app = appPrefix(a);
      if (hasApp(ps, app) && !a.web) out.push(rowOf({ member: `${app}/*`, nick: a.name, name: t("channel.app"), avatar: a.avatar }));
      for (const l of (apps?.logins ?? []).filter((x) => x.app === a.id)) {
        const member = `${app}/${l.id}`;
        // Of another Iridium (its app's login): its node's badge says so, not its app's name.
        const node = who(member).node;
        if (hasLogin(ps, app, l.id)) out.push(rowOf({ member, nick: l.name, name: a.web || node ? "" : a.name, avatar: l.avatar, node }));
      }
    }
    return out;
  }, [apps, members]);
}

/** A channel's members as its words name them (nick.tsx Nicks) and as its composer's @ lists
 *  them: named, for the words (the one looking among them: others name it); others, the people
 *  and apps but the one looking, for the @ list. Pressed in the words, a member's card: the one
 *  its face opens. call: "@name" into the composer; record: as an agent's face takes it. */
export function useNamed({ channel, agents, members, may, call, record }: { channel: string; agents: AgentRow[]; members?: ChannelMembers; may: boolean; call: (name: string) => void; record?: (session: string, name?: string) => void }): { named: Named; others: AgentRow[] } {
  const people = usePeople(members);
  const me = members?.me;
  // As they are now, for a card opened later.
  const fns = useRef({ call, record });
  fns.current = { call, record };
  // Lent to the member's menu opened from the bar's list (menu.ts): the same @, the same way
  // to a session's record, as the faces here have.
  useEffect(() => lendActs(channel, { call: may ? (n) => fns.current.call(n) : undefined, record: record && ((x, n) => fns.current.record?.(x, n)) }), [channel, may, !record]);
  const sig = agents.map((a) => `${a.session}:${a.nick}:${a.name}:${a.status}:${a.agent}`).join(" ");
  const named = useMemo<Named>(
    () => ({
      agents,
      people,
      channel,
      may,
      names: namesOf(agents, people),
      card: (m, done) => {
        const name = (n: string) => (done(), fns.current.call(n));
        if (m.person) return <PersonCard user={userOf(m.member)} name={m.nick} avatar={m.avatar} app={m.name} call={may ? name : undefined} />;
        return <AgentCard channel={channel} a={m} call={may ? name : undefined} record={fns.current.record && ((x, n) => fns.current.record?.(x, n))} may={may} done={done} />;
      },
    }),
    [channel, sig, people, may],
  );
  // An app's all is no one to @ (kumo, 2026-12-04): Iridium marks logins, so its row would put
  // the very "@name" its login's does, twice in the list. Its logins are there.
  const others = useMemo(() => people.filter((p) => p.member !== me && !p.member.endsWith("/*")), [people, me]);
  return { named, others };
}
