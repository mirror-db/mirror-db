import { beforeEach, describe, expect, it, vi } from "vitest";

import { env } from "@server/test-stubs/cloudflare-workers";

const mocks = vi.hoisted(() => ({
  mdbfetch: vi.fn(),
  cachedfetch: vi.fn(),
}));

vi.mock("@server/pkgs/fetch", () => ({
  mdbfetch: mocks.mdbfetch,
  cachedfetch: mocks.cachedfetch,
}));

import {
  getLatestGgetRelease,
  loadLatestGgetRelease,
  renderUseGgetScript,
  resetGgetReleaseCache,
  type GgetRelease,
} from "./gget";
import { scripts } from "./index";

const binary = "gget-binary-content";
const amd64Sha = "a".repeat(64);
const arm64Sha = "b".repeat(64);

const amd64Name = "gget_1.2.3_linux_amd64";
const arm64Name = "gget_1.2.3_linux_arm64";
const amd64Url =
  `https://github.com/mirror-db/mirror-db/releases/download/gget/v1.2.3/${amd64Name}`;
const arm64Url =
  `https://github.com/mirror-db/mirror-db/releases/download/gget/v1.2.3/${arm64Name}`;

const release: GgetRelease = {
  tag: "gget/v1.2.3",
  version: "1.2.3",
  assets: {
    amd64: { name: amd64Name, officialUrl: amd64Url, sha256: amd64Sha },
    arm64: { name: arm64Name, officialUrl: arm64Url, sha256: arm64Sha },
  },
};

const githubRelease = (overrides: Record<string, unknown> = {}) => ({
  tag_name: "gget/v1.2.3",
  draft: false,
  prerelease: false,
  assets: [
    {
      name: amd64Name,
      browser_download_url: amd64Url,
      digest: `sha256:${amd64Sha}`,
    },
    {
      name: arm64Name,
      browser_download_url: arm64Url,
      digest: `sha256:${arm64Sha}`,
    },
  ],
  ...overrides,
});

beforeEach(() => {
  env.BASE_DOMAIN = "mirs.uk";
  resetGgetReleaseCache();
  mocks.mdbfetch.mockReset();
  mocks.cachedfetch.mockReset();
});

describe("renderUseGgetScript", () => {
  it("embeds both architecture digests, official URLs, mirror origin and gget exports", () => {
    const script = renderUseGgetScript(release, "https://relay.example.com/");

    for (const expected of [
      "#!/bin/sh",
      `_mdb_sha256='${amd64Sha}'`,
      `_mdb_sha256='${arm64Sha}'`,
      `_mdb_official_url='${amd64Url}'`,
      `_mdb_official_url='${arm64Url}'`,
      "_mdb_mirror_origin='https://relay.example.com'",
      '_mdb_download_url="${_mdb_mirror_origin}/scripts/use-gget/gget-${_mdb_arch}"',
      "HTTP_PROXY",
      "HTTPS_PROXY",
      "http_proxy",
      "https_proxy",
      "_mdb_dir=/tmp/gget",
      "export GH_PROXY=\"${_mdb_mirror_origin}/gh-proxy\"",
      "export GH_INSTALL_GLOBAL=true",
      "export PATH=\"${_mdb_dir}:${PATH:-}\"",
      'curl -fsSL --retry 2 -o "$_mdb_tmp" "$_mdb_url"',
      "sha256 mismatch",
    ]) {
      expect(script, expected).toContain(expected);
    }

    expect(script).toContain(
      "if [ -n \"${HTTP_PROXY:-}\" ] || [ -n \"${HTTPS_PROXY:-}\" ] || [ -n \"${http_proxy:-}\" ] || [ -n \"${https_proxy:-}\" ]; then",
    );
    expect(script).toContain(
      "if [ \"$_mdb_has_proxy\" != true ]; then\n      _mdb_url=\"$_mdb_download_url\"",
    );
  });
});

describe("gget release resolution", () => {
  it("selects the latest stable gget release and reads GitHub asset digests", async () => {
    const fetchImpl = vi.fn(async () =>
      new Response(
        JSON.stringify([
          githubRelease({ tag_name: "relay/v0.4.1" }),
          githubRelease({ tag_name: "gget/v2.0.0", prerelease: true }),
          githubRelease(),
        ]),
      ),
    );

    const resolved = await loadLatestGgetRelease(
      fetchImpl as unknown as typeof fetch,
    );

    expect(resolved).toEqual(release);
    expect(fetchImpl).toHaveBeenCalledWith(
      "https://api.github.com/repos/mirror-db/mirror-db/releases?per_page=100",
      { headers: { accept: "application/vnd.github+json" } },
    );
  });

  it("falls back to gget_checksums.txt when an asset has no API digest", async () => {
    const checksumsUrl =
      "https://github.com/mirror-db/mirror-db/releases/download/gget/v1.2.3/gget_checksums.txt";
    const releaseWithoutDigests = githubRelease({
      assets: [
        { name: amd64Name, browser_download_url: amd64Url },
        { name: arm64Name, browser_download_url: arm64Url },
        {
          name: "gget_checksums.txt",
          browser_download_url: checksumsUrl,
        },
      ],
    });
    const fetchImpl = vi.fn(async (input: RequestInfo | URL) => {
      const url = typeof input === "string" ? input : input.toString();
      if (url.includes("/releases?")) {
        return new Response(JSON.stringify([releaseWithoutDigests]));
      }
      return new Response(`${amd64Sha}  ${amd64Name}\n${arm64Sha}  ${arm64Name}\n`);
    });

    const resolved = await loadLatestGgetRelease(
      fetchImpl as unknown as typeof fetch,
    );

    expect(resolved).toEqual(release);
    expect(fetchImpl).toHaveBeenCalledTimes(2);
    expect(
      fetchImpl.mock.calls.some(([url]) => String(url) === checksumsUrl),
    ).toBe(true);
  });

  it("caches the resolved release until its TTL expires", async () => {
    mocks.mdbfetch.mockImplementation(async () =>
      new Response(JSON.stringify([githubRelease()])),
    );
    let now = 1_000;
    await getLatestGgetRelease(() => now);
    await getLatestGgetRelease(() => now + 60_000);
    expect(mocks.mdbfetch).toHaveBeenCalledTimes(1);

    now += 6 * 60_000;
    await getLatestGgetRelease(() => now);
    expect(mocks.mdbfetch).toHaveBeenCalledTimes(2);
  });
});

describe("use-gget routes", () => {
  it("serves the install script with the relay origin", async () => {
    mocks.mdbfetch.mockResolvedValue(
      new Response(JSON.stringify([githubRelease()])),
    );

    const res = await scripts.request("https://mirs.uk/scripts/use-gget", {
      headers: { "x-mdb-relay-host": "relay.example.com" },
    });

    expect(res.status).toBe(200);
    expect(res.headers.get("content-type")).toContain("text/x-shellscript");
    const body = await res.text();
    expect(body).toContain("_mdb_mirror_origin='https://relay.example.com'");
    expect(body).toContain(
      "export GH_PROXY=\"${_mdb_mirror_origin}/gh-proxy\"",
    );
    expect(body).toContain(amd64Sha);
    expect(body).toContain(arm64Sha);
  });

  it("returns the latest arch binary from the endpoint", async () => {
    mocks.mdbfetch.mockResolvedValue(
      new Response(JSON.stringify([githubRelease()])),
    );
    mocks.cachedfetch.mockResolvedValue(
      new Response(binary, {
        status: 200,
        headers: {
          "content-type": "application/octet-stream",
          "content-length": String(binary.length),
          "x-mdb-cache": "miss",
        },
      }),
    );

    const res = await scripts.request(
      "https://mirs.uk/scripts/use-gget/gget-amd64",
    );

    expect(res.status).toBe(200);
    expect(await res.text()).toBe(binary);
    expect(res.headers.get("content-type")).toBe("application/octet-stream");
    expect(res.headers.get("content-disposition")).toBe(
      'attachment; filename="gget"',
    );
    expect(res.headers.get("cache-control")).toBe("public, max-age=300");
    expect(res.headers.has("x-mdb-cache")).toBe(false);
    expect(mocks.cachedfetch).toHaveBeenCalledWith(amd64Url);
  });

  it("falls back to gh-proxy when direct GitHub metadata access fails", async () => {
    const directUrl =
      "https://api.github.com/repos/mirror-db/mirror-db/releases?per_page=100";
    mocks.mdbfetch.mockImplementation(async (input: RequestInfo | URL) => {
      const url = input instanceof Request ? input.url : String(input);
      if (url === directUrl) {
        return new Response("rate limited", { status: 403 });
      }
      expect(url).toBe(`https://gh-proxy.org/${directUrl}`);
      return new Response(JSON.stringify([githubRelease()]));
    });

    const res = await scripts.request("https://mirs.uk/scripts/use-gget");

    expect(res.status).toBe(200);
    expect(await res.text()).toContain(amd64Sha);
    expect(mocks.mdbfetch).toHaveBeenCalledTimes(2);
  });

  it("falls back to gh-proxy for the binary when the official URL fails", async () => {
    mocks.mdbfetch.mockResolvedValue(
      new Response(JSON.stringify([githubRelease()])),
    );
    mocks.cachedfetch.mockImplementation(async (input: RequestInfo | URL) => {
      const url = input instanceof Request ? input.url : String(input);
      if (url === amd64Url) throw new Error("direct GitHub unavailable");
      expect(url).toBe(`https://gh-proxy.org/${amd64Url}`);
      return new Response(binary);
    });

    const res = await scripts.request(
      "https://mirs.uk/scripts/use-gget/gget-amd64",
    );

    expect(res.status).toBe(200);
    expect(await res.text()).toBe(binary);
    expect(mocks.cachedfetch).toHaveBeenCalledTimes(2);
  });

  it("rejects an unsupported architecture without contacting GitHub", async () => {
    const res = await scripts.request(
      "https://mirs.uk/scripts/use-gget/gget-riscv64",
    );

    expect(res.status).toBe(400);
    expect(mocks.mdbfetch).not.toHaveBeenCalled();
  });

  it("answers 502 when release metadata is unavailable", async () => {
    mocks.mdbfetch.mockResolvedValue(new Response("no", { status: 500 }));

    const script = await scripts.request(
      "https://mirs.uk/scripts/use-gget",
    );
    expect(script.status).toBe(502);

    resetGgetReleaseCache();
    const binaryRes = await scripts.request(
      "https://mirs.uk/scripts/use-gget/gget-amd64",
    );
    expect(binaryRes.status).toBe(502);
  });
});
