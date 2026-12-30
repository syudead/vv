import { describe, expect, it } from "vitest";

import { encodeObjectUrl } from "./objectUrl";

describe("encodeObjectUrl", () => {
  it("preserves IPv6 origins and existing escapes in blob URLs", () => {
    const url = "blob:http://[::1]:8080/a%20b";
    expect(encodeObjectUrl(url)).toBe(url);
    expect(encodeObjectUrl(`blob:https://example.test/<"'>`)).toBe(
      "blob:https://example.test/%3C%22%27%3E",
    );
  });
});
