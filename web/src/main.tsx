// The page (docs/plan.md "网页"): one sidebar and a main pane, kept live by one event stream.
import { QueryClientProvider } from "@tanstack/react-query";
import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { queryClient } from "./api/client";
import { App } from "./app";
import { useMe } from "./data";
import { LocalLogin } from "./locallogin";
import { WelcomeMount } from "./welcomemount";
import { applyChatSizes } from "./chat/size";
import { restore, watch } from "./device/first";
import { restoreFaceShapes } from "./faceshape";
import { restoreTint } from "./tint";
import { restoreFun } from "./fun";
import { langNow } from "./i18n";
import { watchInstall } from "./install";
import "./styles.css";
import { watchUpgrade } from "./upgrade";
import { watchOver } from "./keepover";
import { watchScrollbars } from "./scrollbars";

langNow();
watchUpgrade();
// What the page had before a load for a new build, put back as it is drawn (keepover.ts).
watchOver();
restoreFun();
restoreTint();
restoreFaceShapes();
watchInstall();
applyChatSizes();
watchScrollbars();
// The sidebar and the faces as this device last had them, in the first frame (device/first.ts).
restore();
watch();
// The chats' copies read from the first press: their code here before it (device/chats.ts).
void import("./device/chats").catch(() => {});

// A file dropped anywhere off the chat, which attaches it, is not opened by the browser in place of the page.
const keepFile = (e: DragEvent) => e.dataTransfer?.types.includes("Files") && e.preventDefault();
addEventListener("dragover", keepFile);
addEventListener("drop", keepFile);

/** The page, or, this machine's own page logged in as no one, who it is first (locallogin.tsx). */
function Page() {
  const me = useMe().data;
  return me?.local && !me.login ? <LocalLogin /> : <App />;
}

createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <QueryClientProvider client={queryClient}>
      <Page />
      {/* Observe the first me response even when its cached login initially shows LocalLogin. */}
      <WelcomeMount />
    </QueryClientProvider>
  </StrictMode>,
);
