// Mermaid imports "katex" dynamically to turn $$…$$ node labels into MathML; Temml is already in
// the app for math (math-render.ts) and produces the same MathML without bundling KaTeX beside it.
import temml from "temml";

export function renderToString(tex: string, opts?: { displayMode?: boolean; throwOnError?: boolean }): string {
  return temml.renderToString(tex, {
    displayMode: opts?.displayMode ?? true,
    throwOnError: opts?.throwOnError ?? true,
    trust: false,
    macros: {},
    maxSize: [20, 20],
    maxExpand: 200,
  });
}

export default { renderToString };
