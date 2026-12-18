// The desktop app's own page (app/, docs/app.md "登录"): built apart (vite.app.config.ts) into
// app/assets/ui, with the web app's own parts and look.
import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { textPaste } from "../editmenu";
import { FieldMenu } from "../fieldmenu";
import "../styles.css";
import { AskPanel } from "./ask";
import Detail from "./detail";
import { Hub } from "./hub";
import { Notice } from "./notice";
import { Login } from "./login";
import { useWords, w } from "./words";

addEventListener("contextmenu", (e) => {
  if (!(e.target as Element).closest?.("input,textarea,[contenteditable]")) e.preventDefault();
});

function AppEditMenu() {
  useWords();
  return (
    <FieldMenu
      labels={{ cut: w("剪切"), copy: w("复制"), paste: w("粘贴"), selectAll: w("全选") }}
      readClipboard={() => textPaste(true)}
      onError={() => {}}
    />
  );
}

createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <AppEditMenu />
    {location.hash === "#ask" ? <AskPanel /> : location.hash === "#notice" ? <Notice /> : location.hash === "#detail" ? <Detail /> : location.hash === "#hub" || location.hash.startsWith("#hub:") ? <Hub /> : <Login />}
  </StrictMode>,
);
