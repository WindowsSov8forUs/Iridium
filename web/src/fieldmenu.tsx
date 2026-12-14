// The edit menu shared by server pages and the app's own forms. Only server pages offer reload.
import { Menu } from "@base-ui/react/menu";
import { ClipboardPaste, Copy, RotateCw, Scan, Scissors } from "lucide-react";
import { useEffect, useState, type ReactNode } from "react";
import { editorAt } from "./editmenu";
import { MENU_ITEM, MenuPortal, useMenuAt, usePointAnchor } from "./ui";

type Props = {
  labels: { cut: string; copy: string; paste: string; selectAll: string };
  onError: () => void;
  readClipboard: (target: HTMLElement) => Promise<DataTransfer>;
  enabled?: () => boolean;
  reload?: string;
};

export function FieldMenu({ labels, onError, readClipboard, enabled, reload }: Props) {
  const [at, setAt] = useMenuAt();
  const [editor, setEditor] = useState<ReturnType<typeof editorAt>>(null);
  const anchor = usePointAnchor(at);
  useEffect(() => {
    const open = (e: MouseEvent, edit: ReturnType<typeof editorAt>) => {
      e.preventDefault();
      setEditor(edit);
      setAt({ x: e.clientX, y: e.clientY });
    };
    const field = (e: MouseEvent) => {
      if (enabled && !enabled()) return;
      const edit = editorAt(e.target);
      if (!edit) return;
      e.stopPropagation();
      open(e, edit);
    };
    const page = (e: MouseEvent) => {
      if (!e.defaultPrevented && (!enabled || enabled())) open(e, null);
    };
    window.addEventListener("contextmenu", field, true);
    if (reload) window.addEventListener("contextmenu", page);
    return () => {
      window.removeEventListener("contextmenu", field, true);
      window.removeEventListener("contextmenu", page);
    };
  }, [enabled, reload, setAt]);
  const pick = (run: () => void | Promise<void>) => {
    setAt(null);
    void Promise.resolve().then(run).catch(onError);
  };
  const action = (title: string, icon: ReactNode, run: () => void | Promise<void>, disabled = false) => (
    <Menu.Item disabled={disabled} className={MENU_ITEM} onClick={() => pick(run)}>
      <span className="text-ink-2">{icon}</span>
      {title}
    </Menu.Item>
  );
  return (
    <Menu.Root modal={false} open={at !== null} onOpenChange={(o) => !o && setAt(null)}>
      <MenuPortal>
        <Menu.Positioner anchor={anchor} side="bottom" align="start" sideOffset={4} collisionPadding={8} className="z-50">
          <Menu.Popup finalFocus={() => editor?.el ?? false} className="g-unfold glass thick float no-bar min-w-40 max-h-(--available-height) overflow-y-auto rounded-lg p-1.5 text-ink outline-none">
            {editor ? (
              <>
                {action(labels.cut, <Scissors size={15} />, () => editor.cutOrCopy(true), !editor.canCopy || !editor.writable)}
                {action(labels.copy, <Copy size={15} />, () => editor.cutOrCopy(false), !editor.canCopy)}
                {action(labels.paste, <ClipboardPaste size={15} />, () => editor.paste(readClipboard), !editor.writable)}
                {action(labels.selectAll, <Scan size={15} />, editor.selectAll)}
              </>
            ) : (
              reload && action(reload, <RotateCw size={15} />, () => location.reload())
            )}
          </Menu.Popup>
        </Menu.Positioner>
      </MenuPortal>
    </Menu.Root>
  );
}
