import { describe, expect, it } from "vitest";
import { BILIBILI_REDIRECT, unknownHostRedirect, YOUTUBE_REDIRECT } from "./not-found";

describe("unknown-host redirect", () => {
  it.each(["zh", "zh-CN", "zh-TW"])("uses Bilibili for %s", (language) => {
    expect(unknownHostRedirect([language])).toBe(BILIBILI_REDIRECT);
  });

  it("uses YouTube for other languages and an empty language list", () => {
    expect(unknownHostRedirect(["en-US", "fr"])).toBe(YOUTUBE_REDIRECT);
    expect(unknownHostRedirect([])).toBe(YOUTUBE_REDIRECT);
  });
});
