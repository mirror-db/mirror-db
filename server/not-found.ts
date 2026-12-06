export interface NotFoundOptions {
  /** The path that was not found, e.g. `/cargo/foo`. */
  pathname: string;
  /** Mirror mounts that do exist, e.g. `["npm", "pypi"]`. */
  mounts: string[];
}

/**
 * Non-navigation misses remain real, machine-safe 404s. Cloudflare answers a
 * missing browser navigation with the SPA, whose router owns the visual 404.
 */
export function notFoundResponse(opts: NotFoundOptions): Response {
  const mount = opts.pathname.replace(/^\/+/, "").split("/")[0] ?? "";
  const mounts = opts.mounts.map((m) => `/${m}/`);
  const body = [
    `404 Not Found: /${mount} is not a mirror on this service.`,
    "",
    "Available mirrors:",
    ...mounts.map((m) => `  ${m}`),
    "",
    "See /api/mirrors for the machine-readable list.",
    "",
  ].join("\n");

  return new Response(body, {
    status: 404,
    headers: {
      "cache-control": "no-store",
      "x-content-type-options": "nosniff",
      "content-type": "text/plain; charset=utf-8",
    },
  });
}
