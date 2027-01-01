// A variable given in an element's style and passed on has every element under it styled and kept
// apart in WebKit (styles.css --k-h): of one on each message's row, 66 MB. One is registered as not
// passed on, or is here: of one element at a time (a window, the root), or with next to nothing in it.
import { readdirSync, readFileSync } from "node:fs";
import { join } from "node:path";
import { expect, test } from "vitest";

const PASSED_ON = {
  root: ["--tint", "--tint-on"],
  // One card, menu, window or message on its way at a time.
  one: ["--transform-origin", "--rows", "--download-progress", "--wheel-color", "--eh", "--frac", "--flash", "--wave-h", "--flown"],
  // A name's stroke, a letter in a disc: words alone in them.
  bare: ["--mark", "--peer"],
};

const src = join(__dirname, "../src");
const files = readdirSync(src, { recursive: true, encoding: "utf8" });
const read = (end: RegExp) => files.filter((f) => end.test(f)).map((f) => readFileSync(join(src, f), "utf8")).join("\n");

test("a variable in an element's style is not passed on, or is known to be of few", () => {
  const own = new Set([...read(/\.css$/).matchAll(/@property (--[\w-]+) \{[^}]*inherits: false/g)].map((m) => m[1]!));
  const given = new Set([...read(/\.tsx?$/).matchAll(/["'](--[\w-]+)["'](?: as string)?\]?: |setProperty\(["'](--[\w-]+)/g)].map((m) => m[1] ?? m[2]!));
  expect(given.size).toBeGreaterThan(10);
  const known = Object.values(PASSED_ON).flat();
  expect([...given].filter((v) => !own.has(v) && !known.includes(v))).toEqual([]);
  expect(known.filter((v) => !given.has(v))).toEqual([]);
});
