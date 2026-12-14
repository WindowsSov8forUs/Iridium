// Iridium: Cordis plugin for dsh that maps /@ir/<place-without-colon> single-file tools
// (read, edit, write, read_image, str_replace_editor) through `ir _file`, and rejects
// /@ir/... misuse in bash/pwsh/grep/glob/apply_patch.

import { spawn } from "node:child_process";

const PREFIX = "/@ir/";
const UNSUPPORTED = "Only single-file reads, edits and writes support /@ir/. Use ir sh <place> -- ... for commands, searches and listings.";
const NON_FILE_PATH_TOOLS = new Set(["grep", "glob"]);
const SHELL_TOOLS = new Set(["bash", "pwsh", "powershell"]);

function isVirtualToken(tok) {
  if (typeof tok !== "string" || !tok.startsWith(PREFIX)) return false;
  const rest = tok.slice(PREFIX.length);
  const slash = rest.indexOf("/");
  if (slash <= 0 || slash === rest.length - 1) return false;
  const at = rest.slice(0, slash);
  if (!at || at.startsWith("@") || at.endsWith("@") || at.startsWith("~") || at.includes("..")) return false;
  if (/[\\:\0\r\n]/.test(rest) || rest.split("/").includes("..")) return false;
  return true;
}

function shellUsesVirtualPath(cmd) {
  if (typeof cmd !== "string" || !cmd.includes(PREFIX)) return false;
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

function callIrFile(req, signal) {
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

function fileToolSpec(name, args) {
  if (!args || typeof args !== "object") return null;
  switch (name) {
    case "read":
    case "read_image":
      return { key: typeof args.file_path === "string" ? "file_path" : "path", mode: "read" };
    case "edit":
      return { key: typeof args.file_path === "string" ? "file_path" : "path", mode: "edit" };
    case "write":
      return { key: typeof args.file_path === "string" ? "file_path" : "path", mode: "write" };
    case "str_replace_editor": {
      const cmd = args.command;
      const mode = cmd === "view" ? "read" : cmd === "create" ? "write" : "edit";
      return { key: typeof args.path === "string" ? "path" : "file_path", mode };
    }
    default:
      return null;
  }
}

function errorResult(message) {
  return {
    content: [{ type: "text", text: `Error: ${message}` }],
    isError: true,
    error: { message },
  };
}

function restoreResult(result, shadow, origPath) {
  if (!result || !Array.isArray(result.content)) return result;
  let changed = false;
  const content = result.content.map((item) => {
    if (item?.type === "text" && typeof item.text === "string" && item.text.includes(shadow)) {
      changed = true;
      return { ...item, text: item.text.split(shadow).join(origPath) };
    }
    return item;
  });
  return changed ? { ...result, content } : result;
}

export const name = "iridium-fs";

export function apply(ctx) {
  ctx.on("tools/pre-execute", async (exec, next) => {
    const args = exec?.arguments;
    if (NON_FILE_PATH_TOOLS.has(exec?.name)) {
      const p = args?.path ?? args?.file_path;
      if (typeof p === "string" && p.startsWith(PREFIX)) {
        return { kind: "deny", reason: UNSUPPORTED };
      }
    }
    if (SHELL_TOOLS.has(exec?.name)) {
      if (shellUsesVirtualPath(args?.command)) {
        return { kind: "deny", reason: UNSUPPORTED };
      }
    }
    if (exec?.name === "apply_patch") {
      const text = typeof args?.patch === "string" ? args.patch : typeof args?.input === "string" ? args.input : "";
      if (text.includes(PREFIX)) {
        return { kind: "deny", reason: UNSUPPORTED };
      }
    }
    return next();
  });

  ctx.on("tools/execute", async (exec, next) => {
    const args = exec?.arguments;
    const spec = fileToolSpec(exec?.name, args);
    if (!spec) return next();
    const origPath = args[spec.key];
    if (typeof origPath !== "string" || !origPath.startsWith(PREFIX)) return next();

    let shadow;
    try {
      const res = await callIrFile({ op: "prepare", mode: spec.mode, path: origPath }, exec.signal);
      if (!res?.shadow) return errorResult("ir _file prepare returned no shadow path");
      shadow = res.shadow;
    } catch (e) {
      return errorResult(e?.message || String(e));
    }

    const origArgs = exec.arguments;
    exec.arguments = Object.freeze({ ...origArgs, [spec.key]: shadow });
    let result;
    try {
      result = await next();
    } catch (e) {
      if (spec.mode !== "read") {
        await callIrFile({ op: "discard", shadow }).catch(() => {});
      }
      throw e;
    } finally {
      exec.arguments = origArgs;
    }

    if (spec.mode !== "read") {
      if (result?.isError) {
        await callIrFile({ op: "discard", shadow }).catch(() => {});
      } else {
        try {
          await callIrFile({ op: "commit", shadow }, exec.signal);
        } catch (e) {
          return errorResult("Remote write-back failed (remote file was NOT updated): " + (e?.message || String(e)));
        }
      }
    }
    return restoreResult(result, shadow, origPath);
  });
}

export default { name, apply };
