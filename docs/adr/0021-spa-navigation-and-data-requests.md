# ADR 0021 — Browser navigation belongs to one SPA, data misses remain Worker requests

- **Status:** accepted (2026-12-05, implemented and deployment-smoke-tested)
- **Date:** 2026-12-05

## Context

The site previously sent every request through the Worker so it could reject an
unknown hostname before Cloudflare served a static page. It also built separate
SSR shells for the 404, APT index, install scripts and directory listings. That
preserved no-JavaScript pages, but duplicated route knowledge and mixed HTML
rendering into resources whose non-browser clients needed JSON or plain text.

## Decision

Cloudflare uses `run_worker_first: false` with
`not_found_handling: "single-page-application"`. An existing asset is served at
the edge; a missing browser navigation receives the root SPA. Non-navigation
requests to known Worker prefixes receive the resource's real response or 404.
Deployed Cloudflare behavior also returns the SPA for completely unknown
non-navigation paths. This is accepted intentionally: an unknown path has no
HTTP-404 contract, and the Vue 404 is sufficient. Worker-owned resources still
return real error statuses. There is one Vue application and no SSR shell.

`server/web-routes.ts` is the client-safe route catalog. Fixed SPA paths and the
Hono resource patterns come from that module, and directory routes derive from
the actual APT/WebList configuration tables. Components are mapped by route name
in client code, without a second path list. The SPA fetches the same URL for APT
JSON, deb822 text and shell scripts; directory data keeps `?format=json`.

Directory filenames are not navigation links. The Actions column exposes one
popover per file with quoted curl/wget/axel command buttons. There is deliberately
no browser file-download path; the earlier streaming-save experiment was removed
on 2026-12-06 rather than retained as another compatibility branch.

The SPA validates its host with a non-navigation `HEAD /api/mirrors`, because an
unknown host's `/` navigation is answered by the asset layer before the Worker
can reject it. An unknown host shows the frontend 404 and, after five seconds,
redirects to the selected Bilibili video for `zh-*` browser languages and the
selected YouTube video otherwise. Language is deliberately only a locale
approximation, not GeoIP. Ordinary path/resource 404s never redirect.

## Consequences

An unknown path or host may have the SPA fallback's HTTP 200, including a
non-navigation unknown path; no Worker-first routing is added to recover HTTP
404 semantics. Direct browser navigation to a mirror
file enters the SPA rather than downloading automatically; users copy a command
from the directory's Actions popover. Package managers and command-line downloads
are unaffected.
Hashed `/assets/*` caching lives in `public/_headers` now that normal asset
requests bypass the Worker.
