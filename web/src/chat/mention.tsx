// Sessions named in what you write (a row dropped on the composer, chat.tsx, or picked after @ in
// it, composer.tsx): in the composer a card among the files; sent, the same card in the bubble's
// row of files (the user, 2026-11-08). One way a session shows in a conversation (the user,
// 2026-11-09): a session named among the words (older messages, letters) or by its id (an agent's
// words, ir send 4ceb1321 in a step) is the same card, in a row under it; the words stay as they
// were written. Each goes there. A place named (docs/channels.md "元素", 2026-11-10) is a card of the same
// kind: its folder (a cloud on it at another machine), its name, where it is. It opens the file
// browser when the page has one.
// Sessions and places named in what is written (docs/channels.md "元素"; the user, 2026-11-12): a link of
// Iridium's among the words (refs.ts Mention), where it was put, drawn there as a download link is:
// its agent's logo (a folder for a place), its name, underlined; pressed, a session opens it and a
// folder opens the file browser (or openPlace outside a page with one). In the composer's box the
// same, under its letters (MentionMarks).
// A step's sessions (ir new, ir send 4ceb1321) are cards under it (MentionCard, NamedCards).
import { useContext, useLayoutEffect, useMemo, useRef, useSyncExternalStore, type ReactNode, type RefObject } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { InQuote } from "./inquote";
import type { Agent, ManagedProc, ProcsSnapshot, Session } from "../api/types.gen";
import { openChat } from "../route";
import { openProc, procsQ } from "../procsopen";
import { procDot, procLabel } from "../procstate";
import { useList } from "../store";
import { useMachines } from "../data";
import { isFar } from "../node";
import { useNodeChannels } from "../noderows";
import { selfNode } from "../who";
import { FileBrowserTrigger } from "../filebrowser-trigger";
import { t } from "../i18n";
import { ChevronRight, Folder, MessageSquare, MessagesSquare } from "lucide-react";
import { MachineFace, OwnerBadge, pathAtMachine, type Machine } from "../machines";
import type { Place } from "../places";
import { AGENTS, agentName, cn, IrMark, Logo, MonitorCodeIcon, TerminalIcon, tilde, Tip, titleOf } from "../ui";
import { channelFaces, Face, FaceStack } from "./channel/face";
import { mentions, sessionIds, sessionLink, sessionOf, shortId, type Mention, type ProcRefItem } from "./refs";
import { boxed, MARK, type Name } from "./boxed";
import type { FwdRef } from "./fwdlink";
import { usePx } from "./size";

/** How the composer names session to, among list: what a row dropped or picked after @ puts in.
 *  Another Iridium's channel by its whole ID here ("<node>/<id>"), not the start of it. */
export const mentionOf = (to: Session, list: Session[]) => sessionLink(titleOf(to) || tilde(to.cwd), isFar(to.id) ? to.id : shortId(to.id, list.map((x) => x.id)));

/** Resolve a link against visible rows only. A node can name its own channel by its
 *  whole address; a short ID stays scoped to the node that supplied it. */
function useNamedRow(id: string | undefined): { s?: Session; list?: Session[]; far?: string } {
  const list = useList();
  const channels = useNodeChannels();
  const here = selfNode();
  const key = here && id?.startsWith(`${here}/`) ? id.slice(here.length + 1) : id;
  const rows = isFar(key) ? channels : list;
  // Another Iridium's channel not among those it shares here: still opened, that Iridium deciding
  // by who looks (a bound pair's person sees their own; kumo, 2026-12-18: one of kumo's said in
  // otae's channel was faint there, even to kumo).
  return { s: key && rows ? sessionOf(key, rows) : undefined, list, far: isFar(key) ? key : undefined };
}

/** The machine a mention names: by its ID, else its name in any case. */
export const machineNamed = (name: string, ms: Machine[]) => ms.find((m) => m.id === name) ?? ms.find((m) => m.name.toLowerCase() === name.toLowerCase());

/** The place a mention names, as the page has it (its machine's ID, its path '/'-separated);
 *  none while its machine is not known (renamed, unpaired), or at another Iridium. */
export function placeOf(m: { machine?: string; node?: string; path: string }, ms: Machine[]): Place | undefined {
  if (m.node) return undefined;
  if (!m.machine) return { path: m.path };
  const x = machineNamed(m.machine, ms);
  return x && { machine: x.id, path: pathAtMachine(x, m.path) };
}

/** A folder's mark; at another computer (machine: its ID or name), its owner's face on its corner
 *  (OwnerBadge; kumo, 2026-12-08, the cloud before). */
export function PlaceIcon({ machine, size = 16 }: { machine?: string; size?: number }) {
  const ms = useMachines();
  return (
    <span className="relative shrink-0 text-ink-3">
      <Folder size={size} className="block" aria-hidden />
      {machine && <OwnerBadge m={machineNamed(machine, ms)} size={9} label={machineNamed(machine, ms)?.name ?? machine} />}
    </span>
  );
}

/** A place's card inside: its folder, its name (the machine's face after it at another), and where,
 *  written whole: "otae-2@Kumo-2:C:\Code\Ds_Benchmark". at: its prefix; machine: the one it is
 *  at, known; path: as that machine writes it. */
export function PlaceLines({ name, at, remote, machine, machineName, path }: { name: string; at: string; remote: boolean; machine?: Machine; machineName?: string; path: string }) {
  return (
    <>
      <PlaceIcon machine={remote ? (machine?.id ?? machineName) : undefined} />
      <span className="min-w-0">
        <span className="flex min-w-0 items-center">
          <span className="truncate text-sm text-ink">{name}</span>
          {machine && <MachineFace m={machine} size={12} className={cn("ml-1 -translate-y-[1.5px]", !machine.online && "opacity-50 grayscale")} />}
        </span>
        <span className="block truncate text-xs text-ink-3">
          {at}:{path}
        </span>
      </span>
    </>
  );
}

/** Whether the words name a session or a place. */
export const hasMention = (text: string) => mentions(text).some((p) => typeof p !== "string");

/** Behind the composer's box, whose own letters are clear while it names something: the same words
 *  in the same place (refs.ts boxed), each named one as the words sent draw it (kumo, 2026-11-25:
 *  no ground): its mark in the slot before its name, underlined; a member named (names: those @
 *  may name), its @ faint, underlined with its name; no face after it, which would take room.
 *  Only colours and lines, never a width, so each letter lies under the caret's.
 *  Scrolls with the box. */
export function MentionMarks({ text, box, className, names }: { text: string; box: RefObject<HTMLTextAreaElement | null>; className: string; names?: readonly Name[] }) {
  const back = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => {
    const el = box.current;
    if (!el) return;
    // Its lines as wide as the box's: a scrollbar there (a long draft) narrows them, so the words
    // drawn here stop as far to the right (else they wrapped elsewhere than the caret's).
    const sync = () => {
      const b = back.current;
      if (!b) return;
      b.style.right = `${Math.max(0, el.offsetWidth - el.clientWidth)}px`;
      b.scrollTop = el.scrollTop;
    };
    sync();
    el.addEventListener("scroll", sync);
    const ro = new ResizeObserver(sync);
    ro.observe(el);
    return () => (el.removeEventListener("scroll", sync), ro.disconnect());
  }, [box, text]);
  const b = boxed(text, names);
  const parts: ReactNode[] = [];
  let at = 0;
  for (const r of b.refs) {
    if (r.from > at) parts.push(b.value.slice(at, r.from));
    if (r.m.kind === "nick") {
      parts.push(
        <span key={r.from} className="text-ink-3 underline decoration-ink-4 underline-offset-2">
          @<span className="text-ink">{b.value.slice(r.from + 1, r.to)}</span>
        </span>,
      );
      at = r.to;
      continue;
    }
    parts.push(
      <span key={r.from}>
        <span className="relative">
          {MARK}
          <span className="absolute inset-0 grid place-items-center">
            <Mark m={r.m} size={14} />
          </span>
        </span>
        <span className="underline decoration-ink-4 underline-offset-2">{b.value.slice(r.from + 1, r.to)}</span>
      </span>,
    );
    at = r.to;
  }
  parts.push(b.value.slice(at));
  return (
    <div ref={back} aria-hidden className={cn("pointer-events-none absolute inset-0 overflow-hidden whitespace-pre-wrap text-ink [overflow-wrap:break-word]", className)}>
      {parts}
      {/* A last empty line is as high as the box draws it. */}
      {"\u200b"}
    </div>
  );
}

function useCachedProc(id: string | undefined): ManagedProc | undefined {
  const qc = useQueryClient();
  const snap = useSyncExternalStore(
    (notify) => qc.getQueryCache().subscribe((ev) => {
      if (ev.query.queryKey[0] === "procs") notify();
    }),
    () => qc.getQueryData<ProcsSnapshot>(procsQ.queryKey),
    () => undefined,
  );
  if (!id) return undefined;
  return snap?.procs?.find((p) => p.id === id);
}

function procStateText(proc?: ManagedProc): string {
  if (!proc) return "";
  if (proc.state === "failed" && proc.exitCode !== undefined && proc.exitCode !== null) return `exit ${proc.exitCode}`;
  if (proc.state === "running" && proc.healthState === "healthy") return t("procs.running");
  return procLabel(proc);
}

/** Compact container card for a handed-over managed process — shared between the composer's
 *  handover strip (above textarea) and sent messages (below bubble). */
export function ProcHandoverCard({
  p,
  compact,
  onPress,
  label,
  marked,
}: {
  p: ProcRefItem;
  compact?: boolean;
  onPress?: () => void;
  label?: string;
  marked?: boolean;
}) {
  const proc = useCachedProc(p.id);
  const title = proc?.kind === "tunnel" ? t("procs.tunnel") : (proc?.name || p.name || p.id);
  const state = procStateText(proc);
  const failed = proc?.state === "failed";
  const sub = [state, proc?.port ? `:${proc.port}` : "", p.id].filter(Boolean).join(" · ");
  return (
    <button
      type="button"
      aria-label={label}
      data-marked={marked || undefined}
      onClick={() => (onPress ? onPress() : openProc(p.id))}
      className={cn(
        "g-press group flex items-center gap-2 rounded-xl bg-paper text-left shadow-[0_0_0_0.5px_var(--edge),0_1px_2px_oklch(0_0_0/0.03)] transition-shadow hover:shadow-[0_0_0_0.5px_oklch(0_0_0/0.14),0_4px_10px_oklch(0_0_0/0.06)]",
        compact ? "h-13 w-52 px-2.5" : "w-64 max-w-full px-2.5 py-2",
        failed && "shadow-[0_0_0_1px_color-mix(in_oklch,var(--err)_35%,transparent)]",
        marked && "outline-2 outline-offset-1 outline-ink outline-solid",
      )}
    >
      <span className="relative grid size-7 shrink-0 place-items-center rounded-lg bg-fill/75 text-ink">
        <ProcMark id={p.id} size={15} />
        <span aria-hidden className={cn("absolute -right-0.5 -bottom-0.5 size-2 rounded-full ring-2 ring-paper", proc ? procDot(proc) : "bg-ink-4")} />
      </span>
      <span className="min-w-0 flex-1">
        <span className="flex items-center gap-1">
          <span className="truncate text-[13px] font-semibold text-ink">{title}</span>
          {proc?.port ? <span className="shrink-0 font-mono text-[10px] text-ink-2">:{proc.port}</span> : null}
        </span>
        <span className={cn("block truncate font-mono text-[10.5px]", failed ? "text-err" : "text-ink-3")}>{sub}</span>
      </span>
      <ChevronRight size={12} className="shrink-0 text-ink-4 transition-transform group-hover:translate-x-0.5 group-hover:text-ink-2" />
    </button>
  );
}

/** Handed-over managed process cards rendered under a message bubble. */
export function ProcCards({ procs }: { procs: readonly ProcRefItem[] }) {
  if (!procs.length) return null;
  return (
    <div className="flex max-w-full flex-col gap-1.5">
      {procs.map((p) => (
        <ProcHandoverCard key={p.id} p={p} />
      ))}
    </div>
  );
}

function ProcMark({ id, size }: { id: string; size: number }) {
  const p = useCachedProc(id);
  if (id === "iridium" || p?.kind === "self") return <IrMark size={size} className="shrink-0 text-ink-2" />;
  if (p?.kind === "agent" && p.session) return <Face id={p.session} agent={(p.agent as Agent) || "claude"} size={size} />;
  if (p?.port) return <MonitorCodeIcon size={size} className="shrink-0 text-ink-3" />;
  return <TerminalIcon size={size} className="shrink-0 text-ink-3" />;
}

/** A named one's mark: a session's own face, as its row in the list has it (kumo, 2026-11-18:
 *  its picture, else its agents' faces, else its agent's logo); one not in the list, its agent's
 *  logo; a place's folder; a managed process's icon. */
function Mark({ m, size }: { m: Mention | FwdRef; size: number }) {
  const { s, list } = useNamedRow(m.kind === "session" ? m.id : undefined);
  // A forward pasted (fwdclip.ts): the mark of a forward's card.
  if (m.kind === "forward") return <MessagesSquare size={size} className="shrink-0 text-ink-3" />;
  if (m.kind === "place") return <PlaceIcon machine={m.machine} size={size} />;
  if (m.kind === "proc") return <ProcMark id={m.id} size={size} />;
  if (s) return <SessionFace s={s} list={list ?? []} size={size} />;
  const agents: Agent[] = m.agent ? AGENTS.filter((a) => a === m.agent || agentName(a) === m.agent) : [];
  if (!agents.length) return <MessageSquare size={size} className="shrink-0 text-ink-3" />;
  return <Logo agent={agents[0]!} size={size} className="shrink-0" />;
}

/** A session's face, size across, as the list draws its row's (sidebar.tsx RowFace). */
export function SessionFace({ s, list, size }: { s: Session; list: Session[]; size: number }) {
  const { one, group } = channelFaces(s, (id) => list.find((x) => x.id === id)?.agent);
  const logo = group ? <FaceStack members={group} size={size} /> : one ? <Face id={one.id} agent={one.agent} src={one.src} size={size} logo={Math.round(size * 0.86)} /> : <Logo agent={s.agent} size={Math.round(size * 0.86)} />;
  return (
    <span className={cn("face-c grid shrink-0 place-items-center rounded-face", !group && "g-disc")} style={{ width: size, height: size }}>
      <Face id={s.id} agent={one?.agent ?? s.agent} size={size} none={logo} className="place-items-center" channel={!!s.channel} />
    </span>
  );
}

/** A session or a place named among the words: its mark, its name underlined, as a file link is;
 *  pressed, it goes there. A session's name is the sidebar's now; one gone, or a place at a machine
 *  not known, is its words faint. */
export function NamedLink({ m }: { m: Mention }) {
  const inQuote = useContext(InQuote);
  const { s, list, far } = useNamedRow(m.kind === "session" ? m.id : undefined);
  const proc = useCachedProc(m.kind === "proc" ? m.id : undefined);
  const ms = useMachines();
  const at = m.kind === "place" ? placeOf(m, ms) : undefined;
  const name = m.kind === "place" ? m.name : m.kind === "proc" ? (proc?.name || m.name) : (s && (titleOf(s) || tilde(s.cwd))) || m.title || m.id;
  const inner = (
    <>
      <span className="self-center"><Mark m={m} size={14} /></span>
      <span className="min-w-0 [overflow-wrap:anywhere]">{name}</span>
    </>
  );
  if (inQuote) {
    return (
      <span className="inline-flex max-w-full items-baseline gap-1 rounded-sm align-baseline text-ink">
        {inner}
      </span>
    );
  }
  const tip =
    m.kind === "place"
      ? `${m.at}:${m.path}`
      : m.kind === "proc"
        ? [proc?.state, proc?.port ? `:${proc.port}` : "", m.id].filter(Boolean).join(" · ")
        : s
          ? `${agentName(s.agent)} · ${isFar(s.id) ? s.id : shortId(s.id, (list ?? []).map((x) => x.id))}`
          : far ?? t("composer.goneSession");
  const to = s?.id ?? far;
  const button = {
    className: "inline-flex max-w-full items-baseline gap-1 rounded-sm align-baseline text-ink underline decoration-ink-4 underline-offset-2 enabled:hover:decoration-ink-2 disabled:text-ink-3 disabled:no-underline",
    children: inner,
  };
  return (
    <Tip label={tip}>
      {m.kind === "place" ? (
        <FileBrowserTrigger place={at} {...button} />
      ) : m.kind === "proc" ? (
        <button type="button" onClick={() => openProc(m.id)} {...button} />
      ) : (
        <button type="button" disabled={!to} onClick={() => to && openChat(to)} {...button} />
      )}
    </Tip>
  );
}

/** Plain words (yours, a letter) with what they name drawn in place. */
export function Worded({ text }: { text: string }) {
  return (
    <>
      {mentions(text).map((p, i) => (typeof p === "string" ? p : <NamedLink key={i} m={p} />))}
    </>
  );
}

const CARD = "g-press flex h-11 w-44 max-w-full items-center gap-2 rounded-lg bg-paper/70 px-2.5 text-left shadow-[0_0_0_0.5px_var(--edge)] enabled:hover:bg-paper disabled:opacity-60";

/** A session named before a message's words, as its card was in the composer: its logo, its title
 *  (as the sidebar has it now), its agent and short id. A folder's card opens the same browser
 *  as a folder named in the words. */
export function MentionCard({ m }: { m: Mention }) {
  if (m.kind === "place") return <PlaceCard m={m} />;
  if (m.kind === "proc") return <ProcCard m={m} />;
  return <SessionCard m={m} />;
}

function ProcCard({ m }: { m: Extract<Mention, { kind: "proc" }> }) {
  const proc = useCachedProc(m.id);
  const dot = proc?.state === "running" ? "bg-run" : proc?.state === "failed" ? "bg-err" : proc?.state === "starting" ? "bg-need" : "bg-ink-4";
  const sub = [proc?.port ? `:${proc.port}` : "", m.id].filter(Boolean).join(" · ");
  return (
    <button type="button" onClick={() => openProc(m.id)} className={CARD}>
      <span className="relative grid size-5 shrink-0 place-items-center">
        <ProcMark id={m.id} size={16} />
        {proc && <span aria-hidden className={cn("absolute -right-0.5 -bottom-0.5 size-1.75 rounded-full ring-1 ring-paper", dot)} />}
      </span>
      <span className="min-w-0">
        <span className="block truncate text-sm text-ink">{proc?.name || m.name}</span>
        <span className="block truncate font-mono text-xs text-ink-3">{sub}</span>
      </span>
    </button>
  );
}

function PlaceCard({ m }: { m: Extract<Mention, { kind: "place" }> }) {
  const ms = useMachines();
  const at = placeOf(m, ms);
  const machine = at?.machine ? ms.find((x) => x.id === at.machine) : undefined;
  return (
    <FileBrowserTrigger place={at} className={CARD}>
      <PlaceLines name={m.name} at={m.at} remote={!!m.machine} machine={machine} machineName={m.machine} path={m.path} />
    </FileBrowserTrigger>
  );
}

function SessionCard({ m }: { m: Extract<Mention, { kind: "session" }> }) {
  const px = usePx("chat");
  const { s, list, far } = useNamedRow(m.id);
  const to = s?.id ?? far;
  const agent: Agent | undefined = s?.agent ?? AGENTS.find((a) => a === m.agent || agentName(a) === m.agent);
  const title = (s && (titleOf(s) || tilde(s.cwd))) || m.title;
  return (
    <button
      type="button"
      disabled={!to}
      onClick={() => to && openChat(to)}
      className={CARD}
    >
      {s ? <SessionFace s={s} list={list ?? []} size={px(20)} /> : agent ? <Logo agent={agent} size={px(16)} className="shrink-0" /> : <MessageSquare size={16} className="shrink-0 text-ink-3" />}
      <span className="min-w-0">
        <span className="block truncate text-sm text-ink">{title}</span>
        <span className="block truncate text-xs text-ink-3">
          {agent ? agentName(agent) : (m.agent ?? "")} · {m.id}
        </span>
      </span>
    </button>
  );
}

/** A session met by its id, as a mention names it. */
const named = (s: Session, id: string, list: Session[]): Mention => ({ kind: "session", title: titleOf(s) || tilde(s.cwd), agent: s.agent, id: shortId(s.id, list.map((x) => x.id)), text: id });

/** The sessions and places text names, each once, in order: as the composer names them, and
 *  sessions by id (or the start of one, as ir prints it); also's too while it names few (ir new,
 *  not ir ls's list). */
export function useNamed(text: string, also?: string): Mention[] {
  const list = useList();
  return useMemo(() => {
    const of = (x: string) => {
      const out: Mention[] = [];
      for (const p of mentions(x))
        if (typeof p !== "string") out.push(p);
        else for (const q of list ? sessionIds(p, list) : []) if (typeof q !== "string") out.push(named(q.s, q.id, list!));
      return out;
    };
    const key = (m: Mention) => (m.kind === "place" ? `p:${m.at.toLowerCase()}:${m.path.replaceAll("\\", "/")}` : m.kind === "proc" ? `proc:${m.id}` : (list?.find((x) => x.id.startsWith(m.id))?.id ?? m.id));
    const more = also ? of(also) : [];
    const all = [...of(text), ...(new Set(more.map(key)).size <= 3 ? more : [])];
    return all.filter((m, i) => all.findIndex((n) => key(n) === key(m)) === i);
  }, [text, also, list]);
}

/** The sessions and places text names, as the cards a message's mentions are: a row, or nothing. */
export function NamedCards({ text, also, className }: { text: string; also?: string; className?: string }) {
  const named = useNamed(text, also);
  if (!named.length) return null;
  return (
    <div className={cn("flex flex-wrap gap-1.5", className)}>
      {named.map((m, i) => (
        <MentionCard key={i} m={m} />
      ))}
    </div>
  );
}
