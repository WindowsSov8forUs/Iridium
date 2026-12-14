// Iridium's remote single-file passthrough extension for pi.
// Intercepts /@ir/<place-without-colon> paths on read/edit/write via `ir _file`,
// mutating event.input.path to the local shadow file and committing back in tool_result.
// Loaded after approval.ts (when mode is "ask") so approval sees the readable /@ir/... path first.

import { spawn } from "node:child_process";

const PREFIX = "/@ir/";
const UNSUPPORTED = "Only single-file reads, edits and writes support /@ir/. Use ir sh <place> -- ... for commands, searches and listings.";
const FILE_MODES: Record<string, "read" | "edit" | "write"> = { read: "read", edit: "edit", write: "write" };
const NON_FILE_PATH_TOOLS = new Set(["grep", "find", "ls"]);
const SHELL_TOOLS = new Set(["bash", "powershell"]);

function isVirtualToken(tok: string): boolean {
  if (!tok.startsWith(PREFIX)) return false;
  const rest = tok.slice(PREFIX.length);
  const slash = rest.indexOf("/");
  if (slash <= 0 || slash === rest.length - 1) return false;
  const at = rest.slice(0, slash);
  if (!at || at.startsWith("@") || at.endsWith("@") || at.startsWith("~") || at.includes("..")) return false;
  if (/[\\:\0\r\n]/.test(rest) || rest.split("/").includes("..")) return false;
  return true;
}

function shellUsesVirtualPath(cmd: string): boolean {
  if (!cmd.includes(PREFIX)) return false;
  for (const seg of cmd.split(/[;|&`\n]+/)) {
    const tokens = seg.match(/(?:[^\s"']+|"[^"]*"|'[^']*')+/g) || [];
    let i = 0;
    while (i < tokens.length && /^[A-Za-z_][A-Za-z0-9_]*=/.test(tokens[i])) {
      const val = tokens[i].slice(tokens[i].indexOf("=") + 1).replace(/^["']|["']$/g, "");
      if (isVirtualToken(val)) return true;
      i++;
    }
    if (i >= tokens.length) continue;
    const prog = tokens[i].replace(/^["']|["']$/g, "").replace(/^.*[\\/]/, "").replace(/\.exe$/i, "").toLowerCase();
    if (prog === "ir" || prog === "iridium") continue;
    for (const raw of tokens.slice(i)) {
      const w = raw.replace(/^["']|["']$/g, "");
      if (isVirtualToken(w)) return true;
      const eq = w.indexOf("=");
      if (eq > 0 && isVirtualToken(w.slice(eq + 1).replace(/^["']|["']$/g, ""))) return true;
      const redir = w.replace(/^[<>]+/, "");
      if (redir !== w && isVirtualToken(redir.replace(/^["']|["']$/g, ""))) return true;
    }
  }
  return false;
}

function callIrFile(req: Record<string, unknown>, signal?: AbortSignal): Promise<any> {
  return new Promise((resolve, reject) => {
    const child = spawn("ir", ["_file"], { stdio: ["pipe", "pipe", "pipe"], signal });
    let out = "";
    let err = "";
    child.stdout.setEncoding("utf8");
    child.stderr.setEncoding("utf8");
    child.stdout.on("data", (d) => { out += d; });
    child.stderr.on("data", (d) => { err += d; });
    child.on("error", (e) => reject(e));
    child.on("close", (code) => {
      if (code !== 0) {
        reject(new Error(err.trim() || `ir _file exited with status ${code}`));
        return;
      }
      try {
        resolve(out.trim() ? JSON.parse(out) : {});
      } catch (e) {
        reject(new Error(`invalid ir _file response: ${e}`));
      }
    });
    child.stdin.end(JSON.stringify(req));
  });
}

export default function (pi: any) {
  const pending = new Map<string, { origPath: string; shadow: string; writeBack: boolean }>();

  pi.on("tool_call", async (event: any, ctx: any) => {
    const mode = FILE_MODES[event.toolName];
    if (mode) {
      const p = event.input?.path;
      if (typeof p !== "string" || !p.startsWith(PREFIX)) return;
      try {
        const res = await callIrFile({ op: "prepare", mode, path: p }, ctx?.signal);
        if (!res?.shadow) return { block: true, reason: "ir _file prepare returned no shadow path" };
        pending.set(event.toolCallId, { origPath: p, shadow: res.shadow, writeBack: mode !== "read" });
        event.input.path = res.shadow;
        return;
      } catch (e: any) {
        return { block: true, reason: e?.message || String(e) };
      }
    }
    if (NON_FILE_PATH_TOOLS.has(event.toolName)) {
      const p = event.input?.path;
      if (typeof p === "string" && p.startsWith(PREFIX)) {
        return { block: true, reason: UNSUPPORTED };
      }
    }
    if (SHELL_TOOLS.has(event.toolName)) {
      const cmd = event.input?.command;
      if (typeof cmd === "string" && shellUsesVirtualPath(cmd)) {
        return { block: true, reason: UNSUPPORTED };
      }
    }
  });

  pi.on("tool_result", async (event: any, ctx: any) => {
    const rec = pending.get(event.toolCallId);
    if (!rec) return;
    pending.delete(event.toolCallId);
    if (rec.writeBack) {
      if (event.isError) {
        await callIrFile({ op: "discard", shadow: rec.shadow }).catch(() => {});
      } else {
        try {
          await callIrFile({ op: "commit", shadow: rec.shadow }, ctx?.signal);
        } catch (e: any) {
          return {
            isError: true,
            content: [{ type: "text", text: "Remote write-back failed (remote file was NOT updated): " + (e?.message || String(e)) }],
          };
        }
      }
    }
    if (Array.isArray(event.content)) {
      let changed = false;
      const content = event.content.map((item: any) => {
        if (item?.type === "text" && typeof item.text === "string" && item.text.includes(rec.shadow)) {
          changed = true;
          return { ...item, text: item.text.split(rec.shadow).join(rec.origPath) };
        }
        return item;
      });
      if (changed) {
        const res: Record<string, unknown> = { content };
        if (event.structuredContent !== undefined) res.structuredContent = event.structuredContent;
        return res;
      }
    }
  });
}
