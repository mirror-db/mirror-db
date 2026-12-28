import { describe, expect, it, vi, beforeEach } from "vitest";

// Mock the fetch helpers before importing the module under test. `ezfetch`
// serves the upstream index.yaml; `cachedfetch` serves tarballs.
vi.mock("@server/pkgs/fetch", () => ({
  ezfetch: vi.fn(),
  cachedfetch: vi.fn(),
}));

import { charts } from "./index";
import { ezfetch, cachedfetch } from "@server/pkgs/fetch";

const mockEzfetch = ezfetch as ReturnType<typeof vi.fn>;
const mockCachedfetch = cachedfetch as ReturnType<typeof vi.fn>;

function makeRequest(path: string, headers?: Record<string, string>) {
  const relativePath = path.replace(/^\/charts\/?/, "").split("?", 1)[0]!;
  return [
    new Request(`https://mirs.uk${path}`, { headers }),
    { relativePath },
  ] as const;
}

// A minimal upstream index.yaml with one cross-host absolute url and one
// same-host relative url — exercises both rewrite branches. The `app` chart
// carries a quoted number-like version, a real `deprecated` bool, and
// annotations (quoted + a bare bool) to exercise the type-preserving dump.
const INDEX_YAML = `apiVersion: v1
generated: "2024-01-01T00:00:00Z"
entries:
  gitlab-runner:
    - name: gitlab-runner
      version: 0.66.0
      urls:
        - https://gitlab-charts.s3.amazonaws.com/gitlab-runner-0.66.0.tgz
      dependencies:
        - name: cert-manager
          version: v1.21.0
          repository: https://charts.jetstack.io/
        - name: other
          version: 1.0.0
          repository: https://charts.example.com/other
  cert-manager:
    - name: cert-manager
      version: v1.21.0
      urls:
        - charts/cert-manager-v1.21.0.tgz
  app:
    - name: app
      version: "1.10"
      appVersion: "1.20"
      deprecated: true
      annotations:
        catalog.cattle.io/auto-install: "true"
        catalog.cattle.io/featured: "3"
        catalog.cattle.io/bare-bool: true
      urls:
        - https://example.com/app-1.10.tgz
`;

// Cilium publishes same-host relative chart urls; keep its seed covered through
// the public mirror interface rather than only testing the generic keeper.
const CILIUM_INDEX_YAML = `apiVersion: v1
generated: "2026-01-01T00:00:00Z"
entries:
  cilium:
    - name: cilium
      version: 1.20.6
      urls:
        - cilium-1.20.6.tgz
`;

const ARGO_INDEX_YAML = `apiVersion: v1
generated: "2026-01-01T00:00:00Z"
entries:
  argo-cd:
    - name: argo-cd
      version: 9.4.1
      urls:
        - argo-cd-9.4.1.tgz
`;

const METALLB_CHART_URL =
  "https://github.com/metallb/metallb/releases/download/metallb-chart-0.16.2/metallb-0.16.2.tgz";
const METALLB_INDEX_YAML = `apiVersion: v1
generated: "2026-11-04T12:23:08Z"
entries:
  metallb:
    - name: metallb
      version: 0.16.2
      urls:
        - ${METALLB_CHART_URL}
`;

const FRR_K8S_CHART_URL =
  "https://github.com/metallb/frr-k8s/releases/download/frr-k8s-chart-0.0.27/frr-k8s-0.0.27.tgz";
const FRR_K8S_INDEX_YAML = `apiVersion: v1
generated: "2026-10-14T10:08:30Z"
entries:
  frr-k8s:
    - name: frr-k8s
      version: 0.0.27
      urls:
        - ${FRR_K8S_CHART_URL}
`;

const TRUENAS_CSI_CHART_URL =
  "https://raw.githubusercontent.com/truenas/truenas-csi/master/charts/truenas-csi-1.4.0.tgz";
const TRUENAS_CSI_INDEX_YAML = `apiVersion: v1
generated: "2026-12-28T00:00:00Z"
entries:
  truenas-csi:
    - name: truenas-csi
      version: 1.4.0
      urls:
        - ${TRUENAS_CSI_CHART_URL}
`;

const METRICS_SERVER_CHART_URL =
  "https://github.com/kubernetes-sigs/metrics-server/releases/download/metrics-server-helm-chart-3.14.0/metrics-server-3.14.0.tgz";
const METRICS_SERVER_INDEX_YAML = `apiVersion: v1
generated: "2026-12-28T00:00:00Z"
entries:
  metrics-server:
    - name: metrics-server
      version: 3.14.0
      urls:
        - ${METRICS_SERVER_CHART_URL}
`;

const EXTERNAL_DNS_CHART_URL =
  "https://github.com/kubernetes-sigs/external-dns/releases/download/external-dns-helm-chart-1.24.0/external-dns-1.24.0.tgz";
const EXTERNAL_DNS_INDEX_YAML = `apiVersion: v1
generated: "2026-12-28T00:00:00Z"
entries:
  external-dns:
    - name: external-dns
      version: 1.24.0
      urls:
        - ${EXTERNAL_DNS_CHART_URL}
`;

beforeEach(() => {
  vi.clearAllMocks();
  // Fresh Response per call — the keeper re-fetches the index on each refresh.
  mockEzfetch.mockImplementation(async () => new Response(INDEX_YAML));
});

describe("charts mirror", () => {
  it("has correct name and path", () => {
    expect(charts.name).toBe("charts");
    expect(charts.path).toBe("charts");
  });

  it("returns repo metadata as JSON", async () => {
    const res = await charts.fetch(...makeRequest("/charts/gitlab"));
    expect(res.status).toBe(200);
    const body = (await res.json()) as { name: string; url: string };
    expect(body.name).toBe("gitlab");
    expect(body.url).toBe("https://charts.gitlab.io");
  });

  it("routes from the explicit relative path, not a mount-prefix check", async () => {
    const [request] = makeRequest("/not-charts/not-the-repo");

    const res = await charts.fetch(request, { relativePath: "gitlab" });

    expect(res.status).toBe(200);
    expect((await res.json()) as { name: string }).toMatchObject({ name: "gitlab" });
  });

  it("root JSON includes chart list with latest version", async () => {
    const res = await charts.fetch(...makeRequest("/charts/gitlab"));
    const body = (await res.json()) as {
      charts: { name: string; latest: string }[];
    };
    expect(body.charts).toEqual(
      expect.arrayContaining([
        { name: "gitlab-runner", latest: "0.66.0" },
        { name: "app", latest: "1.10" },
      ]),
    );
  });

  it("serves index.yaml as application/yaml for CLI clients", async () => {
    const res = await charts.fetch(...makeRequest("/charts/gitlab/index.yaml"));
    expect(res.headers.get("content-type")).toBe("application/yaml");
  });

  it("serves index.yaml as text/plain for browser requests", async () => {
    const req = new Request("https://mirs.uk/charts/gitlab/index.yaml", {
      headers: { accept: "text/html,application/xhtml+xml" },
    });
    const res = await charts.fetch(req, { relativePath: "gitlab/index.yaml" });
    expect(res.headers.get("content-type")).toContain("text/plain");
  });

  it("404s on unknown repos without fetching upstream indexes", async () => {
    for (const path of [
      "/charts/does-not-exist",
      "/charts/does-not-exist/index.yaml",
    ]) {
      const res = await charts.fetch(...makeRequest(path));
      expect(res.status).toBe(404);
      expect(mockEzfetch).toHaveBeenCalledTimes(0);
    }
  });

  it("fetches upstream index.yaml from the repo's url", async () => {
    await charts.fetch(...makeRequest("/charts/gitlab/index.yaml"));
    expect(mockEzfetch).toHaveBeenCalledWith("https://charts.gitlab.io", [
      "index.yaml",
    ]);
  });

  it("registers Cilium and mirrors its relative chart urls", async () => {
    mockEzfetch.mockImplementation(async (url: string) =>
      new Response(url === "https://helm.cilium.io" ? CILIUM_INDEX_YAML : INDEX_YAML),
    );

    const metadata = await charts.fetch(...makeRequest("/charts/cilium"));
    expect(metadata.status).toBe(200);
    expect(await metadata.json()).toMatchObject({
      name: "cilium",
      url: "https://helm.cilium.io",
      example_charts: ["cilium"],
    });

    const index = await charts.fetch(...makeRequest("/charts/cilium/index.yaml"));
    expect(index.status).toBe(200);
    expect(mockEzfetch).toHaveBeenCalledWith("https://helm.cilium.io", ["index.yaml"]);
    const body = await index.text();
    const uuid = body.match(
      /https:\/\/mirs\.uk\/charts\/cilium\/res\/([0-9a-f-]+)\/cilium-1\.20\.6\.tgz/,
    )?.[1];
    expect(uuid).toBeTruthy();

    mockCachedfetch.mockResolvedValue(new Response("cilium-tarball"));
    const tarball = await charts.fetch(
      ...makeRequest(`/charts/cilium/res/${uuid}/cilium-1.20.6.tgz`),
    );
    expect(mockCachedfetch).toHaveBeenCalledWith(
      "https://helm.cilium.io/cilium-1.20.6.tgz",
    );
    expect(await tarball.text()).toBe("cilium-tarball");
  });

  it("registers Argo and mirrors its relative chart urls", async () => {
    mockEzfetch.mockImplementation(async (url: string) =>
      new Response(
        url === "https://argoproj.github.io/argo-helm" ? ARGO_INDEX_YAML : INDEX_YAML,
      ),
    );

    const metadata = await charts.fetch(...makeRequest("/charts/argo"));
    expect(metadata.status).toBe(200);
    expect(await metadata.json()).toMatchObject({
      name: "argo",
      url: "https://argoproj.github.io/argo-helm",
      example_charts: ["argo-cd", "argo-workflows", "argo-rollouts", "argo-events"],
    });

    const index = await charts.fetch(...makeRequest("/charts/argo/index.yaml"));
    expect(index.status).toBe(200);
    expect(mockEzfetch).toHaveBeenCalledWith("https://argoproj.github.io/argo-helm", [
      "index.yaml",
    ]);
    const body = await index.text();
    const uuid = body.match(
      /https:\/\/mirs\.uk\/charts\/argo\/res\/([0-9a-f-]+)\/argo-cd-9\.4\.1\.tgz/,
    )?.[1];
    expect(uuid).toBeTruthy();

    mockCachedfetch.mockResolvedValue(new Response("argo-tarball"));
    const tarball = await charts.fetch(
      ...makeRequest(`/charts/argo/res/${uuid}/argo-cd-9.4.1.tgz`),
    );
    expect(mockCachedfetch).toHaveBeenCalledWith(
      "https://argoproj.github.io/argo-helm/argo-cd-9.4.1.tgz",
    );
    expect(await tarball.text()).toBe("argo-tarball");
  });

  it("registers MetalLB and mirrors its GitHub release chart urls", async () => {
    mockEzfetch.mockImplementation(async (url: string) =>
      new Response(
        url === "https://metallb.github.io/metallb" ? METALLB_INDEX_YAML : INDEX_YAML,
      ),
    );

    const metadata = await charts.fetch(...makeRequest("/charts/metallb"));
    expect(metadata.status).toBe(200);
    expect(await metadata.json()).toMatchObject({
      name: "metallb",
      url: "https://metallb.github.io/metallb",
      example_charts: ["metallb"],
    });

    const index = await charts.fetch(...makeRequest("/charts/metallb/index.yaml"));
    expect(index.status).toBe(200);
    expect(mockEzfetch).toHaveBeenCalledWith("https://metallb.github.io/metallb", [
      "index.yaml",
    ]);
    const body = await index.text();
    expect(body).not.toContain(METALLB_CHART_URL);
    const uuid = body.match(
      /https:\/\/mirs\.uk\/charts\/metallb\/res\/([0-9a-f-]+)\/metallb-0\.16\.2\.tgz/,
    )?.[1];
    expect(uuid).toBeTruthy();

    mockCachedfetch.mockResolvedValue(new Response("metallb-tarball"));
    const tarball = await charts.fetch(
      ...makeRequest(`/charts/metallb/res/${uuid}/metallb-0.16.2.tgz`),
    );
    expect(mockCachedfetch).toHaveBeenCalledWith(METALLB_CHART_URL);
    expect(await tarball.text()).toBe("metallb-tarball");
  });

  it("registers FRR-K8s and mirrors its GitHub release chart urls", async () => {
    mockEzfetch.mockImplementation(async (url: string) =>
      new Response(
        url === "https://metallb.github.io/frr-k8s" ? FRR_K8S_INDEX_YAML : INDEX_YAML,
      ),
    );

    const metadata = await charts.fetch(...makeRequest("/charts/frr-k8s"));
    expect(metadata.status).toBe(200);
    expect(await metadata.json()).toMatchObject({
      name: "frr-k8s",
      url: "https://metallb.github.io/frr-k8s",
      example_charts: ["frr-k8s"],
    });

    const index = await charts.fetch(...makeRequest("/charts/frr-k8s/index.yaml"));
    expect(index.status).toBe(200);
    expect(mockEzfetch).toHaveBeenCalledWith("https://metallb.github.io/frr-k8s", [
      "index.yaml",
    ]);
    const body = await index.text();
    expect(body).not.toContain(FRR_K8S_CHART_URL);
    const uuid = body.match(
      /https:\/\/mirs\.uk\/charts\/frr-k8s\/res\/([0-9a-f-]+)\/frr-k8s-0\.0\.27\.tgz/,
    )?.[1];
    expect(uuid).toBeTruthy();

    mockCachedfetch.mockResolvedValue(new Response("frr-k8s-tarball"));
    const tarball = await charts.fetch(
      ...makeRequest(`/charts/frr-k8s/res/${uuid}/frr-k8s-0.0.27.tgz`),
    );
    expect(mockCachedfetch).toHaveBeenCalledWith(FRR_K8S_CHART_URL);
    expect(await tarball.text()).toBe("frr-k8s-tarball");
  });

  it("registers TrueNAS CSI and mirrors its raw GitHub chart urls", async () => {
    mockEzfetch.mockImplementation(async (url: string) =>
      new Response(
        url === "https://raw.githubusercontent.com/truenas/truenas-csi/master/charts"
          ? TRUENAS_CSI_INDEX_YAML
          : INDEX_YAML,
      ),
    );

    const metadata = await charts.fetch(...makeRequest("/charts/truenas-csi"));
    expect(metadata.status).toBe(200);
    expect(await metadata.json()).toMatchObject({
      name: "truenas-csi",
      url: "https://raw.githubusercontent.com/truenas/truenas-csi/master/charts",
      example_charts: ["truenas-csi"],
    });

    const index = await charts.fetch(...makeRequest("/charts/truenas-csi/index.yaml"));
    expect(index.status).toBe(200);
    expect(mockEzfetch).toHaveBeenCalledWith(
      "https://raw.githubusercontent.com/truenas/truenas-csi/master/charts",
      ["index.yaml"],
    );
    const body = await index.text();
    expect(body).not.toContain(TRUENAS_CSI_CHART_URL);
    const uuid = body.match(
      /https:\/\/mirs\.uk\/charts\/truenas-csi\/res\/([0-9a-f-]+)\/truenas-csi-1\.4\.0\.tgz/,
    )?.[1];
    expect(uuid).toBeTruthy();

    mockCachedfetch.mockResolvedValue(new Response("truenas-csi-tarball"));
    const tarball = await charts.fetch(
      ...makeRequest(`/charts/truenas-csi/res/${uuid}/truenas-csi-1.4.0.tgz`),
    );
    expect(mockCachedfetch).toHaveBeenCalledWith(TRUENAS_CSI_CHART_URL);
    expect(await tarball.text()).toBe("truenas-csi-tarball");
  });

  it("registers metrics-server and mirrors its GitHub release chart urls", async () => {
    mockEzfetch.mockImplementation(async (url: string) =>
      new Response(
        url === "https://kubernetes-sigs.github.io/metrics-server"
          ? METRICS_SERVER_INDEX_YAML
          : INDEX_YAML,
      ),
    );

    const metadata = await charts.fetch(...makeRequest("/charts/metrics-server"));
    expect(metadata.status).toBe(200);
    expect(await metadata.json()).toMatchObject({
      name: "metrics-server",
      url: "https://kubernetes-sigs.github.io/metrics-server",
      example_charts: ["metrics-server"],
    });

    const index = await charts.fetch(...makeRequest("/charts/metrics-server/index.yaml"));
    expect(index.status).toBe(200);
    expect(mockEzfetch).toHaveBeenCalledWith(
      "https://kubernetes-sigs.github.io/metrics-server",
      ["index.yaml"],
    );
    const body = await index.text();
    expect(body).not.toContain(METRICS_SERVER_CHART_URL);
    const uuid = body.match(
      /https:\/\/mirs\.uk\/charts\/metrics-server\/res\/([0-9a-f-]+)\/metrics-server-3\.14\.0\.tgz/,
    )?.[1];
    expect(uuid).toBeTruthy();

    mockCachedfetch.mockResolvedValue(new Response("metrics-server-tarball"));
    const tarball = await charts.fetch(
      ...makeRequest(`/charts/metrics-server/res/${uuid}/metrics-server-3.14.0.tgz`),
    );
    expect(mockCachedfetch).toHaveBeenCalledWith(METRICS_SERVER_CHART_URL);
    expect(await tarball.text()).toBe("metrics-server-tarball");
  });

  it("registers external-dns and mirrors its GitHub release chart urls", async () => {
    mockEzfetch.mockImplementation(async (url: string) =>
      new Response(
        url === "https://kubernetes-sigs.github.io/external-dns"
          ? EXTERNAL_DNS_INDEX_YAML
          : INDEX_YAML,
      ),
    );

    const metadata = await charts.fetch(...makeRequest("/charts/external-dns"));
    expect(metadata.status).toBe(200);
    expect(await metadata.json()).toMatchObject({
      name: "external-dns",
      url: "https://kubernetes-sigs.github.io/external-dns",
      example_charts: ["external-dns"],
    });

    const index = await charts.fetch(...makeRequest("/charts/external-dns/index.yaml"));
    expect(index.status).toBe(200);
    expect(mockEzfetch).toHaveBeenCalledWith(
      "https://kubernetes-sigs.github.io/external-dns",
      ["index.yaml"],
    );
    const body = await index.text();
    expect(body).not.toContain(EXTERNAL_DNS_CHART_URL);
    const uuid = body.match(
      /https:\/\/mirs\.uk\/charts\/external-dns\/res\/([0-9a-f-]+)\/external-dns-1\.24\.0\.tgz/,
    )?.[1];
    expect(uuid).toBeTruthy();

    mockCachedfetch.mockResolvedValue(new Response("external-dns-tarball"));
    const tarball = await charts.fetch(
      ...makeRequest(`/charts/external-dns/res/${uuid}/external-dns-1.24.0.tgz`),
    );
    expect(mockCachedfetch).toHaveBeenCalledWith(EXTERNAL_DNS_CHART_URL);
    expect(await tarball.text()).toBe("external-dns-tarball");
  });

  it("rewrites chart urls to absolute mirror res/<uuid>/<filename> urls", async () => {
    const res = await charts.fetch(...makeRequest("/charts/gitlab/index.yaml"));
    expect(res.status).toBe(200);
    expect(res.headers.get("content-type")).toBe("application/yaml");

    const body = await res.text();
    // No upstream urls leak through.
    expect(body).not.toContain("https://gitlab-charts.s3.amazonaws.com");
    expect(body).not.toContain("charts/cert-manager-v1.21.0.tgz");
    // Both charts become full mirror urls preserving the filename.
    expect(body).toMatch(
      /https:\/\/mirs\.uk\/charts\/gitlab\/res\/[0-9a-f-]+\/gitlab-runner-0\.66\.0\.tgz/,
    );
    expect(body).toMatch(
      /https:\/\/mirs\.uk\/charts\/gitlab\/res\/[0-9a-f-]+\/cert-manager-v1\.21\.0\.tgz/,
    );
  });

  it("resolves chart urls to the relay host when relayed", async () => {
    const res = await charts.fetch(
      ...makeRequest("/charts/gitlab/index.yaml", {
        "x-mdb-relay-host": "cn.example.com",
      }),
    );
    const body = await res.text();
    expect(body).toMatch(
      /https:\/\/cn\.example\.com\/charts\/gitlab\/res\/[0-9a-f-]+\/gitlab-runner-0\.66\.0\.tgz/,
    );
    expect(body).not.toContain("https://mirs.uk/charts/gitlab/res/");
  });

  it("rewrites dependency repositories (seed + auto-mounted) to mirror urls", async () => {
    const res = await charts.fetch(...makeRequest("/charts/gitlab/index.yaml"));
    const body = await res.text();
    // charts.jetstack.io is a seed (`cert-manager`) — matched despite the
    // trailing slash — and rewritten to this mirror's own origin.
    expect(body).toContain("repository: https://mirs.uk/charts/cert-manager");
    expect(body).not.toContain("https://charts.jetstack.io");
    // An un-seeded dep repo is auto-mounted under a url-derived slug and
    // likewise rewritten — no upstream repo url leaks through.
    expect(body).toContain(
      "repository: https://mirs.uk/charts/charts-example-com-other",
    );
    expect(body).not.toContain("https://charts.example.com/other");
  });

  it("serves an auto-mounted dependency repo as its own mirror", async () => {
    // Discover the mount by rendering a seed index that references it.
    await charts.fetch(...makeRequest("/charts/gitlab/index.yaml"));
    // The slug is now routable like any seed repo.
    const res = await charts.fetch(
      ...makeRequest("/charts/charts-example-com-other"),
    );
    expect(res.status).toBe(200);
    const body = (await res.json()) as { name: string; url: string };
    expect(body.name).toBe("charts-example-com-other");
    expect(body.url).toBe("https://charts.example.com/other");
  });

  it("resolves dependency repositories to the relay host when relayed", async () => {
    const res = await charts.fetch(
      ...makeRequest("/charts/gitlab/index.yaml", {
        "x-mdb-relay-host": "cn.example.com",
      }),
    );
    const body = await res.text();
    expect(body).toContain(
      "repository: https://cn.example.com/charts/cert-manager",
    );
    expect(body).not.toContain("https://mirs.uk/charts/cert-manager");
  });

  it("preserves quoted number-like versions as strings", async () => {
    // Parsed and re-emitted under YAML11: a quoted `version: "1.10"` stays a
    // string and dumps re-quoted, so a consumer doesn't reread it as float 1.1.
    const res = await charts.fetch(...makeRequest("/charts/gitlab/index.yaml"));
    const body = await res.text();
    expect(body).toMatch(/version:\s*['"]1\.10['"]/m);
    expect(body).not.toMatch(/version:\s*1\.1(\D|$)/m);
    expect(body).toMatch(/appVersion:\s*['"]1\.20['"]/m);
  });

  it("forces annotation values to quoted strings", async () => {
    // annotations is map[string]string; a value that looks like a bool/number
    // must stay a string or helm fails "cannot unmarshal bool into ... string".
    // Quoted values round-trip; a bare `true` is coerced to a string too.
    const res = await charts.fetch(...makeRequest("/charts/gitlab/index.yaml"));
    const body = await res.text();
    expect(body).toMatch(/catalog\.cattle\.io\/auto-install:\s*['"]true['"]/);
    expect(body).toMatch(/catalog\.cattle\.io\/featured:\s*['"]3['"]/);
    expect(body).toMatch(/catalog\.cattle\.io\/bare-bool:\s*['"]true['"]/);
    expect(body).not.toMatch(/auto-install:\s*true\s*$/m);
  });

  it("keeps genuine bool fields (deprecated) unquoted", async () => {
    // Counterpart to annotation quoting: `deprecated` is a real bool in helm's
    // schema, parsed as a bool and emitted bare. Quoting it would fail "cannot
    // unmarshal string into ... bool".
    const res = await charts.fetch(...makeRequest("/charts/gitlab/index.yaml"));
    const body = await res.text();
    expect(body).toMatch(/deprecated:\s*true\s*$/m);
    expect(body).not.toMatch(/deprecated:\s*['"]true['"]/);
  });

  it("returns 502 when upstream index.yaml is unreachable", async () => {
    mockEzfetch.mockImplementation(async () => new Response("nope", { status: 503 }));
    const res = await charts.fetch(...makeRequest("/charts/gitlab/index.yaml"));
    expect(res.status).toBe(502);
  });

  it("serves generated timestamp after index is built", async () => {
    await charts.fetch(...makeRequest("/charts/gitlab/index.yaml"));
    const res = await charts.fetch(...makeRequest("/charts/gitlab/generated"));
    expect(await res.text()).toBe("2024-01-01T00:00:00Z");
  });

  it("resolves res/<uuid> back to the original upstream url and streams it", async () => {
    // Build the index so the resMap is populated.
    const idx = await charts.fetch(...makeRequest("/charts/gitlab/index.yaml"));
    const body = await idx.text();
    const uuid = body.match(/res\/([0-9a-f-]+)\/gitlab-runner/)?.[1];
    expect(uuid).toBeTruthy();

    mockCachedfetch.mockResolvedValue(new Response("tarball-bytes"));
    const res = await charts.fetch(
      ...makeRequest(`/charts/gitlab/res/${uuid}/gitlab-runner-0.66.0.tgz`),
    );

    expect(mockCachedfetch).toHaveBeenCalledWith(
      "https://gitlab-charts.s3.amazonaws.com/gitlab-runner-0.66.0.tgz",
    );
    expect(await res.text()).toBe("tarball-bytes");
  });

  it("exposes the original url via res/<uuid>/info", async () => {
    const idx = await charts.fetch(...makeRequest("/charts/gitlab/index.yaml"));
    const body = await idx.text();
    const uuid = body.match(/res\/([0-9a-f-]+)\/cert-manager/)?.[1];

    const res = await charts.fetch(
      ...makeRequest(`/charts/gitlab/res/${uuid}/info`),
    );
    expect(await res.text()).toBe(
      "https://charts.gitlab.io/charts/cert-manager-v1.21.0.tgz",
    );
  });

  it("404s on unknown res uuid", async () => {
    await charts.fetch(...makeRequest("/charts/gitlab/index.yaml"));
    const res = await charts.fetch(
      ...makeRequest("/charts/gitlab/res/00000000-0000-0000-0000-000000000000/x.tgz"),
    );
    expect(res.status).toBe(404);
  });
});
