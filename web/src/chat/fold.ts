// The tool calls and thoughts in a chat (Rhodium spec web-chat 196–199): those between two things
// said fold into one line; the calls still running at the end show on their own. Pure, for tests.
import type { Block } from "../api/types.gen";
import { t } from "../i18n";
import { joinPlace, placePath } from "../places";
import { cmdOfCall, cpOfCall, isShell, opensSession, renameOnly, type Cmd, type CpSide } from "./cmd";

export type Tool = Block & { kind: "tool" };
export type Step = Block & { kind: "tool" | "thinking" };
/** What the chat shows: what was said and system lines as they come, the steps between them as a
 *  fold, and the calls still running. */
export type Shown = (Block & { kind: "user" | "assistant" | "system" }) | { kind: "fold"; at: string; steps: Step[] } | { kind: "running"; at: string; tool: Tool };

/** atWork: its turn goes on, so its last calls may still be running. False for a stretch that is
 *  over (what an agent did before its words in a channel, a part of its turn given something more
 *  after it): a call there with no result is one whose result never came (the agent stopped in the
 *  middle of it, its limit out), and it is a step like any other, not a call running for hours. */
/** An agent stopping its own turn (ir api POST internal/sessions/<its id>/interrupt; self in older
 *  records) is stopped in that
 *  call, which its record has as an error: not a failure when its result says it was stopped
 *  (kumo, 2026-11-26). The server's rule (internal/transcript/selfstop.go) for a result paired here. */
const SELF_STOP = /\bir\s+api\s+(?:POST\s+)?\/?(?:v1\/)?internal\/sessions\/[\w.-]+\/interrupt\b/;
const STOPPED = ["stopped while running", "The user doesn't want to proceed with this tool use", "[Request interrupted by user"];
export function selfStopped(b: Block): boolean {
  return b.kind === "tool" && !!b.result?.error && SELF_STOP.test(b.input ?? "") && STOPPED.some((w) => b.result!.text.includes(w));
}

export function folded(blocks: Block[], atWork = true): Shown[] {
  // A result whose call was on another page goes with it by id.
  const results = new Map(blocks.flatMap((b) => (b.kind === "result" && b.id ? [[b.id, b] as const] : [])));
  const all = blocks.flatMap((b): Block[] => {
    // An agent naming its session (ir rename) is the list's, not the chat's.
    if (b.kind === "result" || (b.kind === "tool" && renameOnly(b))) return [];
    const r = b.kind === "tool" && !b.result && b.id ? results.get(b.id) : undefined;
    if (!r) return [b];
    const p: Block = { ...b, result: { at: r.at, time: r.time, text: r.text ?? "", length: r.length, error: r.error, images: r.images } };
    return [selfStopped(p) ? { ...p, result: { ...p.result!, error: false } } : p];
  });
  let end = all.length;
  if (atWork) while (all[end - 1]?.kind === "tool" || all[end - 1]?.kind === "thinking") end--;
  const running = new Set(all.slice(end).filter((b): b is Tool => b.kind === "tool" && !b.result));
  const shown: Shown[] = [];
  // A step that starts another agent's session is a line of its own, never folded with the
  // others (the user, 2026-11-12): the steps before it one fold, those after it another. So are
  // its words to a subagent (SendMessage; kumo, 2026-11-16: drawn as words, dispatched.tsx).
  const alone = new Set<Shown>();
  for (const b of all) {
    if (b.kind === "tool" || b.kind === "thinking") {
      if (running.has(b as Tool)) continue;
      // An empty thought says nothing.
      if (b.kind === "thinking" && !b.text?.trim()) continue;
      const last = shown.at(-1);
      const own = b.kind === "tool" && (startsAgent(b) || (b.name ?? "").toLowerCase() === "sendmessage");
      if (!own && last?.kind === "fold" && !alone.has(last)) last.steps.push(b as Step);
      else {
        const f: Shown = { kind: "fold", at: b.at, steps: [b as Step] };
        if (own) alone.add(f);
        shown.push(f);
      }
    } else shown.push(b as Shown);
  }
  return [...shown, ...[...running].map((tool) => ({ kind: "running" as const, at: tool.at, tool }))];
}

/** Whether a call starts another agent: Claude's Agent (Task) and Workflow, Codex's spawn_agent,
 *  ir new and ir api's channel.create (POST internal/sessions). */
export const startsAgent = (t: { name?: string; input?: string }): boolean => STARTS.has((t.name ?? "").toLowerCase()) || opensSession(t);
const STARTS = new Set(["agent", "task", "workflow", "spawn_agent"]);

export type Kind = "code" | "computer" | "read" | "image" | "search" | "web" | "edit" | "command" | "agent" | "todo" | "ask" | "mcp" | "other" | "thinking";

const NAMES: Record<string, Kind> = {
  read: "read",
  notebookread: "read",
  read_document: "read",
  view_image: "image",
  read_image: "image",
  edit: "edit",
  multiedit: "edit",
  write: "edit",
  notebookedit: "edit",
  apply_patch: "edit",
  bash: "command",
  bashoutput: "command",
  killshell: "command",
  killbash: "command",
  taskoutput: "command",
  taskstop: "command",
  monitor: "command",
  exec_command: "command",
  grep: "search",
  glob: "search",
  find: "search",
  ls: "search",
  webfetch: "web",
  websearch: "web",
  web_search: "web",
  agent: "agent",
  task: "agent",
  sendmessage: "agent",
  spawn_agent: "agent",
  workflow: "agent", // a run of agents in the background
  todowrite: "todo",
  update_plan: "todo",
  askuserquestion: "ask",
  exitplanmode: "ask",
};

/** Approvals can still carry the provider prefix. Keep the original name for dispatch and filtering. */
export function kindOf(name = ""): Kind {
  const key = name.toLowerCase();
  if (key === "ir_code" || key === "mcp__ir__ir_code" || key === "mcp_ir_ir_code") return "code";
  if (key === "icu" || key === "mcp__ir__icu" || key === "mcp_ir_icu" || key === "ipo" || key === "mcp__ir__ipo" || key === "mcp_ir_ipo") return "computer";
  if (key === "see" || key === "mcp__ir__see" || key === "mcp_ir_see") return "image";
  return key.startsWith("mcp__") ? "mcp" : (NAMES[key] ?? "other");
}

/** Short display labels for icu, see, and Codex Apps (connector.tool / connector__tool).
 * Keep the original name for grouping, lookup and tool details. */
export function toolLabel(name = ""): string {
  const key = name.toLowerCase();
  const kind = kindOf(name);
  if (key === "ipo" || key === "mcp__ir__ipo" || key === "mcp_ir_ipo") return "ipo";
  if (kind === "computer") return "icu";
  if (kind === "code") return "";
  if (key === "see" || key === "mcp__ir__see" || key === "mcp_ir_see") return "see";
  const call = /^mcp__codex_apps__(.+?)(?:\.|__)(.+)$/.exec(name);
  if (!call) return name;
  const app = call[1] === "github" ? "GitHub" : call[1]!.replaceAll("_", " ");
  return `${app} ${call[2]}`;
}

export function hasScript(name?: string): boolean {
  const k = kindOf(name);
  return k === "code" || k === "computer";
}

/** Whether a call reads a picture: a picture-reading tool by name, or a read call whose path is a
 *  picture (or whose result gave pictures). */
export function isImageRead(t: { name?: string; input?: string; result?: { images?: unknown[] } }): boolean {
  const k = kindOf(t.name);
  if (k === "image") return true;
  if (k !== "read") return false;
  if (t.result?.images?.length) return true;
  const i = inputOf(t.input);
  return ["file_path", "path"].some((key) => typeof i[key] === "string" && PICTURE.test(i[key]));
}

/** A call's kind, with a read of a picture classified apart as "image". */
export const kindOfCall = (t: { name?: string; input?: string; result?: { images?: unknown[] } }): Kind => (isImageRead(t) ? "image" : kindOf(t.name));
export const kindOfStep = (s: Step): Kind => (s.kind === "thinking" ? "thinking" : kindOfCall(s));

/** The input as an object; one cut short (Block.length) is read for its first string fields. */
export function inputOf(input = ""): Record<string, unknown> {
  try {
    const v = JSON.parse(input);
    return v && typeof v === "object" ? v : {};
  } catch {
    // Cut short (a long input, clipped by the server): its strings as far as they go, the last
    // one too (a heredoc's command showed nothing, the user, 2026-11-16).
    const out: Record<string, unknown> = {};
    for (const m of input.matchAll(/"(\w+)"\s*:\s*"((?:[^"\\]|\\.)*)"?/g)) out[m[1]!] ??= m[2]!.replace(/\\n/g, "\n").replace(/\\(.)/g, "$1");
    return out;
  }
}

const rel = (p: string, cwd?: string) => {
  const bare = placePath(p);
  return cwd && bare.startsWith(cwd + "/") ? bare.slice(cwd.length + 1) : bare;
};

/** Lines added and taken. */
export type Diff = { added: number; taken: number };
const split = (s: unknown): string[] => (typeof s === "string" && s ? s.replace(/\n$/, "").split("\n") : []);
export const plus = (a: Diff | undefined, b: Diff): Diff => ({ added: (a?.added ?? 0) + b.added, taken: (a?.taken ?? 0) + b.taken });

/** The lines b adds to a and takes from it: past their common start and end, less the longest run
 *  they share (a middle too long to compare counts whole). */
export function lineDiff(a: unknown, b: unknown): Diff {
  const x = split(a);
  const y = split(b);
  let s = 0;
  while (s < x.length && s < y.length && x[s] === y[s]) s++;
  let e = 0;
  while (e < x.length - s && e < y.length - s && x[x.length - 1 - e] === y[y.length - 1 - e]) e++;
  const p = x.slice(s, x.length - e);
  const q = y.slice(s, y.length - e);
  let common = 0;
  if (p.length && q.length && p.length * q.length <= 250_000) {
    let prev = new Array<number>(q.length + 1).fill(0);
    for (const u of p) {
      const row = [0];
      for (let j = 0; j < q.length; j++) row.push(u === q[j] ? prev[j]! + 1 : Math.max(prev[j + 1]!, row[j]!));
      prev = row;
    }
    common = prev[q.length]!;
  }
  return { added: q.length - common, taken: p.length - common };
}

/** A patch's + and − lines: a unified diff's or a Codex apply_patch's, headers left out. */
export function patchDiff(text: unknown): Diff {
  const d = { added: 0, taken: 0 };
  const ls = typeof text === "string" ? text.split("\n") : [];
  for (let i = 0; i < ls.length; i++) {
    const l = ls[i]!;
    if (l.startsWith("--- ") && ls[i + 1]?.startsWith("+++ ")) i++;
    else if (/^(@@|\*\*\* |diff --git |index )/.test(l)) continue;
    else if (l.startsWith("+")) d.added++;
    else if (l.startsWith("-")) d.taken++;
  }
  return d;
}

/** One of Codex's file changes: {path, kind: {type}, diff} live, {path, type, content | unified_diff}
 *  in its transcript; an added file's text is all added, a deleted one's all taken. */
function changeDiff(c: unknown): Diff {
  const o = (c && typeof c === "object" ? c : {}) as Record<string, unknown>;
  const kind = o.kind && typeof o.kind === "object" ? (o.kind as Record<string, unknown>).type : o.type;
  const text = o.diff ?? o.unified_diff ?? o.content;
  if (kind === "add") return { added: split(text).length, taken: 0 };
  if (kind === "delete") return { added: 0, taken: split(text).length };
  return patchDiff(text);
}

/** An edit call's lines added and taken, from what it was given: Claude's Edit, MultiEdit, Write and
 *  NotebookEdit, pi's edit (oldText/newText, or edits of them) and write, Codex's apply_patch. A
 *  write counts its whole text as added. An input cut short counts what the page has. */
export function diffOf(t: { name?: string; input?: string }): Diff | undefined {
  if (kindOf(t.name) !== "edit") return undefined;
  const name = (t.name ?? "").toLowerCase();
  const i = inputOf(t.input);
  // Precomputed diff on brief blocks from /first or device cache (no full file/patch body).
  const pre = i._diff as { added?: unknown; taken?: unknown } | undefined;
  if (pre && typeof pre === "object" && (typeof pre.added === "number" || typeof pre.taken === "number")) {
    const d = { added: Number(pre.added) || 0, taken: Number(pre.taken) || 0 };
    return d.added || d.taken ? d : undefined;
  }
  const pair = (e: unknown): Diff => {
    const o = (e && typeof e === "object" ? e : {}) as Record<string, unknown>;
    return lineDiff(o.old_string ?? o.oldText, o.new_string ?? o.newText);
  };
  const sum = (es: unknown[], f: (e: unknown) => Diff) => es.reduce<Diff>((a, e) => plus(a, f(e)), { added: 0, taken: 0 });
  const d =
    name === "write"
      ? { added: split(i.content).length, taken: 0 }
      : name === "notebookedit"
        ? { added: i.edit_mode === "delete" ? 0 : split(i.new_source).length, taken: 0 }
        : name === "apply_patch"
          ? Array.isArray(i.changes)
            ? sum(i.changes, changeDiff)
            : patchDiff(i.input ?? i.patch)
          : Array.isArray(i.edits)
            ? sum(i.edits, pair)
            : pair(i);
  return d.added || d.taken ? d : undefined;
}

/** What a call is about, on one line: its file, command, pattern, address or what it is told; code:
 *  shown in monospace. diff: an edit's lines added and taken. */
/** A call that sent work to the background and came back at once (Claude's run_in_background):
 *  a subagent's, a shell command's (Monitor's always); none for another. */
export function bgLaunch(t: { name?: string; input?: string }): "agent" | "shell" | undefined {
  const name = (t.name ?? "").toLowerCase();
  if (name === "monitor") return "shell";
  if (inputOf(t.input).run_in_background !== true) return undefined;
  if (name === "agent" || name === "task") return "agent";
  if (isShell(name)) return "shell";
  return undefined;
}

export function argOf(t: { name?: string; input?: string }, cwd?: string): { arg: string; code: boolean; diff?: Diff } {
  const i = inputOf(t.input);
  const str = (...ks: string[]) => ks.map((k) => i[k]).find((v): v is string => typeof v === "string" && v !== "");
  const name = (t.name ?? "").toLowerCase();
  if (kindOf(name) === "code") {
    const source = str("code") ?? "";
    const first = source.split("\n").map((line) => line.trim()).find((line) => line && !line.startsWith("// @options:") && !line.startsWith("```"));
    return { arg: first ?? "", code: true };
  }
  if (kindOf(name) === "computer") return { arg: [str("computer", "phone"), str("script")?.split("\n")[0]].filter(Boolean).join(" · "), code: true };
  if (toolLabel(t.name) === "see" && Array.isArray(i.paths)) {
    const paths = i.paths.filter((p): p is string => typeof p === "string" && p !== "").map((p) => rel(p, cwd));
    if (paths.length) {
      const crop = str("crop");
      return { arg: [paths.join(", "), crop && `crop ${crop}`].filter(Boolean).join(" · "), code: true };
    }
  }
  const file = str("file_path", "notebook_path", "path");
  if (kindOf(t.name) === "edit") {
    const files = file ? [file] : Array.isArray(i.changes) ? i.changes.flatMap((c: { path?: unknown }) => (typeof c?.path === "string" ? [c.path] : [])) : [];
    if (files.length) return { arg: files.map((f) => rel(f, cwd)).join(" "), code: true, diff: diffOf(t) };
  }
  if (file) return { arg: rel(file, cwd), code: true };
  const cmd = str("command", "cmd");
  // ir cp: from where to where (2026-11-10).
  const cp = cpOfCall(t);
  if (cp) return { arg: `${sideText(cp.from)} → ${sideText(cp.to)}`, code: true };
  if (cmd) return { arg: cmd.replace(/\s+/g, " ").trim(), code: true };
  const pattern = str("pattern", "query", "url");
  if (pattern) return { arg: pattern, code: name !== "websearch" };
  const said = str("description", "prompt", "subject", "plan");
  if (said) return { arg: said.replace(/\s+/g, " ").trim(), code: false };
  if (Array.isArray(i.todos)) return { arg: `${i.todos.length}`, code: false };
  const first = Object.values(i).find((v): v is string => typeof v === "string");
  return { arg: first ? first.replace(/\s+/g, " ").slice(0, 200) : "", code: true };
}

/** One side of an ir cp as written: "/@ir/machine@node/path" at another machine. */
export const sideText = (x: CpSide) => (x.at ? joinPlace(x.at, x.path) : x.path);

/** A run of calls by one name in a fold: how many, how many failed, the lines its edits changed
 *  (failed ones changed nothing). Thinking's name is "". */
export type Run = { name: string; n: number; failed: number; diff?: Diff };

/** A fold's line: each name once, with ×n for more than one, in the order first called. */
export function foldLine(steps: Step[]): Run[] {
  const runs: Run[] = [];
  for (const s of steps) {
    const name = s.kind === "thinking" ? "" : (s.name ?? "?");
    let r = runs.find((x) => x.name === name);
    if (!r) runs.push((r = { name, n: 0, failed: 0 }));
    r.n++;
    if (s.kind === "tool" && s.result?.error) r.failed++;
    else if (s.kind === "tool") {
      const d = diffOf(s);
      if (d) r.diff = plus(r.diff, d);
    }
  }
  return runs;
}

/** The sorts of shell command the calls by this name in a fold run, each once with how many, in the
 *  order first run: one when they all run the same sort (or none, another tool's), else an icon
 *  each, ×n by it for more than one ("🔍×2 📄 Bash ×3", the user, 2026-11-09). Picture reads are
 *  separated from text reads; the failed ones a group of their own, its icon red (the user,
 *  2026-11-13: pulled out, nothing else red). */
export function runCmds(steps: Step[], name: string): { cmd: Cmd | undefined; image?: true; n: number; failed: boolean }[] {
  const out: { cmd: Cmd | undefined; image?: true; n: number; failed: boolean }[] = [];
  for (const s of steps) {
    if (s.kind !== "tool" || s.name !== name) continue;
    const cmd = cmdOfCall(s);
    const image = isImageRead(s);
    const failed = !!s.result?.error;
    let g = out.find((x) => x.cmd === cmd && !!x.image === image && x.failed === failed);
    if (!g) out.push((g = image ? { cmd, image: true, n: 0, failed } : { cmd, n: 0, failed }));
    g.n++;
  }
  return out;
}

/** The name a step's picture of type mime is downloaded by: the picture file the step read, else
 *  its tool's, with mime's extension. */
export function pictureName(t: { name?: string; input?: string }, mime?: string, index = 0): string {
  const ext = { "image/jpeg": "jpg", "image/gif": "gif", "image/webp": "webp" }[mime ?? ""] ?? "png";
  const i = inputOf(t.input);
  let path = ["file_path", "path"].map((k) => i[k]).find((v): v is string => typeof v === "string" && PICTURE.test(v));
  if (!path && Array.isArray(i.paths)) {
    const cand = i.paths[index] ?? i.paths[0];
    if (typeof cand === "string" && PICTURE.test(cand)) path = cand;
  }
  return (path ? path.split(/[\\/]/).pop()!.replace(PICTURE, "") : toolLabel(t.name) || t.name || "picture") + "." + ext;
}
const PICTURE = /\.(png|jpe?g|gif|webp|bmp|avif)$/i;

/** All the lines a fold's runs changed; undefined for none. */
export const diffSum = (runs: Run[]): Diff | undefined => runs.reduce<Diff | undefined>((a, r) => (r.diff ? plus(a, r.diff) : a), undefined);

/** "+12 −3", either side left out at 0. */
export const diffText = (d: Diff) => [d.added && `+${d.added}`, d.taken && `−${d.taken}`].filter(Boolean).join(" ");

/** A fold's line said: "Tool calls: Bash ×2, Thinking, Edit +12 −3, 1 failed". */
export function foldSaid(runs: Run[]): string {
  const bad = runs.reduce((n, r) => n + r.failed, 0);
  const said = runs.map((r) => [toolLabel(r.name) || t("msg.thinking"), r.n > 1 && `×${r.n}`, r.diff && diffText(r.diff)].filter(Boolean).join(" "));
  if (bad) said.push(t("msg.failedN", { n: bad }));
  return t("msg.toolsSaid", { list: said.join(t("msg.sep")) });
}

/** Total elapsed ms from the first timed step to the last timed result/step, if positive. */
export function foldSpan(steps: Step[]): number | undefined {
  const first = steps.find((s) => s.time)?.time;
  const last = steps.findLast((s) => (s.kind === "tool" && s.result?.time) || s.time);
  const end = last && ((last.kind === "tool" && last.result?.time) || last.time);
  return first && end && end > first ? end - first : undefined;
}

/** Stable React key for a tool fold across draft → running → completed steps, so a live fold
 *  stays one mounted instance as its first call finishes and later calls arrive. */
export function foldKey(steps: Step[], running: Tool[] = [], calls: { tool?: { id: string } }[] = []): string | undefined {
  const s0 = steps[0];
  if (s0) return s0.kind === "tool" && s0.id ? `fold:${s0.id}` : s0.at;
  const r0 = running[0];
  if (r0) return r0.id ? `fold:${r0.id}` : r0.at;
  const c0 = calls[0]?.tool?.id;
  return c0 ? `fold:${c0}` : undefined;
}

export type DiffLine = { kind: "eq" | "del" | "add"; line: string };

/** Unified line diff between oldText and newText: trims common prefix/suffix first, then runs
 *  LCS DP for bounded middle slices (falling back to delete-then-add on very large diffs). */
export function unifiedDiff(oldText: string, newText: string): DiffLine[] {
  const a = oldText.split("\n");
  const b = newText.split("\n");
  let head = 0;
  while (head < a.length && head < b.length && a[head] === b[head]) head++;
  let tail = 0;
  while (tail < a.length - head && tail < b.length - head && a[a.length - 1 - tail] === b[b.length - 1 - tail]) tail++;
  const out: DiffLine[] = [];
  for (let i = 0; i < head; i++) out.push({ kind: "eq", line: a[i]! });
  const am = a.slice(head, a.length - tail);
  const bm = b.slice(head, b.length - tail);
  const m = am.length;
  const n = bm.length;
  if (m === 0) {
    for (const line of bm) out.push({ kind: "add", line });
  } else if (n === 0) {
    for (const line of am) out.push({ kind: "del", line });
  } else if (m * n > 40_000) {
    for (const line of am) out.push({ kind: "del", line });
    for (const line of bm) out.push({ kind: "add", line });
  } else {
    const w = n + 1;
    const dp = new Int32Array((m + 1) * w);
    for (let i = m - 1; i >= 0; i--) {
      for (let j = n - 1; j >= 0; j--) {
        dp[i * w + j] = am[i] === bm[j] ? dp[(i + 1) * w + (j + 1)]! + 1 : Math.max(dp[(i + 1) * w + j]!, dp[i * w + (j + 1)]!);
      }
    }
    let i = 0;
    let j = 0;
    while (i < m && j < n) {
      if (am[i] === bm[j]) {
        out.push({ kind: "eq", line: am[i]! });
        i++;
        j++;
      } else if (dp[(i + 1) * w + j]! >= dp[i * w + (j + 1)]!) {
        out.push({ kind: "del", line: am[i]! });
        i++;
      } else {
        out.push({ kind: "add", line: bm[j]! });
        j++;
      }
    }
    while (i < m) out.push({ kind: "del", line: am[i++]! });
    while (j < n) out.push({ kind: "add", line: bm[j++]! });
  }
  for (let i = a.length - tail; i < a.length; i++) out.push({ kind: "eq", line: a[i]! });
  return out;
}
