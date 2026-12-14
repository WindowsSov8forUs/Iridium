// This terminal's own, at the top of the 终端 panel (settings.tsx): its avatar (upload, cropped
// round, stored at 128px by the gate), its name to change, today's tokens, the device it runs on
// (its messages' badge), all in one line. This machine's own page is the owner's login, drawn and
// renamed as it. Comes with the panel, not the first screen.
import { Crop as CropBox } from "./crop";
import { useQueryClient } from "@tanstack/react-query";
import { EyeOff, Laptop, Monitor, PencilLine, Smartphone } from "lucide-react";
import { useRef, useState, type ReactNode } from "react";
import { ApiError, api } from "./api/client";
import { type Device, type Me } from "./api/types.gen";
import { NO_ME, useMe } from "./data";
import { t } from "./i18n";
import { FaceGlow } from "./glow";
import { errText, toast } from "./toast";
import { Avatar, AvatarKey, IconKey, Tip, tokens } from "./ui";

/** The devices a terminal may say it runs on, in the picker's order; none: no badge shown. */
const DEVICES = ["computer", "laptop", "phone", "none"] as const satisfies readonly Device[];
const DEVICE_ICON: Record<Device, (size: number) => ReactNode> = {
  computer: (n) => <Monitor size={n} />,
  laptop: (n) => <Laptop size={n} />,
  phone: (n) => <Smartphone size={n} />,
  none: (n) => <EyeOff size={n} />,
};

const nameError = (e: unknown) => {
  if (e instanceof ApiError) {
    const code = (e.body as { nameError?: string } | undefined)?.nameError;
    if (code) return code === "taken" ? t("me.nameTaken") : t("me.nameBad");
    if ((e.body as { code?: string } | undefined)?.code === "built_in") return t("me.localOnly");
  }
  return errText(e);
};

/** Its profile saved: the name or the avatar; false if it failed (said in a toast). */
function useSave() {
  const qc = useQueryClient();
  const me: Me = useMe().data ?? NO_ME;
  return async (p: { name?: string; avatar?: Blob }) => {
    try {
      const next = await api.profile(p);
      qc.setQueryData(["me"], { ...me, name: next.name, avatar: next.avatar } satisfies Me);
      void qc.invalidateQueries({ queryKey: ["apps"] });
      return true;
    } catch (e) {
      toast(p.name ? t("me.rename") : t("me.avatar"), { error: true, description: nameError(e) });
      return false;
    }
  };
}

/** Its avatar, name and today's tokens. onPicture: a picture chosen for the avatar, to be cropped. */
export function Profile({ onPicture }: { onPicture: (url: string) => void }) {
  const me: Me = useMe().data ?? NO_ME;
  const name = me.name;
  const save = useSave();
  const [editing, setEditing] = useState(false);
  const [draft, setDraft] = useState(me.name);
  const file = useRef<HTMLInputElement>(null);
  const glow = <Avatar src={me.avatar} name={name} size={20} pattern={me.id} />;
  return (
    <div className="flex flex-col">
      {/* A band over it, the face blurred and spread across, as a member's card has (kumo,
          2026-11-27); the face on its lower edge, ringed in the panel's ground. */}
      <div className="relative -mx-3 -mt-2.5 h-16 shrink-0 overflow-hidden border-b border-edge">
        <FaceGlow seed={me.id}>{glow}</FaceGlow>
      </div>
      <input
        ref={file}
        type="file"
        accept="image/png,image/jpeg,image/webp"
        hidden
        onChange={(e) => {
          const f = e.target.files?.[0];
          if (f) onPicture(URL.createObjectURL(f));
          e.target.value = "";
        }}
      />
      {/* The face: a press changes it. On its corner the device it runs on, a key of its own: a
          press goes on to the next (the user, 2026-11-08). */}
      <span className="relative -mt-8 grid shrink-0 self-start rounded-face bg-paper p-0.75 shadow-[0_1px_3px_var(--edge)]">
        <AvatarKey label={t("me.avatar")} onClick={() => file.current?.click()} src={me.avatar} name={name} size={52} pattern={me.id} />
        <DeviceKey />
      </span>
      <div className="flex items-center gap-3 py-1">
      {editing ? (
        <input
          autoFocus
          aria-label={t("me.rename")}
          value={draft}
          maxLength={12}
          onChange={(e) => setDraft(e.target.value)}
          onBlur={() => setEditing(false)}
          onKeyDown={(e) => {
            if (e.nativeEvent.isComposing || e.keyCode === 229) return;
            if (e.key === "Enter" && draft.trim()) void save({ name: draft.trim() }).then((ok) => ok && setEditing(false));
            if (e.key === "Escape") {
              e.stopPropagation();
              setEditing(false);
            }
          }}
          className="no-ring h-8 min-w-0 flex-1 rounded-md g-field px-2 text-base font-semibold"
        />
      ) : (
        <span className="min-w-0 flex-1">
          <span className="block truncate text-base font-semibold">{name}</span>
          <span className="block truncate text-xs text-ink-3 tabular-nums">{t("term.today", { n: tokens(me.usedToday) })}</span>
        </span>
      )}
      {!editing && (
        <IconKey label={t("me.rename")} onClick={() => (setDraft(me.name), setEditing(true))} className="size-7">
          <PencilLine size={15} />
        </IconKey>
      )}
      </div>
    </div>
  );
}

/** The device this terminal runs on, for every panel to see: the badge on its messages' avatar. A
 *  key on the face's corner, as that badge is, its icon the device now; a press goes on to the next
 *  (the user, 2026-11-08). Under a pointer it inverts: a key, not a mark (the
 *  user, 2026-11-12). */
export function DeviceKey() {
  const qc = useQueryClient();
  const me: Me = useMe().data ?? NO_ME;
  const device: Device = me.device ?? "computer";
  const next = DEVICES[(DEVICES.indexOf(device) + 1) % DEVICES.length]!;
  const set = async (d: Device) => {
    // At once in the page; back as it was if the daemon says no.
    qc.setQueryData(["me"], { ...me, device: d } satisfies Me);
    try {
      const got = await api.device(d);
      qc.setQueryData(["me"], (m: Me | undefined) => m && { ...m, device: got.device });
      void qc.invalidateQueries({ queryKey: ["apps"] });
    } catch (e) {
      qc.setQueryData(["me"], (m: Me | undefined) => m && { ...m, device });
      toast(t("me.device"), { error: true, description: errText(e) });
    }
  };
  // Ringed in the ground under it, as a badge on a face is (ui.tsx Badge); its hit wider than it.
  return (
    <Tip label={`${t("me.device")} · ${t(`device.${device}`)}`}>
      <button
        type="button"
        aria-label={`${t("me.device")} · ${t(`device.${device}`)}`}
        onClick={() => void set(next)}
        className="g-press absolute -right-0.75 -bottom-0.75 grid size-5 place-items-center rounded-full bg-disc text-ink-2 shadow-[inset_0_0_0_0.5px_var(--disc-edge),0_0_0_1.5px_var(--paper)] before:absolute before:-inset-2 before:content-[''] hover:bg-ink hover:text-on-ink focus-visible:bg-ink focus-visible:text-on-ink"
      >
        <span key={device} className="g-pop grid place-items-center">
          {DEVICE_ICON[device](12)}
        </span>
      </button>
    </Tip>
  );
}

/** The crop, its picture saved as the avatar: back once saved, or cancelled. */
export function AvatarCrop({ src, onBack }: { src: string; onBack: () => void }) {
  const save = useSave();
  return <Crop src={src} onCancel={onBack} onDone={(blob) => void save({ avatar: blob }).then((ok) => ok && onBack())} />;
}

/** Round crop: drag to place, slide to zoom. Sent as a 256px PNG; the gate stores 128px. The picture
 *  always covers the circle: it cannot be dragged, nor zoomed back, to leave a gap (the user,
 *  2026-11-06). The preview is the picture whole, as drawn into the PNG. */
export function Crop({ src, onCancel, onDone, take }: { src: string; onCancel: () => void; onDone: (b: Blob) => void; take?: { current: (() => Promise<Blob | null>) | null } }) {
  return <CropBox src={src} onCancel={onCancel} onDone={onDone} take={take} labels={{ zoom: t("me.zoom"), cancel: t("me.cancel"), done: t("me.done") }} />;
}
