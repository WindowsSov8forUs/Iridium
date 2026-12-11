// The card the title's face opens (docs/前端设计规范.md "点头像弹卡，不换页"; kumo, 2026-11-16):
// a popover out of the face, never a page: the channel's name, intro, face and background, the
// channel's own; an agent's card is at the agent's face (members.tsx AgentCard).
// 编辑资料 is a key of the card, the card turning into it in place (edit.tsx), for one of its
// people.
import { useQueryClient } from "@tanstack/react-query";
import { useQuery } from "../../api/query";
import { useState } from "react";
import { PencilLine } from "lucide-react";
import type { Agent } from "../../api/types.gen";
import { t, useLang } from "../../i18n";
import { useList } from "../../store";
import { useNodeRow } from "../../noderows";
import { cn, titleOf } from "../../ui";
import { isFar } from "../../node";
import { isAgent, who } from "../../who";
import { EditBody } from "./edit";
import { Face, FaceStack, type StackMember } from "./face";
import { mayAct, prefetchEdit, profileQ, useMembers } from "./gate";
import { ProfileCard, type CardKey } from "./profilecard";

/** The card of channel id, inside the popover at its face; done puts the popover away. */
export function ChannelCard({ id, agent, done }: { id: string; agent: Agent; done: () => void }) {
  useLang();
  const members = useMembers(id);
  // 编辑资料 (its name and face): one of its people's, a guest of it too (docs/api.md "身份").
  // A node's channel: its row as the node shares it; its card and 编辑资料 asked of the node,
  // done there (docs/link.md "对方 agent 的操作").
  const may = mayAct(members);
  const farRow = useNodeRow(id);
  const row = useList()?.find((x) => x.id === id) ?? farRow;
  const [edit, setEdit] = useState(false);
  // Asked as 编辑资料 asks (one query): what it shows is what is being changed there.
  const q = useQuery({ ...profileQ(id), staleTime: 5_000 });
  const qc = useQueryClient();
  if (edit) return <EditBody editing={{ channel: id }} back={() => setEdit(false)} done={done} />;
  const p = q.data;
  // With no face of its own: its agents' (several stacked; one, its face). On a far channel,
  // members have no local session and carry remote avatar URLs (falling back to row.agents on first draw).
  const far = isFar(id);
  const fromMembers: StackMember[] = (members?.members ?? [])
    .filter((m) => (m.session || isAgent(m.member)) && m.agent)
    .map((m) => ({ id: m.session || who(m.member).session || m.member, agent: m.agent!, ...(far || m.avatar ? { src: m.avatar ?? "" } : {}) }));
  const group: StackMember[] = fromMembers.length
    ? fromMembers
    : (row?.agents ?? []).filter((a) => a.agent).map((a) => ({ id: a.session, agent: a.agent!, ...(far || a.avatar ? { src: a.avatar ?? "" } : {}) }));
  const several = group.length > 1;
  const sole = !agent && group.length === 1 ? group[0] : undefined;
  const keys: CardKey[] = may ? [{ icon: <PencilLine size={14} />, label: t("profile.edit"), run: () => setEdit(true), ahead: () => prefetchEdit(qc, id, row?.id === id ? id : undefined) }] : [];
  return (
    <ProfileCard
      channel
      face={
        <span className={cn("grid size-14 place-items-center rounded-face", !several && "g-disc")}>
          <Face id={id} agent={sole?.agent ?? agent} size={56} logo={30} channel none={several ? <FaceStack members={group} size={56} /> : sole ? <Face id={sole.id} agent={sole.agent} src={sole.src} size={56} logo={30} /> : undefined} />
        </span>
      }
      name={p?.name || (row ? titleOf(row) : "")}
      keys={keys}
    />
  );
}
