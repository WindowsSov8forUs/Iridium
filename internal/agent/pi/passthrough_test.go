package pi

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestPassthroughExtensionRuntime(t *testing.T) {
	t.Parallel()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not found")
	}
	dir := t.TempDir()
	extPath := filepath.Join(dir, PassthroughFile)
	if err := os.WriteFile(extPath, passthroughSource, 0o600); err != nil {
		t.Fatal(err)
	}
	// Fake `ir` script that logs requests and simulates _file responses.
	logPath := filepath.Join(dir, "ir.log")
	binDir := filepath.Join(dir, "bin")
	if err := os.Mkdir(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	fakeIr := `#!/usr/bin/env node
import fs from "node:fs";
const input = fs.readFileSync(0, "utf8");
fs.appendFileSync(` + "`" + logPath + "`" + `, input + "\n");
const req = JSON.parse(input);
if (req.op === "prepare") {
  if (req.path.includes("conflict")) {
    process.stderr.write("file changed remotely\n");
    process.exit(1);
  }
  process.stdout.write(JSON.stringify({ shadow: "/tmp/ir-shadow/fake" + req.path }));
  process.exit(0);
}
if (req.op === "commit") {
  if (req.shadow.includes("failcommit")) {
    process.stderr.write("remote write conflict\n");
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
	irBin := filepath.Join(binDir, "ir")
	if err := os.WriteFile(irBin, []byte(fakeIr), 0o755); err != nil {
		t.Fatal(err)
	}

	driver := `
import assert from "node:assert/strict";
import ext from ` + strconv.Quote(extPath) + `;

const handlers = {};
ext({ on(ev, fn) { handlers[ev] = fn; } });

// 1. Read virtual path rewrites input.path and restores shadow in result
const readEv = { toolCallId: "c1", toolName: "read", input: { path: "/@ir/host@Kumo-2/home/a.go" } };
const r1 = await handlers.tool_call(readEv, {});
assert.equal(r1, undefined);
assert.equal(readEv.input.path, "/tmp/ir-shadow/fake/@ir/host@Kumo-2/home/a.go");
const rr1 = await handlers.tool_result({ toolCallId: "c1", toolName: "read", isError: false, content: [{ type: "text", text: "Read /tmp/ir-shadow/fake/@ir/host@Kumo-2/home/a.go" }] }, {});
assert.equal(rr1.content[0].text, "Read /@ir/host@Kumo-2/home/a.go");

// 2. Edit prepares, commits on success
const editEv = { toolCallId: "c2", toolName: "edit", input: { path: "/@ir/host@Kumo-2/home/a.go" } };
assert.equal(await handlers.tool_call(editEv, {}), undefined);
assert.equal(await handlers.tool_result({ toolCallId: "c2", toolName: "edit", isError: false, content: [] }, {}), undefined);

// 3. Edit failure discards shadow
const failEv = { toolCallId: "c3", toolName: "edit", input: { path: "/@ir/host@Kumo-2/home/b.go" } };
assert.equal(await handlers.tool_call(failEv, {}), undefined);
await handlers.tool_result({ toolCallId: "c3", toolName: "edit", isError: true, content: [] }, {});

// 4. Commit failure turns tool_result into error
const badCommit = { toolCallId: "c4", toolName: "write", input: { path: "/@ir/host@Kumo-2/home/failcommit.go" } };
assert.equal(await handlers.tool_call(badCommit, {}), undefined);
const cr = await handlers.tool_result({ toolCallId: "c4", toolName: "write", isError: false, content: [] }, {});
assert.equal(cr.isError, true);
assert.match(cr.content[0].text, /remote write conflict/);

// 5. Conflict on prepare blocks tool_call
const confEv = { toolCallId: "c5", toolName: "edit", input: { path: "/@ir/host@Kumo-2/home/conflict.go" } };
const confRes = await handlers.tool_call(confEv, {});
assert.equal(confRes.block, true);
assert.match(confRes.reason, /file changed remotely/);

// 6. Grep/Bash misuse blocked; git commit prose allowed
assert.equal((await handlers.tool_call({ toolCallId: "c6", toolName: "grep", input: { path: "/@ir/host@Kumo-2/src" } }, {})).block, true);
assert.equal((await handlers.tool_call({ toolCallId: "c7", toolName: "bash", input: { command: "cat /@ir/host@Kumo-2/etc/hosts" } }, {})).block, true);
assert.equal(await handlers.tool_call({ toolCallId: "c8", toolName: "bash", input: { command: "git commit -m \"support /@ir/<place>\"" } }, {}), undefined);
assert.equal(await handlers.tool_call({ toolCallId: "c9", toolName: "read", input: { path: "/local/file.go" } }, {}), undefined);
console.log("PI_EXT_OK");
`
	driverPath := filepath.Join(dir, "driver.mjs")
	if err := os.WriteFile(driverPath, []byte(driver), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(node, driverPath)
	cmd.Env = append(os.Environ(), "PATH="+binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	out, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "PI_EXT_OK") {
		t.Fatalf("node runtime test failed: %v\n%s", err, string(out))
	}
	logBytes, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	logText := string(logBytes)
	for _, want := range []string{`"mode":"read"`, `"mode":"edit"`, `"mode":"write"`, `"op":"commit"`, `"op":"discard"`} {
		if !strings.Contains(logText, want) {
			t.Errorf("ir _file log missing %s:\n%s", want, logText)
		}
	}
}
