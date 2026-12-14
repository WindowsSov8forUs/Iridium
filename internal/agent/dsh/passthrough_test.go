package dsh

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/kumoSleeping/iridium/internal/agent"
)

func TestPassthroughPatchAndRuntime(t *testing.T) {
	t.Parallel()
	// 1. Verify Spawn writes dsh-fs.mjs and inserts iridium-fs into dsh-patch.yml.
	bin := fakeDsh(t)
	state := t.TempDir()
	pf := filepath.Join(state, "system-prompt.md")
	_ = os.WriteFile(pf, []byte("hello"), 0o600)
	d := New(Options{})
	if _, err := d.Spawn(agent.SpawnOptions{Session: "s1", Cwd: "/w", Env: []string{"PATH=" + bin}, Program: "dsh", SystemPromptFile: pf}); err != nil {
		t.Fatal(err)
	}
	patchBytes, err := os.ReadFile(filepath.Join(state, PatchFile))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(patchBytes), "id: iridium-fs") || !strings.Contains(string(patchBytes), PassthroughFile) {
		t.Fatalf("patch missing iridium-fs:\n%s", string(patchBytes))
	}
	if _, err := os.Stat(filepath.Join(state, PassthroughFile)); err != nil {
		t.Fatalf("missing %s: %v", PassthroughFile, err)
	}

	// 2. Verify passthrough.mjs runs under real Node with a mock Cordis ctx and fake ir binary.
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not found")
	}
	dir := t.TempDir()
	modPath := filepath.Join(dir, PassthroughFile)
	if err := os.WriteFile(modPath, passthroughSource, 0o600); err != nil {
		t.Fatal(err)
	}
	logPath := filepath.Join(dir, "ir.log")
	binDir := filepath.Join(dir, "bin")
	if err := os.Mkdir(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	fakeIr := `#!/usr/bin/env node
import fs from "node:fs";
const input = fs.readFileSync(0, "utf8");
fs.appendFileSync(` + strconv.Quote(logPath) + `, input + "\n");
const req = JSON.parse(input);
if (req.op === "prepare") {
  if (req.path.includes("conflict")) {
    process.stderr.write("remote changed\n");
    process.exit(1);
  }
  process.stdout.write(JSON.stringify({ shadow: "/tmp/ir-shadow/fake" + req.path }));
  process.exit(0);
}
if (req.op === "commit") {
  if (req.shadow.includes("failcommit")) {
    process.stderr.write("write-back failed\n");
    process.exit(1);
  }
  process.stdout.write(JSON.stringify({ text: "Saved" }));
  process.exit(0);
}
if (req.op === "discard") {
  process.stdout.write(JSON.stringify({ text: "" }));
  process.exit(0);
}
process.exit(1);
`
	if err := os.WriteFile(filepath.Join(binDir, "ir"), []byte(fakeIr), 0o755); err != nil {
		t.Fatal(err)
	}

	driver := `
import assert from "node:assert/strict";
import plugin from ` + strconv.Quote(modPath) + `;

const hooks = {};
plugin.apply({ on(ev, fn) { hooks[ev] = fn; } });

// 1. tools/pre-execute blocks grep/glob/bash/apply_patch on /@ir/..., allows git commit prose
const pre = (name, args) => hooks["tools/pre-execute"]({ name, arguments: args }, () => Promise.resolve({ kind: "allow" }));
assert.equal((await pre("grep", { path: "/@ir/host@Kumo-2/src" })).kind, "deny");
assert.equal((await pre("glob", { path: "/@ir/host@Kumo-2/src" })).kind, "deny");
assert.equal((await pre("bash", { command: "cat /@ir/host@Kumo-2/etc/hosts" })).kind, "deny");
assert.equal((await pre("apply_patch", { patch: "*** Update File: /@ir/host@Kumo-2/a.go" })).kind, "deny");
assert.equal((await pre("bash", { command: "git commit -m \"add /@ir/<place>\"" })).kind, "allow");

// 2. tools/execute swaps frozen arguments for read/edit/write/read_image and restores result text
let seenPath = "";
const runExec = async (name, args, body) => {
  const exec = { name, arguments: Object.freeze(args), signal: new AbortController().signal };
  const res = await hooks["tools/execute"](exec, async () => {
    seenPath = exec.arguments.file_path ?? exec.arguments.path;
    return body(exec.arguments);
  });
  return { res, restoredArgs: exec.arguments };
};

const r1 = await runExec("read", { file_path: "/@ir/host@Kumo-2/home/a.go" }, (a) => ({
  isError: false, content: [{ type: "text", text: "Read " + a.file_path }]
}));
assert.equal(seenPath, "/tmp/ir-shadow/fake/@ir/host@Kumo-2/home/a.go");
assert.equal(r1.restoredArgs.file_path, "/@ir/host@Kumo-2/home/a.go");
assert.equal(r1.res.content[0].text, "Read /@ir/host@Kumo-2/home/a.go");

// 3. edit commits on success, discards on error
const r2 = await runExec("edit", { file_path: "/@ir/host@Kumo-2/home/a.go" }, () => ({ isError: false, content: [] }));
assert.equal(r2.res.isError, false);

const r3 = await runExec("edit", { file_path: "/@ir/host@Kumo-2/home/b.go" }, () => ({ isError: true, content: [{ type: "text", text: "not found" }] }));
assert.equal(r3.res.isError, true);

// 4. commit failure surfaces as isError
const r4 = await runExec("write", { file_path: "/@ir/host@Kumo-2/home/failcommit.go" }, () => ({ isError: false, content: [] }));
assert.equal(r4.res.isError, true);
assert.match(r4.res.content[0].text, /write-back failed/);

// 5. prepare conflict returns error without calling body
let bodyCalled = false;
const r5 = await runExec("edit", { file_path: "/@ir/host@Kumo-2/home/conflict.go" }, () => { bodyCalled = true; return { isError: false, content: [] }; });
assert.equal(bodyCalled, false);
assert.equal(r5.res.isError, true);
assert.match(r5.res.content[0].text, /remote changed/);

// 6. str_replace_editor view/create/str_replace
await runExec("str_replace_editor", { command: "create", path: "/@ir/host@Kumo-2/home/c.go" }, () => ({ isError: false, content: [] }));

console.log("DSH_PLUGIN_OK");
`
	driverPath := filepath.Join(dir, "driver.mjs")
	if err := os.WriteFile(driverPath, []byte(driver), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(node, driverPath)
	cmd.Env = append(os.Environ(), "PATH="+binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	out, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "DSH_PLUGIN_OK") {
		t.Fatalf("dsh node runtime test failed: %v\n%s", err, string(out))
	}
	logBytes, _ := os.ReadFile(logPath)
	logText := string(logBytes)
	for _, want := range []string{`"mode":"read"`, `"mode":"edit"`, `"mode":"write"`, `"op":"commit"`, `"op":"discard"`} {
		if !strings.Contains(logText, want) {
			t.Errorf("ir _file log missing %s:\n%s", want, logText)
		}
	}
}
