import { Tooltip } from "@base-ui/react/tooltip";
import { QueryClientProvider } from "@tanstack/react-query";
import { act } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, beforeEach, expect, test } from "vitest";
import { queryClient } from "../src/api/client";
import { Where } from "../src/chat/away";
import { CAN_NONE } from "../src/who";
import { WorkLine } from "../src/chat/work";
import { t } from "../src/i18n";
import { ServerFace } from "../src/ui";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

beforeEach(() => {
  queryClient.clear();
  queryClient.setQueryData(["apps"], {
    ownName: "kumo",
    apps: [
      { id: "n1", name: "OtaeNode", type: "iridium", online: true },
      { id: "n2", name: "DownNode", type: "iridium", online: false },
    ],
  });
  queryClient.setQueryData(["machines"], { machines: [] });
});

afterEach(() => {
  document.body.innerHTML = "";
});

test("Where and WorkLine Told display linked node prefix and offline state", async () => {
  const host = document.createElement("div");
  document.body.append(host);
  const root = createRoot(host);
  await act(async () =>
    root.render(
      <QueryClientProvider client={queryClient}>
        <Tooltip.Provider>
          <WorkLine
            channel="ch1"
            n={5}
            session="far:ch1:5"
            work={{ steps: 3, running: false, from: 0, tool: "Bash", ms: 1200 }}
            may={false}
            can={CAN_NONE}
            away={{ node: "n1", path: "" }}
          />
          <Where place={{ node: "n2", path: "/repo" }} />
        </Tooltip.Provider>
      </QueryClientProvider>,
    ),
  );

  const onlineEl = host.querySelector(`[data-away-node="n1"]`);
  expect(onlineEl).not.toBeNull();
  expect(onlineEl?.textContent).toContain("OtaeNode");

  const offlineEl = host.querySelector(`[data-away-node="n2"]`);
  expect(offlineEl).not.toBeNull();
  expect(offlineEl?.textContent).toContain("DownNode");
  expect(offlineEl?.textContent).toContain(t("status.offline"));

  await act(async () => root.unmount());
});

test("ServerFace script replaces bottom-right IrMark with dedicated ScrollText script badge", async () => {
  const host = document.createElement("div");
  document.body.append(host);
  const root = createRoot(host);
  await act(async () =>
    root.render(
      <QueryClientProvider client={queryClient}>
        <ServerFace size={32} script />
      </QueryClientProvider>,
    ),
  );

  // Even before a custom server image loads, the script badge is rendered.
  const scriptLabel = t("apps.type.script");
  expect(host.querySelector(`[role="img"][aria-label="${scriptLabel}"]`)).not.toBeNull();

  // After a custom server image loads, script badge stays and no corner IrMark is drawn.
  const img = host.querySelector("img")!;
  await act(async () => {
    img.dispatchEvent(new Event("load"));
  });
  expect(host.querySelector(`[role="img"][aria-label="${scriptLabel}"]`)).not.toBeNull();
  // Corner IrMark uses rounded-[30%] wrapper; must not appear on script faces.
  expect(host.querySelector(`[class*="rounded-[30%]"]`)).toBeNull();

  await act(async () => root.unmount());
});
