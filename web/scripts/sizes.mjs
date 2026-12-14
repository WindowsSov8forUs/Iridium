// The build's sizes (plan "弱网"), said after `npm run build` from what it wrote: the first screen's, the chat's
// (loaded only when opened, its libraries apart from the first screen's) and the math renderer's (loaded only for
// math), as text, with no mark to be past (kumo, 2026-11-23). It fails only when a part loaded later is in the
// first screen after all, or is missing from the list fetched ahead once idle.
import { existsSync, readdirSync, readFileSync, rmSync, statSync } from "node:fs";
import { join } from "node:path";
import { brotliDecompressSync, gzipSync } from "node:zlib";

const out = join(import.meta.dirname, "../../internal/webui/dist");
const manifest = JSON.parse(readFileSync(join(out, ".vite/manifest.json"), "utf8"));
const html = readFileSync(join(out, "index.html"), "utf8");
const later = /<meta name="later" content="([^"]*)"/.exec(html)[1].split(" ");

const has = (f) => existsSync(join(out, f)) || existsSync(join(out, `${f}.br`));
const read = (f) => (existsSync(join(out, f)) ? readFileSync(join(out, f)) : brotliDecompressSync(readFileSync(join(out, `${f}.br`))));
const gz = (f) => gzipSync(read(f), { level: 9 }).length;
const kb = (fs) => [...fs].reduce((n, f) => n + gz(f), 0) / 1024;
const text = (fs) => [...fs].map((f) => read(f).toString("utf8")).join("\n");
/** A chunk's files with all it imports statically, and their styles. */
function files(key, into = new Set()) {
  const c = manifest[key];
  if (into.has(c.file)) return into;
  into.add(c.file);
  c.css?.forEach((f) => into.add(f));
  c.imports?.forEach((k) => files(k, into));
  return into;
}
const say = (what, size, unit = "gzipped") => process.stdout.write(`${what} ${size.toFixed(1)}KB ${unit}\n`);
const wrong = [];
const want = (ok, what) => ok || wrong.push(what);

const first = files("index.html");
const chat = files("src/chat/chat.tsx");
const firstJs = text(first);
say("first screen", kb(first) + ["index.html", "favicon.svg", "theme.js"].filter(has).reduce((n, f) => n + gz(f), 0) / 1024);
want(!firstJs.includes("data-streamdown"), "the chat's Markdown is in the first screen");
want(!firstJs.includes('unique "key" prop'), "React's development build");

const chatOnly = [...chat].filter((f) => !first.has(f));
say("chat", kb(chatOnly));
want(manifest["src/chat/chat.tsx"].isDynamicEntry, "the chat is not loaded apart");
for (const f of chatOnly) want(later.includes(`/${f}`), `${f} (the chat's) not fetched ahead`);
for (const f of first) want(!later.includes(`/${f}`), `${f} (the first screen's) listed to fetch ahead`);

const math = [...files("src/chat/math-render.ts")].filter((f) => !first.has(f) && !chat.has(f));
say("math", kb(math));
want(!text(first).includes("application/x-tex") && !text(chat).includes("application/x-tex"), "the math renderer is in the first screen or the chat");
const face = readdirSync(join(out, "assets")).find((f) => /^noto-sans-math.*\.woff2$/.test(f));
if (face) say("math face", statSync(join(out, "assets", face)).size / 1024, "woff2");

const diagrams = Object.values(manifest).filter((c) => c.file.startsWith("assets/lib-diagram"));
for (const { file } of diagrams) want(!first.has(file) && !chat.has(file) && !html.includes(file), `${file} (diagrams) loaded before a diagram`);

// Build manifest is only for this check; never embed it into the Go binary via all:dist.
rmSync(join(out, ".vite"), { recursive: true, force: true });

if (wrong.length) {
  console.error("web/scripts/sizes.mjs:\n  " + wrong.join("\n  "));
  process.exit(1);
}
