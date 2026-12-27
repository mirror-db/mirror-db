import { Hono } from "hono";
import { z } from "zod";
import { zValidator } from "@hono/zod-validator";

import { cachedfetch, mdbfetch } from "@server/pkgs/fetch";
import { relayInfo } from "@server/relay";
import {
  useGgetBinaryHandlerRoute,
  useGgetScriptHandlerRoute,
} from "@server/web-routes";

import { sendScript } from "./utils";

export const GgetArchitectures = ["amd64", "arm64"] as const;
export type GgetArchitecture = (typeof GgetArchitectures)[number];

const GgetRepository = "mirror-db/mirror-db";
const GgetReleasePrefix = "gget/v";
const GgetReleasesUrl =
  `https://api.github.com/repos/${GgetRepository}/releases?per_page=100`;
const GhProxyOrigin = "https://gh-proxy.org";
const GgetReleaseTtlMs = 5 * 60 * 1000;

export interface GgetReleaseAsset {
  name: string;
  officialUrl: string;
  sha256: string;
}

export interface GgetRelease {
  tag: string;
  version: string;
  assets: Record<GgetArchitecture, GgetReleaseAsset>;
}

interface GithubAsset {
  name?: unknown;
  browser_download_url?: unknown;
  digest?: unknown;
}

interface GithubRelease {
  tag_name?: unknown;
  draft?: unknown;
  prerelease?: unknown;
  assets?: unknown;
}

interface RawGgetAsset {
  name: string;
  officialUrl: string;
  sha256?: string;
}

type GithubFetch = (url: string) => Promise<Response>;

/**
 * Cloudflare's direct GitHub route is occasionally unavailable or rate-limited.
 * The project's gh-proxy upstream is the fallback; a non-OK direct response is
 * consumed/cancelled before trying it, while the caller handles the final error.
 */
async function fetchGithub(
  fetchImpl: typeof fetch,
  url: string,
  init?: RequestInit,
): Promise<Response> {
  try {
    const direct = await fetchImpl(url, init);
    if (direct.ok) return direct;
    await direct.body?.cancel();
  } catch {
    // Try the fallback below. Preserve the fallback's real failure to callers.
  }
  return fetchImpl(`${GhProxyOrigin}/${url}`, init);
}

const isRecord = (value: unknown): value is Record<string, unknown> =>
  typeof value === "object" && value !== null && !Array.isArray(value);

const isGgetRelease = (value: unknown): value is GithubRelease & {
  tag_name: string;
  assets: GithubAsset[];
} =>
  isRecord(value) &&
  value.draft !== true &&
  value.prerelease !== true &&
  typeof value.tag_name === "string" &&
  value.tag_name.startsWith(GgetReleasePrefix) &&
  Array.isArray(value.assets);

const expectedAssetName = (version: string, arch: GgetArchitecture) =>
  `gget_${version}_linux_${arch}`;

const releaseAssetUrl = (
  asset: GithubAsset,
  tag: string,
  assetName: string,
): string => {
  const browserUrl = typeof asset.browser_download_url === "string"
    ? asset.browser_download_url
    : "";
  if (/^https:\/\/\S+$/.test(browserUrl)) return browserUrl;
  return `https://github.com/${GgetRepository}/releases/download/${tag}/${assetName}`;
};

const digestSha256 = (asset: GithubAsset): string | undefined => {
  if (typeof asset.digest !== "string") return;
  const match = asset.digest.trim().match(/^sha256:([0-9a-f]{64})$/i);
  return match?.[1].toLowerCase();
};

const checksumMap = async (
  assets: GithubAsset[],
  tag: string,
  fetchAsset: GithubFetch,
): Promise<Map<string, string>> => {
  const asset = assets.find((item) => item.name === "gget_checksums.txt");
  if (!asset) return new Map();

  const response = await fetchAsset(
    releaseAssetUrl(asset, tag, "gget_checksums.txt"),
  );
  if (!response.ok) {
    throw new Error(`gget checksum download failed: ${response.status}`);
  }

  const checksums = new Map<string, string>();
  for (const line of (await response.text()).split(/\r?\n/)) {
    const match = line.match(/^([0-9a-f]{64})\s+\*?(.+?)\s*$/i);
    if (!match) continue;
    checksums.set(match[2], match[1].toLowerCase());
  }
  return checksums;
};

const resolveRelease = async (
  releases: unknown,
  fetchAsset: GithubFetch,
): Promise<GgetRelease> => {
  if (!Array.isArray(releases)) {
    throw new Error("GitHub releases response is not an array");
  }

  const latest = releases.find(isGgetRelease);
  if (!latest) throw new Error("no gget release found");

  const version = latest.tag_name.slice(GgetReleasePrefix.length);
  if (!/^[0-9A-Za-z][0-9A-Za-z.+-]*$/.test(version)) {
    throw new Error(`invalid gget release tag: ${latest.tag_name}`);
  }

  const rawAssets = {} as Record<GgetArchitecture, RawGgetAsset>;
  for (const arch of GgetArchitectures) {
    const name = expectedAssetName(version, arch);
    const asset = latest.assets.find(
      (item): item is GithubAsset => isRecord(item) && item.name === name,
    );
    if (!asset) throw new Error(`gget release is missing ${name}`);
    rawAssets[arch] = {
      name,
      officialUrl: releaseAssetUrl(asset, latest.tag_name, name),
      sha256: digestSha256(asset),
    };
  }

  let checksums: Promise<Map<string, string>> | undefined;
  const assets = {} as Record<GgetArchitecture, GgetReleaseAsset>;
  for (const arch of GgetArchitectures) {
    const raw = rawAssets[arch];
    let sha256 = raw.sha256;
    if (!sha256) {
      checksums ??= checksumMap(latest.assets, latest.tag_name, fetchAsset);
      sha256 = (await checksums).get(raw.name);
    }
    if (!sha256) throw new Error(`gget release has no sha256 for ${raw.name}`);
    assets[arch] = { ...raw, sha256 };
  }

  return { tag: latest.tag_name, version, assets };
};

export async function loadLatestGgetRelease(
  fetchImpl: typeof fetch = mdbfetch,
): Promise<GgetRelease> {
  const response = await fetchGithub(fetchImpl, GgetReleasesUrl, {
    headers: { accept: "application/vnd.github+json" },
  });
  if (!response.ok) {
    throw new Error(`GitHub releases request failed: ${response.status}`);
  }
  return resolveRelease(
    await response.json(),
    (url) => fetchGithub(fetchImpl, url),
  );
}

let releaseCache: { value: GgetRelease; expiresAt: number } | undefined;
let releasePending: Promise<GgetRelease> | undefined;

export async function getLatestGgetRelease(
  now: () => number = Date.now,
  fetchImpl: typeof fetch = mdbfetch,
): Promise<GgetRelease> {
  const current = now();
  if (releaseCache && releaseCache.expiresAt > current) {
    return releaseCache.value;
  }
  if (releasePending) return releasePending;

  const loading = loadLatestGgetRelease(fetchImpl);
  releasePending = loading;
  try {
    const value = await loading;
    releaseCache = { value, expiresAt: now() + GgetReleaseTtlMs };
    return value;
  } finally {
    releasePending = undefined;
  }
}

/** Clear the process-local release cache between tests. */
export const resetGgetReleaseCache = () => {
  releaseCache = undefined;
  releasePending = undefined;
};

const shellSingleQuote = (value: string) =>
  `'${value.replaceAll("'", "'\\''")}'`;

export function renderUseGgetScript(
  release: GgetRelease,
  origin: string,
): string {
  const baseOrigin = origin.replace(/\/+$/, "");
  const amd64 = release.assets.amd64;
  const arm64 = release.assets.arm64;

  return `#!/bin/sh
# Generated by mirror-db for gget ${release.version}.
# Usage: source <(curl -fsSL ${baseOrigin}/scripts/use-gget)
_mdb_gget_hash() {
  if command -v sha256sum >/dev/null 2>&1; then
    _mdb_digest=$(sha256sum "$1") || return 1
  elif command -v shasum >/dev/null 2>&1; then
    _mdb_digest=$(shasum -a 256 "$1") || return 1
  else
    printf '%s\\n' 'use-gget: neither sha256sum nor shasum is available' >&2
    return 1
  fi
  printf '%s\\n' "\${_mdb_digest%% *}"
}

_mdb_use_gget() {
  _mdb_machine=$(uname -m 2>/dev/null || true)
  case "$_mdb_machine" in
    x86_64|amd64) _mdb_arch=amd64 ;;
    aarch64|arm64) _mdb_arch=arm64 ;;
    *)
      printf '%s\\n' "use-gget: unsupported architecture: \${_mdb_machine:-unknown}" >&2
      return 1
      ;;
  esac

  _mdb_sha256=''
  _mdb_official_url=''
  case "$_mdb_arch" in
    amd64)
      _mdb_sha256=${shellSingleQuote(amd64.sha256)}
      _mdb_official_url=${shellSingleQuote(amd64.officialUrl)}
      ;;
    arm64)
      _mdb_sha256=${shellSingleQuote(arm64.sha256)}
      _mdb_official_url=${shellSingleQuote(arm64.officialUrl)}
      ;;
  esac

  _mdb_mirror_origin=${shellSingleQuote(baseOrigin)}
  _mdb_download_url="\${_mdb_mirror_origin}/scripts/use-gget/gget-\${_mdb_arch}"
  _mdb_dir=/tmp/gget
  _mdb_bin="\${_mdb_dir}/gget"

  _mdb_has_proxy=false
  if [ -n "\${HTTP_PROXY:-}" ] || [ -n "\${HTTPS_PROXY:-}" ] || [ -n "\${http_proxy:-}" ] || [ -n "\${https_proxy:-}" ]; then
    _mdb_has_proxy=true
  fi

  mkdir -p "$_mdb_dir" || return 1

  _mdb_present=false
  if [ -f "$_mdb_bin" ]; then
    _mdb_actual=$(_mdb_gget_hash "$_mdb_bin") || _mdb_actual=''
    if [ "$_mdb_actual" = "$_mdb_sha256" ]; then
      _mdb_present=true
    fi
  fi

  if [ "$_mdb_present" != true ]; then
    _mdb_url="$_mdb_official_url"
    if [ "$_mdb_has_proxy" != true ]; then
      _mdb_url="$_mdb_download_url"
    fi
    _mdb_tmp=$(mktemp "\${_mdb_dir}/gget.XXXXXX") || return 1
    if ! curl -fsSL --retry 2 -o "$_mdb_tmp" "$_mdb_url"; then
      rm -f "$_mdb_tmp"
      printf '%s\\n' "use-gget: failed to download \${_mdb_url}" >&2
      return 1
    fi
    _mdb_actual=$(_mdb_gget_hash "$_mdb_tmp") || _mdb_actual=''
    if [ "$_mdb_actual" != "$_mdb_sha256" ]; then
      rm -f "$_mdb_tmp"
      printf '%s\\n' "use-gget: sha256 mismatch for \${_mdb_url} (expected \${_mdb_sha256}, got \${_mdb_actual:-none})" >&2
      return 1
    fi
    chmod 0755 "$_mdb_tmp" || { rm -f "$_mdb_tmp"; return 1; }
    mv -f "$_mdb_tmp" "$_mdb_bin" || { rm -f "$_mdb_tmp"; return 1; }
  fi
  chmod 0755 "$_mdb_bin" || return 1

  if [ "$_mdb_has_proxy" != true ]; then
    export GH_PROXY="\${_mdb_mirror_origin}/gh-proxy"
  fi
  export GH_INSTALL_GLOBAL=true
  case ":\${PATH:-}:" in
    *":\${_mdb_dir}:"*) ;;
    *) export PATH="\${_mdb_dir}:\${PATH:-}" ;;
  esac
  return 0
}

_mdb_use_gget
_mdb_gget_status=$?
unset -f _mdb_use_gget _mdb_gget_hash
unset _mdb_machine _mdb_arch _mdb_sha256 _mdb_official_url _mdb_mirror_origin _mdb_download_url _mdb_dir _mdb_bin _mdb_has_proxy _mdb_present _mdb_actual _mdb_url _mdb_tmp _mdb_digest
if [ "$_mdb_gget_status" -eq 0 ]; then
  unset _mdb_gget_status
else
  unset _mdb_gget_status
  return 1 2>/dev/null || exit 1
fi
`;
}

const ggetAssetTargets = ["gget-amd64", "gget-arm64"] as const;
const assetValidator = z.object({ asset: z.enum(ggetAssetTargets) });

export const regUseGgetRoute = (h: Hono) => {
  h.get(useGgetScriptHandlerRoute, async (c) => {
    try {
      const release = await getLatestGgetRelease();
      return sendScript(c, renderUseGgetScript(release, relayInfo(c).origin));
    } catch (error) {
      console.error("use-gget script failed", error);
      return c.text("Bad Gateway\n", 502);
    }
  });

  h.get(
    useGgetBinaryHandlerRoute,
    zValidator("param", assetValidator),
    async (c) => {
      const { asset } = c.req.valid("param");
      const arch = asset.slice("gget-".length) as GgetArchitecture;
      try {
        const release = await getLatestGgetRelease();
        const upstream = await fetchGithub(
          (input, init) => init ? cachedfetch(input, init) : cachedfetch(input),
          release.assets[arch].officialUrl,
        );
        if (!upstream.ok) return c.text("Bad Gateway\n", 502);

        const headers = new Headers(upstream.headers);
        headers.set("content-type", "application/octet-stream");
        headers.set("content-disposition", 'attachment; filename="gget"');
        headers.set("cache-control", "public, max-age=300");
        headers.delete("x-mdb-cache");

        return new Response(upstream.body, {
          status: upstream.status,
          statusText: upstream.statusText,
          headers,
        });
      } catch (error) {
        console.error("use-gget binary failed", error);
        return c.text("Bad Gateway\n", 502);
      }
    },
  );
};
