// A message just sent, till the log brings it (chat/said.tsx Pending; kumo, 2026-12-05): on a
// phone a long one was drawn wider than the window, then jerked narrower as its message came. Two
// causes, both held here: with no files, the files' column (340px wide) is not drawn at all (it
// was, empty, a `false` among the children counted as a file); and its row is as wide as the
// conversation's column, as its message's is, not sized by what it holds.
import { act } from "react";
import { createRoot } from "react-dom/client";
import { expect, test } from "vitest";
import { Pending } from "../src/chat/said";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const who = { kind: "you" as const, name: "Ann", device: "none" as const };
const FILES = ".w-\\[340px\\]";

function draw(files: { ref: string; name: string; type: string; size: number }[]) {
  const box = document.body.appendChild(document.createElement("div"));
  const root = createRoot(box);
  act(() => root.render(<Pending s={{ key: "one", from: 0, text: "a long line ".repeat(40), files }} who={who} retry={async () => {}} drop={() => {}} />));
  return { box, done: () => (act(() => root.unmount()), box.remove()) };
}

test("words alone: no files' column under the bubble", () => {
  const { box, done } = draw([]);
  expect(box.querySelector("[data-bubble-bg]")).not.toBeNull();
  expect(box.querySelector(FILES)).toBeNull();
  done();
});

test("a file: its column, and the row as wide as its place, not as what it holds", () => {
  const { box, done } = draw([{ ref: "f1", name: "notes.txt", type: "text/plain", size: 12 }]);
  expect(box.querySelector(FILES)?.textContent).toContain("notes.txt");
  // The row (Sender) is stretched across its wrapper: nothing there aligns it to its own width.
  const row = box.querySelector("[data-bubble-bg]")!.closest(".flex-row-reverse")!;
  expect(row.parentElement!.className).not.toMatch(/\bitems-(end|start|center)\b/);
  expect(row.className).not.toMatch(/\bself-(end|start|center)\b/);
  done();
});
