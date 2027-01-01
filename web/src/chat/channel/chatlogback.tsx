// The way back to 聊天记录 (chatlog.ts), put away, from a message of it gone to, beside the
// conversation's key down (kumo, 2027-01-02); × lets it go, as leaving the channel does.
import { TextSearch, X } from "lucide-react";
import { t } from "../../i18n";
import { backToLog, leaveLog, useLog } from "./chatlog";

export function LogBack({ channel }: { channel: string }) {
  const on = useLog((l) => !!l?.away && !l.open && l.channel === channel);
  if (!on) return null;
  return (
    <span className="g-pop glass thick float flex h-8 shrink-0 items-center rounded-full text-xs font-medium text-ink pointer-coarse:h-9">
      <button type="button" onClick={backToLog} className="g-press flex h-full items-center gap-1.5 rounded-l-full pr-1.5 pl-3">
        <TextSearch size={13} />
        {t("log.back")}
      </button>
      <button type="button" aria-label={t("log.leave")} onClick={() => leaveLog(channel)} className="g-press grid h-full w-8 place-items-center rounded-r-full pr-1 text-ink-3 hover:text-ink">
        <X size={13} />
      </button>
    </span>
  );
}
