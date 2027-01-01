// Who may move the page (docs/动画.md): what changes a row's place or height by an animation, or
// writes a scroll place, is one of the few listed here. A new one is not added to a component:
// it is left to the page's movers (chat/scroll/engine.ts, the conversation's scroll: what changes height
// in it needs to say nothing; moves.ts, rows that change places), or, when it must be its own,
// added here with its reason in docs/动画.md.
import { readdirSync, readFileSync, statSync } from "node:fs";
import { join, relative, sep } from "node:path";
import { expect, test } from "vitest";

const src = join(import.meta.dirname, "../src");
const files = (dir: string): string[] => readdirSync(dir).flatMap((f) => (statSync(join(dir, f)).isDirectory() ? files(join(dir, f)) : /\.(tsx?|css)$/.test(f) ? [join(dir, f)] : []));
const code = (f: string) =>
  readFileSync(f, "utf8")
    .split("\n")
    .filter((l) => !/^\s*(\/\/|\*|\/\*)/.test(l))
    .join("\n");
const using = (re: RegExp) =>
  files(src)
    .filter((f) => re.test(code(f)))
    .map((f) => relative(src, f).split(sep).join("/"))
    .sort();

test("an animation made by script only where it is listed", () => {
  expect(using(/\.animate\(/)).toEqual([
    "chat/channel/jump.ts", // the message a quote went to, lit for a moment (colour only)
    "chat/scroll/send.ts", // a message sent: its words, its pictures, on their way over the page
    "chat/scroll/slide.ts", // the conversation meanwhile: what is seen of it, to where it already is
    "lamp.ts", // a lamp breathing in place (its opacity, its halo's size)
    "motion.ts", // sliding keys and message arrival
    "moves.ts", // rows that change places
    "panel.ts", // the phone's bottom panels: where each stands, and what goes at the window's foot with it
    "usage.tsx", // the usage panel's numbers
  ]);
});

test("a conversation's scroll place written only by its follow, and where a thing goes to something", () => {
  expect(using(/\bscrollTop\s*[+-]?=[^=]|scrollIntoView\(|\.scrollTo\(/).filter((f) => f.startsWith("chat/"))).toEqual([
    "chat/channel/chatlogpanel.tsx", // 聊天记录's own list: back where it was left, narrowed anew at its top
    "chat/channel/hand.tsx", // the phone's deck: its own strip, to the card in front or back to rest
    "chat/channel/jump.ts", // to the message a quote answers
    "chat/channel/timeline.tsx", // timeline overview's own list: centers the active bucket on open
    "chat/channel/wakelist.tsx", // 唤醒's own list: a Bot's logins, unfolded, into sight
    "chat/composer.tsx", // the row picked in its own lists, @ and /
    "chat/mention.tsx", // the composer's backdrop with its text
    "chat/said.tsx", // a fold of steps' own list (scrolled in place, capped), kept at its newest
    "chat/scroll/engine.ts", // the conversation's own scroll: the follow, what is seen kept, the page before put in
  ]);
});

test("a row's room opened or shut by CSS only where it is listed", () => {
  expect(using(/g-reveal|grid-rows-\[0fr\]/).filter((f) => f.startsWith("chat/"))).toEqual([
    "chat/channel/nick.tsx", // 未送达: a few words' width in their line
    "chat/channel/profilecard.tsx",
    "chat/channel/script.tsx",
    "chat/channel/wakelist.tsx", // 唤醒: a Bot's logins open under its row
    "chat/composer.tsx",
    "chat/dispatched.tsx",
    "chat/react.tsx",
    "chat/said.tsx",
  ]);
});
