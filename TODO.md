# TODO

Follow-ups from the 2026-11-03 full review. Each item states how it was observed,
so it can be re-checked without redoing the investigation.

## 1. `gcr.io` — reachability from the CN egress (keep the mirror)

Observed: three probes of `https://gcr.io/v2/` timed out from the default
network, while `ghcr.io`, `quay.io`, `mcr.microsoft.com`, `nvcr.io`,
`container-registry.oracle.com` and `lscr.io` all answered.

Re-checked through `https_proxy=http://10.0.0.5:3128`: `gcr.io`, `eu.gcr.io`,
`us.gcr.io` and `mirror.gcr.io` all answer `401` with a well-formed
`Bearer realm="https://gcr.io/v2/token"` — the registry is alive. So this is a
routing/DPI problem on the path, not a shutdown. **Mirror kept.**

Open question: does `dcr/ghcr/k8s/...`-style proxying of `gcr.io` work from a
real CN client, or only from the relay? Needs one test from a domestic host
(`docker pull gcr.mirs.uk/...`).

## 2. ~~`apt.syncthing.dev` no longer resolves~~ — resolved

`apt.syncthing.dev` has no DNS record; the archive lives at
`https://apt.syncthing.net/` with suite `syncthing` (components `stable`,
`stable-v2`, `candidate`, `nightly`). The mirror now points there; `dists/` has
no listing upstream, so the suite list stays explicit. Since M3 the mount is a
snapshot mount, so directory browsing is synthesised from its metadata instead
of answering `404`.

## 2b. Syncthing's second signing certificate

The archive is dual-signed but only one certificate is published. Our key mirror
serves both, so the mount works; the underlying upstream inconsistency is
theirs. Recheck when they drop the 2014 signature (then the extra fetch can go).

## 2c. ~~`debian-ports` has no key endpoint~~ — resolved

`https://www.ports.debian.org/` publishes the yearly keys directly. The key
mirror merges `archive_2026.key` and `archive_2027.key`; add the next yearly key
before the older certificate expires.

## 3. ~~`packages.opentofu.org` is not an APT tree~~ — resolved

The APT root is `https://packages.opentofu.org/opentofu/tofu/any/` with suite
`any` and component `main`. Its index is signed by the packagecloud repository
key, not just the provider key, so the key mirror now merges both.

## 4. ~~`packages.k8s.io` prefix returns 403~~ — resolved

Only the bare repository prefix answers 403. Concrete
`core:/stable:/v<minor>/deb/` trees anonymously serve InRelease, Packages,
Release.key and packages. The configuration presets use those stable trees.

## 5. `/pypi/simple/` transfers 48 MB on a miss

Upstream serves 48,031,464 B identity and 7,663,752 B gzip. The mirror requests
identity, so a cold entry costs 48 MB. With the new 10-minute revalidation this
happens rarely; if it becomes a cost problem, the fix is to request `gzip` for
this one document and store the compressed variant with its own cache key —
do **not** store a re-encoded body under the identity key.

## 6. `cuda` base is a moving target

`developer.download.nvidia.com/compute/cuda/repos/` lists per-distro dirs
(`debian12/`, `ubuntu2204/`, …) — the repo layout behind them changes with each
CUDA release, and the old ones stay. Nothing to do now; revisit if a stale
`/cuda/…` path starts advertising removed packages.

## 7. `wrangler dev` leaves `pkg/sumdb/` in the repo root

Go module sumdb cache created by `go test`/`go build` when `GOFLAGS`/`GOPATH`
resolve into the repo. Add `/pkg` to `.gitignore` if it keeps reappearing (it
was deleted manually this round).

## 8. M1–M4 Relay cache stack deployment verification

Implementation and automated tests are present, but no deployed stack has been
verified. Exercise the M1 hash store, M2 request cache and policy handling, M3
APT metadata/prefetch, the immutable active segment and M4 telemetry on a real
relay. For M4, configure a real Prometheus scrape of the authenticated endpoint
and check the exported families, labels and lifecycle under live traffic.

Evidence so far is limited to tests, the one-shot Docker RustFS 1.0.6 check on
2026-11-23 and one-off snapshot builds against five real APT upstreams. Those
checks are not deployment verification and are not part of CI.

## 9. Per-mirror response directive review after M4

The current directives are a conservative generic baseline. Review each mirror's
upstream semantics before selecting `X-MDB-Relay` values such as `no-store` and
`prefetch`, or standard controls such as `Cache-Control: no-transform`. Do not
apply one mirror's publication or caching contract globally, and do not move
these response-side decisions into manifest policy.

## 10. Immutable path coverage — six unresolved checks

The [2026-11-27 audit](docs/design/immutable-path-coverage.md) records the
evidence and classification behind these open items:

1. **`ubuntu-cd` directory semantics.** Version directories, `current/` aliases
   and point-release respins have not been fully probed, so no static rule is
   declared.
2. **Third-party APT pool re-uploads.** Vendor-maintained pools have no common
   same-path/no-re-upload promise; `pool/` remains unproven rather than immutable.
3. **npm unpublish residue.** npm permits restricted unpublish, so a removed
   version could later reappear with different bytes; the current tarball rule
   accepts that residual risk.
4. **Class-B publication contracts.** The no-rewrite assumption for `debian-cd`,
   `debian-cloud`, `ubuntu-cloud` and `nodejs` is an upstream contract, not a
   protocol guarantee, and needs review when those contracts change.
5. **`gcr` audit network.** The 2026-11-27 research network timed out, leaving
   `artifacts-downloads/…` unverified. General `gcr.io` reachability is already
   tracked in TODO item 1 above.
6. **Ubuntu `release-YYYYMMDD.N` suffixes.** `.N` respin directories were
   observed and are covered, but other future suffix rules are unproven; they
   would cause false negatives, not false immutable declarations.
