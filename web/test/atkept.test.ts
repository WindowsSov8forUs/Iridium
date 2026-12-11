// An agent's <at> in a channel message is kept in its words, drawn as whom it calls (kumo,
// 2026-12-07: Rin's "<at name="Nova"/> Could you…" showed as "Could you…").
import { expect, test } from "vitest";
import { msgOf, nickMarkdown, nickOfURL, nickURL } from "../src/chat/channel/lib";
import { fromSatori } from "../src/chat/refs";

// This Iridium's node (Me.node): its agents "home/agent:<session>".

test("an <at> at a paragraph's start and in a sentence is kept", () => {
  const m = msgOf({ id: "8458", content: 'ask her directly.\n\n<at name="Nova"/> Could you?\n\nAnd 「<at id="home/agent:s1" name="A&amp;B"/>」 <at type="all"/> too.', user: { id: "home/agent:r", name: "Rin" }, created_at: 1, _data: {} } as never)!;
  expect(fromSatori(m.text)).toBe("ask her directly.\n\n@Nova Could you?\n\nAnd 「@A&B」 @全体成员 too.");
});

test("explicit mentions keep the whole nickname, and examples in code stay literal", () => {
  const name = "A&B (Rin)";
  const at = '<at name="A&amp;B (Rin)"/>';
  const code = [`\`${at}\``, `\`\` \` ${at} \`\``, "~~~xml", at, "~~~", "\`\`\`xml", at, "\`\`\`"].join("\n");
  expect(fromSatori(`${at}\n${code}`, undefined, nickMarkdown)).toBe(`[@A&B (Rin)](ir:member/A%26B%20%28Rin%29)\n${code}`);
  expect(nickOfURL(nickURL(name))).toBe(name);
});
