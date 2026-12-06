import { Hono } from "hono";
import { describe, expect, it } from "vitest";

import { sendScript } from "./utils";

const source = 'echo "<script>alert(1)</script>"\n';
const app = new Hono();
app.get("/", (c) => sendScript(c, source));

describe("sendScript", () => {
  it.each(["Mozilla/5.0", "curl/8.5.0"])(
    "keeps the exact shellscript response for %s requests that reach the Worker",
    async (userAgent) => {
      const res = await app.request("/", { headers: { "user-agent": userAgent } });

      expect(res.headers.get("content-type")).toContain("text/x-shellscript");
      expect(await res.text()).toBe(source);
    },
  );
});
