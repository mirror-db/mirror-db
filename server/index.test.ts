import { beforeEach, describe, expect, it, vi } from "vitest";

import { env } from "@server/test-stubs/cloudflare-workers";
import { mirrorsByPath, mirrorsBySubdomain } from "./mirrors";

/**
 * Routing at the front door.
 *
 * Non-navigation requests that reach the Worker and do not resolve to a mount
 * receive a real plain-text 404. Cloudflare's assets layer separately answers
 * missing browser navigations with the SPA and its client-side 404.
 */

const assets = {
  fetch: vi.fn(),
};

async function loadWorker() {
  env.BASE_DOMAIN = "mirs.uk";
  // `ASSETS` is a real binding in production; here it is a stub that knows only
  // the SPA shell and one static file.
  (env as any).ASSETS = assets;
  const mod = await import("./index");
  return mod.default;
}

const req = (path: string, headers: Record<string, string> = {}) =>
  new Request(`https://mirs.uk${path}`, { headers }) as unknown as
    Parameters<Awaited<ReturnType<typeof loadWorker>>["fetch"]>[0];

beforeEach(() => {
  assets.fetch.mockReset();
  assets.fetch.mockImplementation(async (input: any) => {
    const url = typeof input === "string" ? input : input.url;
    if (url.endsWith("/index.html")) {
      return new Response("<!doctype html><title>app</title>", {
        headers: { "content-type": "text/html" },
      });
    }
    if (url.endsWith("/favicon.ico")) {
      return new Response("ico", { headers: { "content-type": "image/x-icon" } });
    }
    return new Response(null, { status: 404 });
  });
});

describe("front door — host routing", () => {
  it("routes a subdomain mirror even when the host carries a port", async () => {
    const worker = await loadWorker();
    // The OCI API probe is local; the spy proves no upstream request is needed.
    const fetchSpy = vi
      .spyOn(globalThis, "fetch")
      .mockImplementation(async () => new Response("upstream", { status: 200 }));
    try {
      // A relay or a dev server on a non-default port must not lose the mirror.
      const res = await worker.fetch(
        new Request("http://dcr.mirs.uk:8788/v2/", {
          headers: { host: "dcr.mirs.uk:8788" },
        }) as any,
      );
      const body = await res.text();
      expect(res.status).toBe(200);
      expect(body).toBe("{}");
      expect(fetchSpy).not.toHaveBeenCalled();
    } finally {
      fetchSpy.mockRestore();
    }
  });

  it("does not serve the site on a subdomain that is not a mirror", async () => {
    const worker = await loadWorker();
    const res = await worker.fetch(
      new Request("https://nope.mirs.uk/", { headers: { host: "nope.mirs.uk" } }) as any,
    );
    expect(res.status).toBe(404);
    expect(assets.fetch).not.toHaveBeenCalled();
  });

  it("treats loopback as the bare domain for local data requests", async () => {
    const worker = await loadWorker();
    const res = await worker.fetch(
      new Request("http://127.0.0.1:4173/api/mirrors", {
        headers: { host: "127.0.0.1:4173" },
      }) as any,
    );
    expect(res.status).toBe(200);
    expect(res.headers.get("content-type")).toContain("application/json");
  });

  it("rejects a host outside BASE_DOMAIN", async () => {
    const worker = await loadWorker();
    const res = await worker.fetch(
      new Request("http://evil.example/v2/", { headers: { host: "evil.example" } }) as any,
    );
    expect(res.status).toBe(404);
    expect(await res.text()).toContain("is not a mirror on this service");
  });
});

describe("front door — mount context", () => {
  it.each([
    ["/npm", ""],
    ["/npm/", ""],
    ["/npm/@Scope/pkg", "@Scope/pkg"],
    ["/npm//empty///segments/?download=a%2Fb", "/empty///segments/"],
    ["/npm/%2fCase%2FStill", "%2fCase%2FStill"],
  ])("resolves %s without rewriting its path", async (path, relativePath) => {
    const worker = await loadWorker();
    const mirror = mirrorsByPath.get("npm")!;
    const fetch = vi.spyOn(mirror, "fetch").mockResolvedValue(
      new Response(null, { status: 204 }),
    );
    try {
      const request = req(path);
      await worker.fetch(request);
      // The mirror receives the same request and the router's only path split.
      expect(fetch).toHaveBeenCalledWith(request, { relativePath });
    } finally {
      fetch.mockRestore();
    }
  });

  it("gives a subdomain mirror its full path without an added slash", async () => {
    const worker = await loadWorker();
    const mirror = mirrorsBySubdomain.get("dcr")!;
    const fetch = vi.spyOn(mirror, "fetch").mockResolvedValue(
      new Response(null, { status: 204 }),
    );
    try {
      const request = new Request("https://dcr.mirs.uk/v2//Thing%2F?x=1", {
        headers: { host: "dcr.mirs.uk" },
      }) as any;
      await worker.fetch(request);
      expect(fetch).toHaveBeenCalledWith(request, { relativePath: "v2//Thing%2F" });
    } finally {
      fetch.mockRestore();
    }
  });
});

describe("front door — unknown paths", () => {
  it("answers a plain-text 404 for an unknown mount (non-browser)", async () => {
    const worker = await loadWorker();
    const res = await worker.fetch(req("/cargo/index.json", { "user-agent": "cargo/1.80" }));

    expect(res.status).toBe(404);
    expect(res.headers.get("content-type")).toContain("text/plain");
    expect(res.headers.get("cache-control")).toBe("no-store");
    const body = await res.text();
    expect(body).toContain("404");
    expect(body).toContain("/cargo");
    // The page lists what does exist, so a typo is self-correcting.
    expect(body).toContain("/npm/");
  });

  it("keeps a direct Worker miss plain-text even when its headers look like a browser", async () => {
    const worker = await loadWorker();
    const res = await worker.fetch(
      req("/goproxy/", { accept: "text/html", "user-agent": "Mozilla/5.0" }),
    );

    // Production navigation is answered by the assets layer as the SPA. Any
    // request that reaches the Worker is a data request, not an HTML render.
    expect(res.status).toBe(404);
    expect(res.headers.get("content-type")).toContain("text/plain");
    expect(await res.text()).toContain("/api/mirrors");
  });

  it("serves the root static shell without owning a second SPA route list", async () => {
    const worker = await loadWorker();
    const res = await worker.fetch(req("/", { accept: "text/html" }));
    expect(res.status).toBe(200);
    expect(await res.text()).toContain("<title>app</title>");

    // Other SPA paths are resolved by Cloudflare's navigation fallback. A
    // direct non-navigation Worker request does not guess that it needs HTML.
    const dataMiss = await worker.fetch(req("/guide/debian", { accept: "application/json" }));
    expect(dataMiss.status).toBe(404);
  });

  it("keeps unknown guide paths as real 404s", async () => {
    const worker = await loadWorker();
    for (const path of ["/guide", "/guide/", "/guide/unknown"]) {
      const res = await worker.fetch(req(path, { accept: "text/html" }));
      expect(res.status).toBe(404);
    }
  });

  it("still serves real static assets", async () => {
    const worker = await loadWorker();
    const res = await worker.fetch(req("/favicon.ico"));
    expect(res.status).toBe(200);
    expect(res.headers.get("content-type")).toContain("image/x-icon");
    expect(res.headers.get("cache-control")).toBeNull();
  });

  it.each([
    "/assets/main-DtKMtfQQ.js",
    "/assets/main-BELREdL1.css",
    "/assets/json-qhed-kSA.js",
    "/assets/fonts/inter-Latin_Ext-Bq8j2mP0.woff2",
  ])("caches the fingerprinted asset %s for ten years", async (path) => {
    const worker = await loadWorker();
    assets.fetch.mockResolvedValue(new Response("asset", {
      headers: {
        "cache-control": "public, max-age=0, must-revalidate",
        etag: '"asset-etag"',
        expires: "Thu, 01 Jan 1970 00:00:00 GMT",
      },
    }));

    const res = await worker.fetch(req(path));
    expect(res.status).toBe(200);
    expect(res.headers.get("cache-control")).toBe("public, max-age=315360000, immutable");
    expect(res.headers.get("etag")).toBe('"asset-etag"');
    expect(res.headers.has("expires")).toBe(false);
    expect(await res.text()).toBe("asset");
  });

  it("does not make the SPA shell immutable", async () => {
    const worker = await loadWorker();
    assets.fetch.mockResolvedValue(new Response("<!doctype html>", {
      headers: { "cache-control": "public, max-age=0, must-revalidate" },
    }));

    const res = await worker.fetch(req("/"));
    expect(res.headers.get("cache-control")).toBe("public, max-age=0, must-revalidate");
  });

  it("renews the immutable lifetime on a hashed asset's 304", async () => {
    const worker = await loadWorker();
    assets.fetch.mockResolvedValue(new Response(null, {
      status: 304,
      headers: { "cache-control": "public, max-age=0, must-revalidate" },
    }));

    const res = await worker.fetch(req("/assets/main-DtKMtfQQ.js", {
      "if-none-match": '"asset-etag"',
    }));
    expect(res.status).toBe(304);
    expect(res.headers.get("cache-control")).toBe("public, max-age=315360000, immutable");
  });

  it("routes /conf/ to the configuration app, not the SPA", async () => {
    const worker = await loadWorker();
    const res = await worker.fetch(req("/conf/apt/debian-12.sources"));
    expect(assets.fetch).not.toHaveBeenCalled();
    expect(res.status).toBe(200);
    expect(res.headers.get("content-type")).toBe("text/plain; charset=utf-8");
    expect(await res.text()).toContain("URIs: https://mirs.uk/debian/");

    // A typo below /conf/ is still a real 404, never the SPA shell.
    const miss = await worker.fetch(req("/conf/aptx"));
    expect(miss.status).toBe(404);
    expect(assets.fetch).not.toHaveBeenCalled();
  });

  it("routes /relaytest/ to the deterministic test upstream, not the SPA", async () => {
    const worker = await loadWorker();
    const res = await worker.fetch(req("/relaytest/fresh"));

    expect(res.status).toBe(200);
    expect(res.headers.get("etag")).toBe('"fresh-v1"');
    expect(await res.text()).toBe("relaytest: fresh v1\n");
    expect(assets.fetch).not.toHaveBeenCalled();
  });

  it("does not let the SPA swallow a known-but-missing mirror path", async () => {
    const worker = await loadWorker();
    // `debian` is a mount, so the request must reach the mirror, never ASSETS.
    const res = await worker.fetch(req("/debian/does-not-exist"));
    expect(assets.fetch).not.toHaveBeenCalled();
    expect(res.status).not.toBe(200);
  });
});
