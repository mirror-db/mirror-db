import { describe, expect, it } from "vitest";

import { highlightBash } from "./bash-highlight";

describe("highlightBash", () => {
  it("adds token markup for Bash syntax", () => {
    const html = highlightBash('if true; then echo "$HOME"; fi');
    expect(html).toContain("hljs-keyword");
    expect(html).toContain("hljs-variable");
  });

  it("escapes source HTML while highlighting", () => {
    const html = highlightBash('echo "<script>alert(1)</script>"');
    expect(html).not.toContain("<script>");
    expect(html).toContain("&lt;script&gt;");
    expect(html).toContain("&lt;/script&gt;");
  });
});
