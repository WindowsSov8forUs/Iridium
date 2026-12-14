import { readFileSync } from "node:fs";
import { join } from "node:path";
import { expect, test } from "vitest";
import { nativeAt } from "../src/chat/at";
import { pathAtMachine } from "../src/machines";
import { atNode, cutAt, formatPlace, knowApps, nodeArg, placeArg, placePath, setOwnNode, splitPlace } from "../src/places";

// The cases internal/place is tested by too.
type Cases = {
  apps: Record<string, string>;
  split: { in: string; name?: string; path: string }[];
  format: { app: string; path: string; out: string }[];
  key: { app: string; path: string; key: string; back?: string }[];
  machine: { sep: string; home: string; in: string; page: string; native: string }[];
};
const c: Cases = JSON.parse(readFileSync(join(import.meta.dirname, "../../internal/place/testdata/places.json"), "utf8"));

test("split and format", () => {
  for (const x of c.split) {
    const got = splitPlace(x.in);
    expect(got).toEqual(x.name ? { name: x.name, path: x.path } : null);
  }
  for (const x of c.format) expect(formatPlace(x.app ? { machine: x.app, path: x.path } : { path: x.path }, (id) => c.apps[id])).toBe(x.out);
});

test("an argument whole, either side by its ID: the host, a computer, another Iridium", () => {
  knowApps({ ownName: "Kumo-2", apps: [{ id: "a1", type: "computer" }, { id: "n1", type: "iridium" }] });
  expect(atNode()).toBe("host@Kumo-2");
  expect(atNode("pc", "otae")).toBe("pc@otae");
  expect(placeArg(undefined, "~/x")).toBe("/@ir/host@Kumo-2/~/x");
  expect(placeArg("a1", "/tmp")).toBe("/@ir/a1@Kumo-2/tmp");
  expect(placeArg("n1", "/srv")).toBe("/@ir/host@n1/srv");
  expect(nodeArg("n2", "/g")).toBe("/@ir/host@n2/g");
  expect(formatPlace({ path: "/x" }, () => undefined)).toBe("/@ir/host@Kumo-2/x");
  expect(placePath("/@ir/host@otae/srv")).toBe("/srv");
});

test("a prefix cut: the host and this node none", () => {
  setOwnNode("Kumo-2");
  expect(cutAt("host@kumo-2")).toEqual({});
  expect(cutAt("Mac@Kumo-2")).toEqual({ computer: "Mac" });
  expect(cutAt("HOST@otae")).toEqual({ node: "otae" });
  expect(cutAt("pc@otae")).toEqual({ computer: "pc", node: "otae" });
  for (const p of ["pc", "@otae", "@", "pc@"]) expect(cutAt(p)).toBeNull();
});

test("machine drive conversion matches Go remote.Native cases", () => {
  expect(c.machine.length).toBeGreaterThan(0);
  for (const x of c.machine) {
    const page = pathAtMachine({ sep: x.sep }, x.in);
    expect(page).toBe(x.page);
    expect(nativeAt({ sep: x.sep }, page)).toBe(x.native);
  }
});
