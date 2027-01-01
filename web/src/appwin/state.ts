// What the app tells its own page (internal/desktop/console.go, members.go), and what is made of it
// before the app answers.

export type ProcSample = {
  at: number;
  cpuPercent: number;
  memBytes: number;
  readBps: number;
  writeBps: number;
  physReadBps?: number;
  physWriteBps?: number;
  procs: number;
};

export type ProcTarget = {
  id: string;
  name: string;
  kind: "internal" | "service";
  state: string;
  autoStart?: boolean;
  restart?: string;
  cron?: string;
  latest: ProcSample;
  history: ProcSample[];
};

export type ProcSnapshot = {
  at: number;
  total: ProcSample;
  history: ProcSample[];
  targets: ProcTarget[];
};

export type ConsoleShortcuts = {
  global?: string;
  previous: string;
  next: string;
  digits: string; // "primary" | "alt" | "off"
};

export type ConsoleUpdate = {
  available?: string;
  updating?: boolean;
  pct?: number;
  error?: string;
  notice?: string;
  canRestart?: boolean;
  beta?: boolean;
};

export type ConsolePrefs = {
  theme: string; // "auto" | "light" | "dark"
  fun: boolean;
  lang: string; // "" | "zh" | "en"
  tint: string; // "" | "ink" | "wave" | tag color
  railTint: string; // "" | "ink" | "wave" | tag color
  faceRim: string; // "" | tag color
  zoom: number;
  railAt: string; // "left" | "top"
  railTilt: string; // "left" | "straight" | "right"
  dnd: boolean;
  hideDock: boolean;
  menuBarIcon: boolean;
  menuBarBadge: string; // "number" | "dot" | "off"
  shortcuts: ConsoleShortcuts;
  update: ConsoleUpdate;
};

export type ConsolePeer = {
  url: string;
  name: string;
  host?: string;
  face?: string;
  rtt?: number;
  online?: boolean;
  computer?: string;
  nameNote?: string;
  alwaysAllow?: boolean;
  approvalReminder?: string; // "notification" | "badge" | "silent"
  mentionReminder?: string; // "notification" | "badge" | "silent"
  /** This computer is given to it, by its parts that are on. */
  given?: boolean;
  /** Connected in 0-privilege keepalive standby without Shell/CU/Link granted. */
  standby?: boolean;
};

export type ModKey = "shell" | "icu" | "agent" | "web";

/** What macOS must give for Computer Use, by the name its own settings have (rights_darwin.go). */
export type Right = { key: "screen" | "access"; name: string; ok: boolean };

import type { CUCapture } from "../api/types.gen";
export type { CUCapture };

export type ConsoleMods = {
  shell: { on: boolean; exec: boolean; allRoots: boolean; roots: string[] };
  icu: { on: boolean; activeWindow?: string; captures?: CUCapture[]; rights?: Right[] };
  /** Link. */
  agent: { on: boolean };
  web: { on: boolean; running?: boolean; addr?: string; publicUrl?: string };
};

export type ConsoleState = {
  host: string;
  version: string;
  os?: string;
  runtimeUp?: boolean;
  theme?: string;
  lang?: string;
  mod: ConsoleMods;
  peers: ConsolePeer[];
  proc?: ProcSnapshot;
  prefs?: ConsolePrefs;
  /** May the app show notifications? Not there: the system does not say. */
  notices?: "on" | "off";
};

/** 权限配置 (internal/desktop/members.go): a member's row of a roster. */
export type RosterRow = { admin?: boolean; icu?: boolean; all?: boolean; guilds?: number[]; harness?: string[] };

export type RosterMember = {
  who: string;
  name: string;
  avatar?: string;
  /** Everyone of it (<node>/*). */
  every?: boolean;
  /** 本机: its Master. */
  master?: boolean;
  /** The computer's Master there. */
  owner?: boolean;
  /** Its row at this computer there. */
  pc?: RosterRow;
  /** Its row at the Link (本机: at the host). */
  node?: RosterRow;
  bound?: { node: string; name: string }[];
  /** Another Iridium's, linked there (RosterPlace.peers). */
  of?: string;
  /** The login there it is bound to, whose rights at the computer it has. */
  as?: string;
};

/** An Iridium's card; url "": 本机. */
export type RosterPlace = {
  url: string;
  editPc?: boolean;
  hasPc?: boolean;
  hasNode?: boolean;
  invite?: boolean;
  /** Not joined or linked yet: a roster is still to come. */
  waiting?: boolean;
  error?: string;
  members: RosterMember[];
  /** The Iridiums linked there, whose people the computer's roster may name. */
  peers?: { id: string; name: string; avatar?: string }[];
};

export type NodeProc = { id: string; name: string; state: string; restart?: string; port?: number; cpu: number; mem: number };

export type Roster = {
  places: RosterPlace[] | null;
  node: { groups: { id: number; name: string; avatar?: string; color?: string }[] | null; procs: NodeProc[] | null };
};

export function defaultPrefs(): ConsolePrefs {
  return {
    theme: "auto",
    fun: false,
    lang: "",
    tint: "ink",
    railTint: "wave",
    faceRim: "",
    zoom: 1,
    railAt: "left",
    railTilt: "right",
    dnd: false,
    hideDock: false,
    menuBarIcon: true,
    menuBarBadge: "number",
    shortcuts: { previous: "Ctrl+Shift+Tab", next: "Ctrl+Tab", digits: "primary" },
    update: { canRestart: true },
  };
}

export function emptyConsoleState(): ConsoleState {
  return {
    host: "",
    version: "",
    mod: { shell: { on: false, exec: true, allRoots: true, roots: [] }, icu: { on: false }, agent: { on: false }, web: { on: false } },
    peers: [],
  };
}

/** What keeps a part on ("": nothing): Link lends everything, Computer Use a terminal with it
 *  (settings.go heldBy). */
export const heldBy = (m: ConsoleMods, k: ModKey): string => (k === "shell" || k === "icu") && m.agent.on ? "Link" : k === "shell" && m.icu.on ? "Computer Use" : "";

/** How many of the rights Computer Use needs macOS has not given. */
export const missing = (icu: ConsoleMods["icu"]): number => (icu.rights ?? []).filter((r) => !r.ok).length;

/** The parts as they are once k is on or off (settings.go setModule). */
export function withMod(m: ConsoleMods, k: ModKey, on: boolean): ConsoleMods {
  const next = { ...m, [k]: { ...m[k], on } } as ConsoleMods;
  if (on && k === "agent") next.icu = { ...m.icu, on: true };
  if (on && (k === "agent" || k === "icu")) next.shell = { ...m.shell, on: true };
  return next;
}

export function memText(bytes: number): string {
  const mb = (bytes || 0) / (1024 * 1024);
  return mb >= 1024 ? `${(mb / 1024).toFixed(2)} GB` : `${mb.toFixed(mb >= 100 ? 0 : 1)} MB`;
}
