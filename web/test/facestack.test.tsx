// Multi-agent default channel avatar (FaceStack): deduplicates identical effective avatars
// (same image/glyph version, same explicit URL, or same fallback agent logo) and renders
// 1 (full), 2 (diagonal), 3 (pyramid), or 4 (2×2 cluster) faces.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, test } from "vitest";
import { FaceStack, stackDistinct, stackSlots, type StackMember } from "../src/chat/channel/face";
import { setCarried } from "../src/store";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let host: HTMLDivElement;
let root: Root;

beforeEach(() => {
  setCarried("faces", {});
  setCarried("avatars", 0);
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(async () => {
  await act(async () => root.unmount());
  host.remove();
});

test("stackDistinct deduplicates identical versions, remote hashes, and fallback logos, capping at 4", () => {
  const faces = {
    s1: "4033c90a495b",
    s2: "4033c90a495b", // same image hash as s1
    s3: "", // no image -> logo:claude
    s4: "", // no image -> logo:claude (dup of s3)
    s5: "", // no image -> logo:codex
    s6: "aabbccddeeff",
    s7: "112233445566",
  };
  const members: StackMember[] = [
    { id: "s1", agent: "claude" },
    { id: "s2", agent: "claude" },
    { id: "r1", agent: "claude", src: "/v1/internal/nodes/otae/avatar?src=%2Ffoo&v=4033c90a495b" }, // same hash as s1
    { id: "s3", agent: "claude" },
    { id: "s4", agent: "claude" },
    { id: "s5", agent: "codex" },
    { id: "s6", agent: "agy" },
    { id: "s7", agent: "pi" },
  ];
  expect(stackDistinct(members, faces).map((m) => m.id)).toEqual(["s1", "s3", "s5", "s6"]);
});

test("stackDistinct keeps unmanaged sessions (absent from faces) separate", () => {
  const members: StackMember[] = [
    { id: "u1", agent: "claude" },
    { id: "u2", agent: "claude" },
  ];
  expect(stackDistinct(members, {}).map((m) => m.id)).toEqual(["u1", "u2"]);
});

test("stackSlots geometry for 1, 2, 3, and 4 faces at 36px", () => {
  expect(stackSlots(1, 36)).toEqual([{ left: 0, top: 0, size: 36 }]);
  expect(stackSlots(2, 36)).toEqual([
    { left: 0, top: 0, size: 24 },
    { left: 12, top: 12, size: 24 },
  ]);
  expect(stackSlots(3, 36)).toEqual([
    { left: 10, top: 0, size: 19 },
    { left: 0, top: 12, size: 18 },
    { left: 15, top: 15, size: 21 },
  ]);
  expect(stackSlots(4, 36)).toEqual([
    { left: 4, top: 0, size: 18 },
    { left: 20, top: 4, size: 16 },
    { left: 0, top: 14, size: 17 },
    { left: 16, top: 16, size: 20 },
  ]);
});

test("FaceStack collapses identical avatars to a single full-size face", async () => {
  setCarried("faces", { a1: "4033c90a495b", a2: "4033c90a495b", a3: "4033c90a495b" });
  const members: StackMember[] = [
    { id: "a1", agent: "claude" },
    { id: "a2", agent: "claude" },
    { id: "a3", agent: "codex" },
  ];
  await act(async () => root.render(<FaceStack members={members} size={36} />));
  const imgs = [...host.querySelectorAll("img")];
  expect(imgs).toHaveLength(1);
  expect(imgs[0]!.getAttribute("src")).toContain("a1/avatar?v=4033c90a495b");
  const outer = host.firstElementChild as HTMLElement;
  expect(outer.classList).toContain("g-disc");
  expect(outer.style.width).toBe("36px");
});

test("FaceStack renders tilted organic clusters for 3 and 4 distinct faces", async () => {
  setCarried("faces", {
    a1: "aaaaaaaaaaaa",
    a2: "aaaaaaaaaaaa", // dup of a1
    a3: "bbbbbbbbbbbb",
    a4: "cccccccccccc",
    a5: "dddddddddddd",
    a6: "eeeeeeeeeeee",
  });
  const three: StackMember[] = [
    { id: "a1", agent: "claude" },
    { id: "a2", agent: "claude" },
    { id: "a3", agent: "codex" },
    { id: "a4", agent: "agy" },
  ];
  await act(async () => root.render(<FaceStack members={three} size={36} />));
  const discs3 = [...host.firstElementChild!.children] as HTMLElement[];
  expect(discs3).toHaveLength(3);
  expect(discs3.map((d) => [d.style.left, d.style.top, d.style.width])).toEqual([
    ["10px", "0px", "19px"],
    ["0px", "12px", "18px"],
    ["15px", "15px", "21px"],
  ]);
  expect(discs3[0]!.style.boxShadow).toContain("1.5px");

  const five: StackMember[] = [
    ...three,
    { id: "a5", agent: "pi" },
    { id: "a6", agent: "claude" },
  ];
  await act(async () => root.render(<FaceStack members={five} size={36} />));
  const discs4 = [...host.firstElementChild!.children] as HTMLElement[];
  expect(discs4).toHaveLength(4);
  expect(discs4.map((d) => [d.style.left, d.style.top, d.style.width])).toEqual([
    ["4px", "0px", "18px"],
    ["20px", "4px", "16px"],
    ["0px", "14px", "17px"],
    ["16px", "16px", "20px"],
  ]);

  // Compact sizes (<=20px) use a tighter 1px ring.
  await act(async () => root.render(<FaceStack members={five} size={18} />));
  const compact = host.firstElementChild!.children[0] as HTMLElement;
  expect(compact.style.boxShadow).toContain("1px var(--row-bg");
});
