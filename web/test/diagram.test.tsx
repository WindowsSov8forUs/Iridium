import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeAll, describe, expect, test, vi } from "vitest";
import katexShim from "../src/chat/katex-temml";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

// happy-dom strips SVG content inside DOMPurify; pass SVG strings through in unit tests.
vi.mock("dompurify", () => {
  const sanitize = (s: string) => s;
  const hooks = () => {};
  const purify = Object.assign((() => ({ sanitize, addHook: hooks, removeAllHooks: hooks })) as unknown as Record<string, unknown>, {
    sanitize,
    addHook: hooks,
    removeAllHooks: hooks,
  });
  return { default: purify };
});

beforeAll(async () => {
  (window as unknown as { MathMLElement?: unknown }).MathMLElement ??= HTMLElement;
  for (const C of [SVGElement, (globalThis as { SVGGraphicsElement?: typeof SVGElement }).SVGGraphicsElement]) {
    if (!C) continue;
    const proto = C.prototype as unknown as {
      getBBox?: () => DOMRect;
      getComputedTextLength?: () => number;
      getScreenCTM?: () => DOMMatrix;
    };
    proto.getBBox = () => ({ x: 0, y: 0, width: 80, height: 24, top: 0, left: 0, right: 80, bottom: 24, toJSON: () => ({}) }) as DOMRect;
    proto.getComputedTextLength = () => 60;
    proto.getScreenCTM = () => ({ a: 1, b: 0, c: 0, d: 1, e: 0, f: 0 }) as DOMMatrix;
  }
  await import("mermaid");
}, 25_000);

const roots: Root[] = [];
afterEach(() => {
  for (const r of roots.splice(0)) act(() => r.unmount());
  document.body.innerHTML = "";
});

async function renderDiagram(source: string): Promise<HTMLElement> {
  const { Diagram } = await import("../src/chat/diagram");
  const host = document.createElement("div");
  document.body.append(host);
  const root = createRoot(host);
  roots.push(root);
  await act(async () => {
    root.render(<Diagram source={source} fallback={<pre data-fallback="">{source}</pre>} />);
  });
  for (let i = 0; i < 320 && !host.querySelector("img"); i++) {
    await act(async () => {
      await new Promise((r) => setTimeout(r, 25));
    });
  }
  return host;
}

describe("Mermaid Temml math shim and built-in offline diagrams", () => {
  test("katex shim renders LaTeX to MathML through Temml", () => {
    const out = katexShim.renderToString("E = mc^2", { displayMode: true, throwOnError: true });
    expect(out).toContain("<math");
    expect(out).toContain("E");
    expect(() => katexShim.renderToString("\\notacommand", { throwOnError: true })).toThrow();
  });

  test("diagram math label renders MathML via Temml shim", async () => {
    const host = await renderDiagram("sequenceDiagram\n  Alice->>Bob: $$x^2 + 1$$");
    const img = host.querySelector("img");
    expect(img).toBeTruthy();
    const src = img!.getAttribute("src")!;
    expect(src).toMatch(/^data:image\/svg\+xml,/);
    const svg = decodeURIComponent(src.slice("data:image/svg+xml,".length));
    expect(svg).toContain("<math");
  }, 15_000);

  test.each([
    ["sequence", "sequenceDiagram\n  Alice->>Bob: ping"],
    ["pie", "pie showData\n  \"Go\" : 70\n  \"Web\" : 30"],
    ["gitGraph", "gitGraph\n  commit id: \"a\"\n  branch dev\n  checkout dev\n  commit id: \"b\""],
    ["packet", "packet-beta\n  0-15: \"Source Port\"\n  16-31: \"Destination Port\""],
    ["flowchart", "flowchart TD\n  A[Start] --> B[End]"],
    ["sankey", "sankey-beta\n  Source,Target,10"],
  ])("renders built-in %s diagram offline", async (_kind, src) => {
    const host = await renderDiagram(src);
    const img = host.querySelector("img");
    expect(img).toBeTruthy();
    expect(img!.getAttribute("src")).toMatch(/^data:image\/svg\+xml,/);
  }, 15_000);

  test("malformed diagram keeps fallback source block", async () => {
    const { Diagram } = await import("../src/chat/diagram");
    const host = document.createElement("div");
    document.body.append(host);
    const root = createRoot(host);
    roots.push(root);
    const bad = "flowchart TD\n  A -->";
    await act(async () => {
      root.render(<Diagram source={bad} fallback={<pre data-fallback="">{bad}</pre>} />);
    });
    await act(async () => {
      await new Promise((r) => setTimeout(r, 150));
    });
    expect(host.querySelector("img")).toBeNull();
    expect(host.querySelector("[data-fallback]")?.textContent).toBe(bad);
  });
});
