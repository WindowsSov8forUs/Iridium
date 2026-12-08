// The portrait top bar's [Ir] (irkey.tsx; kumo, 2026-12-08): in a channel it goes home; on the home
// page it brings the sessions' sheet out, and pressed again puts it away.
import { act, useState } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, test } from "vitest";
import { PhoneIrKey } from "../src/irkey";
import { go, route } from "../src/route";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let host: HTMLDivElement;
let root: Root;
beforeEach(() => {
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});
afterEach(async () => {
  await act(async () => root.unmount());
  host.remove();
});

const key = () => host.querySelector("button")!;
const press = () => act(async () => key().click());

test("in a channel: home", async () => {
  go({ name: "chat", id: "c1" });
  expect(route().name).toBe("chat");
  let listed = 0;
  await act(async () => root.render(<PhoneIrKey home={false} onList={() => listed++} />));
  expect(key().getAttribute("aria-expanded")).toBeNull();
  await press();
  expect(route().name).toBe("home");
  expect(listed).toBe(0);
});

test("on the home page: the sheet out, and away pressed again", async () => {
  // As the app holds it (app.tsx onSheet): the same key toggles the sheet.
  function Home() {
    const [out, setOut] = useState(false);
    return (
      <>
        <PhoneIrKey home listOut={out} onList={() => setOut((o) => !o)} />
        {out && <div data-sheet />}
      </>
    );
  }
  go({ name: "home" });
  await act(async () => root.render(<Home />));
  const sheet = () => host.querySelector("[data-sheet]");
  expect(key().getAttribute("aria-expanded")).toBe("false");
  expect(sheet()).toBeNull();
  await press();
  expect(key().getAttribute("aria-expanded")).toBe("true");
  expect(sheet()).not.toBeNull();
  expect(route().name).toBe("home");
  await press();
  expect(key().getAttribute("aria-expanded")).toBe("false");
  expect(sheet()).toBeNull();
});
