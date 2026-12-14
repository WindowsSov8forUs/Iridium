function listenForRailKeys(keys) {
  function chord(e) {
    const mods = [];
    if (e.ctrlKey) mods.push("Ctrl");
    if (e.altKey) mods.push("Alt");
    if (e.shiftKey) mods.push("Shift");
    if (e.metaKey) mods.push("Cmd");
    if (["Control", "Alt", "AltGraph", "Shift", "Meta", "OS", "Dead", "Process", "Unidentified"].includes(e.key)) return "";
    let key = e.key.replace(/^Arrow/, "");
    if (/^Key[A-Z]$/.test(e.code)) key = e.code.slice(3);
    else if (/^Digit[0-9]$/.test(e.code)) key = e.code.slice(5);
    else if (key === " ") key = "Space";
    else if (key === "+") key = "Plus";
    else if (key.length === 1) key = key.toUpperCase();
    return [...mods, key].join("+");
  }
  addEventListener("ir-app", (e) => {
    if (e.detail?.shortcuts) keys = e.detail.shortcuts;
  });
  addEventListener(
    "keydown",
    (e) => {
      if (e.isComposing || e.keyCode === 229) return;
      const key = chord(e);
      if (e.target?.closest?.("[data-key-record]")) {
        e.preventDefault();
        e.stopImmediatePropagation();
        if (key && !e.repeat) e.target.dispatchEvent(new CustomEvent("ir-key-record", { bubbles: true, detail: key }));
        return;
      }
      const step = key === keys.previous ? "prev" : key === keys.next ? "next" : "";
      if (!step) return;
      e.preventDefault();
      e.stopPropagation();
      window._wails?.invoke("ir:rail:" + step);
    },
    true,
  );
}
