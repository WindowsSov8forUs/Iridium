import { describe, expect, it } from "vitest";
import { connectLine, installLine } from "../src/apps";

// 添加电脑 (apps.tsx): the lines a person pastes on the computer that joins, a join code in them.
const at = "https://ir.example.com";

describe("installLine", () => {
  it("quotes a word that needs it, as each shell does", () => {
    expect(installLine("unix", at, ["computer", "it's"])).toContain("computer 'it'\\''s'");
    expect(installLine("win", at, ["computer", "它's"])).toContain("computer '它''s'");
  });
});

describe("connectLine", () => {
  it("serves native /connect.sh on Unix and /connect.ps1 on Windows", () => {
    expect(connectLine("unix", at, "ABCD-1234")).toBe(`curl -fsSL ${at}/connect.sh | sh -s -- ${at} ABCD-1234`);
    expect(connectLine("win", at, "ABCD-1234")).toBe(`powershell -c "& ([scriptblock]::Create((irm ${at}/connect.ps1))) ${at} ABCD-1234"`);
    expect(connectLine("unix", at, "ABCD-1234", false)).toBe(`curl -fsSL ${at}/connect.sh | sh -s -- ${at} ABCD-1234 --no-service`);
    expect(connectLine("win", at, "ABCD-1234", false)).toBe(`powershell -c "& ([scriptblock]::Create((irm ${at}/connect.ps1))) ${at} ABCD-1234 --no-service"`);
    expect(connectLine("unix", at, "ABCD-1234", { service: false, shell: false, name: "MyBox" })).toBe(
      `curl -fsSL ${at}/connect.sh | sh -s -- ${at} ABCD-1234 --no-service --no-shell --name MyBox`,
    );
    expect(connectLine("win", at, "ABCD-1234", { service: true, shell: false, name: "MyBox" })).toBe(
      `powershell -c "& ([scriptblock]::Create((irm ${at}/connect.ps1))) ${at} ABCD-1234 --no-shell --name MyBox"`,
    );
  });
});
