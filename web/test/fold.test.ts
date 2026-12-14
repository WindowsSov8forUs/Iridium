import { partialInput } from "../src/chat/partial";
// A fold's line: the lines each kind of edit adds and takes, and the line read out.
import { describe, expect, test } from "vitest";
import type { Block } from "../src/api/types.gen";
import { cmdOf, cmdOfCall, cpOfCall, newOfCall, renameOnly } from "../src/chat/cmd";
import { argOf, diffOf, diffSum, diffText, folded, selfStopped, foldKey, foldLine, foldSpan, lineDiff, runCmds, unifiedDiff, type Step } from "../src/chat/fold";
import { setOwnNode } from "../src/places";

const call = (name: string, input: unknown, more: Partial<Omit<Block, "kind">> = {}): Step => ({ at: `${name}.${Math.random()}`, kind: "tool", name, input: typeof input === "string" ? input : JSON.stringify(input), result: { at: "r", text: "ok" }, ...more });

describe("lineDiff", () => {
  test("only the lines that differ count, past the common start and end", () => {
    expect(lineDiff("a\nb\nc", "a\nB\nc")).toEqual({ added: 1, taken: 1 });
    expect(lineDiff("a\nc\n", "a\nb\nc\n")).toEqual({ added: 1, taken: 0 });
    expect(lineDiff("a\nb\nc\nd", "a\nd")).toEqual({ added: 0, taken: 2 });
    expect(lineDiff("x\ny\nz", "y\nq\nz\nw")).toEqual({ added: 2, taken: 1 });
    expect(lineDiff("", "one\ntwo")).toEqual({ added: 2, taken: 0 });
    expect(lineDiff(undefined, undefined)).toEqual({ added: 0, taken: 0 });
  });
});

describe("diffOf", () => {
  test("Claude's Edit, MultiEdit, Write and NotebookEdit", () => {
    expect(diffOf({ name: "Edit", input: JSON.stringify({ file_path: "/a", old_string: "a\nb", new_string: "a\nB\nc" }) })).toEqual({ added: 2, taken: 1 });
    expect(diffOf({ name: "MultiEdit", input: JSON.stringify({ file_path: "/a", edits: [{ old_string: "x", new_string: "y" }, { old_string: "p", new_string: "p\nq" }] }) })).toEqual({ added: 2, taken: 1 });
    expect(diffOf({ name: "Write", input: JSON.stringify({ file_path: "/a", content: "1\n2\n3\n" }) })).toEqual({ added: 3, taken: 0 });
    expect(diffOf({ name: "NotebookEdit", input: JSON.stringify({ notebook_path: "/n", new_source: "a\nb" }) })).toEqual({ added: 2, taken: 0 });
  });
  test("pi's edit, one or several, and write", () => {
    expect(diffOf({ name: "edit", input: JSON.stringify({ path: "/a", oldText: "a", newText: "b" }) })).toEqual({ added: 1, taken: 1 });
    expect(diffOf({ name: "edit", input: JSON.stringify({ path: "/a", edits: [{ oldText: "a", newText: "b" }, { oldText: "c\nd", newText: "c" }] }) })).toEqual({ added: 1, taken: 2 });
    expect(diffOf({ name: "write", input: JSON.stringify({ path: "/a", content: "x" }) })).toEqual({ added: 1, taken: 0 });
  });
  test("Codex's apply_patch, live and from its transcript", () => {
    const live = { changes: [{ path: "/w/n.txt", kind: { type: "add" }, diff: "hi\nthere\n" }, { path: "/w/o.txt", kind: { type: "update", move_path: null }, diff: "@@ -1 +1 @@\n-a\n+b\n" }, { path: "/w/d.txt", kind: { type: "delete" }, diff: "gone\n" }] };
    expect(diffOf({ name: "apply_patch", input: JSON.stringify(live) })).toEqual({ added: 3, taken: 2 });
    const kept = { changes: [{ path: "/w/n.txt", type: "add", content: "hi\n" }, { path: "/w/o.txt", type: "update", unified_diff: "@@ -1,2 +1,1 @@\n-a\n-b\n+c\n" }] };
    expect(diffOf({ name: "apply_patch", input: JSON.stringify(kept) })).toEqual({ added: 2, taken: 2 });
    expect(argOf({ name: "apply_patch", input: JSON.stringify(kept) }, "/w")).toEqual({ arg: "n.txt o.txt", code: true, diff: { added: 2, taken: 2 } });
  });
});

describe("a fold's line", () => {
  const steps: Step[] = [
    call("Bash", { command: "ls" }),
    { at: "t", kind: "thinking", text: "hmm" },
    call("Bash", { command: "go test" }, { result: { at: "r", text: "FAIL", error: true } }),
    call("Edit", { file_path: "/a", old_string: "a\nb", new_string: "a\nB\nc" }),
    call("Write", { file_path: "/b", content: "1\n2\n3\n4\n5\n6\n7\n8\n9\n10\n" }),
    call("Edit", { file_path: "/a", old_string: "x\ny\nz", new_string: "x" }),
    call("Edit", { file_path: "/a", old_string: "q", new_string: "r" }, { result: { at: "r", text: "no match", error: true } }),
  ];
  test("each name once, its count, failures, and the lines its edits changed; failed edits changed none", () => {
    const runs = foldLine(steps);
    expect(runs).toEqual([
      { name: "Bash", n: 2, failed: 1 },
      { name: "", n: 1, failed: 0 },
      { name: "Edit", n: 3, failed: 1, diff: { added: 2, taken: 3 } },
      { name: "Write", n: 1, failed: 0, diff: { added: 10, taken: 0 } },
    ]);
    expect(diffSum(runs)).toEqual({ added: 12, taken: 3 });
    expect(diffSum(foldLine(steps.slice(0, 3)))).toBeUndefined();
    expect(diffText({ added: 12, taken: 3 })).toBe("+12 −3");
    expect(diffText({ added: 10, taken: 0 })).toBe("+10");
    expect(diffText({ added: 0, taken: 4 })).toBe("−4");
  });
  test("foldSpan and foldKey stay stable across draft → running → completed steps", () => {
    const timed: Step[] = [
      { at: "1.0", kind: "tool", id: "toolu_1", name: "Bash", input: "{}", time: 1000, result: { at: "2.0", text: "ok", time: 2500 } },
      { at: "3.0", kind: "tool", id: "toolu_2", name: "Read", input: "{}", time: 3000, result: { at: "4.0", text: "ok", time: 5200 } },
    ];
    expect(foldSpan(timed)).toBe(4200);
    expect(foldKey([], [], [{ tool: { id: "toolu_1" } }])).toBe("fold:toolu_1");
    expect(foldKey([], [{ at: "1.0", kind: "tool", id: "toolu_1", name: "Bash" }])).toBe("fold:toolu_1");
    expect(foldKey(timed)).toBe("fold:toolu_1");
  });
});

describe("a shell call's sort", () => {
  test("past cd, variables, sudo, env, wrappers and comments; through pipes and bash -c", () => {
    expect(cmdOf("env -u X FOO=1 BAR='a b' git status")).toBe("git-status");
    expect(cmdOf("export X=1; cd /tmp && timeout 30 go test ./...")).toBe("test");
    expect(cmdOf("echo hi | ir send ab -")).toBe("ir-send");
    expect(cmdOf("cat log | grep err")).toBe("read");
    expect(cmdOf("X=$(git rev-parse HEAD) && git show $X")).toBe("git-diff");
    expect(cmdOf("(cd web && npm test)")).toBe("test");
    expect(cmdOf("# look\nls")).toBe("list");
    expect(cmdOf("bash -lc 'cd /x && git log -1'")).toBe("git-log");
    expect(cmdOf("for f in *.ts; do wc -l $f; done")).toBe("read");
  });
  test("from a call: Bash, pi's bash and Codex's exec_command and shell; other tools have none", () => {
    expect(cmdOfCall({ name: "Bash", input: JSON.stringify({ command: "git -C r commit -m x", description: "Commit" }) })).toBe("git-commit");
    expect(cmdOfCall({ name: "bash", input: JSON.stringify({ command: "ir wait ab" }) })).toBe("ir-wait");
    expect(cmdOfCall({ name: "exec_command", input: JSON.stringify({ cmd: "rg foo" }) })).toBe("search");
    expect(cmdOfCall({ name: "shell", input: JSON.stringify({ command: ["bash", "-lc", "go test ./..."] }) })).toBe("test");
    expect(cmdOfCall({ name: "Bash", input: '{"command":"curl -s http://x/a?q=1 | jq' })).toBe("net");
    expect(cmdOfCall({ name: "Grep", input: JSON.stringify({ pattern: "x" }) })).toBeUndefined();
    expect(cmdOfCall({ name: "Bash", input: JSON.stringify({ command: "frobnicate" }) })).toBeUndefined();
  });
  test("a call that only names the session (ir rename) is left out of the chat", () => {
    const r = (name: string, command: unknown) => renameOnly({ name, input: JSON.stringify({ command }) });
    expect(r("Bash", 'ir rename "会话命名"')).toBe(true);
    expect(r("exec_command", "bash -lc 'ir rename x'")).toBe(true);
    expect(r("shell", ["bash", "-lc", "ir rename x"])).toBe(true);
    expect(renameOnly({ name: "Bash", input: '{"command":"ir rename \\"会话' })).toBe(true);
    expect(r("Bash", "ir rename x && rm -rf y")).toBe(false);
    expect(r("Bash", "ir rename x > /tmp/y")).toBe(false);
    expect(r("Bash", "ir ls")).toBe(false);
    expect(r("Read", "ir rename x")).toBe(false);
    expect(r("Bash", 'ir api channel.update channel_id=self data.name="会话 命名"')).toBe(true);
    expect(r("Bash", "ir api channel.update channel_id=1a2b data.name=x")).toBe(true);
    expect(r("Bash", "ir api channel.update channel_id=1a2b channel_id=3c data.name=x")).toBe(false);
    expect(r("Bash", "ir api channel.update data.name=x")).toBe(false);
    expect(r("Bash", "ir api channel.update channel_id=self data.name=x _data.archived:=true")).toBe(false);
    expect(cmdOfCall({ name: "Bash", input: JSON.stringify({ command: "ir api message.create channel_id=1a2b _data.text=hi" }) })).toBe("ir-send");
    expect(cmdOfCall({ name: "Bash", input: JSON.stringify({ command: "ir api POST internal/sessions/1a2b/stop" }) })).toBe("ir-stop");
    expect(cmdOfCall({ name: "Bash", input: JSON.stringify({ command: "ir api channel.create _data.agent=claude _data.cwd=. _data.text=hi" }) })).toBe("ir-new");
    expect(cmdOfCall({ name: "Bash", input: JSON.stringify({ command: "ir api internal/files path==/tmp" }) })).toBe("ir-files");
    expect(cmdOfCall({ name: "Bash", input: JSON.stringify({ command: "ir api PATCH internal/guilds/3 name=x" }) })).toBe("ir-ws");
    expect(cmdOfCall({ name: "Bash", input: JSON.stringify({ command: "ir api channel.list --grep x" }) })).toBe("ir-find");
    expect(cmdOfCall({ name: "Bash", input: JSON.stringify({ command: "ir api channel.update channel_id=1a2b _data.archived:=false" }) })).toBe("ir-unarchive");
    expect(cmdOfCall({ name: "Bash", input: JSON.stringify({ command: "ir api message.list channel_id=1a2b" }) })).toBe("ir-read");
    // Iridium's own routes, by path and method (ir api help all).
    const api = (c: string) => cmdOfCall({ name: "Bash", input: JSON.stringify({ command: `ir api ${c}` }) });
    expect(api("POST internal/sessions _data.agent=claude _data.cwd=.")).toBe("ir-new");
    expect(api("internal/sessions _data.agent=claude")).toBe("ir-new");
    expect(api("GET internal/sessions/1a2b --wait")).toBe("ir-wait");
    expect(api("internal/sessions/1a2b")).toBe("ir-list");
    expect(api("POST internal/sessions/1a2b/interrupt")).toBe("ir-stop");
    expect(api("PUT internal/sessions/1a2b/model model=x")).toBe("ir-settings");
    expect(api("POST internal/sessions/1a2b/shell line=ls")).toBe("remote");
    expect(api("POST internal/machines/box/shell line=ls --wait")).toBe("remote");
    expect(api("POST internal/links path=/tmp/a.png")).toBe("ir-share");
    expect(api("POST internal/files/copy from=a to=b:c")).toBe("ir-files");
    expect(api("PUT internal/secrets/tok note=x --wait")).toBe("ir-secret");
    expect(api("GET internal/usage days==7")).toBe("ir-usage");
    expect(api("internal/apps")).toBe("ir-machines");
    expect(api("PUT internal/machines/host/access/home/x bash:=true")).toBe("ir-access");
    expect(api("POST internal/button id=c1 option=yes")).toBe("ir-answer");
    expect(api("message.delete channel_id=a message_id=b")).toBe("delete");
    const shown = folded([
      { at: "0", kind: "user", text: "go" },
      { at: "1", kind: "tool", id: "a", name: "Bash", input: JSON.stringify({ command: "ir rename x" }) },
      { at: "2", kind: "result", id: "a", text: "" },
      { at: "3", kind: "assistant", text: "ok" },
    ]);
    expect(shown.map((s) => s.kind)).toEqual(["user", "assistant"]);
  });
  test("a fold's run of one name counts its calls by sort, in order", () => {
    const think: Step = { at: "t", kind: "thinking", text: "hmm" };
    expect(runCmds([call("Bash", { command: "ir send a x" }), think, call("Read", { file_path: "/a" }), call("Bash", { command: "cd ~ && ir send b y" })], "Bash")).toEqual([{ cmd: "ir-send", n: 2, failed: false }]);
    expect(runCmds([call("Bash", { command: "ir send a x" }), call("Bash", { command: "git status" }), call("Bash", { command: "ir send a x" })], "Bash")).toEqual([{ cmd: "ir-send", n: 2, failed: false }, { cmd: "git-status", n: 1, failed: false }]);
    expect(runCmds([call("Bash", { command: "ir send a x" }), call("Bash", { command: "frobnicate" })], "Bash")).toEqual([{ cmd: "ir-send", n: 1, failed: false }, { cmd: undefined, n: 1, failed: false }]);
    expect(runCmds([call("Read", { file_path: "/a" }), call("Read", { file_path: "/b" })], "Read")).toEqual([{ cmd: undefined, n: 2, failed: false }]);
    expect(runCmds([call("Bash", { command: "cat a" }, { result: { at: "r", text: "no", error: true } }), call("Bash", { command: "cat b" })], "Bash")).toEqual([{ cmd: "read", n: 1, failed: true }, { cmd: "read", n: 1, failed: false }]);
  });
});

describe("a call's input as it is written", () => {
  test("the string fields so far, escapes read, one cut in an escape as written", () => {
    expect(partialInput('{"command":"ir send ab \\"hi')).toEqual({ command: 'ir send ab "hi' });
    expect(partialInput('{"file_path":"/a/b.ts","old_string":"x\\ny","new')).toEqual({ file_path: "/a/b.ts", old_string: "x\ny" });
    expect(partialInput('{"command":"echo \\')).toEqual({ command: "echo " });
    expect(partialInput("")).toEqual({});
  });
});

describe("an ir call's words (在哪干活)", () => {
  const bash = (command: string, result?: { text: string; error?: boolean }) => ({ name: "Bash", input: JSON.stringify({ command }), ...(result ? { result } : {}) });
  test("ir cp: from, to; each side a place as written, one not whole its words alone", () => {
    setOwnNode("Kumo-2");
    expect(cpOfCall(bash("ir cp /@ir/host@Kumo-2/./a.txt /@ir/kumo-mac@Kumo-2/~/"))).toEqual({ from: { at: "host@Kumo-2", path: "./a.txt" }, to: { at: "kumo-mac@Kumo-2", computer: "kumo-mac", path: "~/" } });
    expect(cpOfCall(bash("ir cp '/@ir/otae-2@Kumo-2/C/Code/x.log' /@ir/host@otae/tmp/x.log"))).toEqual({ from: { at: "otae-2@Kumo-2", computer: "otae-2", path: "/C/Code/x.log" }, to: { at: "host@otae", node: "otae", path: "/tmp/x.log" } });
    expect(cpOfCall(bash("ir cp ./a:b ~/c"))).toEqual({ from: { path: "./a:b" }, to: { path: "~/c" } });
    expect(cpOfCall(bash("ir cp /@ir/小机@Kumo-2/~/a.txt 'C:\\x'"))).toEqual({ from: { at: "小机@Kumo-2", computer: "小机", path: "~/a.txt" }, to: { path: "C:\\x" } });
    expect(cpOfCall(bash("ir cp a"))).toBeUndefined();
    expect(cpOfCall(bash("ir files ab"))).toBeUndefined();
    expect(argOf(bash("ir cp /@ir/host@Kumo-2/./a.txt /@ir/kumo-mac@Kumo-2/~/"))).toEqual({ arg: "/@ir/host@Kumo-2/./a.txt → /@ir/kumo-mac@Kumo-2/~/", code: true });
  });
  test("ir new: the session it printed first, its agent past the options; none before it is done or as it failed", () => {
    expect(newOfCall(bash("ir new --model x claude --machine m ~/x 'go 1a2b3c4d'", { text: "9f8e7d6c\nanswer" }))).toEqual({ id: "9f8e7d6c", agent: "claude" });
    expect(newOfCall(bash("ir api channel.create _data.agent=codex _data.cwd=. _data.text=hi", { text: "1f2e3d4c-aaaa-bbbb-cccc-000000000000\nok" }))).toEqual({ id: "1f2e3d4c-aaaa-bbbb-cccc-000000000000", agent: "codex" });
    expect(newOfCall(bash("ir new codex 'go'"))).toBeUndefined();
    expect(newOfCall(bash("ir new codex 'go'", { text: "no such agent", error: true }))).toBeUndefined();
    expect(newOfCall(bash("ir new codex 'go'", { text: "usage: ir new <agent>" }))).toBeUndefined();
    expect(newOfCall(bash("ir send ab 'go'", { text: "9f8e7d6c" }))).toBeUndefined();
  });
});

describe("unifiedDiff for Edit cards", () => {
  test("keeps shared prefix/suffix as context and marks middle deletions/additions", () => {
    expect(unifiedDiff("a\nb\nc\nd", "a\nb1\nb2\nd")).toEqual([
      { kind: "eq", line: "a" },
      { kind: "del", line: "b" },
      { kind: "del", line: "c" },
      { kind: "add", line: "b1" },
      { kind: "add", line: "b2" },
      { kind: "eq", line: "d" },
    ]);
  });
});

describe("selfStopped", () => {
  const stop = JSON.stringify({ command: "ir api POST internal/sessions/self/interrupt", description: "End turn" });
  const said = "The user doesn't want to proceed with this tool use. The tool use was rejected. Correction to the text above: this call was stopped while running, not refused before it ran.";
  const call = (input: string, text: string, error = true): Block => ({ at: "1.0", kind: "tool", id: "c", name: "Bash", input, result: { at: "2.0", text, error } });
  test("an agent stopping itself: no failure, paired here too", () => {
    expect(selfStopped(call(stop, said))).toBe(true);
    expect(selfStopped(call(stop.replace("/self/", "/0b5e2c1a-7d3f/"), said))).toBe(true); // by its id; self in older records
    const [s] = folded([{ at: "1.0", kind: "tool", id: "c", name: "Bash", input: stop }, { at: "2.0", kind: "result", id: "c", text: said, error: true }], false);
    expect(s?.kind).toBe("fold");
    expect(JSON.stringify(s)).not.toContain('"error":true');
  });
  test("its call answered with an error, or another call stopped: still a failure", () => {
    expect(selfStopped(call(stop, "Error: Exit code 1\nir: 403 forbidden"))).toBe(false);
    expect(selfStopped(call(JSON.stringify({ command: "sleep 100" }), said))).toBe(false);
    expect(selfStopped(call(stop, said, false))).toBe(false);
  });
});
