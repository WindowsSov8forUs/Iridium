// What a file shows as when pressed (2026-11-12), pure for tests: its kind of preview by
// its name, else its type; its first bytes as text (UTF-8, UTF-16 BOM, GB18030 fallback), if they
// are; a table's rows.

/** How a file previews: Markdown drawn, a table, code in colours, plain text, SVG image/source,
 *  PDF embedded, an Office file's words, tables and pictures as the server reads them, or native
 *  video/audio playback; none, it downloads. */
export type PreviewKind = "markdown" | "mermaid" | "html" | "svg" | "csv" | "tsv" | "code" | "text" | "pdf" | "office" | "video" | "audio";

export type TextEncoding = "utf-8" | "gb18030" | "utf-16le" | "utf-16be";

/** At most this much of a file is fetched to preview it. */
export const PREVIEW_BYTES = 1 << 20;
/** At most this many rows of a table are drawn. */
export const PREVIEW_ROWS = 5000;

const TEXT = new Set(["txt", "text", "log", "out", "err"]);
const VIDEO = new Set(["mp4", "m4v", "webm", "ogv", "mov", "mkv", "avi", "3gp"]);
const AUDIO = new Set(["mp3", "m4a", "aac", "wav", "ogg", "oga", "opus", "flac", "aif", "aiff", "weba"]);
// The names internal/office reads (office.Is).
const OFFICE = new Set(["docx", "docm", "dotx", "dotm", "xlsx", "xlsm", "xltx", "xltm", "pptx", "pptm", "ppsx", "ppsm", "potx", "potm"]);
// Code and config, coloured where hl.tsx knows the language.
const CODE = new Set(
  (
    "js jsx mjs cjs ts tsx mts cts go rs py pyi rb java kt kts scala c h cc cpp cxx hpp hh cs swift m mm php pl lua r dart zig nim ex exs erl hs ml clj " +
    "sh bash zsh fish ps1 psm1 bat cmd css scss sass less html htm xhtml xml xsl vue svelte astro json jsonc json5 jsonl ndjson yaml yml toml ini cfg conf " +
    "env properties sql graphql gql proto diff patch tf hcl nix gradle cmake mk make dockerfile containerfile gitignore gitattributes editorconfig lock csproj sln"
  ).split(" "),
);
// Files known by their whole name.
const NAMED = new Set(["dockerfile", "containerfile", "makefile", "gnumakefile", "cmakelists.txt", "license", "readme", "procfile", "justfile", "vagrantfile", "gemfile", "rakefile"]);

/** The preview a file of name and mime type has; undefined: none (it downloads). By its extension
 *  first, then its type: video/*, audio/*, PDF, SVG, text/*, JSON. */
export function previewKind(name: string, mime?: string): PreviewKind | undefined {
  const n = name.toLowerCase();
  const ext = /\.([a-z0-9]+)$/.exec(n)?.[1];
  if (ext === "md" || ext === "markdown" || ext === "mdx") return "markdown";
  if (ext === "mmd" || ext === "mermaid") return "mermaid";
  if (ext === "html" || ext === "htm") return "html";
  if (ext === "svg") return "svg";
  if (ext === "csv") return "csv";
  if (ext === "tsv" || ext === "tab") return "tsv";
  if (ext === "pdf") return "pdf";
  if (ext && OFFICE.has(ext)) return "office";
  if (ext && VIDEO.has(ext)) return "video";
  if (ext && AUDIO.has(ext)) return "audio";
  if (ext && TEXT.has(ext)) return "text";
  if (ext && CODE.has(ext)) return "code";
  if (NAMED.has(n) || (n.startsWith(".") && CODE.has(n.slice(1)))) return "code";
  const m = (mime ?? "").split(";")[0]!.trim().toLowerCase();
  if (m === "application/pdf") return "pdf";
  if (m === "image/svg+xml") return "svg";
  if (m.startsWith("video/")) return "video";
  if (m.startsWith("audio/")) return "audio";
  if (m === "text/markdown") return "markdown";
  if (m === "text/csv") return "csv";
  if (m === "text/tab-separated-values") return "tsv";
  if (m === "application/json" || m.endsWith("+json") || m === "application/xml" || m.endsWith("+xml")) return "code";
  if (m.startsWith("text/")) return "text";
  return undefined;
}

/** What the server makes of a file of kind to preview it (?preview=); undefined: the file as it is. */
export function madeFor(kind: PreviewKind): "media" | "document" | undefined {
  return kind === "video" || kind === "audio" ? "media" : kind === "office" ? "document" : undefined;
}

/** url asking for that preview, unless it asks for a download or a preview already. */
export function previewURL(url: string, kind: PreviewKind): string {
  const made = madeFor(kind);
  if (!made || url.startsWith("blob:")) return url; // one of this page's own: no server makes any
  const [base, query = ""] = url.split("?");
  const params = new URLSearchParams(query);
  if (!params.has("download") && !params.has("preview")) params.set("preview", made);
  return `${base}?${params}`;
}

/** The total size a response's Content-Range gives ("bytes 0-1048575/5242880"); undefined: not
 *  said. */
export function rangeTotal(header: string | null): number | undefined {
  const m = /\/(\d+)\s*$/.exec(header ?? "");
  return m ? Number(m[1]) : undefined;
}

function hasControlBytes(bytes: Uint8Array): boolean {
  for (let i = 0; i < bytes.length; i++) {
    const b = bytes[i]!;
    if (b === 0 || (b < 0x20 && b !== 0x09 && b !== 0x0a && b !== 0x0d) || b === 0x7f) return true;
  }
  return false;
}

function hasControlChars(text: string): boolean {
  for (let i = 0; i < text.length; i++) {
    const c = text.charCodeAt(i);
    if (c === 0 || (c < 0x20 && c !== 0x09 && c !== 0x0a && c !== 0x0d) || c === 0x7f) return true;
  }
  return false;
}

function decodeUTF16(bytes: Uint8Array, encoding: "utf-16le" | "utf-16be", cut: boolean): string | null {
  let end = bytes.length;
  if (cut) {
    end &= ~1;
    // Drop a trailing lone high surrogate split across the preview byte boundary.
    if (end >= 4) {
      const hi = encoding === "utf-16le" ? (bytes[end - 1]! << 8) | bytes[end - 2]! : (bytes[end - 2]! << 8) | bytes[end - 1]!;
      if (hi >= 0xd800 && hi <= 0xdbff) end -= 2;
    }
  } else if (end % 2 !== 0) {
    return null;
  }
  try {
    const text = new TextDecoder(encoding, { fatal: true, ignoreBOM: false }).decode(bytes.subarray(0, end));
    return hasControlChars(text) ? null : text;
  } catch {
    return null;
  }
}

/** Decodes bytes as text (UTF-16 BOM, UTF-8, then GB18030 fallback); null when binary or invalid.
 *  cut: the file continues past bytes, so an incomplete trailing character is dropped. */
export function decodeText(bytes: Uint8Array, cut: boolean): { text: string; encoding: TextEncoding } | null {
  if (bytes.length >= 2) {
    if (bytes[0] === 0xff && bytes[1] === 0xfe) {
      const text = decodeUTF16(bytes, "utf-16le", cut);
      return text === null ? null : { text, encoding: "utf-16le" };
    }
    if (bytes[0] === 0xfe && bytes[1] === 0xff) {
      const text = decodeUTF16(bytes, "utf-16be", cut);
      return text === null ? null : { text, encoding: "utf-16be" };
    }
  }
  if (hasControlBytes(bytes)) return null;

  let end = bytes.length;
  if (cut) {
    // Back over a last UTF-8 character begun but not ended: at most 3 bytes 10xxxxxx after its lead.
    let i = end - 1;
    while (i >= 0 && end - i <= 4 && (bytes[i]! & 0xc0) === 0x80) i--;
    if (i >= 0) {
      const b = bytes[i]!;
      const len = b >= 0xf0 ? 4 : b >= 0xe0 ? 3 : b >= 0xc0 ? 2 : 1;
      if (i + len > end) end = i;
    }
  }
  try {
    const text = new TextDecoder("utf-8", { fatal: true, ignoreBOM: false }).decode(bytes.subarray(0, end));
    return { text, encoding: "utf-8" };
  } catch {
    // Fall back to GB18030 (superset of GBK/GB2312) for non-UTF-8 Chinese text files.
  }

  const maxTrim = cut ? Math.min(3, bytes.length) : 0;
  for (let trim = 0; trim <= maxTrim; trim++) {
    try {
      const text = new TextDecoder("gb18030", { fatal: true }).decode(bytes.subarray(0, bytes.length - trim));
      if (!hasControlChars(text)) return { text, encoding: "gb18030" };
    } catch {
      // Retry trimming up to 3 bytes if cut mid-character.
    }
  }
  return null;
}

/** bytes as decoded text; null when binary or undecodable. */
export function textOf(bytes: Uint8Array, cut: boolean): string | null {
  return decodeText(bytes, cut)?.text ?? null;
}

/** text's rows, its fields split at sep (',' or '\t'): a field in double quotes may hold sep, a
 *  line break and "" for a quote (RFC 4180). At most max rows; more: whether there were more. cut:
 *  the text stops short of the file's end, its last row maybe half, so left out. */
export function parseTable(text: string, sep: string, max = PREVIEW_ROWS, cut = false): { rows: string[][]; more: boolean } {
  const rows: string[][] = [];
  let row: string[] = [];
  let field = "";
  let quoted = false;
  let i = 0;
  let more = false;
  const endRow = () => {
    row.push(field);
    field = "";
    if (rows.length >= max) more = true;
    else rows.push(row);
    row = [];
  };
  for (; i < text.length; i++) {
    const c = text[i]!;
    if (quoted) {
      if (c === '"') {
        if (text[i + 1] === '"') (field += '"'), i++;
        else quoted = false;
      } else field += c;
      continue;
    }
    if (c === '"' && field === "") quoted = true;
    else if (c === sep) row.push(field), (field = "");
    else if (c === "\n" || c === "\r") {
      if (c === "\r" && text[i + 1] === "\n") i++;
      endRow();
      if (more) break;
    } else field += c;
  }
  if (!more && !cut && (field !== "" || row.length)) endRow();
  return { rows, more };
}
