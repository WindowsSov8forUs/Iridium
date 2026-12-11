// A forward opened (kumo, 2026-12-03: as the usage's and 设置's window, not a card of a tool's
// step): the file browser's window over the page (file-window.tsx), its messages drawn as a
// channel draws its own, from the same parts: an agent's its face, nick and words as Markdown; a
// person's its face and bubble (said.tsx YouBubble), every one on the left as a record's. A
// forward in one is its card (forwardcard.tsx); pressed, opened in this window over them, back at
// its top left.
import { Dialog } from "@base-ui/react/dialog";
import { ChevronLeft } from "lucide-react";
import { useState } from "react";
import { useApps } from "../data";
import { useWindowBack } from "../file-window";
import { t, useLang } from "../i18n";
import { useListRow } from "../store";
import { IconKey, ServerFace } from "../ui";
import { Face as ChannelFace, MemberFace } from "./channel/face";
import { loginID, who } from "../who";
import type { FileRef } from "../api/types.gen";
import { ForwardCard, ForwardHead, type FwdAt } from "./forwardcard";
import { forwardCount, type Fwd, type FwdMsg } from "./forward";
import { Markdown } from "./markdown";
import { Attached, MsgRow, Run, YouBubble } from "./said";
import { chatLogoSize, useChatFace } from "./size";

/** The window's body: the forward on top of the stack, a forward inside it pushed over it. */
export default function ForwardPage({ f, at }: { f: Fwd; at?: FwdAt }) {
  useLang();
  const [stack, setStack] = useState<Fwd[]>([f]);
  const [back, setBack] = useState(false);
  const top = stack.at(-1)!;
  const out = () => (setBack(true), setStack((s) => s.slice(0, -1)));
  // The blank over the window, in the phone's layout, the same way back (file-window.tsx).
  useWindowBack(stack.length > 1 ? out : undefined);
  return (
    <div className="flex min-h-0 flex-1 flex-col">
      <header className="flex h-12 shrink-0 items-center gap-1 px-3 pointer-coarse:h-13">
        {stack.length > 1 && (
          <IconKey label={t("nav.back")} onClick={out} className="-ml-1">
            <ChevronLeft size={17} />
          </IconKey>
        )}
        <Dialog.Title className="flex min-w-0 flex-1 items-center gap-1.5 px-1 text-sm font-normal text-ink-3">
          <ForwardHead n={forwardCount(top)} />
        </Dialog.Title>
      </header>
      <div key={stack.length} data-dir={back ? "back" : undefined} className="g-slide flex min-h-0 flex-1 flex-col overflow-y-auto">
        <div className="chat-scope flex w-full flex-col gap-4 px-4 pt-2 pb-6">
          {top.msgs.map((m, i) => (
            <ForwardMsg key={`${m.id}:${i}`} m={m} at={at} open={(g) => (setBack(false), setStack((s) => [...s, g]))} />
          ))}
        </div>
      </div>
    </div>
  );
}

/** One message of a forward, as the channel drew it. */
function ForwardMsg({ m, open, at }: { m: FwdMsg; open: (f: Fwd) => void; at?: FwdAt }) {
  const d = useApps().data;
  const size = useChatFace();
  // Who said it (who.ts): an agent's, this Iridium's by its session, another's by its id alone.
  const w = who(m.user);
  const agent = w.kind === "agent";
  const session = agent && !w.node ? w.session : undefined;
  const listed = useListRow(session);
  const inner = m.forwards.map((g, j) => <ForwardCard key={j} f={g} open={open} />);
  // Its files (kumo, 2026-12-04: a picture forwarded was only its name): those of the message
  // the forward is in, by their refs; one not there (gone, or no place given), its name.
  const files = (m.files ?? []).map((x) => ({ x, f: at?.files.find((f) => f.ref === x.ref) }));
  // An agent's, shown in its words by a file link: drawn there, as its reply had it.
  const linked: FileRef[] = agent ? files.flatMap(({ x, f }) => (f && x.link ? [{ ...f, path: `ir:${x.link}` }] : [])) : [];
  const under = files
    .filter(({ x, f }) => !(agent && f && x.link))
    .map(({ x, f }) => (f && at ? <Attached key={x.ref} session={at.session} f={f} /> : <span key={x.ref} className="text-sm text-ink-3">[{x.name}]</span>));
  // A person's: its face and its bubble, its files' names in its words.
  // A person's (one with no id among them, as forwards before wrote it), not Iridium's or a command's.
  if (!agent && w.kind !== "script" && !(m.user && w.kind === "system")) {
    const login = d?.logins.find((l) => loginID(l, d.apps) === m.user);
    return (
      <Run>
        <YouBubble text={m.text} who={{ kind: "you", name: m.who || login?.name || "?", avatar: login?.avatar, device: "none" }} left>
          {under}
          {inner}
        </YouBubble>
      </Run>
    );
  }
  // An agent's (Iridium's, a command's: Iridium's face): its face, its nick over its words.
  return (
    <MsgRow className="flex min-w-0 items-start gap-2.5">
      {agent ? (
        <span className="grid shrink-0 place-items-center rounded-face g-disc" style={{ width: size, height: size }}>
          {listed && session ? <ChannelFace id={session} agent={listed.agent} size={size} logo={chatLogoSize(size)} /> : <MemberFace member={m.user} name={m.who} size={size} />}
        </span>
      ) : (
        <ServerFace size={size} />
      )}
      <Run className="flex min-w-0 flex-1 flex-col gap-1.5">
        <div className="flex min-h-(--text-xs--line-height) min-w-0 items-center">
          <span className="chat-sender-name truncate font-medium text-ink-2">{m.who || "?"}</span>
        </div>
        {m.text && <Markdown text={m.text} className="chat-body-text w-full" session={linked.length ? at?.session : undefined} files={linked} />}
        {under.length > 0 && <div className="flex min-w-0 flex-col items-start gap-1.5">{under}</div>}
        {inner.length > 0 && <div className="flex min-w-0 flex-col gap-1.5">{inner}</div>}
      </Run>
    </MsgRow>
  );
}
