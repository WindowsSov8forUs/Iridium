// Inline backtick message references (markdown.tsx InlineCode + nick.tsx codeSeqParts).
import { act, type ReactNode } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, describe, expect, test, vi } from "vitest";
import { InPopup } from "../src/api/inpopup";
import { Markdown } from "../src/chat/markdown";
import { codeSeqParts } from "../src/chat/channel/lib";
import { Nicks, NickWords, SeqRefs, type Named, type Seqs } from "../src/chat/channel/nick";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const roots: Root[] = [];
function draw(node: ReactNode): HTMLDivElement {
  const host = document.createElement("div");
  document.body.appendChild(host);
  const root = createRoot(host);
  roots.push(root);
  act(() => root.render(node));
  return host;
}

afterEach(() => {
  vi.restoreAllMocks();
  for (const r of roots.splice(0)) act(() => r.unmount());
  document.body.innerHTML = "";
});

describe("codeSeqParts", () => {
  test("parses single and delimited message references within [1, end]", () => {
    expect(codeSeqParts("#123", 500)).toEqual([{ seq: 123 }]);
    expect(codeSeqParts("#97 / #100", 500)).toEqual([{ seq: 97 }, " / ", { seq: 100 }]);
    expect(codeSeqParts("#1471–#1502", 2000)).toEqual([{ seq: 1471 }, "–", { seq: 1502 }]);
    expect(codeSeqParts("#1471-#1502", 2000)).toEqual([{ seq: 1471 }, "-", { seq: 1502 }]);
    expect(codeSeqParts("#70、#74", 500)).toEqual([{ seq: 70 }, "、", { seq: 74 }]);
    expect(codeSeqParts("#12, #13, #14", 500)).toEqual([{ seq: 12 }, ", ", { seq: 13 }, ", ", { seq: 14 }]);
    expect(codeSeqParts("#10..#20", 500)).toEqual([{ seq: 10 }, "..", { seq: 20 }]);
    expect(codeSeqParts("#97 & #100", 500)).toEqual([{ seq: 97 }, " & ", { seq: 100 }]);
    expect(codeSeqParts("#97 和 #100", 500)).toEqual([{ seq: 97 }, " 和 ", { seq: 100 }]);
    expect(codeSeqParts("#97 与 #100 及 #101", 500)).toEqual([{ seq: 97 }, " 与 ", { seq: 100 }, " 及 ", { seq: 101 }]);
    expect(codeSeqParts("#97 #100", 500)).toEqual([{ seq: 97 }, " ", { seq: 100 }]);
    // Partial out-of-range keeps in-range refs clickable and leaves out-of-range numbers as text.
    expect(codeSeqParts("#97 / #999", 500)).toEqual([{ seq: 97 }, " / #999"]);
  });

  test("rejects hex colours, PR refs, commands, multiline text, and out-of-range or invalid numbers", () => {
    expect(codeSeqParts("#333a", 500)).toBeNull();
    expect(codeSeqParts("#fff", 500)).toBeNull();
    expect(codeSeqParts("#12px", 500)).toBeNull();
    expect(codeSeqParts("#0", 500)).toBeNull();
    expect(codeSeqParts("#012", 500)).toBeNull();
    expect(codeSeqParts("# 123", 500)).toBeNull();
    expect(codeSeqParts("##123", 500)).toBeNull();
    expect(codeSeqParts("owner/repo#123", 500)).toBeNull();
    expect(codeSeqParts("kumoSleeping/Iridium#123", 500)).toBeNull();
    expect(codeSeqParts("git commit -m \"fix #123\"", 500)).toBeNull();
    expect(codeSeqParts("echo #123", 500)).toBeNull();
    expect(codeSeqParts("color: #123", 500)).toBeNull();
    expect(codeSeqParts("#123#456", 500)).toBeNull();
    expect(codeSeqParts("#123\n#456", 500)).toBeNull();
    expect(codeSeqParts("#501", 500)).toBeNull();
    expect(codeSeqParts("#123", 0)).toBeNull();
  });
});

describe("Markdown inline code sequence jumps", () => {
  test("turns inline backtick message refs into clickable buttons calling seqs.jump(n)", () => {
    const jump = vi.fn();
    const seqs: Seqs = { end: 2000, jump };
    const host = draw(
      <SeqRefs.Provider value={seqs}>
        <Markdown text={"看 `#123`、`#97 / #100` 和 `#1471–#1502`，超出范围 `#2001` 不跳。"} />
      </SeqRefs.Provider>,
    );

    const buttons = [...host.querySelectorAll<HTMLButtonElement>("code button")];
    expect(buttons.map((b) => b.textContent)).toEqual(["#123", "#97", "#100", "#1471", "#1502"]);

    for (const b of buttons) {
      act(() => { b.click(); });
    }
    expect(jump.mock.calls.map((c) => c[0])).toEqual([123, 97, 100, 1471, 1502]);

    // Out-of-range inline code stays plain text with no button.
    const codes = [...host.querySelectorAll("code")];
    const outOfRange = codes.find((c) => c.textContent === "#2001")!;
    expect(outOfRange).not.toBeNull();
    expect(outOfRange.querySelector("button")).toBeNull();
  });

  test("leaves fenced code blocks, hex colours, PR refs, shell commands, and link-wrapped code untouched", () => {
    const jump = vi.fn();
    const seqs: Seqs = { end: 2000, jump };
    const md = [
      "色值 `#333a`，PR `owner/repo#123`，命令 `echo #123`，链接 [`#123`](https://example.com)。",
      "",
      "```",
      "#123",
      "```",
    ].join("\n");
    const host = draw(
      <SeqRefs.Provider value={seqs}>
        <Markdown text={md} />
      </SeqRefs.Provider>,
    );

    expect(host.querySelectorAll("code button")).toHaveLength(0);
    expect(host.querySelector("a button")).toBeNull();
    expect(host.querySelector("pre code")?.textContent).toContain("#123");
    expect(jump).not.toHaveBeenCalled();
  });

  test("renders plain inline code when rendered outside SeqRefs context", () => {
    const host = draw(<Markdown text={"看 `#123`"} />);
    const code = host.querySelector("code")!;
    expect(code.textContent).toBe("#123");
    expect(code.querySelector("button")).toBeNull();
  });

  test("disables inline code sequence jumps inside popups (forwards, attachment previews) even under outer SeqRefs", () => {
    const jump = vi.fn();
    const seqs: Seqs = { end: 2000, jump };
    const host = draw(
      <SeqRefs.Provider value={seqs}>
        <InPopup.Provider value={true}>
          <Markdown text={"转发里的 `#123` 和 `#97 / #100` 不应跳到背景频道。"} />
        </InPopup.Provider>
      </SeqRefs.Provider>,
    );
    expect(host.querySelectorAll("code button")).toHaveLength(0);
    expect([...host.querySelectorAll("code")].map((c) => c.textContent)).toEqual(["#123", "#97 / #100"]);
    expect(jump).not.toHaveBeenCalled();
  });

  test("NickWords shares codeSeqParts for inline backticks while skipping fences, colours, and commands", () => {
    const jump = vi.fn();
    const seqs: Seqs = { end: 2000, jump };
    const named: Named = { agents: [], people: [], names: [], card: () => null };
    const text = [
      "人发的 `#123`、`#97 和 #100`、`#70 #74`，忽略 `#333a`、`echo #123`、`#2001`。",
      "```",
      "`#55`",
      "```",
    ].join("\n");
    const host = draw(
      <Nicks.Provider value={named}>
        <SeqRefs.Provider value={seqs}>
          <NickWords text={text} />
        </SeqRefs.Provider>
      </Nicks.Provider>,
    );
    const buttons = [...host.querySelectorAll<HTMLButtonElement>("button")];
    expect(buttons.map((b) => b.textContent)).toEqual(["#123", "#97", "#100", "#70", "#74"]);
    expect(host.textContent).toContain("`#123`");
    expect(host.textContent).toContain("`#97 和 #100`");
    expect(host.textContent).toContain("`#55`");
    for (const b of buttons) {
      act(() => { b.click(); });
    }
    expect(jump.mock.calls.map((c) => c[0])).toEqual([123, 97, 100, 70, 74]);
  });
});
