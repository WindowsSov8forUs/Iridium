// Why a change of a channel's members was refused, and the line shown in the composer's place to
// one who is not of its people (docs/channels.md).
import { useState } from "react";
import { api, ApiError } from "../../api/client";
import type { Session } from "../../api/types.gen";
import { t, useLang } from "../../i18n";
import { useMachine } from "../../machines";
import { errText, toast } from "../../toast";
import { tilde } from "../../ui";

/** Why a change of the members was refused, in the page's words. */
export function memberError(e: unknown): string {
  if (e instanceof ApiError) {
    const code = (e.body as { code?: string } | undefined)?.code;
    if (e.status === 403) return t("channel.forbidden");
    if (e.status === 409 && code === "nick_taken") return t("channel.nickTaken");
    if (e.status === 400 && /a name is letters/.test(e.message)) return t("channel.nickBad");
    if (e.status === 422 && code === "bad_on" && /loop/.test(e.message)) return t("on.loopRefused");
    if (e.status === 422 && code === "bad_approvers" && /loop/.test(e.message)) return t("approve.loopRefused");
  }
  return errText(e);
}

/** Where the composer would be, for one not of the channel's people: 未加入. */
export function NotJoined() {
  useLang();
  return <div className="glass float rest flex h-12 items-center justify-center rounded-[calc(20px*var(--s))] px-4 text-sm text-ink-3">{t("channel.notJoined")}</div>;
}

/** Where the composer would be, in a channel whose folder is gone (docs/channels.md "路径不存在"):
 *  the path, and 重新检查, which looks again at once (back, the list brings the composer back). */
export function FolderGone({ s }: { s: Session }) {
  useLang();
  const m = useMachine(s.computer);
  const [busy, setBusy] = useState(false);
  const path = s.computer ? `${m?.name ?? s.computer}:${s.cwd}` : tilde(s.cwd);
  const recheck = () => {
    setBusy(true);
    api.recheck(s.id).then(
      (r) => r.gone && toast(t("channel.gone", { path })),
      (e) => toast(t("err.action"), { error: true, description: errText(e) }),
    ).finally(() => setBusy(false));
  };
  return (
    <div className="glass float rest flex h-12 items-center gap-3 rounded-[calc(20px*var(--s))] pr-2 pl-4 text-sm text-ink-3">
      <span className="no-bar min-w-0 flex-1 overflow-x-auto whitespace-nowrap">{t("channel.gone", { path })}</span>
      <button type="button" disabled={busy} onClick={recheck} className="g-press h-8 shrink-0 rounded-md px-2.5 text-ink-2 hover:g-picked hover:text-ink disabled:opacity-60 pointer-coarse:h-10">
        {t("channel.recheck")}
      </button>
    </div>
  );
}
