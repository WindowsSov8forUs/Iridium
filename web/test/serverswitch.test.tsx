// Cross-node internal API URL routing (at.ts): ensures peer member/invite API calls stay isolated
// to `/v1/internal/nodes/<peer>/settings/...` and never rewrite non-internal routes.
import { describe, expect, test } from "vitest";
import { atURL } from "../src/at";

const NODE = "bezws27lqpb3rnkp";

describe("atURL", () => {
  test("every request of the internal API is that Iridium's, its query kept", () => {
    expect(atURL("/v1/internal/apps?all=1", NODE)).toBe(`/v1/internal/nodes/${NODE}/settings/apps?all=1`);
    expect(atURL("/v1/internal/apps", "")).toBe("/v1/internal/apps");
  });
  test("what is not of it is never sent to this one", () => {
    expect(() => atURL("/v1/message.create", NODE)).toThrow();
    expect(atURL("/v1/message.create", "")).toBe("/v1/message.create");
  });
});
