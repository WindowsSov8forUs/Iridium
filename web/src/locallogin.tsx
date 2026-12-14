// This machine's own page, logged in as no one (docs/node.md "本机"; kumo, 2026-12-07: no owner):
// it speaks nowhere till it is someone. Who: one of the logins here, pressed, or a new one by its
// name and optional cropped avatar; the page then is that login's (本机登录, a device's login of
// theirs, its cookie set) and newly created logins proceed to server-driven onboarding (welcome.tsx).
import { UserRound } from "lucide-react";
import { useRef, useState } from "react";
import { api } from "./api/client";
import { ofWeb } from "./apps";
import { Choice } from "./choice";
import { Crop } from "./crop";
import { useApps } from "./data";
import { t, useLang } from "./i18n";
import { errText, toast } from "./toast";
import { Avatar, FaceChangeOver, IrMark } from "./ui";
import { personPattern } from "./who";

export function LocalLogin() {
  useLang();
  const apps = useApps().data;
  const [name, setName] = useState("");
  const [avatar, setAvatar] = useState("");
  const [picture, setPicture] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const file = useRef<HTMLInputElement>(null);

  const drop = () =>
    setPicture((old) => {
      if (old) URL.revokeObjectURL(old);
      return null;
    });

  const go = async (as: { login?: string; name?: string; avatar?: string }) => {
    if (busy) return;
    setBusy(true);
    try {
      await api.localLogin(as);
      location.reload();
    } catch (e) {
      toast(t("local.failed"), { error: true, description: errText(e) });
      setBusy(false);
    }
  };

  // Whole as it is drawn: nothing till the logins are here (kept from before, or asked at once).
  if (!apps) return null;
  const logins = apps.logins.filter((l) => ofWeb(l) && l.approvedAt);
  const typed = name.trim();
  const first = logins.length === 0;

  const avatarPicker = (
    <>
      <button
        type="button"
        aria-label={t("me.avatar")}
        disabled={busy}
        onClick={() => file.current?.click()}
        className="group g-press relative grid size-20 shrink-0 place-items-center overflow-hidden rounded-full g-disc text-ink-3"
      >
        {avatar ? (
          <img src={avatar} alt="" draggable={false} className="size-full object-cover" />
        ) : (
          <UserRound size={38} strokeWidth={1.5} />
        )}
        <FaceChangeOver size={80} />
      </button>
      <input
        ref={file}
        type="file"
        accept="image/*"
        hidden
        onChange={(e) => {
          const f = e.target.files?.[0];
          if (f) {
            setPicture((old) => {
              if (old) URL.revokeObjectURL(old);
              return URL.createObjectURL(f);
            });
          }
          e.target.value = "";
        }}
      />
      {picture && (
        <div className="w-full">
          <Crop
            src={picture}
            onCancel={drop}
            labels={{ zoom: t("me.zoom"), cancel: t("me.cancel"), done: t("me.done") }}
            onDone={(blob) => {
              const r = new FileReader();
              r.onload = () => {
                setAvatar(String(r.result));
                drop();
              };
              r.readAsDataURL(blob);
            }}
          />
        </div>
      )}
    </>
  );

  if (first) {
    return (
      <div className="g-fade flex min-h-dvh items-center justify-center bg-paper p-6 text-ink">
        <form
          className="flex w-full max-w-80 flex-col items-center gap-5"
          onSubmit={(e) => {
            e.preventDefault();
            if (typed) void go({ name: typed, ...(avatar ? { avatar } : {}) });
          }}
        >
          <div className="flex items-center gap-2 text-ink">
            <IrMark size={22} />
            <span className="text-base font-semibold tracking-tight">{t("local.title")}</span>
          </div>
          {avatarPicker}
          <input
            value={name}
            placeholder={t("local.name")}
            aria-label={t("local.name")}
            autoFocus
            onChange={(e) => setName(e.target.value)}
            className="no-ring h-11 w-full rounded-xl g-field px-3.5 text-center text-sm select-text placeholder:text-ink-3"
          />
          <Choice
            go={{
              children: t("local.enter"),
              disabled: !typed,
              busy,
              onClick: () => {
                if (typed) void go({ name: typed, ...(avatar ? { avatar } : {}) });
              },
            }}
          />
        </form>
      </div>
    );
  }

  return (
    <div className="g-fade flex min-h-dvh items-center justify-center bg-paper p-6 text-ink">
      <div className="flex w-full max-w-xs flex-col gap-4">
        <div className="flex items-center gap-2 text-ink">
          <IrMark size={22} />
          <span className="text-base font-medium">{t("local.title")}</span>
        </div>
        <div className="flex flex-col gap-1">
          {logins.map((l) => (
            <button
              key={l.id}
              type="button"
              disabled={busy}
              onClick={() => void go({ login: l.id })}
              className="g-press flex h-10 items-center gap-2.5 rounded-md px-2 text-left text-sm text-ink hover:g-picked"
            >
              <Avatar src={l.avatar} name={l.name} size={24} pattern={personPattern(`${l.app}/${l.id}`)} />
              <span className="min-w-0 flex-1 truncate">{l.name}</span>
              {!l.bash && !l.admin && <span className="text-xs text-ink-3">{t("guest.tag")}</span>}
            </button>
          ))}
        </div>
        <form
          className="flex flex-col gap-2"
          onSubmit={(e) => {
            e.preventDefault();
            if (typed) void go({ name: typed, ...(avatar ? { avatar } : {}) });
          }}
        >
          <div className="flex items-center gap-2">
            <button
              type="button"
              aria-label={t("me.avatar")}
              disabled={busy}
              onClick={() => file.current?.click()}
              className="group g-press relative grid size-9 shrink-0 place-items-center overflow-hidden rounded-full g-disc text-ink-3"
            >
              {avatar ? (
                <img src={avatar} alt="" draggable={false} className="size-full object-cover" />
              ) : (
                <UserRound size={18} strokeWidth={1.6} />
              )}
              <FaceChangeOver size={36} />
            </button>
            <input
              ref={file}
              type="file"
              accept="image/*"
              hidden
              onChange={(e) => {
                const f = e.target.files?.[0];
                if (f) {
                  setPicture((old) => {
                    if (old) URL.revokeObjectURL(old);
                    return URL.createObjectURL(f);
                  });
                }
                e.target.value = "";
              }}
            />
            <input
              value={name}
              placeholder={t("local.name")}
              aria-label={t("local.name")}
              onChange={(e) => setName(e.target.value)}
              className="no-ring h-9 min-w-0 flex-1 rounded-md g-field px-2.5 text-sm select-text"
            />
            <button
              type="submit"
              disabled={!typed || busy}
              className={typed ? "g-press g-picked h-9 shrink-0 rounded-md px-3 text-sm font-medium text-ink disabled:opacity-50" : "h-9 shrink-0 rounded-md px-3 text-sm text-ink-3"}
            >
              {t("local.enter")}
            </button>
          </div>
          {picture && (
            <Crop
              src={picture}
              onCancel={drop}
              labels={{ zoom: t("me.zoom"), cancel: t("me.cancel"), done: t("me.done") }}
              onDone={(blob) => {
                const r = new FileReader();
                r.onload = () => {
                  setAvatar(String(r.result));
                  drop();
                };
                r.readAsDataURL(blob);
              }}
            />
          )}
        </form>
      </div>
    </div>
  );
}
