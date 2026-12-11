// 群聊配置's own reckoning (src/chat/channel/setup.ts): the people as member strings, a new
// session's draft as the ChannelSetup it is made with, the key's count, who may act.
import { describe, expect, test } from "vitest";
import { keepMe, pressLogin, setApp } from "../src/chat/channel/setup";

// A guest is in a channel by its own name alone (docs/api.md "身份"): 全部 does not bring it
// in, and naming everyone else does not gather it into 全部.
// Each app by its ID whole: this Iridium's people "home", a Bot of it "home/bot" (its logins are
// not this one's people's: "home/bot/*" is not of "home").
describe("a login apart (a guest)", () => {
  const apart = (m: string) => m === "home/mika";
  const loginsOf = (app: string) => (app === "home" ? ["kumo", "mika"] : []);
  test("pressed: its own name in or out, 全部 kept", () => {
    expect(pressLogin(["home/*", "home/bot/*"], ["home", "home/bot"], loginsOf, "home", "mika", undefined, apart)).toEqual(["home/*", "home/bot/*", "home/mika"]);
    expect(pressLogin(["home/*", "home/mika"], ["home"], loginsOf, "home", "mika", undefined, apart)).toEqual(["home/*"]);
  });
  test("everyone else named: gathered into 全部, its name kept apart", () => {
    expect(pressLogin(["home/mika"], ["home"], loginsOf, "home", "kumo", undefined, apart)).toEqual(["home/mika", "home/*"]);
  });
});

// An app by its ID whole (docs/node.md "身份"): this Iridium's people "home", its Bot "home/bot"
// beneath it by its form, never among its people.
describe("apps whole", () => {
  test("this Iridium's people all on or off: a Bot's logins of it stay as they are", () => {
    expect(setApp(["home/kumo", "home/bot/x"], "home", true)).toEqual(["home/bot/x", "home/*"]);
    expect(setApp(["home/*", "home/bot/x"], "home", false)).toEqual(["home/bot/x"]);
    expect(setApp(["home/kumo", "home/bot/x"], "home/bot", false, "home/kumo")).toEqual(["home/kumo"]);
  });
  test("me kept: its app's all is the part before its login", () => {
    expect(keepMe(["home/bot/*"], "home/bot/x")).toEqual(["home/bot/*"]);
    expect(keepMe(["home/bot/*"], "home/kumo")).toEqual(["home/bot/*", "home/kumo"]);
  });
});
