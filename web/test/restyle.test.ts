// Tailwind's space-* and divide-* come out as :where(.x > :not(:last-child)): asked of every element
// there is, so any parent given or losing a child has all before it, and all in them, worked out
// again. Base UI puts guards into #root as each popover opens and shuts: the whole page, 24 ms and
// more a time (kumo, 2026-12-23: every press on the sidebar lagged). A flex gap, or a border with
// last: on the row itself, asks it of that row alone.
import { readdirSync, readFileSync, statSync } from "node:fs";
import { join, relative } from "node:path";
import { expect, test } from "vitest";

const src = join(import.meta.dirname, "../src");
const files = (dir: string): string[] => readdirSync(dir).flatMap((f) => (statSync(join(dir, f)).isDirectory() ? files(join(dir, f)) : /\.(tsx?|css)$/.test(f) ? [join(dir, f)] : []));
const code = (f: string) => readFileSync(f, "utf8").replace(f.endsWith(".css") ? /\/\*[^]*?\*\//g : /^\s*(\/\/|\*|\/\*).*$/gm, "");
const using = (re: RegExp) => files(src).filter((f) => re.test(code(f))).map((f) => relative(src, f));

test("no class that has the whole page's style worked out again as a child comes or goes", () => {
  expect(using(/[\s"'`:](-?space|divide)-[xy](-|[\s"'`])/)).toEqual([]);
});

// The same of a selector that ends in :last-child alone (".g-swap > :last-child"): asked of #root's
// own children too, and then all of the page is styled again as a popover or the settings leave it,
// 140 ms on a long page.
test("no selector that ends in the last child of anything", () => {
  expect(using(/[\s>+~(,]:(last|only|nth-last)-(child|of-type)/)).toEqual([]);
});

// What is in a group drawn otherwise by the focus somewhere in it: 14 ms a move of the focus, of
// which a popover makes two as it opens and two as it shuts. ui.tsx focusIn, focusRing instead.
test("no class that has the whole page gone over as the focus moves", () => {
  expect(using(/[\s"'`:](group|in|peer)-(focus-within|has-\[[^\]\s]*focus)[^\s"'`]*:/)).toEqual([]);
});

// A :has() asked of every element (":has(> .pack-frame)"): each change anywhere has all it is under, and
// all in that, worked out again. 2400 elements twice as the phone's sheet was let go, 160 ms on a slow
// phone (kumo, 2027-01-02). It is asked of a class, or within one.
test("no selector that asks every element what it has", () => {
  expect(using(/^\s*\*?:has\(/m)).toEqual([]);
});

// Tailwind's rotate-* turns a thing by its `rotate`, and that of an <svg> Chromium leaves to the page: a frame
// worked out again each 16 ms for as long as an arrow turns, all through what it opens (2027-01-02).
// rotate-z-* turns it by its transform, which the browser plays by itself.
test("no icon turned by the page itself", () => {
  expect(using(/transition-(transform|all|\[[^\]]*rotate)[^\n]*[\s"'`:]-?rotate-[\d[(]/)).toEqual([]);
});
