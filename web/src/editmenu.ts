// The menu takes focus. Keep the field or editable range that the user clicked.
export function editorAt(target: EventTarget | null) {
  const el = target instanceof Element ? target.closest<HTMLElement>("input,textarea,[contenteditable]") : null;
  if (!el) return null;
  const field = el instanceof HTMLInputElement || el instanceof HTMLTextAreaElement ? el : null;
  if (field?.disabled || (el instanceof HTMLInputElement && !/^(text|search|url|tel|email|number|password)$/.test(el.type))) return null;
  if (!field && !el.isContentEditable) return null;

  const sel = window.getSelection();
  const range = !field && sel?.rangeCount && el.contains(sel.anchorNode) && el.contains(sel.focusNode) ? sel.getRangeAt(0).cloneRange() : null;
  const value = field?.value;
  const start = field?.selectionStart;
  const end = field?.selectionEnd;
  const selected = field && start != null && end != null ? field.value.slice(start, end) : ((range ?? (document.activeElement === el ? sel : null))?.toString() ?? "");
  const focus = () => {
    if (!el.isConnected) return false;
    el.focus({ preventScroll: true });
    if (field && start != null && end != null) field.setSelectionRange(start, end);
    else if (range && el.contains(range.commonAncestorContainer)) {
      sel!.removeAllRanges();
      sel!.addRange(range);
    }
    return document.activeElement === el;
  };
  const unchanged = () => {
    if (document.activeElement !== el) return false;
    if (field) return field.value === value && field.selectionStart === start && field.selectionEnd === end;
    if (!range) return !sel?.toString();
    if (!sel?.rangeCount) return false;
    const now = sel.getRangeAt(0);
    return now.compareBoundaryPoints(Range.START_TO_START, range) === 0 && now.compareBoundaryPoints(Range.END_TO_END, range) === 0 && now.toString() === selected;
  };
  const writable = !field?.readOnly;
  return {
    el,
    writable,
    canCopy: !!selected && !(el instanceof HTMLInputElement && el.type === "password"),
    insert(text: string) {
      if (writable && focus()) document.execCommand("insertText", false, text);
    },
    selectAll() {
      if (!focus()) return;
      if (field) return field.select();
      const all = document.createRange();
      all.selectNodeContents(el);
      sel?.removeAllRanges();
      sel?.addRange(all);
    },
    async cutOrCopy(cut: boolean) {
      if (!focus()) return;
      if (document.execCommand(cut ? "cut" : "copy")) return;
      await navigator.clipboard.writeText(selected);
      if (cut && unchanged()) document.execCommand("delete");
    },
    async paste(read: (target: HTMLElement) => Promise<DataTransfer>) {
      if (!writable || !focus()) return;
      if (document.execCommand("paste")) return;
      const data = await read(el);
      if (!data.types.length || !unchanged()) return;
      const paste = new ClipboardEvent("paste", { clipboardData: data, bubbles: true, cancelable: true });
      const text = data.getData("text/plain");
      if (el.dispatchEvent(paste) && text) document.execCommand("insertText", false, text);
    },
  };
}

/** Text fields use the native clipboard on the app's own pages and the Web Clipboard API on servers. */
export async function textPaste(ownPage: boolean): Promise<DataTransfer> {
  const text = await readClipboard(ownPage);
  const data = new DataTransfer();
  if (text) data.setData("text/plain", text);
  return data;
}

async function readClipboard(ownPage: boolean): Promise<string> {
  const native = (window as Window & { mygo?: { call(name: string): Promise<string> } }).mygo;
  if (ownPage && native) return native.call("IRApp.Paste");
  try {
    return await navigator.clipboard.readText();
  } catch (err) {
    if (!native) throw err;
    return native.call("IRApp.Paste");
  }
}
