// Where you type to a session (web/sample's composer; Rhodium spec web-write): attach, the words,
// one round key whose icon says what it does now; the meters are under it, not in it (chat.tsx). The
// composer is the person's, not the agent's (kumo, 2026-11-16): its key sends, and is never the
// stop key (that is on the agent's row at work, live.tsx StopKey); empty, it waits; with words in
// the agent's turn they join it at once (kumo, 2026-11-19: no queue to choose, nothing above the
// composer for one). / at
// the start lists the session's commands; @ lists what to name (docs/channels.md "元素", 2026-11-10):
// sessions, this machine's groups, each machine's workspaces, a folder by its path; a session's or
// a group's row dropped here names one too, on a phone the list alone: a link where the caret is,
// the box showing its mark and its name, one piece a Backspace takes whole (the user, 2026-11-12;
// refs.ts boxed, edited); in an empty box, an attachment, two presses each (bsattach.ts). Only a reference: nothing delivered, no one notified, nothing
// granted. Shift+Tab cycles the approval mode; Esc stops the turn. The draft is kept on
// this device; files pasted, dropped or attached go up in chunks while you type, a picture in its
// own shape under a veil drawn back as it goes; nothing is sent till all are up.
import { inviteOnly, sentWith, membersOf, LeadCard } from "./channel/hand";
import { takePicks, undeal, usePicks } from "./channel/picks";
import { ComposerScene, emblemAction, SendEmblem, useActiveFestival } from "../festival";
import { PackComposer, useMyLook } from "../packs";
import { MenuKey, useOffer, useOffered, useMenuKey } from "../menukey";
import { ArrowUp, Box, Brain, ChartPie, Circle, CircleCheck, Copy, Eraser, FileCode2, FileText, FoldVertical, Gauge, Paperclip, PencilLine, RotateCw, ShieldCheck, Trash2, X, type LucideIcon } from "lucide-react";
import { copyImage } from "./copyimage";
import { QUOTE_LINE, QuoteLine } from "./said";
import { useQuery } from "../api/query";
import { forwardRef, Fragment, useEffect, useImperativeHandle, useLayoutEffect, useMemo, useRef, useState, useSyncExternalStore, type CSSProperties, type ReactNode } from "react";
import type { Agent, Command, Script, Session, SessionState as LiveSession } from "../api/types.gen";
import { MARK_FOR, press } from "./bsattach";
import { lift } from "./scroll/send";
import { ScriptFace, useScripts } from "./channel/script";
import { runShell, shellLine, useShellable } from "./shell";
import { api, lostSendReply, missing } from "../api/client";
import { optimisticClearNeed } from "../pending";
import type { Sent } from "../chats";
import { t } from "../i18n";
import { errText, toast } from "../toast";
import { stopTurn } from "./live";
import { getCarried, rowIn, useList } from "../store";
import { foldersQ, useHome, useMachines, useHostAccess, useWorkspaces } from "../data";
import { nodeRowOf } from "../noderows";
import { ago, agentName, cn, fine, IconKey, keep, kept, own, OwnPopup, SHELL, SHELL_LINE, tilde, Tip, titleOf, useEver, useLongPress, useMenuAt, useMinute, usePointAnchor, MenuPortal } from "../ui";
import { MenuItems } from "../sidebar";
import { Menu } from "@base-ui/react/menu";
import { MentionMarks, mentionOf, PlaceIcon, ProcHandoverCard, SessionFace } from "./mention";
import { atWord, procLink, type ProcRefItem } from "./refs";
import { boxAt, boxed, edited, outOf, wordsAt, wordsEnd, type Name, type PlainRange } from "./boxed";
import { arrowInto, atPath, atSections, pathSection, placeMention, typedPath, type AtHead, type AtRow, type AtSection, type NamedPlace } from "./at";
import { MachineFace, MachineLink } from "../machines";
import { Clip, CODE, previews, size, Zoom } from "./files";
import { giveUp, upload } from "./upload";
import { squeeze } from "./squeeze";
import { squeezable } from "./squeeze-fit";
import { findSecretish } from "./secretish";
import { ALL_AGENTS, ALL_MEMBERS, atNamesKey, callOf, insertNick, insertWords, matchAgents, startsAt, type AgentRow } from "./channel/lib";
import { AgentPic, Face } from "./channel/face";
import { NickList } from "./channel/nicklist";
import { localSession } from "../who";
import { SaveSecret } from "./savesecret";
import { clipFrom, FWD_TYPE, sendForm } from "./fwdclip";
import { fwdLink, hasFwd } from "./fwdlink";
import { filesOver, focusOver, keepFilesOver, keepOver, over, takeOver } from "../keepover";
import { uuid } from "../uuid";

/** How long after an input method's composing ended its own events may still come (ms): its
 *  commit's input and keydown come at once, a key pressed after it never so soon. */
const IME_END = 100;

/** The words' box, as MentionMarks draws them under it too. */
const BOX = "px-0.5 py-1 text-md leading-5.25";
export const draftKey = (id: string) => `draft:${id}`;
const DRAFT_DEBOUNCE_MS = 350;
const pendingDrafts = new Map<string, { value: string | null; timer: ReturnType<typeof setTimeout> }>();

/** Flushes all pending debounced composer drafts to localStorage immediately (unmount, pagehide, saveOver). */
export function flushDrafts() {
  for (const [id, entry] of [...pendingDrafts]) {
    clearTimeout(entry.timer);
    pendingDrafts.delete(id);
    keep(draftKey(id), entry.value);
  }
}

function readDraft(id: string): string {
  if (pendingDrafts.has(id)) return pendingDrafts.get(id)!.value ?? "";
  return kept(draftKey(id)) ?? "";
}

function scheduleDraftSave(id: string, value: string | null) {
  if (!value) {
    const prev = pendingDrafts.get(id);
    if (prev) {
      clearTimeout(prev.timer);
      pendingDrafts.delete(id);
    }
    keep(draftKey(id), null);
    return;
  }
  const prev = pendingDrafts.get(id);
  if (prev) clearTimeout(prev.timer);
  const timer = setTimeout(() => {
    pendingDrafts.delete(id);
    keep(draftKey(id), value);
  }, DRAFT_DEBOUNCE_MS);
  pendingDrafts.set(id, { value, timer });
}

if (typeof window !== "undefined") {
  window.addEventListener("pagehide", flushDrafts);
  document.addEventListener("visibilitychange", () => {
    if (document.visibilityState === "hidden") flushDrafts();
  });
}
keepOver("__flush_drafts", () => (flushDrafts(), undefined));


/** The commands for what was typed after the /: names that start with it first, then names that
 *  have it, then descriptions that do. */
export function matching<C extends Command>(commands: C[], typed: string): C[] {
  const q = typed.toLowerCase();
  const rank = (c: C) => (c.name.toLowerCase().startsWith(q) ? 0 : c.name.toLowerCase().includes(q) ? 1 : (c.description ?? "").toLowerCase().includes(q) ? 2 : 3);
  return commands
    .map((c) => [rank(c), c] as const)
    .filter(([r]) => r < 3)
    .sort((a, b) => a[0] - b[0])
    .map(([, c]) => c);
}

/** What the page says of the commands every session has (the server sends them without words). */
const COMMON = ["clear", "compact", "context", "usage", "model", "effort", "mode"] as const;
const describe = (c: Command): Command => (c.description || !COMMON.includes(c.name as (typeof COMMON)[number]) ? c : { ...c, description: t(`cmd.${c.name as (typeof COMMON)[number]}`) });

/** A session's commands (the server's list: the common ones, then its agent's own), or the common
 *  ones before its state has come. Those the page does itself (model, mode…) open their keys;
 *  /clear goes on in a new session. */
export function commandsOf(s: LiveSession): Command[] {
  const noGoQuota = s.agent === "opencode" && !(s.model || s.pick)?.startsWith("opencode-go/");
  if (s.commands?.length) return s.commands.filter((c) => !noGoQuota || c.name !== "usage").map(describe);
  const usage = !noGoQuota && s.agent !== "pi" && s.agent !== "agy";
  return COMMON.filter((n) => n !== "effort" && (n !== "usage" || usage)).map((name) => describe({ name }));
}

type AttOutcome = { ref: string; path?: string } | { error: string } | { aborted: true };
type AttCtrl = {
  orig: File;
  small?: File | null;
  squeezeDone: Promise<File | null>;
  whole: boolean;
  file: File;
  stop?: AbortController;
  task?: Promise<AttOutcome>;
  done?: { ref: string; path?: string };
  aborted?: boolean;
};

/** A file attached. file: what goes (orig, or small where it is sent smaller); small: undefined
 *  while it is being made smaller, null where it goes as it is (squeeze.ts); stop: its upload's,
 *  none till it has begun. */
type Att = { key: string; orig: File; small?: File | null; file: File; sent: number; ref?: string; path?: string; error?: string; url?: string; stop?: AbortController; w?: number; h?: number; ctrl: AttCtrl };

/** Each chat's files not yet sent, kept on this page while another chat is open (kumo,
 *  2026-11-17: a picture attached was gone on coming back); an upload under way goes on into it. */
const unsent = new Map<string, Att[]>();
const unsentSubs = new Set<() => void>();
const NO_ATTS: Att[] = [];
const subscribeUnsent = (f: () => void) => (unsentSubs.add(f), () => void unsentSubs.delete(f));
const setUnsent = (id: string, f: (a: Att[]) => Att[]) => {
  const next = f(unsent.get(id) ?? NO_ATTS);
  if (next.length) unsent.set(id, next);
  else unsent.delete(id);
  for (const x of unsentSubs) x();
};
/** Managed processes handed over to each chat (Option 1: card bar above the composer, sent as
 *  standalone ir:proc/<id> container cards instead of inline text chips). Persisted alongside draft text. */
const handedKey = (id: string) => `handed:${id}`;
const handedMap = new Map<string, ProcRefItem[]>();
const handedSubs = new Set<() => void>();
const NO_HANDED: ProcRefItem[] = [];
const subscribeHanded = (f: () => void) => (handedSubs.add(f), () => void handedSubs.delete(f));
function loadHanded(id: string): ProcRefItem[] {
  const cached = handedMap.get(id);
  if (cached) return cached;
  const raw = kept(handedKey(id));
  if (!raw) return NO_HANDED;
  try {
    const arr = JSON.parse(raw);
    if (Array.isArray(arr)) {
      const valid = arr.filter((x): x is ProcRefItem => !!x && typeof x.id === "string" && typeof x.name === "string" && x.id.length > 0);
      if (valid.length) {
        handedMap.set(id, valid);
        return valid;
      }
    }
  } catch {
    // Ignore corrupt localStorage entry.
  }
  return NO_HANDED;
}
const setHanded = (id: string, f: (p: ProcRefItem[]) => ProcRefItem[]) => {
  const next = f(loadHanded(id));
  if (next.length) {
    handedMap.set(id, next);
    keep(handedKey(id), JSON.stringify(next));
  } else {
    handedMap.delete(id);
    keep(handedKey(id), "");
  }
  for (const x of handedSubs) x();
};
/** The chats whose pictures go as they are (原图), till their message is sent. */
const whole = new Set<string>();
const setWhole = (id: string, on: boolean) => {
  if (on) whole.add(id);
  else whole.delete(id);
  const list = unsent.get(id);
  if (list) for (const a of list) a.ctrl.whole = on;
  for (const x of unsentSubs) x();
};

function startCtrlUpload(id: string, key: string, ctrl: AttCtrl, again = false): Promise<AttOutcome> | undefined {
  if (ctrl.aborted) return undefined;
  const file = ctrl.whole || ctrl.small === null ? ctrl.orig : ctrl.small;
  if (!file) return undefined;
  if (ctrl.done && ctrl.file === file && !again) return Promise.resolve(ctrl.done);
  if (ctrl.task && ctrl.file === file && !again) return ctrl.task;
  ctrl.stop?.abort();
  const stop = new AbortController();
  ctrl.file = file;
  ctrl.stop = stop;
  ctrl.done = undefined;
  const set = (p: Partial<Att>) => setUnsent(id, (all) => all.map((x) => (x.key === key && x.stop === stop ? { ...x, ...p } : x)));
  setUnsent(id, (all) => all.map((x) => (x.key === key ? { ...x, file, stop, sent: 0, ref: undefined, path: undefined, error: undefined } : x)));
  const task: Promise<AttOutcome> = upload(id, file, (sent) => set({ sent }), stop.signal).then(
    (d) => {
      if (ctrl.stop === stop) ctrl.done = { ref: d.ref, path: d.path };
      set({ ref: d.ref, path: d.path, sent: file.size });
      return { ref: d.ref, path: d.path };
    },
    (e): AttOutcome => {
      if (stop.signal.aborted) return { aborted: true };
      const msg = missing(e) ? t("err.notYet") : errText(e);
      if (ctrl.task === task) ctrl.task = undefined;
      set({ error: msg });
      return { error: msg };
    },
  );
  ctrl.task = task;
  return task;
}

/** Starts att key's upload in chat id with what it is to send now (its original under 原图, else
 *  its smaller copy once made), unless that is what goes already (again: it failed, and is
 *  asked for once more); one going with the other is stopped, kept to go on with if it is chosen
 *  again (upload.ts). */
function begin(id: string, key: string, again = false) {
  const a = unsent.get(id)?.find((x) => x.key === key);
  if (!a) return;
  a.ctrl.whole = whole.has(id);
  void startCtrlUpload(id, key, a.ctrl, again);
}

async function waitForAtt(id: string, key: string, ctrl: AttCtrl, retryFailed = false): Promise<{ ref: string; path?: string }> {
  if (!ctrl.whole && ctrl.small === undefined) await ctrl.squeezeDone;
  const task = startCtrlUpload(id, key, ctrl, retryFailed);
  if (!task) throw new Error(t("err.upload"));
  const out = await task;
  if ("ref" in out) return out;
  if ("error" in out) throw new Error(out.error || t("err.upload"));
  return waitForAtt(id, key, ctrl, retryFailed);
}

const nextFrame = () =>
  typeof requestAnimationFrame === "function"
    ? new Promise<void>((r) => requestAnimationFrame(() => r()))
    : Promise.resolve();

/** Files attached to chat id: each its upload begun, a still picture measured off-thread and made smaller after paint. */
function attachTo(id: string, files: File[]) {
  const isWhole = whole.has(id);
  const add = files.map((file): Att => {
    const key = uuid();
    const canSqueeze = squeezable(file);
    const ctrl: AttCtrl = {
      orig: file,
      small: canSqueeze ? undefined : null,
      squeezeDone: Promise.resolve(null),
      whole: isWhole,
      file,
    };
    if (file.type.startsWith("image/") && typeof createImageBitmap === "function") {
      void createImageBitmap(file).then(
        (bmp) => {
          const w = bmp.width;
          const h = bmp.height;
          bmp.close();
          if (w && h) setUnsent(id, (all) => all.map((x) => (x.key === key ? { ...x, w, h } : x)));
        },
        () => {},
      );
    }
    if (canSqueeze) {
      ctrl.squeezeDone = nextFrame()
        .then(() => (ctrl.aborted ? null : squeeze(file)))
        .catch(() => null)
        .then((small) => {
          ctrl.small = small;
          setUnsent(id, (all) => all.map((x) => (x.key === key ? { ...x, small } : x)));
          if (!ctrl.aborted && !ctrl.whole) void startCtrlUpload(id, key, ctrl);
          return small;
        });
    }
    return {
      key,
      orig: file,
      file,
      small: ctrl.small,
      sent: 0,
      url: /^(image|video)\//.test(file.type) ? URL.createObjectURL(file) : undefined,
      ctrl,
    };
  });
  setUnsent(id, (a) => [...a, ...add]);
  for (const a of add) {
    startCtrlUpload(id, a.key, a.ctrl);
  }
}

// The files waiting in each composer, kept over a load for a new build (keepover.ts): their
// originals saved, attached again as they were (an upload goes on where it stopped, upload.ts).
keepFilesOver(() => [...unsent].map(([chat, atts]) => ({ chat, files: atts.map((a) => a.orig), whole: whole.has(chat) })));
void filesOver().then((all) => {
  for (const x of all) {
    if (x.whole) setWhole(x.chat, true);
    attachTo(x.chat, x.files);
  }
});

/** insert: words at the caret, a space either side; atStart: @name at the words' start, unless
 *  they begin with it (a quote's, as QQ does; kumo, 2026-11-21), the caret at their end; name:
 *  a session (its ID) or a place named, a link where the caret is (a row dropped here, chat.tsx). */
export type ComposerHandle = { focus: () => void; insert: (text: string) => void; atStart: (name: string) => void; attach: (files: File[]) => void; name: (to: string | NamedPlace) => void; handProc: (p: ProcRefItem) => void; box: () => HTMLTextAreaElement | null; edit: (words: string, procs?: ProcRefItem[]) => void };

type Props = {
  s: LiveSession;
  /** The session's own agent is in a turn: what is typed queues or steers in (keyMode), Esc
   *  stops it. Nothing of the composer shows it. */
  turn: boolean;
  /** A message is going: shown at once as yours, faint till the transcript has it. */
  onSent: (sent: Sent) => void;
  onSentDone: (sent: Sent, restored?: boolean) => void;
  cycleMode: () => void;
  openModel: () => void;
  openMode: () => void;
  /** /usage: the quota popover, not the agent's (the user, 2026-11-06). */
  openUsage: () => void;
  /** /context: the context ring's popover; false if there is none yet. */
  openContext: () => boolean;
  /** Unseen: the mode and model keys whose menus /mode and /model open (chat.tsx Under). */
  tools?: ReactNode;
  /** When the channel has exactly one agent, its session: enables agent slash commands, /model,
   *  /mode, /clear, /stop, Shift+Tab mode cycling and Esc to stop its turn. */
  solo?: LiveSession;
  /** The channel's agents, which @ lists and calls by nick. */
  nicks?: AgentRow[];
  /** Agents configured to automatically wake when the current user speaks: drawn as a quiet
   *  visual hint (`→ [avatar] Name, ...`) inside the empty box, never sent as text. */
  listeners?: AgentRow[];
  /** The message being answered (Satori's <quote>): shown over the words, sent with them;
   *  unquote: put it away (Esc, or once sent). edit: it is one's own being changed (编辑): the
   *  words go to onEdit as its new words, the draft before them back in the box after. */
  quote?: { n: number; who: ReactNode; text: ReactNode; edit?: boolean };
  unquote?: () => void;
  onEdit?: (n: number, words: string) => Promise<void>;
  /** The channel's people and apps, which @ names beside its agents (peers, the user, 2026-11-13). */
  people?: AgentRow[];
};

/** The names that call more than one in a channel (internal/deliver AllMembers, AllAgents), as
 *  rows of the @ list. */
const everyoneRows = (): AgentRow[] => [
  { session: "", member: "*", agent: "" as Agent, nick: ALL_MEMBERS, name: t("channel.atMembers"), status: "idle", on: [] },
  { session: "", member: "agent:*", agent: "" as Agent, nick: ALL_AGENTS, name: t("channel.atAgents"), status: "idle", on: [] },
];

export const Composer = forwardRef<ComposerHandle, Props>(function Composer({ s, solo, turn, onSent, onSentDone, cycleMode, openModel, openMode, openUsage, openContext, tools, nicks, listeners, quote, unquote, onEdit, people }, ref) {
  const hasSolo = !!solo;
  const multi = (nicks?.length ?? 0) > 1;
  // The quote as last shown: its row keeps its words while it shuts.
  const lastQuote = useRef(quote);
  if (quote) lastQuote.current = quote;
  const shownQuote = quote ?? lastQuote.current;
  // The draft there was as a message's words came in to be changed: back once they went or not.
  const beforeEdit = useRef<string | null>(over<string>(`before:${s.id}`) ?? null);
  const beforeEditProcs = useRef<ProcRefItem[] | null>(null);
  useEffect(() => (takeOver(`before:${s.id}`), keepOver(`before:${s.id}`, () => beforeEdit.current)), [s.id]);
  useEffect(() => () => flushDrafts(), [s.id]);
  const [text, setText] = useState(() => readDraft(s.id));
  const atts = useSyncExternalStore(subscribeUnsent, () => unsent.get(s.id) ?? NO_ATTS);
  const handed = useSyncExternalStore(subscribeHanded, () => loadHanded(s.id));
  const lastHanded = useRef(handed);
  if (handed.length) lastHanded.current = handed;
  const shownHanded = handed.length ? handed : lastHanded.current;
  // The attachment a Backspace in the empty box marked (bsattach.ts): a second takes it; it goes
  // by itself after a while.
  const [picked, setPicked] = useState<string | null>(null);
  useEffect(() => {
    if (!picked) return;
    const id = setTimeout(() => setPicked(null), MARK_FOR);
    return () => clearTimeout(id);
  }, [picked]);
  const sid = s.id;
  const setAtts = (f: (a: Att[]) => Att[]) => setUnsent(sid, f);
  const [busy, setBusy] = useState(false);
  // The row pointed at in the open list; null: its first (in a typed path with a name begun, the
  // first folder that name finds).
  const [at, setAt] = useState<number | null>(null);
  const [stepped, setStepped] = useState(0);
  const [shut, setShut] = useState<string | null>(null);
  const [composing, setComposing] = useState(false);
  // Range in words currently composed by an input method: plain @nicks touching it keep their
  // exact letters without a trailing face slot until composition commits and settles.
  const [compRange, setCompRange] = useState<PlainRange | undefined>(undefined);
  const compTimer = useRef<ReturnType<typeof setTimeout> | null>(null);
  // Caret to restore synchronously right after React commits a rewritten textarea value.
  const pendingCaret = useRef<{ value: string; caret: number } | null>(null);
  // When an input method last ended its composing (an event's timeStamp), till that key is let
  // go: WebKit ends it before the input that commits its letters and the keydown of the key that
  // committed them (Enter), neither then said to be composing (imeEnd).
  const imeEnded = useRef<number | null>(null);
  /** Whether an event at stamp is the composing's end's own (imeEnded). */
  const imeEnd = (stamp: number) => imeEnded.current !== null && stamp - imeEnded.current < IME_END;
  // Where the caret is in the words (not the box: a link there is its name) while the box has it:
  // an @word there lists the sessions to name.
  const [caret, setCaret] = useState<number | null>(null);
  const box = useRef<HTMLTextAreaElement>(null);
  const shell = useRef<HTMLDivElement>(null);
  const lists = useRef<HTMLDivElement>(null);
  const boxKey = `composer:${s.id}`;
  const picker = useRef<HTMLInputElement>(null);
  // The system's chooser asked for once: not again within a moment of its being asked for, nor of
  // its answer (kumo, 2026-11-25: on Android two of them came up, one over the other).
  const pickedAt = useRef(0);
  const pickFiles = () => {
    if (Date.now() - pickedAt.current < 800) return;
    pickedAt.current = Date.now();
    picker.current?.click();
  };
  // On a phone the left key may be chosen to bring the sessions' sheet out (menukey.tsx); the files
  // are chosen from the dock's + too.
  useOffer("attach", pickFiles);
  const toSheet = useOffered("sheet");
  const menuKey = useMenuKey();
  // What @ may name: each is one piece in the box, as a session named is (kumo, 2026-11-21).
  // One called by its id (<at id/>) is shown by its name, never as the tag (atNamesKey).
  const nameKey = atNamesKey(nicks ?? [], people ?? []);
  const hasEveryone = multi || (nicks !== undefined && ((nicks.length + (people?.length ?? 0)) > 1));
  const names = useMemo(
    (): Name[] => [...nameKey.split("\n").map((n): Name => (n.includes("\t") ? { id: n.slice(0, n.indexOf("\t")), shown: n.slice(n.indexOf("\t") + 1) } : n)), ...(hasEveryone ? [ALL_MEMBERS, ALL_AGENTS] : [])].filter(Boolean),
    [nameKey, hasEveryone],
  );
  const shownBox = boxed(text, names, compRange);
  const marked = shownBox.refs.length > 0;
  // Where the box's caret was last: an arrow stepping into a name goes on past it (boxed.ts outOf).
  const selWas = useRef<number | undefined>(undefined);
  const textNow = useRef(text);
  textNow.current = text;
  const namesNow = useRef(names);
  namesNow.current = names;
  const shownBoxNow = useRef(shownBox);
  shownBoxNow.current = shownBox;
  const clearCompTimer = () => {
    if (compTimer.current !== null) {
      clearTimeout(compTimer.current);
      compTimer.current = null;
    }
  };
  useEffect(() => clearCompTimer, []);
  /** Leave IME plain-nick mode once composition has settled, keeping the caret aligned if a
   *  committed @nick just gained its trailing face slot. */
  const endComp = (keepCaret: boolean) => {
    clearCompTimer();
    setCompRange((prev) => {
      if (!prev) return prev;
      if (keepCaret && box.current && document.activeElement === box.current) {
        const cur = shownBoxNow.current;
        const wCaret = wordsAt(cur, box.current.selectionStart);
        const nextBox = boxed(textNow.current, namesNow.current);
        if (nextBox.value !== cur.value) {
          const c = boxAt(nextBox, wCaret);
          pendingCaret.current = { value: nextBox.value, caret: c };
          selWas.current = c;
        }
      }
      return undefined;
    });
  };
  useLayoutEffect(() => {
    const p = pendingCaret.current;
    const b = box.current;
    if (p && b && b.value === p.value) {
      pendingCaret.current = null;
      b.setSelectionRange(p.caret, p.caret);
    }
  }, [shownBox.value]);
  /** The box's caret at the words' position i of words v, once the box shows them. */
  const caretAt = (v: string, i: number) => requestAnimationFrame(() => {
    const at = boxAt(boxed(v, names), i);
    box.current?.focus();
    box.current?.setSelectionRange(at, at);
  });

  // The row picked in the open list is brought into its view by a key or by words typed alone. Brought
  // at each draw, the list went back to it whenever the page was drawn (an agent writing), and could
  // not be scrolled (kumo, 2026-12-24).
  useLayoutEffect(() => {
    lists.current?.querySelector('[role="option"][aria-selected="true"]')?.scrollIntoView({ block: "nearest" });
  }, [stepped, text]);

  const type = (v: string, debounce = false) => {
    setPicked(null);
    if (!debounce) {
      clearCompTimer();
      setCompRange(undefined);
    }
    setText(v);
    if (debounce) scheduleDraftSave(s.id, v || null);
    else {
      const prev = pendingDrafts.get(s.id);
      if (prev) {
        clearTimeout(prev.timer);
        pendingDrafts.delete(s.id);
      }
      keep(draftKey(s.id), v || null);
    }
    setAt(null);
    setShut(null);
  };
  const grow = () => {
    const el = box.current;
    if (!el) return;
    // Measured without a scrollbar: one there (a long draft's) narrows the lines measured, and
    // the box, its bar then hidden, was not as tall as its words (otae-c, 2026-11-29).
    el.style.overflowY = "hidden";
    el.style.height = "auto";
    const need = el.scrollHeight;
    el.style.height = `${Math.min(need, 220)}px`;
    // No scrollbar till the words are more than the box holds (kumo, 2026-11-26: it showed as a
    // line was added, the box scrolled to its caret a moment before it grew, and stayed all the
    // while words kept coming, as they do spoken): nothing to scroll, none drawn, the words at
    // their top.
    el.style.overflowY = need > 220 ? "auto" : "hidden";
    if (need <= 220 && el.scrollTop) el.scrollTop = 0;
  };
  // Before it is painted: a frame after, the composer was still as tall as the words just sent
  // while their bubble was already above it.
  useLayoutEffect(grow, [text]);
  // Its width changed (the pane, the sidebar, the keys beside it): its lines wrap anew, so its
  // height is measured again; else a draft restored at one width kept that width's height.
  useLayoutEffect(() => {
    const el = box.current;
    if (!el) return;
    let w = el.offsetWidth;
    const ro = new ResizeObserver(() => {
      if (el.offsetWidth === w) return;
      w = el.offsetWidth;
      grow();
    });
    ro.observe(el);
    return () => ro.disconnect();
  }, []);
  // On a computer the caret is here as a chat opens; a phone would bring up its keyboard.
  // Not over the field that had it before a load for a new build (keepover.ts), given it back.
  useEffect(() => void (fine() && (focusOver() ?? boxKey) === boxKey && box.current?.focus({ preventScroll: true })), [s.id]);

  // Every chat takes files, a channel with no agent too (kumo, 2026-11-16: uploaded to the
  // channel, kept with its message); another Iridium's too, uploaded there through this one
  // (docs/link.md "附件").
  // A still picture is made smaller first (squeeze.ts) and goes so, unless 原图 is on: then its
  // original goes at once, the smaller one made all the same for if it is turned off.
  const attach = (files: File[]) => void attachTo(sid, files);
  /** The upload of what att does not send (its original, or its smaller copy) let go. */
  const other = (a: Att) => {
    const no = a.file === a.orig ? a.small : a.orig;
    if (no) giveUp(sid, no);
  };
  const original = useSyncExternalStore(subscribeUnsent, () => whole.has(sid));
  const setOriginal = (on: boolean) => {
    setWhole(sid, on);
    for (const a of atts) begin(sid, a.key);
  };
  const remove = (key: string) =>
    setAtts((all) =>
      all.filter((a) => {
        if (a.key !== key) return true;
        a.ctrl.aborted = true;
        a.ctrl.stop?.abort();
        a.stop?.abort();
        if (!a.ref) giveUp(s.id, a.ctrl.file);
        other(a);
        // After the row has shut: the last one is drawn as it does.
        if (a.url) setTimeout(() => URL.revokeObjectURL(a.url!), 1000);
        return false;
      }),
    );
  // The keys under it glide as one changes width (UltraCode's mark, a longer name), never jump.
  // The ring comes once the agent has said its context: faded in as the keys are.
  /** words put where the caret is, a space either side (insertWords). */
  const insert = (words: string) => {
    const el = box.current;
    const v = textNow.current;
    // Where the caret was: a box keeps its selection when it loses focus.
    const bx = boxed(v, names);
    const a = el ? wordsAt(bx, el.selectionStart) : v.length;
    const b = el ? wordsAt(bx, el.selectionEnd) : v.length;
    const next = insertWords(v, a, b, words);
    type(next.text);
    caretAt(next.text, next.caret);
  };
  /** What calls name (atWords) at the words' start, unless they begin with it; the caret at
   *  their end. */
  const atStart = (name: string) => {
    // The box focused now, in the press that asked for it (a swipe's): a phone's keyboard comes
    // up only for a focus in the press itself, not one a frame after.
    box.current?.focus({ preventScroll: true });
    const v = textNow.current;
    const next = startsAt(v, name) ? v : insertNick(v, 0, 0, name).text;
    if (next !== v) type(next);
    caretAt(next, next.length);
  };
  /** How words name session or channel id: its link; none for this one or one not listed (here,
   *  or another Iridium's channel as its node shares it). */
  const sessionWords = (id: string) => {
    const to = id !== s.id ? (rowIn(sessions, id) ?? nodeRowOf(id)) : undefined;
    return to ? mentionOf(to, sessions ?? []) : "";
  };
  useImperativeHandle(ref, () => ({
    focus: () => box.current?.focus(),
    insert,
    atStart,
    attach,
    name: (to) => {
      const words = typeof to === "string" ? sessionWords(to) : placeMention(to, machines);
      if (words) insert(words);
    },
    handProc: (p) => {
      setHanded(sid, (all) => (all.some((x) => x.id === p.id) ? all : [...all, p]));
      requestAnimationFrame(() => box.current?.focus());
    },
    box: () => box.current,
    edit: (words, procs) => {
      if (beforeEdit.current === null) {
        beforeEdit.current = textNow.current;
        beforeEditProcs.current = loadHanded(sid);
      }
      type(words);
      setHanded(sid, () => procs ?? []);
      caretAt(words, words.length);
    },
  }));
  /** The row over the box put away (Esc, a Backspace in the empty box, a press on it): an edit
   *  given up, the draft back. */
  const dropQuote = () => {
    if (quote?.edit && beforeEdit.current !== null) type(beforeEdit.current);
    if (quote?.edit && beforeEditProcs.current !== null) setHanded(sid, () => beforeEditProcs.current ?? []);
    beforeEdit.current = null;
    beforeEditProcs.current = null;
    unquote?.();
  };

  // The pictures and files row opens and shuts (the user, 2026-11-06): the composer grows to it
  // instead of jumping taller; the last ones stay drawn as it shuts.
  const lastAtts = useRef(atts);
  const row = atts.length > 0;
  if (row) lastAtts.current = atts;
  const shownAtts = row ? atts : lastAtts.current;
  // 原图 shows while a picture that may go smaller is attached.
  const sizable = shownAtts.some((a) => a.small !== null);
  const wholeSize = shownAtts.reduce((n, a) => n + (a.small !== null ? a.orig.size : 0), 0);

  const commands = solo ? commandsOf(solo) : [];
  // The commands of the channel's scripts (docs/channels.md "命令"): "/name" goes to the script.
  const scriptCmds = scriptCommands(useScripts(s.id));
  // Nothing typed after the /: with a sole agent, common + agent commands + channel scripts;
  // otherwise channel scripts alone.
  const cmds: Cmd[] = hasSolo ? [...commands.filter(isCommon), ...commands.filter((c) => !isCommon(c)), ...scriptCmds] : scriptCmds;
  const list = /^\/\S*$/.test(text) && text !== shut ? (text === "/" ? cmds : matching(cmds, text.slice(1))) : [];
  const sessions = useList();
  const machines = useMachines();
  const full = useHostAccess();
  const workspaces = useWorkspaces().data ?? [];
  const home = useHome().data; // ~ typed after the @ is this; named, a whole path
  // & names a session or a place; @ calls a member of the channel, by nick, or all of them.
  const open = caret !== null && text !== shut && !list.length;
  const word = open ? atWord(text, caret, "&") : null;
  const nickWord = (!!nicks?.length || !!people?.length) && open ? atWord(text, caret) : null;
  const nickOpts = nickWord ? matchAgents([...(nicks ?? []), ...(people ?? []), ...(hasEveryone ? everyoneRows() : [])], nickWord.q) : [];
  const nickSel = nickOpts.length ? Math.min(at ?? 0, nickOpts.length - 1) : 0;
  const call = (r: AgentRow) => {
    if (!nickWord) return;
    const next = insertNick(text, nickWord.from, caret ?? nickWord.from, callOf(r));
    type(next.text);
    setCaret(next.caret);
    caretAt(next.text, next.caret);
  };
  // A path typed after the @: its folder and those in it, asked for as the picker does (~ the
  // daemon's to resolve, the folder named by the path it gives). Folders are a non-guest's
  // (docs/access.md "成员").
  const path = word && full ? atPath(word.q, machines, home) : null;
  const folders = useQuery({ ...foldersQ(path?.dir ?? "", path?.m?.id), enabled: !!path });
  const sections: AtSection[] = !word
    ? []
    : path
      ? [pathSection(path, { path: folders.data?.path, folders: folders.data?.folders, missing: !!folders.error })]
      : sessions
        ? atSections({ list: sessions, here: s.id, workspaces, machines }, word.q)
        : [];
  const opts = sections.flatMap((x) => x.rows).filter((r) => !r.off);
  const sel = opts.length ? Math.min(at ?? (path?.part && opts.length > 1 && opts[0]!.kind === "place" && opts[0]!.self ? 1 : 0), opts.length - 1) : 0;
  /** The @word made row r's link, a space after it, the caret after that. */
  const name = (r: AtRow) => {
    if (!word) return;
    const end = caret ?? word.from;
    const words = r.kind === "session" ? sessionWords(r.s.id) : placeMention(r.p, machines);
    const next = words ? insertWords(text, word.from, end, words) : { text: text.slice(0, word.from) + text.slice(end).replace(/^ /, ""), caret: word.from };
    type(next.text);
    setCaret(next.caret);
    caretAt(next.text, next.caret);
  };
  /** Into place r's folder: its path after the @, the list then the folders in it. */
  const enter = (r: AtRow) => {
    if (!word || r.kind !== "place") return;
    const end = caret ?? word.from;
    const typed = `&${typedPath(r.p, machines)}`;
    const next = text.slice(0, word.from) + typed + text.slice(end);
    type(next);
    const to = word.from + typed.length;
    setCaret(to);
    caretAt(next, to);
  };
  /** Whether → goes into row r's folder (arrowInto), the box as it is. */
  const into = (r: AtRow | undefined, el: HTMLTextAreaElement, held: boolean) => !!word && r?.kind === "place" && arrowInto(text, word.from, wordsAt(shownBox, el.selectionStart), wordsAt(shownBox, el.selectionEnd), `&${typedPath(r.p, machines)}`, held);
  const atOpen = sections.length > 0;
  const shown = list.length || opts.length || nickOpts.length;
  // What looks like a key: store it as a credential and say {{NAME}} instead (savesecret.tsx); a
  // non-guest's, as the server stores one (docs/api.md "凭据").
  const [notSecret, setNotSecret] = useState<ReadonlySet<string>>(new Set());
  const secretish = shown || atOpen || !full ? null : findSecretish(text, notSecret);
  const uploadFailed = atts.some((a) => !!a.error);
  // The empty channel's cards picked (channel/hand.tsx): sent with the words, or alone.
  const hand = usePicks(s.id);
  const empty = !text.trim() && !atts.length && !hand.length && !handed.length;
  // $ and a command line: a non-guest's (docs/access.md "成员").
  const shellable = useShellable(s) && full;

  /** Page-handled commands for the channel's sole agent: true when done here. */
  const own = (words: string) => {
    if (!solo) return false;
    const w = words.trim().toLowerCase();
    if (w === "/model" || w === "/effort") return (type(""), openModel(), true);
    if (w === "/mode") return (type(""), openMode(), true);
    if (w === "/usage") return (type(""), openUsage(), true);
    if (w === "/stop") return (type(""), void stopTurn(solo.id), true);
    if (w === "/clear" || w === "/new") return (type(""), void clear(), true);
    if (w === "/context") {
      if (openContext()) return (type(""), true);
      // Claude says it itself; the others have nothing to say before a turn.
      if (solo.agent !== "claude") return (type(""), toast(t("cmd.noContext")), true);
    }
    return false;
  };
  const clear = async () => {
    setBusy(true);
    try {
      await api.send(s.id, "/clear");
    } catch (e) {
      toast(t("err.clear"), { error: true, description: errText(e) });
    } finally {
      setBusy(false);
    }
  };
  const [snap, setSnap] = useState(false);
  useEffect(() => void (snap && setSnap(false)), [snap]);
  const go = async () => {
    const procLines = handed.map((p) => procLink(p.name, p.id)).join("\n");
    const joinProc = (w: string) => [w, procLines].filter(Boolean).join("\n");
    // One's own message changed: its new words, no new message; the draft before back.
    if (quote?.edit) {
      const words = joinProc(text.trim());
      if (!words || busy) return;
      setSnap(true);
      type(beforeEdit.current ?? "");
      beforeEdit.current = null;
      const restore = beforeEditProcs.current ?? [];
      beforeEditProcs.current = null;
      setHanded(sid, () => restore);
      unquote?.();
      return void onEdit?.(quote.n, words);
    }
    if (busy || empty) return;
    if (uploadFailed) return toast(t("err.upload"), { error: true });
    // $ and a command line: run at the channel's machine, not sent to an agent (shell.tsx).
    const line = shellable && !atts.length && !handed.length ? shellLine(text) : null;
    if (line) {
      type("");
      setBusy(true);
      return void runShell(s, line).finally(() => setBusy(false));
    }
    const typed = joinProc(text.trim());
    if (hasSolo && !atts.length && !handed.length && own(typed)) return;
    // Cards picked and nothing said: each invited, no message (hand.tsx).
    if (!typed && !atts.length) return void inviteOnly(s.id, takePicks(s.id));
    // The words as they are, the links in them what the agent reads; a forward pasted in them
    // (fwdclip.ts) its messages, read from the server now, as the merged forward 转发 sends.
    let words = typed;
    let content: string | undefined;
    if (hasFwd(typed)) {
      setBusy(true);
      try {
        ({ text: words, content } = await sendForm(typed));
      } catch (e) {
        return void toast(t("err.forward"), { error: true, description: e instanceof Error && e.message === "gone" ? t("err.forwardGone") : errText(e) });
      } finally {
        setBusy(false);
      }
    }
    const sendingAtts = [...atts];
    // A picture's copy here stays: the bubble shows it while sending, and once landed till the
    // server's thumbnail has come (chat/files.tsx previews).
    for (const a of sendingAtts) if (a.url && a.path) previews.set(a.path, a.url);
    // A picture's size goes with it: its bubble keeps its place before it is drawn.
    const files = sendingAtts.map((a) => ({ ref: a.ref ?? a.key, name: a.file.name, type: a.file.type, size: a.file.size, url: a.url, ...(a.w && a.h ? { w: a.w, h: a.h } : {}) }));
    const needsUpload = sendingAtts.some((a) => !a.ref);
    const prepareUploads = async (retryFailed = false) => {
      await Promise.all(
        sendingAtts.map(async (a, i) => {
          const d = a.ref && !retryFailed ? { ref: a.ref, path: a.path } : await waitForAtt(s.id, a.key, a.ctrl, retryFailed);
          a.ref = d.ref;
          a.path = d.path;
          files[i]!.ref = d.ref;
          if (a.url && d.path) previews.set(d.path, a.url);
          other({ ...a, file: a.ctrl.file, small: a.ctrl.small });
        }),
      );
    };
    // Its id chosen here: the transcript's block is found by it as it comes, whenever the answer does.
    const cards = takePicks(s.id);
    const sent: Sent = {
      key: uuid(),
      made: Date.now(),
      text: words,
      ...(content ? { content } : {}),
      files,
      from: 0,
      input: uuid(),
      ...(quote ? { quote: quote.n } : {}),
      ...(cards.length ? { members: membersOf(s.id, cards) } : {}),
      ...(needsUpload ? { prepare: () => prepareUploads(true) } : {}),
    };
    for (const a of sendingAtts) if (a.ref) other(a);
    lift(shell.current);
    // The rows over the box (the answered, the attachments) shut at once as it goes, with the
    // bubble's coming: one move of the conversation, not the bubble's up and theirs down after.
    setSnap(true);
    type("");
    setAtts(() => []);
    setHanded(sid, () => []);
    setWhole(sid, false);
    unquote?.();
    // Preserve each outgoing attachment's chosen original/compressed mode after setWhole(sid, false) resets the composer tray.
    for (const a of sendingAtts) a.ctrl.whole = original;
    // In a turn it joins the turn. What the server keeps for the turn's end (a command) or for the
    // quota stays your bubble, a clock by it (chats.ts waiting).
    onSent(sent);
    try {
      const sendMsg = async () => {
        if (needsUpload) {
          await prepareUploads(false);
          sent.prepare = undefined;
        }
        return api.send(s.id, words, files.map((f) => f.ref), sent.input, sent.quote, content, sent.members);
      };
      // SessionState (GET /sessions/{id}) does not carry channel needs; read from the live list / remote row.
      const hasNeed = !!(s.needs || rowIn(getCarried<Session[]>("list"), s.id)?.needs || nodeRowOf(s.id)?.needs);
      const going = s.channel && hasNeed && !/^\/\S/.test(words) ? optimisticClearNeed(s.id, sendMsg, (r) => !r.command) : sendMsg();
      const r = await sentWith(s.id, cards, going);
      sent.input = r.input || sent.input;
      sent.queued = r.queued;
      // A command the agent runs itself (Codex's /compact) never comes in the transcript: the
      // turn's lamp says it.
      sent.gone = r.command && !r.queued;
      sent.seq = r.seq;
      sent.to = r.to;
    } catch (e) {
      sent.failed = errText(e);
      if (cards.length && !lostSendReply(e)) {
        // A definite refusal can be edited and submitted as a new message.
        undeal(s.id, cards);
        type([text, readDraft(s.id)].filter(Boolean).join("\n"));
        if (sendingAtts.length) setAtts((now) => [...sendingAtts, ...now]);
        if (handed.length) setHanded(sid, (now) => [...handed, ...now]);
        toast(sent.failed, { error: true });
        return onSentDone(sent, true);
      }
      // An unanswered send stays in its bubble, with its original input ID.
      if (cards.length) undeal(s.id);
    }
    onSentDone(sent);
  };

  const label = t("composer.send");
  const icon = <ArrowUp size={16} strokeWidth={2.25} />;
  const packComposer = Boolean(useMyLook("trim") || useMyLook("fall"));
  const activeFestival = useActiveFestival();
  const festival = packComposer ? null : activeFestival;

  // The palette beside the composer, not in it: a frosted layer inside another sees only that one.
  return (
    <div ref={lists} className="relative">
      {<Palette open={list.length > 0} list={list} at={Math.min(at ?? 0, list.length - 1)} agent={solo?.agent ?? s.agent} grouped={text === "/"} point={setAt} pick={(c) => (!c.script && own(`/${c.name}`) ? undefined : (type(`/${c.name} `), box.current?.focus()))} />}
      {<AtList open={atOpen} sections={sections} at={sel} point={setAt} pick={name} />}
      {<NickList open={nickOpts.length > 0} rows={nickOpts} at={nickSel} point={setAt} pick={call} />}
      {secretish && (
        <SaveSecret
          key={secretish.value}
          found={secretish}
          session={s.id}
          skip={() => setNotSecret(new Set([...notSecret, secretish.value]))}
          saved={(n) => {
            const words = `{{${n}}}`;
            type(text.slice(0, secretish.start) + words + text.slice(secretish.end));
            requestAnimationFrame(() => box.current?.focus());
          }}
        />
      )}
      {hand[0] && <LeadCard channel={s.id} card={hand[0]} />}
    <div ref={shell} className={cn(SHELL, SHELL_LINE, "rest relative isolate @container")}>
      <PackComposer>
        <ComposerScene quiet={!!text || composing || !!quote || row || handed.length > 0 || (listeners?.length ?? 0) > 1} burst={snap} />
      </PackComposer>
      {/* The message answered: its row opens and shuts as the attachments' does, no × (docs/
          前端设计规范.md): Esc, a Backspace in an empty box, or a press on it put it away. */}
      <div aria-hidden={!quote || undefined} className={cn("g-reveal", snap && "g-snap")} data-open={quote ? "" : undefined}>
        <div className="min-h-0 overflow-hidden">
          <button type="button" tabIndex={quote ? 0 : -1} aria-label={t(shownQuote?.edit ? "msg.unedit" : "msg.unquote")} onClick={dropQuote} className={cn(QUOTE_LINE, "w-full px-3.5 pt-2.5 hover:text-ink-2")}>
            {shownQuote?.edit ? <QuoteLine icon={PencilLine} who={t("msg.edit")} words={shownQuote.text} /> : <QuoteLine who={shownQuote?.who} words={shownQuote?.text} />}
          </button>
        </div>
      </div>
      {/* Handed-over managed processes: container cards above the box, sent with the message. */}
      <div aria-hidden={!handed.length || undefined} className={cn("g-reveal", snap && "g-snap")} data-open={handed.length ? "" : undefined}>
        <div className="flex min-h-0 items-end overflow-hidden">
          <ul data-handed-procs onWheel={(e) => Math.abs(e.deltaY) > Math.abs(e.deltaX) && (e.currentTarget.scrollLeft += e.deltaY)} className="no-bar m-0 flex min-w-0 flex-1 list-none gap-2 overflow-x-auto px-3.5 pt-3 pb-0">
            {shownHanded.map((p) => (
              <li key={p.id} className="g-pop relative shrink-0 pt-0.5">
                <ProcHandoverCard
                  p={p}
                  compact
                  marked={picked === `proc:${p.id}`}
                  label={`${p.name || p.id} · ${t("composer.remove")}`}
                  onPress={() => setHanded(sid, (all) => all.filter((x) => x.id !== p.id))}
                />
              </li>
            ))}
          </ul>
        </div>
      </div>
      <div aria-hidden={!row || undefined} className={cn("g-reveal", snap && "g-snap")} data-open={row ? "" : undefined}>
        <div className="flex min-h-0 items-end overflow-hidden">
        <ul data-attachments onWheel={(e) => Math.abs(e.deltaY) > Math.abs(e.deltaX) && (e.currentTarget.scrollLeft += e.deltaY)} className="no-bar m-0 flex min-w-0 flex-1 list-none gap-2 overflow-x-auto px-3.5 pt-3 pb-0">
          {shownAtts.map((a) => {
            // Its part sent, 0..1; a picture keeps its own shape, its height the row's.
            const part = a.ref ? 1 : a.file.size ? a.sent / a.file.size : 0;
            const going = !a.ref && !a.error;
            return (
              <AttachmentItem key={a.key} shown={!!a.url} image={a.file.type.startsWith("video/") ? undefined : a.url} remove={() => remove(a.key)}>
                <span data-marked={a.key === picked || undefined} className={cn("relative block overflow-hidden rounded-lg shadow-[0_0_0_0.5px_var(--edge)] outline-offset-1 transition-[outline-color] duration-(--dur-2)", a.key === picked ? "outline-2 outline-ink outline-solid" : "outline-2 outline-transparent outline-solid")}>
                  {a.url && a.file.type.startsWith("video/") ? (
                    <Clip small name={a.file.name} view={a.url} href={a.url} src={a.url} onLost={() => setUnsent(sid, (all) => all.map((x) => (x.key === a.key ? { ...x, url: undefined } : x)))} />
                  ) : a.url ? (
                    <Zoom full={a.url} name={a.file.name} copy={false}>
                      <button type="button" aria-label={`${a.file.name} · ${t("msg.openImage")}`} className="block cursor-zoom-in">
                        <img
                          src={a.url}
                          alt={a.file.name}
                          decoding="async"
                          width={a.w ?? 56}
                          height={a.h ?? 56}
                          onLoad={(e) => {
                            const nw = e.currentTarget.naturalWidth;
                            const nh = e.currentTarget.naturalHeight;
                            if (nw && nh) {
                              a.w = nw;
                              a.h = nh;
                            }
                          }}
                          className={cn("block h-14 w-auto max-w-40 min-w-10 object-cover", a.error && "opacity-50")}
                        />
                      </button>
                    </Zoom>
                  ) : (
                    <button
                      type="button"
                      aria-label={`${a.file.name} · ${t("composer.remove")}`}
                      onClick={() => !a.error && remove(a.key)}
                      className="flex h-14 w-44 items-center gap-2 px-2.5 text-left"
                    >
                      {a.error ? <RotateCw size={16} className="shrink-0 text-err" /> : CODE.test(a.file.name) ? <FileCode2 size={16} className="shrink-0 text-ink-3" /> : <FileText size={16} className="shrink-0 text-ink-3" />}
                      <span className="min-w-0">
                        <span className="block truncate text-sm">{a.file.name}</span>
                        <span className={cn("block truncate text-xs tabular-nums", a.error ? "text-err" : "text-ink-3")}>{a.error ? t("composer.uploadFailed") : size(a.file.size)}</span>
                      </span>
                    </button>
                  )}
                  {/* Going up: a veil over what has not gone yet, drawn back as it goes, and a ring
                      in the middle; gone, it fades. Till then it cannot be sent (go). */}
                  <span aria-hidden className={cn("pointer-events-none absolute inset-y-0 right-0 bg-paper/60 backdrop-blur-[1.5px] transition-[left,opacity] duration-(--dur-3) ease-(--ease-out)", !going && "opacity-0")} style={{ left: `${part * 100}%` }} />
                  {going && (
                    <span className="pointer-events-none absolute inset-0 grid place-items-center" role="progressbar" aria-label={t("composer.uploading")} aria-valuenow={Math.round(part * 100)}>
                      <Ring part={part} />
                    </span>
                  )}
                </span>
                {/* Failed: the whole of it one key that tries again, its state written on it, a
                    file's in place of its icon and size, over a picture in its middle (kumo,
                    2026-12-01: no "!"). */}
                {a.error && (
                  <Tip label={t("msg.retry")}>
                    <button type="button" onClick={() => begin(sid, a.key, true)} aria-label={`${t("composer.uploadFailed")} · ${t("msg.retry")}`} className={cn("g-press absolute inset-0 top-1.5 flex flex-col items-center justify-center gap-0.5 rounded-lg text-err", a.url && "right-1.5 bg-paper/70")}>
                      {a.url && (
                        <>
                          <RotateCw size={15} aria-hidden />
                          <span className="text-[length:calc(10px*var(--s))] leading-3 font-medium whitespace-nowrap">{t("composer.uploadFailed")}</span>
                        </>
                      )}
                    </button>
                  </Tip>
                )}
                {a.url && (
                  <button
                    type="button"
                    aria-label={`${a.file.name} · ${t("composer.remove")}`}
                    onPointerDown={(e) => e.stopPropagation()}
                    onContextMenu={(e) => (e.preventDefault(), e.stopPropagation())}
                    onClick={() => remove(a.key)}
                    className="g-press glass thick float absolute top-0 right-0 z-10 grid size-5 place-items-center rounded-full text-ink-2 hover:text-ink before:absolute before:-inset-0.5 before:content-['']"
                  >
                    <X size={12} aria-hidden />
                  </button>
                )}
              </AttachmentItem>
            );
          })}
        </ul>
        {/* 原图 (as QQ has it): the pictures go as they are, their size by it; off, smaller. */}
        {sizable && (
          <button type="button" aria-pressed={original} onClick={() => setOriginal(!original)} className={cn("g-press mr-2.5 mb-0.5 flex h-7 shrink-0 items-center gap-1 rounded-full px-2 text-xs select-none", original ? "text-ink" : "text-ink-3 hover:text-ink-2")}>
            {original ? <CircleCheck size={14} /> : <Circle size={14} />}
            <span>{t("composer.original")}</span>
            {original && <span className="text-ink-3 tabular-nums">{size(wholeSize)}</span>}
          </button>
        )}
        </div>
      </div>
      {/* One row (kumo, 2026-11-16: no keys under it any more, the box smaller): attach (or 菜单键), the
          words, one line high and growing to their height, send at the far right; the keys at the
          words' last line. */}
      <div className="flex min-w-0 items-end gap-0.5 p-2">
        <input
          ref={picker}
          type="file"
          multiple
          hidden
          onChange={(e) => {
            pickedAt.current = Date.now();
            attach([...(e.target.files ?? [])]);
            e.target.value = "";
          }}
        />
        {menuKey && toSheet ? (
          <MenuKey onPress={toSheet} />
        ) : (
          <IconKey label={t("composer.attach")} onClick={pickFiles}>
            <Paperclip size={17} />
          </IconKey>
        )}
        {/* What is named lies on a soft mark, its logo or folder in the slot before its name: the
            box's own letters clear over it. */}
        <div className="min-w-0 flex-1 py-[1.5px] pointer-coarse:py-[5.5px]">
        <div className="chat-input relative">
        {!text && !composing && !!listeners?.length && (
          <div
            aria-hidden
            data-composer-listeners=""
            className={cn(
              BOX,
              "pointer-events-none absolute inset-0 flex items-center gap-1 overflow-hidden whitespace-nowrap text-ink-3 select-none [mask-image:linear-gradient(to_right,#000_calc(100%-16px),transparent)]",
            )}
          >
            <span className="shrink-0 text-ink-4">→</span>
            {listeners.map((a, i) => {
              const local = localSession(a);
              const label = a.nick || a.name;
              return (
                <span key={a.member} className="inline-flex shrink-0 items-center gap-1">
                  {i > 0 && <span className="-ml-0.5 text-ink-4">,</span>}
                  <span className="inline-flex shrink-0 opacity-75">
                    {local !== undefined ? (
                      <Face id={local} agent={a.agent} size={16} logo={11} src={a.avatar} />
                    ) : (
                      <AgentPic member={a.member} avatar={a.avatar} agent={a.agent || undefined} size={16} logo={11} />
                    )}
                  </span>
                  <span>{label}</span>
                </span>
              );
            })}
          </div>
        )}
        {marked && <MentionMarks text={text} box={box} className={BOX} names={names} agents={nicks} people={people} plain={compRange} />}
        <textarea
          ref={box}
          rows={1}
          value={shownBox.value}
          data-draft="1"
          data-keep={boxKey}
          // Its letters clear over what it names: the browser's spelling marks would lie under the
          // marks' names (a title is no misspelling).
          spellCheck={marked ? false : undefined}
          aria-label={t("composer.placeholder")}
          onChange={(e) => {
            const el = e.target;
            // An input method's letters (as it composes them, as it commits them): a name they
            // make is theirs to change letter by letter (edited ime). Taken whole, the box was
            // given other words than it holds mid-composing, which lost the composing: a candidate
            // or a commit over @mio left mio, the Enter after it a new line (composing stuck).
            const ne = e.nativeEvent as InputEvent;
            const ime = composing || ne.isComposing || /Composition/.test(ne.inputType ?? "") || imeEnd(ne.timeStamp);
            const r = edited(text, el.value, el.selectionStart, names, ime, compRange);
            const nextPlain = ime ? r.plain : undefined;
            if (!ime) clearCompTimer();
            setCompRange(nextPlain);
            const nextBox = boxed(r.words, names, nextPlain);
            const want = nextBox.value;
            if (want !== el.value && !ime) pendingCaret.current = { value: want, caret: r.caret };
            type(r.words, true);
            selWas.current = r.caret;
            setCaret(wordsAt(nextBox, r.caret));
          }}
          onSelect={(e) => {
            const el = e.currentTarget;
            // Not inside a name: the caret past it, or to its nearer edge (outOf).
            if (el.selectionStart === el.selectionEnd && !composing && el.value === shownBox.value) {
              const out = outOf(shownBox, el.selectionStart, selWas.current);
              if (out !== el.selectionStart) el.setSelectionRange(out, out);
            }
            selWas.current = el.selectionStart === el.selectionEnd ? el.selectionStart : undefined;
            setCaret(wordsAt(shownBox, el.selectionStart));
          }}
          onFocus={(e) => setCaret(wordsAt(shownBox, e.currentTarget.selectionStart))}
          onBlur={() => (endComp(false), setCaret(null), setPicked(null))}
          onPointerDown={() => setPicked(null)}
          onCompositionStart={(e) => {
            clearCompTimer();
            const el = e.currentTarget;
            setCompRange({ from: wordsAt(shownBox, el.selectionStart), to: wordsAt(shownBox, el.selectionEnd) });
            setComposing(true);
            setPicked(null);
            imeEnded.current = null;
          }}
          onCompositionEnd={(e) => {
            setComposing(false);
            imeEnded.current = e.nativeEvent.timeStamp;
            clearCompTimer();
            compTimer.current = setTimeout(() => endComp(true), IME_END);
          }}
          onKeyUp={() => {
            imeEnded.current = null;
            if (!composing) endComp(true);
          }}
          onCopy={(e) => {
            const el = e.currentTarget;
            if (!marked || el.selectionStart === el.selectionEnd) return;
            e.clipboardData.setData("text/plain", text.slice(wordsAt(shownBox, el.selectionStart), wordsEnd(shownBox, el.selectionEnd)));
            e.preventDefault();
          }}
          onCut={(e) => {
            const el = e.currentTarget;
            if (!marked || el.selectionStart === el.selectionEnd) return;
            const from = wordsAt(shownBox, el.selectionStart);
            const to = wordsEnd(shownBox, el.selectionEnd);
            e.clipboardData.setData("text/plain", text.slice(from, to));
            e.preventDefault();
            const next = text.slice(0, from) + text.slice(to);
            type(next);
            caretAt(next, from);
          }}
          onPaste={(e) => {
            // A forward copied (fwdclip.ts): one piece in the words, 聊天记录 · N 条.
            const fwd = clipFrom({ custom: e.clipboardData.getData(FWD_TYPE), html: e.clipboardData.getData("text/html") });
            if (fwd) {
              e.preventDefault();
              return insert(fwdLink(fwd.channel, fwd.seqs, t("channel.forward", { n: fwd.seqs.length })));
            }
            const pasted = [...e.clipboardData.files];
            if (!pasted.length || e.clipboardData.getData("text/plain")) return;
            e.preventDefault();
            attach(pasted);
          }}
          onKeyDown={(e) => {
            // An input method's key: while it composes (Chrome says so, WebKit with 229), and the
            // key that ended it (WebKit's keydown comes after the end: 229 there, Enter too in
            // some). Its Enter never sends nor picks a row; the next one does.
            const composes = e.nativeEvent.isComposing || e.keyCode === 229 || imeEnd(e.nativeEvent.timeStamp);
            // A key no input method has: none composing, whatever was last heard (a composing the
            // box's words dropped ends with no compositionend).
            if (composing && !composes) setComposing(false);
            // Backspace in the empty box: its handed procs & attachments, two presses each (bsattach.ts);
            // after the message answered, which one press puts away first.
            const chipKeys = quote ? [] : [...handed.map((p) => `proc:${p.id}`), ...atts.map((a) => a.key)];
            const dropChip = (k: string) => {
              if (k.startsWith("proc:")) {
                const pid = k.slice(5);
                setHanded(sid, (all) => all.filter((x) => x.id !== pid));
              } else {
                remove(k);
              }
            };
            const b = press(picked, { key: e.key, words: text, composing: composes, repeat: e.repeat, keys: chipKeys });
            if (b.marked !== picked) setPicked(b.marked);
            if (b.ours) {
              if (b.take) dropChip(b.take);
              return e.preventDefault();
            }
            if (composes) return;
            const move = shown ? { ArrowDown: 1, ArrowUp: -1 }[e.key] : undefined;
            const now = list.length ? Math.min(at ?? 0, list.length - 1) : nickOpts.length ? nickSel : sel;
            if (move) (setAt((now + move + shown) % shown), setStepped((n) => n + 1));
            else if (list.length && (e.key === "Enter" || e.key === "Tab") && !e.shiftKey) {
              const c = list[now]!;
              if (c.script || !own(`/${c.name}`)) type(`/${c.name} `);
            } else if (opts.length && (e.key === "Enter" || e.key === "Tab") && !e.shiftKey) name(opts[sel]!);
            else if (nickOpts.length && (e.key === "Enter" || e.key === "Tab") && !e.shiftKey) call(nickOpts[nickSel]!);
            // → goes into the folder pointed at, only while the list is open on one.
            else if (e.key === "ArrowRight" && word && into(opts[sel], e.currentTarget, e.shiftKey || e.ctrlKey || e.metaKey || e.altKey)) enter(opts[sel]!);
            else if ((shown || atOpen) && e.key === "Escape") setShut(text);
            else if (quote && (e.key === "Escape" || (e.key === "Backspace" && !text && e.currentTarget.selectionStart === 0))) dropQuote();
            else if (e.key === "Escape" && !(solo && turn) && chipKeys.length > 0) {
              const target = picked && chipKeys.includes(picked) ? picked : chipKeys[chipKeys.length - 1]!;
              setPicked(null);
              dropChip(target);
            }
            else if (e.key === "Tab" && e.shiftKey && hasSolo) cycleMode();
            // Enter sends on a computer (Ctrl or ⌘ with it on a phone); in an empty box it does nothing.
            // Esc stops the sole agent's turn, as its stop key does.
            else if (e.key === "Enter" && !e.shiftKey && (fine() || e.ctrlKey || e.metaKey)) void (empty || go());
            else if (e.key === "Escape" && solo && turn) void stopTurn(solo.id);
            else return;
            e.preventDefault();
          }}
          className={cn("no-ring no-bar relative block max-h-55 min-h-7.25 w-full resize-none bg-transparent placeholder:text-ink-3", BOX, marked && "text-transparent [caret-color:var(--ink)]")}
        />
        </div>
        </div>
        {/* /mode and /model's menus, unseen, where their keys were (chat.tsx Under). */}
        <div className="flex w-0 shrink-0">
          {tools}
        </div>
        <Tip label={label}>
          {(() => {
            const showEmblem = Boolean(festival && empty && !composing && !busy && !uploadFailed);
            const send = emblemAction(festival, showEmblem, () => void go());
            return (
              <button
                type="button"
                aria-label={label}
                disabled={!send.playable && (empty || busy || uploadFailed)}
                onClick={send.onClick}
                className="group/send g-press grid size-8 shrink-0 place-items-center pointer-coarse:size-10"
              >
                {/* A rounded square the size of the attach key's glyph area, not a large disc; the
                    whole key still takes the press (the user, 2026-11-08). */}
                <SendEmblem
                  festival={festival}
                  showEmblem={showEmblem}
                  busy={busy}
                  icon={icon}
                />
              </button>
            );
          })()}
        </Tip>
      </div>
    </div>
    </div>
  );
});

/** What an @ may name, as the commands are (the user, 2026-11-10): a card at the box's corner, grown
 *  out of the @, a section each under its head: 会话, 本机, each machine (its face, its name, its
 *  lamp; away, faint, none to pick); a typed path, its machine and folder. A session's row: its
 *  logo, its title, how long ago; a place's: its folder (a cloud on it at another machine), its
 *  name, its path faint at the end. ↑↓, → into a folder, Enter or Tab on a keyboard, a tap on a
 *  phone. */
function AtList({ open, sections, at, pick, point }: { open: boolean; sections: AtSection[]; at: number; pick: (r: AtRow) => void; point: (i: number) => void }) {
  const sessions = useList();
  const now = useMinute();
  let i = -1;
  let n = 0;
  return (
    <OwnPopup open={open} role="listbox" aria-label={t("composer.atList")} className="absolute bottom-full left-2 z-10 mb-2 max-h-[min(calc(360px*var(--s)),50dvh)] w-100 max-w-[calc(100%-16px)] no-bar overflow-y-auto overscroll-contain rounded-lg p-1.5 text-ink">
      <div className="g-stagger flex flex-col">
        {sections.map((sec) => (
          <Fragment key={sec.key}>
            <AtHeadRow head={sec.head} off={sec.off} />
            {sec.rows.map((r) => {
              const idx = r.off ? -1 : ++i;
              const on = idx === at;
              return (
                <button
                  key={r.key}
                  type="button"
                  role="option"
                  aria-selected={on}
                  aria-disabled={r.off || undefined}
                  disabled={r.off}
                  onPointerDown={(e) => e.preventDefault()}
                  onPointerMove={() => r.off || on || point(idx)}
                  onClick={() => r.off || pick(r)}
                  style={{ "--i": n++ } as CSSProperties}
                  className={cn("flex h-8 w-full shrink-0 cursor-default items-center gap-2.5 rounded-md px-2.5 text-left text-base outline-none select-none pointer-coarse:h-9", on && "g-picked-in", r.off && "opacity-50")}
                >
                  {r.kind === "session" ? (
                    <>
                      <SessionFace s={r.s} list={sessions ?? []} size={18} />
                      <span className="min-w-0 flex-1 truncate">{titleOf(r.s)}</span>
                      <span className="shrink-0 text-xs text-ink-3 tabular-nums">{ago(r.s.updatedAt, now, true)}</span>
                    </>
                  ) : (
                    <>
                      <PlaceIcon machine={r.p.machine} size={15} />
                      <span className={cn("min-w-0 truncate", r.hint ? "shrink" : "flex-1")}>{r.p.name}</span>
                      {r.hint && (
                        <span className="ml-auto max-w-[55%] min-w-0 shrink-0 truncate text-xs text-ink-3 [direction:rtl]">
                          <bdi>{r.hint}</bdi>
                        </span>
                      )}
                    </>
                  )}
                </button>
              );
            })}
          </Fragment>
        ))}
      </div>
    </OwnPopup>
  );
}

/** A section's head in the @ list. A machine's is a component of its own: its lamp is a hook's. */
function AtHeadRow({ head, off }: { head: AtHead; off?: boolean }) {
  const cls = cn("flex min-w-0 shrink-0 items-center gap-1.5 px-2.5 pt-2 pb-1 text-xs text-ink-3 select-none first:pt-1", off && "opacity-50");
  if (head.kind === "sessions") return <div className={cls}>{t("composer.atSessions")}</div>;
  if (head.kind === "local") return <div className={cls}>{t("new.local")}</div>;
  if (head.kind === "machine")
    return (
      <div className={cls}>
        <MachineFace m={head.m} size={14} />
        <span className="min-w-0 truncate">{head.m.name}</span>
        <MachineLink m={head.m} />
      </div>
    );
  return (
    <div className={cls}>
      {head.m && <MachineFace m={head.m} size={14} />}
      <span className="shrink-0">{head.m ? head.m.name : t("new.local")}</span>
      <span className="min-w-0 truncate [direction:rtl]">
        <bdi>{head.m ? head.path : tilde(head.path)}</bdi>
      </span>
    </div>
  );
}

/** The common commands' icons; an agent's own have none (no slash: the user, 2026-11-09). */
const CMD_ICONS: Record<(typeof COMMON)[number], LucideIcon> = { clear: Eraser, compact: FoldVertical, context: ChartPie, usage: Gauge, model: Box, effort: Brain, mode: ShieldCheck };
const isCommon = (c: Cmd) => !c.script && COMMON.includes(c.name as (typeof COMMON)[number]);

/** A command of the palette: the agent's, or a script's (its face beside it). */
type Cmd = Command & { script?: Script };
/** The commands of a channel's scripts that are on, each its script's intro (or name) as what it does. */
const scriptCommands = (scripts?: Script[]): Cmd[] => (scripts ?? []).filter((x) => x.enabled).flatMap((x) => x.on.flatMap((tr) => (tr.command ? [{ name: tr.command, description: x.name, script: x }] : [])));
const groupOf = (c: Cmd) => (c.script ? "script" : isCommon(c) ? "common" : "agent");

/** The commands as the page's menus are (the model's, a right press's), not a bar as wide as the
 *  composer over it (the user, 2026-11-09): a card at the box's corner, grown out of the /; a row
 *  each, its icon, its name, what it does faint at its end; while nothing is typed after the /, the
 *  common ones, then the agent's own, each under its head. ↑↓ and Enter or Tab on a keyboard. */
function Palette({ open, list, at, agent, grouped, pick, point }: { open: boolean; list: Cmd[]; at: number; agent: Agent; grouped: boolean; pick: (c: Cmd) => void; point: (i: number) => void }) {
  return (
    <OwnPopup open={open} role="listbox" aria-label={t("composer.commands")} className="absolute bottom-full left-2 z-10 mb-2 max-h-[min(calc(360px*var(--s)),50dvh)] w-80 max-w-[calc(100%-16px)] no-bar overflow-y-auto overscroll-contain rounded-lg p-1.5 text-ink">
      <div className="g-stagger flex flex-col">
        {list.map((c, i) => {
          const Icon = isCommon(c) ? CMD_ICONS[c.name as (typeof COMMON)[number]] : undefined;
          const head = grouped && (i === 0 || groupOf(list[i - 1]!) !== groupOf(c));
          return (
            <Fragment key={`${groupOf(c)}:${c.name}`}>
              {head && <div className="truncate px-2.5 pt-2 pb-0.5 text-xs text-ink-3 select-none first:pt-1">{c.script ? t("script.group") : isCommon(c) ? t("composer.cmdCommon") : agentName(agent)}</div>}
              <button
                type="button"
                role="option"
                aria-selected={i === at}
                onPointerDown={(e) => e.preventDefault()}
                onPointerMove={() => i === at || point(i)}
                onClick={() => pick(c)}
                style={{ "--i": i } as CSSProperties}
                className={cn("flex h-8 w-full shrink-0 cursor-default items-center gap-2.5 rounded-md px-2.5 text-left text-base outline-none select-none pointer-coarse:h-9", i === at && "g-picked-in")}
              >
                {Icon && <Icon size={15} className="shrink-0 text-ink-2" aria-hidden />}
                {c.script && <ScriptFace size={15} />}
                <span className="shrink-0">{c.name}</span>
                {c.argumentHint && <span className="max-w-[30%] min-w-0 shrink truncate font-mono text-xs text-ink-3">{c.argumentHint}</span>}
                <span className="min-w-0 flex-1 truncate text-right text-xs text-ink-3">{c.description}</span>
              </button>
            </Fragment>
          );
        })}
      </div>
    </OwnPopup>
  );
}

/** A ring that fills as an upload goes. */
function Ring({ part }: { part: number }) {
  const r = 9;
  const c = 2 * Math.PI * r;
  return (
    <svg width="24" height="24" viewBox="0 0 24 24" className="drop-shadow-[0_0_2px_var(--paper)]">
      <circle cx="12" cy="12" r={r} fill="none" stroke="var(--fill-2)" strokeWidth="2.5" />
      <circle cx="12" cy="12" r={r} fill="none" stroke="var(--ink)" strokeWidth="2.5" strokeLinecap="round" strokeDasharray={c} strokeDashoffset={c * (1 - Math.max(0.04, part))} transform="rotate(-90 12 12)" className="transition-[stroke-dashoffset] duration-(--dur-2) ease-(--ease-out)" />
    </svg>
  );
}

/** One attachment in the row: its menu, a right click or a long press away, offers 复制图片
 *  (for images) and 移除 in one popup (a picture's own press opens it, and its top-right ×
 *  removes it directly). */
function AttachmentItem({ image, shown, remove, children }: { image?: string; shown: boolean; remove: () => void; children: ReactNode }) {
  const [at, setAt] = useMenuAt();
  const lp = useLongPress(setAt, { suppressTouchClick: true });
  const anchor = usePointAnchor(at);
  const ever = useEver(at !== null);
  const items = [
    ...(image ? [{ icon: <Copy size={15} />, label: t("msg.copyImage"), run: () => void copyImage(image) }] : []),
    { icon: <Trash2 size={15} />, label: t("composer.remove"), run: remove },
  ];
  return (
    <li
      {...lp}
      onContextMenu={(e) => {
        if (e.defaultPrevented || lp.onContextMenu(e) || !own(e)) return;
        e.preventDefault();
        setAt({ x: e.clientX, y: e.clientY });
      }}
      className={cn("g-pop relative shrink-0 pt-1.5 select-none [-webkit-touch-callout:none]", shown && "pr-1.5")}
    >
      {children}
      {ever && (
        <Menu.Root open={at !== null} onOpenChange={(o) => !o && setAt(null)}>
          <MenuPortal>
            <Menu.Positioner anchor={anchor} side="top" align="start" sideOffset={4} collisionPadding={8} className="z-50">
              <MenuItems items={items} />
            </Menu.Positioner>
          </MenuPortal>
        </Menu.Root>
      )}
    </li>
  );
}
