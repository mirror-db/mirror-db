import { afterEach, describe, expect, it, vi } from "vitest";
import { effectScope, nextTick } from "vue";

import { createMdbEndpoints } from "@/config/endpoint-catalog";

import { useDockerScript } from "./useDockerScript";

const endpoints = createMdbEndpoints({
  origin: "https://mirs.uk",
  protocol: "https:",
  host: "mirs.uk",
});

const inlineKey = [
  "-----BEGIN PGP PUBLIC KEY BLOCK-----",
  " .",
  " live certificate",
  " -----END PGP PUBLIC KEY BLOCK-----",
].join("\n");

afterEach(() => {
  vi.restoreAllMocks();
});

describe("useDockerScript", () => {
  it("fetches the current inline key once and reuses it across option changes", async () => {
    const fetchSpy = vi.spyOn(globalThis, "fetch").mockResolvedValue(
      new Response(`${inlineKey}\n`, {
        status: 200,
        headers: { "content-type": "text/plain" },
      }),
    );
    const scope = effectScope();
    const docker = scope.run(() => useDockerScript(endpoints))!;

    await vi.waitFor(() => {
      expect(docker.script.value).toContain(`Signed-By: ${inlineKey}\n`);
    });
    expect(fetchSpy).toHaveBeenCalledTimes(1);
    expect(fetchSpy.mock.calls[0][0]).toBe(
      "https://mirs.uk/keys/apt/docker-ce/in-sources",
    );
    expect(docker.evaluating.value).toBe(false);

    docker.form.packages = ["docker-ce"];
    docker.form.options = ["mirror"];
    await nextTick();
    expect(docker.script.value).toContain("apt install -y docker-ce\n");
    expect(docker.script.value).toContain("https://dcr.mirs.uk");
    expect(fetchSpy).toHaveBeenCalledTimes(1);
    scope.stop();
  });

  it("surfaces a key-fetch failure without generating a script", async () => {
    vi.spyOn(globalThis, "fetch").mockResolvedValue(
      new Response("bad gateway", {
        status: 502,
        headers: { "content-type": "text/plain" },
      }),
    );
    const scope = effectScope();
    const docker = scope.run(() => useDockerScript(endpoints))!;

    await vi.waitFor(() => {
      expect(docker.errorMessage.value).toBe(
        "无法获取 Docker 签名证书，请稍后重试。",
      );
    });
    expect(docker.script.value).toBe("");
    expect(docker.evaluating.value).toBe(false);
    scope.stop();
  });
});
