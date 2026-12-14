// A member named among the words of a channel (docs/channels.md; agents, people and apps are
// peers, the user, 2026-11-13): drawn as a session named is (mention.tsx NamedLink), the @ kept
// in front (the user, 2026-11-12), its name, then its face (kumo, 2026-11-17; an agent's own, as
// beside its words, its model's face.tsx; a person's or an app's avatar), underlined; pressed, its card, the one its face opens. The names of all
// (全体成员, 全体Agent) a mark and the words, no key. One form, in a person's words and in an
// agent's Markdown (chat/markdown.tsx, by the link lib.ts linkNicks makes of it).
import { Popover } from "@base-ui/react/popover";
import { useQueryClient } from "@tanstack/react-query";
import { Bot, Users } from "lucide-react";
import { createContext, useContext, useRef, useState, type ReactNode } from "react";
import { ahead } from "../../prefetch";
import { PopSurface } from "../../ui";
import { cardAhead } from "./gate";
import { Face, MemberPic } from "./face";
import { agentID, localSession, who } from "../../who";
import { Worded } from "../mention";
import { fromSatori } from "../refs";
import { ALL_AGENTS, ALL_MEMBERS, nickParts, userOf, type AgentRow, type Author } from "./lib";
import { CARD_POP } from "./profilecard";
import { Marked, useAgentColor } from "../../colors";

/** The channel's members as words may name them: its agents, its people and apps (person rows:
 *  their name as nick); names, all that an @ may name, the names of all among them; card, what a
 *  press on one opens (done: put it away). channel: which channel; may: the one looking is one of
 *  its people (it may react to a message there and take one back: react.tsx). */
export type Named = { agents: AgentRow[]; people: AgentRow[]; names: string[]; card: (m: AgentRow, done: () => void) => ReactNode; channel?: string; may?: boolean };
export const Nicks = createContext<Named | null>(null);

/** The nick of the member an <at id/> names, by its whole ID (docs/node.md "身份"): among the
 *  channel's agents and its people alike (an agent of another Iridium's is among the people of
 *  its node's channel, one of this one's among the agents of this one's). */
export function nickBy(ch: Pick<Named, "agents" | "people">, id: string): string | undefined {
  return (ch.agents.find((a) => a.member === id) ?? ch.people.find((p) => p.member === id))?.nick;
}

/** The channel's message numbers as words name them ("#462": lib.ts refSpans): end, the newest
 *  now (read as the words are drawn); jump, to one (channel/jump.ts, as a quote pressed). One
 *  object kept for the page, its fields set as they change: nothing drawn again for a new end. */
export type Seqs = { end: number; jump: (n: number) => void };
export const SeqRefs = createContext<Seqs | null>(null);

/** A message's number named in the words: pressed, the message itself, shown softly a moment.
 *  Not underlined: a pull request's name is (pull.tsx; kumo, 2026-12-01, the two told apart). */
export function SeqLink({ n }: { n: number }) {
  const seqs = useContext(SeqRefs);
  if (!seqs) return <>#{n}</>;
  return (
    <button type="button" onClick={() => seqs.jump(n)} className="rounded-sm font-medium text-ink-2 tabular-nums hover:text-ink">
      #{n}
    </button>
  );
}

/** All that an @ may name in a channel of these. */
export const namesOf = (agents: AgentRow[], people: AgentRow[]) => [...agents.map((a) => a.nick), ...people.map((p) => p.nick), ALL_MEMBERS, ALL_AGENTS].filter(Boolean);

const LINK = "inline-flex max-w-full items-baseline gap-1 rounded-sm align-baseline text-ink";

export function NickLink({ nick, member }: { nick: string; member?: string }) {
  const ch = useContext(Nicks);
  const w = nick.toLowerCase();
  const all = !member ? (w === ALL_MEMBERS.toLowerCase() ? Users : w === ALL_AGENTS.toLowerCase() ? Bot : undefined) : undefined;
  if (ch && all) {
    const Mark = all;
    return (
      <span className={LINK}>
        <span className="-mr-0.5 text-ink-3">@</span>
        <span className="min-w-0 font-medium [overflow-wrap:anywhere]">{nick}</span>
        <Mark size={13} className="shrink-0 self-center text-ink-2" />
      </span>
    );
  }
  const byMember = (x: AgentRow) => {
    if (!member) return false;
    if (x.member === member) return true;
    const parsed = who(member);
    return parsed.kind === "agent" && !!parsed.session && x.session === parsed.session && (!parsed.node || !x.node || parsed.node === x.node);
  };
  const m =
    ch &&
    ((member && (ch.agents.find(byMember) ?? ch.people.find(byMember))) ||
      ch.agents.find((x) => x.nick.toLowerCase() === w) ||
      ch.people.find((x) => x.nick.toLowerCase() === w));
  if (!ch || !m) return <>@{nick}</>;
  return <MemberLink m={m} at />;
}

/** Who did what an event of the channel tells of (its message's author: docs/channels.md "事件"),
 *  by name, as a member named is drawn (its face, underlined; pressed, its card), with no @: an
 *  agent of the channel by its row; a person by theirs, or as they are where they are none of its
 *  people now. Anyone else (an agent gone, a command, a line before 0.2.118): the name alone. */
export function ActorLink({ a, name }: { a: Author; name: string }) {
  const ch = useContext(Nicks);
  if (!ch || !name) return <>{name}</>;
  if (a.kind === "agent") {
    // By its ID, among the agents and the people (another Iridium's in its channel: its row among
    // the people, an agent's: person.tsx usePeople).
    const id = agentID(a);
    const m = ch.agents.find((x) => x.member === id) ?? ch.people.find((x) => x.member === id);
    return m ? <MemberLink m={m} /> : <>{name}</>;
  }
  if (a.kind !== "person") return <>{name}</>;
  const m = ch.people.find((x) => userOf(x.member) === a.id) ?? { session: "", member: a.id, agent: "" as AgentRow["agent"], nick: name, name: "", status: "idle", on: [], person: true };
  return <MemberLink m={m} />;
}

/** A member of the channel named in its words or lines: its name and face, underlined (at: an @
 *  before it), an agent's colour a stroke over them (colors.tsx Marked); pressed, its card. */
function MemberLink({ m, at }: { m: AgentRow; at?: boolean }) {
  const ch = useContext(Nicks);
  const qc = useQueryClient();
  const [open, setOpen] = useState(false);
  const key = useRef<HTMLButtonElement>(null);
  const color = useAgentColor(m);
  if (!ch) return <>{m.nick}</>;
  return (
    <Popover.Root open={open} onOpenChange={setOpen}>
      <Popover.Trigger
        render={
          <button ref={key} type="button" {...ahead(() => cardAhead(qc, m.member))} className={`${LINK} underline decoration-ink-4 underline-offset-2 hover:decoration-ink-2`}>
            <Marked color={color} wrap>
              {at && <span className="mr-0.5 text-ink-3">@</span>}
              {m.nick}
            </Marked>
            <span className="self-center">{localSession(m) === undefined ? <MemberPic member={m.member} name={m.nick} avatar={m.avatar} agent={m.agent || undefined} node={m.node} size={14} /> : <Face id={m.session} agent={m.agent} src={m.avatar} size={14} />}</span>
          </button>
        }
      />
      <PopSurface anchor={key.current} still className={CARD_POP}>{ch.card(m, () => setOpen(false))}</PopSurface>
    </Popover.Root>
  );
}

/** A person's words in a channel: what they name drawn in place (Worded), the members they name
 *  too. Outside a channel's page (no members given): the words as Worded draws them. */
export function NickWords({ text, n }: { text: string; n?: number }) {
  const ch = useContext(Nicks);
  const seqs = useContext(SeqRefs);
  if (!ch) return <Worded text={text} />;
  // An <at> written in them reads as "@nick" (Satori's elements and Markdown mixed).
  const words = fromSatori(text, (id) => nickBy(ch, id));
  const parts = nickParts(words, ch.names, seqs ? Math.max(seqs.end, n ?? 0) : 0);
  return <>{parts.map((p, i) => (typeof p === "string" ? <Worded key={i} text={p} /> : "nick" in p ? <NickLink key={i} nick={p.nick} /> : <SeqLink key={i} n={p.seq} />))}</>;
}
