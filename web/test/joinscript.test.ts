import { describe, expect, it } from "vitest";
import { installLine, irLine, joinArgs } from "../src/apps";

// 添加电脑 (apps.tsx): the lines a person pastes on the computer that joins, a join code in them.
const at = "https://ir.example.com";
const code = "ABCDEFGHJKLMNPQR";

describe("joinArgs", () => {
  it("are ir's one entry for joining this Iridium by a code", () => {
    expect(joinArgs(at, code)).toEqual(["computer", at, code]);
    expect(joinArgs(at, code, true)).toEqual(["computer", at, code, "--proxy"]);
  });
});

describe("installLine", () => {
  it("installs from GitHub, then runs ir with the args; with proxy, the script of this Iridium", () => {
    expect(installLine("unix", at, joinArgs(at, code))).toBe(
      "curl -fsSL https://github.com/kumoSleeping/Iridium/releases/latest/download/install.sh | sh -s -- computer https://ir.example.com ABCDEFGHJKLMNPQR",
    );
    expect(installLine("unix", at, joinArgs(at, code, true), true)).toBe(
      "curl -fsSL 'https://ir.example.com/install?proxy' | sh -s -- computer https://ir.example.com ABCDEFGHJKLMNPQR --proxy",
    );
    expect(installLine("win", at, joinArgs(at, code))).toBe(
      'powershell -c "& ([scriptblock]::Create((irm https://github.com/kumoSleeping/Iridium/releases/latest/download/install.ps1))) computer https://ir.example.com ABCDEFGHJKLMNPQR"',
    );
  });
  it("quotes a word that needs it, as each shell does", () => {
    expect(installLine("unix", at, ["computer", "it's"])).toContain("computer 'it'\\''s'");
    expect(installLine("win", at, ["computer", "它's"])).toContain("computer '它''s'");
  });
});

describe("irLine", () => {
  it("is ir's entry, for a computer that has ir", () => {
    expect(irLine("unix", at, code)).toBe("ir computer https://ir.example.com ABCDEFGHJKLMNPQR");
  });
});
