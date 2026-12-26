/// <reference types="vitest/config" />
// The web app (docs/web.md). `npm run build` writes it to internal/webui/dist, which
// the Go binary embeds (internal/webui): hashed files under assets/ kept for good, the HTML asked
// afresh, each script, style and WebAssembly module stored only as its brotli (x.br).
import tailwindcss from "@tailwindcss/vite";
import react from "@vitejs/plugin-react";
import { dirname, join } from "node:path";
import { precompress } from "./precompress.ts";
import { defineConfig, type Plugin } from "vite";

/** A package's module, or a bundler's helper: what goes in the libraries' files, apart from ours. Not
 *  the icons: which of them a part uses changes with our code, and would rename the libraries' files. */
const LIB = /node_modules(?!\/lucide-react\/)|^\0/;

/** @jsquash/webp checks wasm-feature-detect simd() and falls back to ./codec/enc/webp_enc.js;
 *  fixed-width WebAssembly SIMD is Baseline across all engines Iridium runs on, so point that
 *  branch to webp_enc_simd.js and omit the unreachable non-SIMD JS + WASM copy. */
function simdOnlyWebp(): Plugin {
  return {
    name: "iridium-simd-only-webp",
    enforce: "pre",
    resolveId(source, importer) {
      if (importer?.replaceAll("\\", "/").includes("/node_modules/@jsquash/webp/") && source === "./codec/enc/webp_enc.js") {
        return join(dirname(importer), "codec/enc/webp_enc_simd.js");
      }
      return null;
    },
  };
}

/** lucide's icons drawn by src/icon.ts: each its strokes in one path, by one component. */
function iconsInOne(): Plugin {
  return {
    name: "iridium-icons-in-one",
    enforce: "pre",
    resolveId(source, importer) {
      return source === "../createLucideIcon.mjs" && importer?.replaceAll("\\", "/").includes("/lucide-react/dist/esm/icons/") ? join(import.meta.dirname, "src/icon.ts") : null;
    },
  };
}

/** micromark's syntax extensions merged once for each list of them (src/markdown-syntax.ts), not at each text read. */
function syntaxOnce(): Plugin {
  return {
    name: "iridium-syntax-once",
    enforce: "pre",
    resolveId(source, importer) {
      return source === "micromark-util-combine-extensions" && importer?.replaceAll("\\", "/").includes("/node_modules/micromark/") ? join(import.meta.dirname, "src/markdown-syntax.ts") : null;
    },
  };
}

/** The parts that come only as they are opened (src/app.tsx), the chat first: their files the first
 *  screen does not load go in a <meta name="later"> the page fetches ahead once idle (src/prefetch.ts). */
const LATER = ["/src/chat/chat.tsx", "/src/home/home.tsx", "/src/settings.tsx", "/src/manage.tsx", "/src/jump.tsx", "/src/secret.tsx"];

/** LATER's files, in a <meta name="later">, and the home page's in a <meta name="home">. */
function later(): Plugin {
  return {
    name: "iridium-later",
    apply: "build",
    transformIndexHtml: {
      order: "post",
      handler(_, { bundle, path, chunk }) {
        if (path !== "/index.html") return [];
        const files = (from: string[], into = new Set<string>()): Set<string> => {
          for (const name of from) {
            const c = bundle![name];
            if (c?.type !== "chunk" || into.has(name)) continue;
            into.add(name);
            c.viteMetadata?.importedCss.forEach((css) => into.add(css));
            files(c.imports, into);
          }
          return into;
        };
        const chunks = Object.values(bundle!).flatMap((c) => (c.type === "chunk" ? [c] : []));
        const part = (...ends: string[]) => ends.flatMap((p) => chunks.filter((c) => c.facadeModuleId?.endsWith(p)).map((c) => c.fileName));
        const loaded = files(chunk ? [chunk.fileName] : []);
        const later = new Set<string>();
        for (const p of LATER) files(part(p), later);
        const said = (all: Set<string>) =>
          [...all]
            .filter((f) => !loaded.has(f))
            .map((f) => `/${f}`)
            .join(" ");
        // The home page's own part and its two workers: asked for with the page that opens on it (public/theme.js).
        const home = files(part("/src/home/home.tsx"));
        for (const [name, c] of Object.entries(bundle!)) if (c.type === "asset" && /(planet|stage)-engine-[^/]*\.js$/.test(name)) home.add(name);
        return [
          { tag: "meta", attrs: { name: "home", content: said(home) }, injectTo: "head-prepend" },
          { tag: "meta", attrs: { name: "later", content: said(later) }, injectTo: "head" },
        ];
      },
    },
  };
}

const api = process.env.IR_API ?? "http://127.0.0.1:7810";

/** The dev server's page is told its node as the daemon's is (internal/webui: <meta name="ir-node">),
 *  asked of the daemon it stands in front of (its /me, as this machine). */
function irNode(): Plugin {
  let node: Promise<string> | undefined;
  return {
    name: "ir-node",
    apply: "serve",
    async transformIndexHtml() {
      node ??= fetch(`${api}/v1/internal/me`).then(async (r) => {
        if (!r.ok) throw new Error(`${api}/v1/internal/me: ${r.status}`);
        return ((await r.json()) as { node: string }).node;
      });
      return [{ tag: "meta", attrs: { name: "ir-node", content: await node }, injectTo: "head-prepend" }];
    },
  };
}

export default defineConfig({
  plugins: [simdOnlyWebp(), iconsInOne(), syntaxOnce(), react(), tailwindcss(), precompress(), later(), irNode()],
  // A module worker (chat/squeeze.worker.ts): it loads its encoder as it is first asked.
  worker: { format: "es", plugins: () => [simdOnlyWebp()] },
  build: {
    outDir: "../internal/webui/dist",
    emptyOutDir: true,
    manifest: true,
    chunkSizeWarningLimit: 1024, // scripts/sizes.mjs guards what is sent
    rolldownOptions: {
      input: { index: `${import.meta.dirname}/index.html` },
      output: {
        // The libraries apart from our code, so an update that changes only ours keeps their files'
        // names: those of the first screen in one file, those two or more later parts share in
        // another, and each part's own in its own.
        codeSplitting: {
          groups: [
            { name: "lib", test: LIB, tags: ["$initial"], priority: 2 },
            // Many Mermaid diagram types share large dependencies, but only with other diagrams.
            { name: "lib-diagram", test: /node_modules\/mermaid\//, entriesAware: true, priority: 2 },
            // Temml is shared only between math-render.ts and Mermaid's katex-temml shim, never chat.
            { name: "lib-math", test: /node_modules\/temml\//, entriesAware: true, priority: 2 },
            { name: "lib-shared", test: LIB, minShareCount: 2, priority: 1 },
            { name: "lib", test: LIB, entriesAware: true },
          ],
        },
      },
    },
  },
  // The files a script names (what a part loads ahead), by the script's own address: a public link's
  // view takes them from under its link, the panel from /assets/ as before.
  experimental: { renderBuiltUrl: (_, { hostType }) => (hostType === "js" ? { relative: true } : undefined) },
  resolve: {
    alias: {
      // Streamdown imports rehype-raw for its default plugins, which src/chat/markdown.tsx turns off:
      // a big part of the chat's libraries, never run (Rhodium #356).
      "rehype-raw": `${import.meta.dirname}/src/chat/no-raw.ts`,
      // Mermaid imports katex only for MathML node labels; reuse Temml instead of bundling KaTeX.
      katex: `${import.meta.dirname}/src/chat/katex-temml.ts`,
    },
  },
  server: {
    host: "127.0.0.1",
    port: 7820,
    // Allow reading files from the repo root in dev/vitest (user guide lives in src/guidetopics.ts).
    fs: { allow: [".."] },
    // The daemon's own guard takes the page's Host and Origin as they are: keep the Host.
    proxy: {
      "/_ir": { target: api, changeOrigin: false },
      // Satori with ir and Iridium's own /v1/internal (the event stream a WebSocket).
      "/v1": { target: api, changeOrigin: false, ws: true },
    },
  },
  test: {
    environment: "happy-dom",
    server: { deps: { inline: ["mermaid"] } },
    include: ["test/**/*.test.{ts,tsx}"],
    // This Iridium is the node "home" (setup.ts: the page's <meta name="ir-node">).
    setupFiles: ["test/setup.ts"],
    testTimeout: 120_000,
  },
});
