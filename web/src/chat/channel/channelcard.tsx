// The card the title's face opens (docs/前端设计规范.md "点头像弹卡，不换页"; kumo, 2026-11-16):
// a popover out of the face, never a page: the channel's name, intro, face and background. A
// session's own channel's are its own, not its agent's (kumo, 2026-11-16: changing the channel's
// face changed the agent's); its agent's card is at the agent's face (members.tsx AgentCard).
// 编辑资料 is a key of the card, the card turning into it in place (edit.tsx), for one of its
// people.
import { useQueryClient } from "@tanstack/react-query";
import { useQuery } from "../../api/query";
import { useState } from "react";
import { PencilLine } from "lucide-react";
import type { Agent } from "../../api/types.gen";
import { t, useLang } from "../../i18n";
import { useTrusted } from "../../data";
import { useList } from "../../store";
import { cn, titleOf } from "../../ui";
import { EditBody } from "./edit";
import { Face, FaceStack } from "./face";
import { mayAct, prefetchEdit, profileQ, useMembers } from "./gate";
import { ProfileCard, type CardKey } from "./profilecard";

/** The card of channel id, inside the popover at its face; done puts the popover away. */
export function ChannelCard({ id, agent, done }: { id: string; agent: Agent; done: () => void }) {
  useLang();
  const members = useMembers(id);
  // 编辑资料: a trusted person's (docs/api.md "身份": a basic login changes no channel).
  const trusted = useTrusted();
  const may = mayAct(members) && trusted;
  const row = useList()?.find((x) => x.id === id);
  const [edit, setEdit] = useState(false);
  // Asked as 编辑资料 asks (one query): what it shows is what is being changed there.
  const q = useQuery({ ...profileQ(id), staleTime: 5_000 });
  const qc = useQueryClient();
  if (edit) return <EditBody editing={{ channel: id }} back={() => setEdit(false)} done={done} />;
  const p = q.data;
  // Of several agents, with no face of its own: theirs; of one agent in a bare channel: its face.
  const group = members?.members.filter((m) => m.session && m.agent).map((m) => ({ id: m.session!, agent: m.agent! })) ?? [];
  const several = group.length > 1;
  const sole = !agent && group.length === 1 ? group[0] : undefined;
  const keys: CardKey[] = may ? [{ icon: <PencilLine size={14} />, label: t("profile.edit"), run: () => setEdit(true), ahead: () => prefetchEdit(qc, id, row?.id === id ? id : undefined) }] : [];
  return (
    <ProfileCard
      face={
        <span className={cn("grid size-14 place-items-center rounded-full", !several && "bg-fill")}>
          <Face id={id} agent={sole?.agent ?? agent} size={56} logo={30} channel none={several ? <FaceStack members={group} size={56} /> : sole ? <Face id={sole.id} agent={sole.agent} size={56} logo={30} /> : undefined} />
        </span>
      }
      name={p?.name || (row ? titleOf(row) : "")}
      keys={keys}
    />
  );
}
