import { copyFileSync, readdirSync, readFileSync, renameSync, statSync, writeFileSync } from "node:fs";

const output = new URL("../../internal/desktop/assets/ui/", import.meta.url);
renameSync(new URL("app.html", output), new URL("index.html", output));
copyFileSync(new URL("../public/theme.js", import.meta.url), new URL("theme.js", output));
writeFileSync(new URL(".gitkeep", output), "");

// Guard appwin against re-coupling to main-app i18n dictionaries, store, or @tanstack/query-core.
const assets = new URL("assets/", output);
const jsFiles = readdirSync(assets).filter((f) => f.endsWith(".js"));
if (jsFiles.length !== 1) {
  throw new Error(`appwin expected 1 JS bundle, got ${jsFiles.length}: ${jsFiles.join(", ")}`);
}
const jsPath = new URL(jsFiles[0], assets);
const bytes = statSync(jsPath).size;
if (bytes > 480 * 1024) {
  throw new Error(`appwin JS bundle grew to ${(bytes / 1024).toFixed(1)} KiB (limit 480 KiB)`);
}
const code = readFileSync(jsPath, "utf8");
for (const leaked of ["session.new", "needsElsewhere", "replaceEqualDeep", "QueryClient"]) {
  if (code.includes(leaked)) {
    throw new Error(`appwin JS bundle leaked main-app dependency marker: ${leaked}`);
  }
}
