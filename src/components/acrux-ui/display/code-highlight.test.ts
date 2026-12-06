import { describe, expect, it } from "vitest";

import { highlightCode } from "./code-highlight";

describe("CodeBlock highlighting", () => {
  it("tokenizes Bash without changing the source text", async () => {
    const code = 'if true; then echo "$HOME"; fi';
    const lines = await highlightCode(code, "bash");

    expect(lines).not.toBeNull();
    expect(lines?.map((line) => line.map((token) => token.content).join("")).join("\n"))
      .toBe(code);
    expect(lines?.flat().some((token) => token.htmlStyle?.["--shiki-light"])).toBe(true);
    expect(lines?.flat().some((token) => token.htmlStyle?.["--shiki-dark"])).toBe(true);
  });

  it("supports shell aliases and preserves hostile text as token content", async () => {
    const code = 'echo "<script>alert(1)</script>"';
    const lines = await highlightCode(code, "sh");

    expect(lines?.flat().map((token) => token.content).join("")).toBe(code);
  });

  it("falls back to plain text for an unregistered language", async () => {
    await expect(highlightCode("plain text", "unknown")).resolves.toBeNull();
  });
});
