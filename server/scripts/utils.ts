import type { Context } from "hono";

/** Browser navigations enter the SPA; every request reaching Hono is data. */
export const sendScript = (c: Context, script: string) =>
  c.text(script, 200, { "Content-Type": "text/x-shellscript" });
