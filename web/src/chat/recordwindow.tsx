// A session's record in a window over the page (docs/route.md; kumo, 2026-12-04: as a forward
// opens, forwardpage.tsx): the file browser's window (file-window.tsx), as tall, on a phone too;
// its head the session's face and name, under it a line on what the record cannot have; then its
// record as its agent had it (record.tsx plain; kumo, 2026-12-06: 上下文, not a conversation): each
// thing it was given a block of text as given where that is kept, no face or bubble, what it wrote
// under it, its steps as anywhere, from its newest. Opened by
// showRecord (recordopen.ts) once what it draws is here; one window for the page, drawn by the
// app (app.tsx), over whatever page is under it.
import { Dialog } from "@base-ui/react/dialog";
import { useEffect, useRef, useState } from "react";
import { FileWindow } from "../file-window";
import { t, useLang } from "../i18n";
import { onMove, openChat } from "../route";
import { titleOf } from "../ui";
import { Face } from "./channel/face";
import { RecordBody, useRecord } from "./record";
import { hideRecord, recordChat, useShownRecord, type Shown } from "./recordopen";
import { SubFace, subName } from "./subwork";

const stop = (e: { stopPropagation: () => void }) => e.stopPropagation();

/** The window, shut till a record is shown; what it showed kept as it shuts. */
export function RecordWindow() {
  const cur = useShownRecord();
  const last = useRef(cur);
  if (cur) last.current = cur;
  // Gone as the page goes to another place: not opened again over the next one.
  useEffect(() => onMove(hideRecord), []);
  const at = last.current;
  return (
    <Dialog.Root open={!!cur} onOpenChange={(o) => !o && hideRecord()}>
      <FileWindow>
        {/* Presses in it are its own: not the chat's under it in React's tree. */}
        <div className="contents" onClick={stop} onDoubleClick={stop} onContextMenu={stop} onPointerDown={stop} onMouseDown={stop} onTouchStart={stop}>
          {at && <RecordPage key={at.id} at={at} />}
        </div>
      </FileWindow>
    </Dialog.Root>
  );
}

/** Its body: the head, the line, the record. */
export function RecordPage({ at }: { at: Shown }) {
  useLang();
  const [chat] = useState(() => recordChat(at.id));
  const r = useRecord(at.id, chat, true);
  const { s, row, list, lost } = r;
  const sub = !!(s ?? row)?.subagent;
  const agent = (s ?? row)?.agent ?? "claude";
  const name = at.name || (row ? (sub ? subName(row) : titleOf(row)) : "");
  return (
    <div className="flex min-h-0 flex-1 flex-col">
      <header className="flex h-12 shrink-0 items-center gap-1 px-3 pr-12 pointer-coarse:h-13 pointer-coarse:pr-13">
        <Dialog.Title className="flex min-w-0 flex-1 items-center gap-2 px-1 text-sm font-medium text-ink-2">
          {sub ? <SubFace agent={agent} size={18} /> : <Face id={at.id} agent={agent} size={18} />}
          <span className="min-w-0 truncate">{name}</span>
        </Dialog.Title>
      </header>
      <div className="relative min-h-0 flex-1">
        {s ? (
          <RecordBody id={at.id} r={{ ...r, s }} asGiven plain top={12} bottom={8} onJump={(x) => (hideRecord(), openChat(x))} />
        ) : (
          lost && list !== undefined && !row && <p className="g-fade m-0 pt-24 text-center text-sm text-ink-3">{t("chat.gone")}</p>
        )}
      </div>
    </div>
  );
}
