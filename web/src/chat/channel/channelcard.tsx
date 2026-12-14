// The card the title's face opens (docs/前端设计规范.md "点头像弹卡，不换页"; kumo, 2026-11-16):
// a popover out of the face, never a page: the channel's name, face, and working directory; an
// agent's card is at the agent's face (members.tsx AgentCard). For members of the channel, avatar,
// name, and local working directory are edited inline right on the card (same pattern as GroupCard;
// no 编辑资料 button).
import { useQueryClient } from "@tanstack/react-query";
import { useQuery } from "../../api/query";
import { useEffect, useRef, useState } from "react";
import { api } from "../../api/client";
import type { Agent, Profile, ProfilePatch } from "../../api/types.gen";
import { WorkingDirectory } from "../../directory";
import { asDataURL } from "../../facepick";
import { t, useLang } from "../../i18n";
import { Crop } from "../../profile";
import { useList } from "../../store";
import { useNodeRow } from "../../noderows";
import { toast } from "../../toast";
import { cn, titleOf } from "../../ui";
import { isFar } from "../../node";
import { isAgent, who } from "../../who";
import { Face, FaceStack, type StackMember } from "./face";
import { mayAct, profileQ, useMembers } from "./gate";
import { memberError } from "./key";
import { InlineName, ProfileCard } from "./profilecard";

/** The card of channel id, inside the popover at its face. */
export function ChannelCard({ id, agent }: { id: string; agent: Agent }) {
  useLang();
  const members = useMembers(id);
  // Inline edits (name, face, local cwd): one of its people's, a guest of it too (docs/api.md "身份").
  // A node's channel: its row as the node shares it; its card and edits asked of the node,
  // done there (docs/link.md "对方 agent 的操作").
  const may = mayAct(members);
  const farRow = useNodeRow(id);
  const row = useList()?.find((x) => x.id === id) ?? farRow;
  const pq = profileQ(id);
  const q = useQuery({ ...pq, staleTime: 5_000 });
  const qc = useQueryClient();
  const p = q.data;
  const [picture, setPicture] = useState<string>();
  const [savingAvatar, setSavingAvatar] = useState(false);
  const file = useRef<HTMLInputElement>(null);
  useEffect(
    () => () => {
      if (picture) URL.revokeObjectURL(picture);
    },
    [picture],
  );
  const save = async (patch: ProfilePatch) => {
    const next = await api.patchChannel(id, patch);
    qc.setQueryData(pq.queryKey, (was: Profile | undefined) => ({ ...was, ...next }));
    void qc.invalidateQueries({ queryKey: ["members", id] });
    void qc.invalidateQueries({ queryKey: ["card"] });
  };
  const saveAvatar = async (v: string) => {
    if (savingAvatar) return;
    setSavingAvatar(true);
    try {
      await save({ avatar: v });
      setPicture(undefined);
    } catch (e) {
      toast(t("me.avatar"), { error: true, description: memberError(e) });
    } finally {
      setSavingAvatar(false);
    }
  };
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
  const displayName = p?.name || (row ? titleOf(row) : "");
  const hasAvatar = Boolean(p?.avatar);

  if (may && picture) {
    return (
      <div className="g-slide face-c p-3.5">
        <Crop src={picture} onCancel={() => setPicture(undefined)} onDone={(blob) => void asDataURL(blob).then(saveAvatar, (e) => toast(t("me.avatar"), { error: true, description: memberError(e) }))} />
      </div>
    );
  }
  return (
    <>
      {may && (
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
        channel
        face={
          <span className={cn("grid size-14 place-items-center rounded-face", !several && "g-disc")}>
            <Face id={id} agent={sole?.agent ?? agent} size={56} logo={30} channel none={several ? <FaceStack members={group} size={56} /> : sole ? <Face id={sole.id} agent={sole.agent} src={sole.src} size={56} logo={30} /> : undefined} />
          </span>
        }
        faceEdit={
          may
            ? {
                label: t("profile.avatarChange"),
                onClick: () => file.current?.click(),
                extra: hasAvatar ? (
                  <button
                    type="button"
                    disabled={savingAvatar}
                    onClick={() => void saveAvatar("")}
                    className="g-press mb-0.5 cursor-pointer rounded-md px-1.5 py-0.5 text-xs text-ink-3 hover:g-picked hover:text-ink disabled:opacity-50"
                  >
                    {t("group.removeFace")}
                  </button>
                ) : undefined,
              }
            : undefined
        }
        name={displayName}
        title={
          may ? (
            <InlineName
              value={displayName}
              label={t("profile.name")}
              max={80}
              save={(next) => save({ name: next })}
              explain={memberError}
            />
          ) : undefined
        }
        more={
          may && !far ? (
            <div className="px-2 pt-1">
              <WorkingDirectory id={id} />
            </div>
          ) : undefined
        }
        keys={[]}
      />
    </>
  );
}
