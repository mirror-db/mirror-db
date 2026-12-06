import { env } from "cloudflare:workers";

import { mirrorsBySubdomain, mirrorsByPath, mirrors } from "./mirrors";
import { api } from "./api";
import { conf } from "./conf";
import { keys } from "./keys";
import { scripts } from "./scripts";
import { handleSpeedtest } from "./speedtest";
import { handleRelaytest } from "./relaytest";
import { normalizeRelayRequest, withRelayDirectives } from "./relay-control";
import { notFoundResponse } from "./not-found";
import type { Mirror, MountContext } from "./types";
import { mountSwitches } from "./web-routes";

// Vite emits only content-hashed files here; HTML and public files live outside.
// Keep unhashed files out of public/assets/ to preserve this directory invariant.
const VITE_ASSET_CACHE_CONTROL = "public, max-age=315360000, immutable";

/** Mount names advertised on the 404 page, in a stable order. */
const MOUNTS = mirrors
  .filter((m) => m.path)
  .map((m) => m.path as string)
  .sort();

export default {
  async fetch(request) {
    // A direct client must not be able to inject relay response controls; the
    // valid relay-host marker is what makes the header trustworthy.
    request = normalizeRelayRequest(request);
    const url = new URL(request.url);

    // Route on the host, without any port: a relay or a local dev server on a
    // non-default port still has to resolve to the same mirror.
    const rawHost = request.headers.get("host") || url.host;
    const host = rawHost.replace(/:\d+$/, "").replace(/\.$/, "").toLowerCase();
    if (!host) return notFound(request);
    // Loopback is the bare host for local Vite/Wrangler data requests.
    const loopback = host === "localhost" || host === "127.0.0.1" || host === "[::1]";
    if (!loopback && host !== env.BASE_DOMAIN && !host.endsWith(`.${env.BASE_DOMAIN}`)) {
      return notFound(request);
    }
    const subdomain = loopback || host === env.BASE_DOMAIN
      ? "@"
      : host.slice(0, -(env.BASE_DOMAIN.length + 1));

    // Subdomain-routed mirrors (OCI registries) win first.
    const mirror = mirrorsBySubdomain.get(subdomain);
    if (mirror) {
      return serveMirror(mirror, request, { relativePath: url.pathname.slice(1) });
    }

    // A subdomain that is not a mirror is not this site either: the web UI and
    // the path mounts live on the bare domain only. Serving the SPA shell here
    // would answer `200 text/html` for a typo in a registry hostname.
    if (subdomain !== "@") return notFound(request);

    // Path-routed mounts on the bare domain.
    const [, firstSeg, ...rest] = url.pathname.split("/");

    if (firstSeg === mountSwitches.speedtest) return handleSpeedtest(request, rest[0]);
    if (firstSeg === mountSwitches.relaytest) return handleRelaytest(request, rest[0]);

    const pathMirror = firstSeg && mirrorsByPath.get(firstSeg);
    if (pathMirror) {
      return serveMirror(pathMirror, request, { relativePath: rest.join("/") });
    }

    if (firstSeg === "") return serveStatic(request);
    if (firstSeg === mountSwitches.keys) return keys.fetch(request);
    if (firstSeg === mountSwitches.api) return api.fetch(request);
    if (firstSeg === mountSwitches.scripts) return scripts.fetch(request);
    if (firstSeg === mountSwitches.conf) return conf.fetch(request);

    // Cloudflare serves a missing browser navigation as the SPA. A request that
    // reaches this Worker is non-navigation traffic: existing assets may be
    // served, but an unknown path remains a real 404 rather than a shell.
    return serveStaticOr404(request);
  },
} satisfies ExportedHandler<Env>;

/**
 * Every mirror response passes through one shared relay-control middleware.
 * Only mirrors that declare directives are touched; the merge never overrides
 * a directive the mirror (or upstream) already set.
 *
 * Exported so the wiring itself can be tested without reaching an upstream.
 */
export async function serveMirror(
  mirror: Mirror,
  request: Request,
  context: MountContext,
): Promise<Response> {
  const response = await mirror.fetch(request, context);
  return withRelayDirectives(response, mirror.relayDirectives);
}

const notFound = (request: Request): Response =>
  notFoundResponse({ pathname: new URL(request.url).pathname, mounts: MOUNTS });

/** Serve an asset, marking Vite's generated asset directory as immutable. */
async function fetchAsset(request: Request): Promise<Response> {
  const resp = await env.ASSETS.fetch(request);
  const { pathname } = new URL(request.url);
  if ((!resp.ok && resp.status !== 304) || !pathname.startsWith("/assets/")) {
    return resp;
  }

  const headers = new Headers(resp.headers);
  headers.set("cache-control", VITE_ASSET_CACHE_CONTROL);
  headers.delete("expires");
  return new Response(resp.body, {
    status: resp.status,
    statusText: resp.statusText,
    headers,
  });
}

/** Serve from the static assets binding, falling back to the SPA shell. */
async function serveStatic(request: Request): Promise<Response> {
  const resp = await fetchAsset(request);
  if (resp.status !== 404) return resp;
  return env.ASSETS.fetch("http://mirs.uk/index.html");
}

/** Serve a static asset if one exists, otherwise 404. */
async function serveStaticOr404(request: Request): Promise<Response> {
  const resp = await fetchAsset(request);
  if (resp.status !== 404) return resp;
  return notFound(request);
}
