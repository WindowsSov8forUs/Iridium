// 编辑资料 (docs/next/group.md "改资料", "资料卡"; kumo, 2026-11-16: never a page of its own):
// what a card turns into in its own popover (g-slide, back to the card at its top left), or what
// pops out of a menu's item. An agent's: what it is called by, its intro, its persona (a page of
// the popover: persona.tsx), its face, its background; 存为角色. A channel's: its name in place of the nick, its face apart from its agents' (kumo,
// 2026-11-16). Each is saved as it is changed. The face itself changes the face (docs/前端设计规范.md "点头像就是换头像"): a picture
// chosen, cropped round as this panel's own avatar is (profile.tsx Crop). Yours (a person's):
// SelfEdit, this panel's own profile (profile.tsx), in the same frame.
import { isFar } from "../../node";
import { WorkingDirectory } from "../../directory";
import { useQueryClient } from "@tanstack/react-query";
import { useQuery } from "../../api/query";
import { Menu } from "@base-ui/react/menu";
import { ChevronLeft, Contact, LoaderCircle, Plus } from "lucide-react";
import { useEffect, useRef, useState, type CSSProperties, type ReactNode } from "react";
import { api } from "../../api/client";
import { type Agent, type Profile, type ProfilePatch } from "../../api/types.gen";
import { asDataURL, FacePick, Field } from "../../facepick";
import { FaceGlow } from "../../glow";
import { PersonaEditor, PersonaRow } from "../../persona";
import { t, useLang } from "../../i18n";
import { AvatarCrop, Crop, Profile as Own } from "../../profile";
import { useCarried, useList } from "../../store";
import { errText, toast } from "../../toast";
import { saveAsRole, useRoles } from "../../roles";
import { cn, FaceChangeOver, IconKey, MENU_ITEM, MenuPortal, Tip } from "../../ui";
import type { Editing } from "./editing";
import { OnSection } from "./onedit";
import { Face } from "./face";
import { cardQ, profileQ } from "./gate";
import { memberError } from "./key";
import { validNick } from "./lib";
import { agentOfRecord } from "../../who";

/** Asks again for what key names whenever the carried state does (not as it is first drawn). */
function useAgain(state: string, key: unknown[]) {
  const seq = useCarried<number>(state);
  const qc = useQueryClient();
  const first = useRef(true);
  const k = JSON.stringify(key);
  useEffect(() => {
    if (first.current) return void (first.current = false);
    void qc.invalidateQueries({ queryKey: JSON.parse(k) });
  }, [seq, k, qc]);
}

/** The popover's frame for 编辑资料 (and the like: a script's editor, title): its head (back to
 *  the card, when it came from one; its name), what scrolls under it. dir: "back", come back to. */
export function Frame({ back, title = t("profile.edit"), dir, children }: { back?: () => void; title?: string; dir?: "back"; children: ReactNode }) {
  return (
    <div data-dir={dir} className="g-slide flex max-h-[min(calc(600px*var(--s)),var(--available-height))] flex-col" role="dialog" aria-label={title}>
      <header className="flex h-10 shrink-0 items-center gap-0.5 px-1.5 pointer-coarse:h-12">
        {back && (
          <IconKey label={t("nav.back")} onClick={back} tipSide="bottom" className="size-7 pointer-coarse:size-9">
            <ChevronLeft size={16} />
          </IconKey>
        )}
        <h2 className={cn("m-0 min-w-0 flex-1 truncate text-sm font-semibold", !back && "px-2")}>{title}</h2>
      </header>
      <div className="no-bar min-h-0 flex-1 overflow-y-auto px-3.5 pb-3.5">{children}</div>
    </div>
  );
}

/** 编辑资料 of a channel's card, or of agent's (editing.agent). back: to the card it came
 *  from. */
export function EditBody({ editing, back }: { editing: Editing; back?: () => void }) {
  useLang();
  const { channel, agent } = editing;
  const qc = useQueryClient();
  const pq = profileQ(channel, agent);
  const key = pq.queryKey;
  // An agent's: its card, which its face opened, there from the first frame (gate.ts prefetchEdit).
  const q = useQuery({ ...pq, staleTime: 0, initialData: agent ? () => qc.getQueryData<Profile>(cardQ(agentOfRecord(agent)).queryKey) : undefined, initialDataUpdatedAt: agent ? () => qc.getQueryState(cardQ(agentOfRecord(agent)).queryKey)?.dataUpdatedAt : undefined });
  useAgain("cards", key);
  const p = q.data;
  const row = useList()?.find((x) => x.id === (agent ?? channel));
  const kind = (p?.agent ?? row?.agent ?? "") as Agent;
  // The session whose card this is: the agent's.
  const session = agent ?? p?.session;
  const face = agent ?? channel;
  const save = async (patch: ProfilePatch) => {
    const next = agent ? await api.patchMemberCard(agentOfRecord(agent), patch, channel) : await api.patchChannel(channel, patch);
    qc.setQueryData(key, (was: Profile | undefined) => ({ ...was, ...next }));
    void qc.invalidateQueries({ queryKey: ["members", channel] });
    void qc.invalidateQueries({ queryKey: ["card"] });
  };
  // A picture chosen for the face, being cropped (in the popover, as a page of it).
  const [picture, setPicture] = useState<string | null>(null);
  // Its persona open whole, as a page of the popover.
  const [persona, setPersona] = useState(false);
  const file = useRef<HTMLInputElement>(null);
  // Any size: the crop sends 256px.
  const chosen = (f: File) => setPicture(URL.createObjectURL(f));
  const cropped = (b: Blob) =>
    void asDataURL(b)
      .then((v) => save({ avatar: v }))
      .then(
        () => setPicture(null),
        (e) => toast(t("me.avatar"), { error: true, description: memberError(e) }),
      );
  const name = p?.name ?? "";
  if (picture)
    return (
      <div className={cn("g-slide", !agent && "face-c")}>
        <Crop src={picture} onCancel={() => setPicture(null)} onDone={cropped} />
      </div>
    );
  if (persona && agent && p)
    return (
      <Frame back={() => setPersona(false)} title={t("profile.persona")}>
        <PersonaEditor value={p.persona} save={(v) => save({ persona: v })} />
      </Frame>
    );
  return (
    <Frame back={back}>
      <input
        ref={file}
        type="file"
        accept="image/png,image/jpeg,image/webp"
        hidden
        onChange={(e) => {
          const f = e.target.files?.[0];
          e.target.value = "";
          if (f) chosen(f);
        }}
      />
      {q.error ? (
        <p className="m-0 py-10 text-center text-sm text-err">{errText(q.error)}</p>
      ) : !p ? (
        <div className="grid h-40 place-items-center text-ink-3">
          <LoaderCircle size={18} className="animate-spin" />
        </div>
      ) : (
        <>
          {/* As its card shows it: the banner its face's colours, the face on its lower edge; the
              face is the key that changes it. */}
          <div className={cn("relative mb-9 h-20 rounded-lg shadow-[0_0_0_1px_var(--edge)]", !agent && "face-c")}>
            <span className="absolute inset-0 overflow-hidden rounded-lg">
              <FaceGlow seed={face}>
                <Face id={face} agent={kind} size={56} logo={30} channel={!agent} />
              </FaceGlow>
            </span>
            <Tip label={t("profile.avatarChange")}>
              <button type="button" aria-label={t("profile.avatarChange")} onClick={() => file.current?.click()} className="group g-press absolute -bottom-7 left-3.5 grid size-15.5 place-items-center rounded-face bg-paper">
                <span className="relative grid size-14 place-items-center overflow-hidden rounded-face g-disc">
                  <Face id={face} agent={kind} size={56} logo={30} channel={!agent} />
                  <FaceChangeOver size={56} />
                </span>
              </button>
            </Tip>
          </div>
          <Field
            label={t("profile.name")}
            // An agent's own name, none till it chooses one: what it is shown as meanwhile (its
            // model's), faint (docs/channels.md "称呼").
            value={agent ? (p.agentName ?? "") : name}
            placeholder={agent ? name : undefined}
            max={agent ? 32 : 80}
            bad={(v) => (agent ? (v && !validNick(v) ? t("channel.nickBad") : "") : !v.trim() ? " " : "")}
            save={(v) => save(agent ? { name: v } : { name: v.trim() })}
            explain={memberError}
          />
          {!isFar(channel) && <WorkingDirectory id={agent ?? channel} agent={!!agent} />}
          {agent && <PersonaRow value={p.persona} open={() => setPersona(true)} />}
          {/* The face: a picture, cropped as the face's, or none. */}
          <FacePick
            label={t("profile.avatar")}
            preview={
              <span className={cn("g-disc grid size-7 place-items-center overflow-hidden rounded-face", !agent && "face-c")}>
                <Face id={face} agent={kind} size={28} logo={16} channel={!agent} />
              </span>
            }
            set={(v) => save({ avatar: v })}
            upload={chosen}
          />
          {session && <RoleRow session={session} channel={channel} agent={kind} />}
          {session && <OnSection channel={channel} session={session} />}
        </>
      )}
    </Frame>
  );
}

/** 编辑资料 of your own card (a person's): this panel's own profile (profile.tsx: the face a key
 *  that changes it, cropped; the name), in the same frame. */
export function SelfEdit({ back }: { back?: () => void }) {
  useLang();
  const [picture, setPicture] = useState<string | null>(null);
  if (picture)
    return (
      <div className="g-slide">
        <AvatarCrop src={picture} onBack={() => setPicture(null)} />
      </div>
    );
  return (
    <Frame back={back}>
      <Own onPicture={setPicture} />
    </Frame>
  );
}

const KEY = "g-press flex h-7 shrink-0 items-center gap-1.5 rounded-md px-2.5 text-sm hover:g-picked disabled:opacity-50 pointer-coarse:h-9";

/** 存为角色 (docs/channels.md "角色"; kumo, 2026-12-06: a role is a card to start sessions from,
 *  no session is one's): the session's card, memory and what it runs copied onto a new role, or
 *  onto one of its agent's chosen (pressed twice: it is written over; roles.tsx saveAsRole, as an
 *  agent's menu does it). The roles asked for ahead (roles.tsx useRoles), so the menu is whole as
 *  it opens. */
function RoleRow({ session, channel, agent }: { session: string; channel: string; agent: string }) {
  const qc = useQueryClient();
  const roles = useRoles().filter((r) => r.agent === agent);
  const [busy, setBusy] = useState(false);
  const [armed, setArmed] = useState("");
  const keep = (over?: string) => {
    setBusy(true);
    void saveAsRole(session, over)
      .then(() => void qc.invalidateQueries({ queryKey: ["members", channel] }))
      .finally(() => setBusy(false));
  };
  const items: { id: string; label: string; sure?: string }[] = [
    { id: "", label: t("profile.roleNew") },
    ...roles.map((r) => ({ id: r.id, label: r.name, sure: t("profile.roleOver", { name: r.name }) })),
  ];
  return (
    <div className="flex min-h-10 items-center gap-3 py-1">
      <span className="min-w-0 flex-1 truncate text-sm">{t("profile.role")}</span>
      <Menu.Root onOpenChange={(o) => !o && setArmed("")}>
        <Menu.Trigger disabled={busy} className={cn(KEY, "data-popup-open:g-picked")}>
          {busy && <LoaderCircle size={13} className="animate-spin" />}
          {t("profile.roleSave")}
        </Menu.Trigger>
        <MenuPortal>
          <Menu.Positioner side="bottom" align="end" sideOffset={4} collisionPadding={8} className="z-50">
            <Menu.Popup finalFocus={false} className="g-unfold glass thick float no-bar max-h-(--available-height) max-w-[calc(100vw-16px)] min-w-48 overflow-y-auto rounded-lg p-1.5 text-ink outline-none">
              <div className="g-stagger flex flex-col">
                {items.map((it, i) => {
                  const red = !!it.sure && armed === it.id;
                  const asks = !!it.sure && !red;
                  return (
                    <Menu.Item key={it.id || "new"} closeOnClick={!asks} onClick={asks ? () => setArmed(it.id) : () => keep(it.id || undefined)} style={{ "--i": i } as CSSProperties} className={cn(MENU_ITEM, red && "text-err")}>
                      <span className={red ? "text-err" : "text-ink-2"}>{it.id ? <Contact size={15} /> : <Plus size={15} />}</span>
                      <span className="min-w-0 truncate">{red ? it.sure : it.label}</span>
                    </Menu.Item>
                  );
                })}
              </div>
            </Menu.Popup>
          </Menu.Positioner>
        </MenuPortal>
      </Menu.Root>
    </div>
  );
}
