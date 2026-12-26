// The page (docs/前端设计规范.md "布局"): one sidebar and a main pane, kept live by one event stream.
import "./finished";
import { QueryClientProvider } from "@tanstack/react-query";
import { StrictMode, useEffect } from "react";
import { createRoot } from "react-dom/client";
import { queryClient } from "./api/client";
import { App, loadHome } from "./app";
import { arrived } from "./arrive";
import { loadQueries, useMe } from "./data";
import { homeQ } from "./home/data";
import { warmStage } from "./home/stage";
import { warmPlanet } from "./planet";
import { settled } from "./prefetch";
import { route } from "./route";
import { LocalLogin } from "./locallogin";
import { WelcomeMount } from "./welcomemount";
import { applyChatSizes } from "./chat/size";
import { loadRowHeights } from "./chat/channel/rowheights";
import { RESTORE_WAIT, restore, watch } from "./device/first";
import { restoreFaceShapes } from "./faceshape";
import { restoreTint } from "./tint";
import { restoreFun } from "./fun";
import { langNow } from "./i18n";
import { watchInstall } from "./install";
import "./styles.css";
import { loadUnread } from "./unread";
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
// The sidebar and the faces as this device last had them, in the first frame (device/first.ts),
// the unread counts (unread.ts) and the queries' copies (data.ts keptQuery): read from the
// device's database, waited for at most RESTORE_WAIT before the page is drawn.
// The home page is ready before it is come to (kumo, 2026-12-23: nothing loaded as it is to be seen): its code,
// its numbers, and the planet and the line with the graphics card; at once where the page opens on it.
const homeAhead = () => (warmPlanet(), warmStage(), void queryClient.prefetchQuery(homeQ), loadHome().catch(() => {}));
const onHome = route().name === "home";
const restoring = Promise.all([restore(), loadUnread(), loadQueries(), loadRowHeights(), onHome && homeAhead()]);
if (!onHome) void settled().then(homeAhead);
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
  // The home page says it itself, once it is whole (home/home.tsx).
  useEffect(() => void (onHome || requestAnimationFrame(arrived)), []);
  return me?.local && !me.login ? <LocalLogin /> : <App />;
}

void Promise.race([restoring, new Promise((r) => setTimeout(r, RESTORE_WAIT))]).then(() =>
  createRoot(document.getElementById("root")!).render(
    <StrictMode>
      <QueryClientProvider client={queryClient}>
        <Page />
        {/* Observe the first me response even when its cached login initially shows LocalLogin. */}
        <WelcomeMount />
      </QueryClientProvider>
    </StrictMode>,
  ),
);
