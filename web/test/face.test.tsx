// Regression for #577 / #965: a Face that has already shown a real picture must keep showing it
// (never flashing back to <Logo>) when a newer version fails during a peer restart and retries.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { Face } from "../src/chat/channel/face";
import { setCarried } from "../src/store";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let host: HTMLDivElement;
let root: Root;

beforeEach(() => {
  vi.useFakeTimers();
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(async () => {
  await act(async () => root.unmount());
  host.remove();
  await act(async () => {
    vi.runOnlyPendingTimers();
  });
  vi.useRealTimers();
});

test("Face keeps previously loaded picture across error and retries instead of flashing <Logo>", async () => {
  const id = "face-flicker-1";
  const v1 = "/v1/internal/nodes/peer/avatar?v=1";
  const v2 = "/v1/internal/nodes/peer/avatar?v=2";

  await act(async () => root.render(<Face id={id} agent="claude" size={56} src={v1} />));
  const img1 = host.querySelector<HTMLImageElement>(`img[src="${v1}"]`);
  expect(img1).not.toBeNull();
  // First load completes.
  await act(async () => {
    img1!.dispatchEvent(new Event("load"));
  });
  expect(host.querySelector("svg")).toBeNull();

  // Peer restarts and version changes to v2, which fails with onError.
  await act(async () => root.render(<Face id={id} agent="claude" size={56} src={v2} />));
  const wasEl = host.querySelector<HTMLImageElement>(`img[src="${v1}"]`);
  const nextEl = host.querySelector<HTMLImageElement>(`img[src="${v2}"]`);
  expect(wasEl).not.toBeNull();
  expect(nextEl).not.toBeNull();
  expect(nextEl!.className).toContain("opacity-0");

  await act(async () => {
    nextEl!.dispatchEvent(new Event("error"));
  });
  // During gaveUp: v1 stays mounted (exact same DOM node), no <Logo> fallback, broken v2 removed.
  expect(host.querySelector("svg")).toBeNull();
  expect(host.querySelector<HTMLImageElement>(`img[src="${v1}"]`)).toBe(wasEl);
  expect(host.querySelector(`img[src="${v2}"]`)).toBeNull();

  // Backoff retry fires after 2s: v1 STILL stays the exact same DOM node while v2 retries hidden.
  await act(async () => {
    vi.advanceTimersByTime(2_000);
  });
  expect(host.querySelector("svg")).toBeNull();
  expect(host.querySelector<HTMLImageElement>(`img[src="${v1}"]`)).toBe(wasEl);
  const retryEl = host.querySelector<HTMLImageElement>(`img[src="${v2}"]`);
  expect(retryEl).not.toBeNull();
  expect(retryEl!.className).toContain("opacity-0");

  // Retry succeeds: cleanly swaps to v2 and drops v1.
  await act(async () => {
    retryEl!.dispatchEvent(new Event("load"));
  });
  expect(host.querySelector("svg")).toBeNull();
  expect(host.querySelector(`img[src="${v1}"]`)).toBeNull();
  const finalEl = host.querySelector<HTMLImageElement>(`img[src="${v2}"]`);
  expect(finalEl).not.toBeNull();
  expect(finalEl!.className).not.toContain("opacity-0");
});

test("Face remounted while a newer version fails still keeps last shown picture", async () => {
  const id = "face-flicker-remount";
  const v1 = "/v1/internal/nodes/peer/avatar?v=r1";
  const v2 = "/v1/internal/nodes/peer/avatar?v=r2";

  await act(async () => root.render(<Face id={id} agent="claude" size={36} src={v1} />));
  await act(async () => {
    host.querySelector<HTMLImageElement>(`img[src="${v1}"]`)!.dispatchEvent(new Event("load"));
  });

  // Unmount and remount with a failing newer URL (e.g. sidebar fold/unfold during peer restart).
  await act(async () => root.render(null));
  await act(async () => root.render(<Face id={id} agent="claude" size={36} src={v2} />));
  await act(async () => {
    host.querySelector<HTMLImageElement>(`img[src="${v2}"]`)!.dispatchEvent(new Event("error"));
  });
  expect(host.querySelector("svg")).toBeNull();
  expect(host.querySelector(`img[src="${v1}"]`)).not.toBeNull();
});

test("Face clears to <Logo> when server explicitly removes avatar", async () => {
  const id = "face-flicker-cleared";
  setCarried("faces", { [id]: "v1" });
  await act(async () => root.render(<Face id={id} agent="claude" size={36} />));
  const img = host.querySelector<HTMLImageElement>("img");
  expect(img).not.toBeNull();
  await act(async () => {
    img!.dispatchEvent(new Event("load"));
  });
  expect(host.querySelector("svg")).toBeNull();

  // Explicit removal: faces[id] === "" -> immediately shows <Logo>.
  await act(async () => {
    setCarried("faces", { [id]: "" });
  });
  expect(host.querySelector("img")).toBeNull();
  expect(host.querySelector("svg")).not.toBeNull();
});

test("Never-loaded Face keeps <Logo> steady and hides retrying <img> until load", async () => {
  const id = "face-flicker-fresh";
  const url = "/v1/internal/nodes/peer/avatar?v=fresh1";

  await act(async () => root.render(<Face id={id} agent="claude" size={36} src={url} />));
  const img = host.querySelector<HTMLImageElement>(`img[src="${url}"]`);
  expect(img).not.toBeNull();
  expect(img!.className).toContain("opacity-0");
  expect(host.querySelector("svg")).not.toBeNull();

  await act(async () => {
    img!.dispatchEvent(new Event("error"));
  });
  expect(host.querySelector("img")).toBeNull();
  expect(host.querySelector("svg")).not.toBeNull();

  await act(async () => {
    vi.advanceTimersByTime(2_000);
  });
  const retry = host.querySelector<HTMLImageElement>(`img[src="${url}"]`);
  expect(retry).not.toBeNull();
  expect(retry!.className).toContain("opacity-0");
  expect(host.querySelector("svg")).not.toBeNull();
});
