// 娱乐性功能 (otae-c, 2026-12-04): one switch in the settings, this browser's, off unless turned
// on, for the jokes: a compacting agent's face dancing to "朋友的酒" (motion.css g-wine) and a
// session or folder named jeb_ in a rolling rainbow (g-jeb). The marks are always drawn; the root's
// data-fun alone lets them move, so turning it over redraws nothing.
import { useSyncExternalStore } from "react";
import { keep, kept } from "./ui";

const KEY = "fun";
const subs = new Set<() => void>();
const show = (on: boolean) => {
  if (on) document.documentElement.dataset.fun = "";
  else delete document.documentElement.dataset.fun;
};

/** Whether this browser has 娱乐性功能 on. */
export const funOn = () => kept(KEY) === "1";
/** Turns 娱乐性功能 on or off here, kept. */
export function setFun(on: boolean) {
  keep(KEY, on ? "1" : null);
  show(on);
  for (const f of subs) f();
}
/** 娱乐性功能 as the switch shows it. */
export const useFun = () =>
  useSyncExternalStore(
    (f) => (subs.add(f), () => subs.delete(f)),
    funOn,
    () => false,
  );
/** The root as kept, at the page's start. */
export const restoreFun = () => show(funOn());

/** The rainbow's class for a name that is jeb_ exactly (a folder: its last part). */
export const jeb = (name?: string) => (name?.split(/[\\/]/).pop() === "jeb_" ? "g-jeb" : undefined);
