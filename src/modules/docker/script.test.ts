import { describe, expect, it } from "vitest";

import { createMdbEndpoints } from "@/config/endpoint-catalog";

import {
  createDockerDaemonJson,
  createDockerFormState,
  createDockerInstallScript,
  DockerPackages,
} from "./script";

const endpoints = createMdbEndpoints({
  origin: "https://relay.example.com:8443",
  protocol: "https:",
  host: "relay.example.com:8443",
});

const inlineKey = [
  "-----BEGIN PGP PUBLIC KEY BLOCK-----",
  " .",
  " test certificate",
  " -----END PGP PUBLIC KEY BLOCK-----",
].join("\n");

describe("createDockerInstallScript", () => {
  it("inlines the certificate and expands os-release at each deb822 use point", () => {
    const state = createDockerFormState();
    const script = createDockerInstallScript(state, endpoints, inlineKey);

    expect(state.packages).toEqual([...DockerPackages]);
    expect(script).toMatch(/^install -m 0644/);
    expect(script).toContain(
      "install -m 0644 /dev/stdin /etc/apt/sources.list.d/docker.sources <<EOF\n" +
        "Types: deb\n" +
        'URIs: https://relay.example.com:8443/docker-ce/linux/$(. /etc/os-release && echo "${ID}")/\n' +
        'Suites: $(. /etc/os-release && echo "$VERSION_CODENAME")\n' +
        "Components: stable\n" +
        "Architectures: $(dpkg --print-architecture)\n" +
        `Signed-By: ${inlineKey}\n` +
        "EOF\n",
    );
    expect(script).toContain(
      "apt update && apt install -y docker-ce docker-ce-cli containerd.io \\\n  docker-buildx-plugin docker-compose-plugin\n",
    );
    expect(script).not.toContain("curl");
    expect(script).not.toContain("ca-certificates");
    expect(script).not.toContain("/etc/apt/keyrings");
    expect(script).not.toContain(".gpg");
    expect(script).not.toContain("/conf/");
    expect(script).not.toContain("set -eu");
    expect(script).not.toContain('case "${ID}"');
    expect(script).not.toContain("Docker repository requires VERSION_CODENAME");
    expect(script).not.toContain("/etc/docker/daemon.json");
  });

  it("writes the requested registry mirror and creates its directory", () => {
    const state = createDockerFormState();
    state.options = ["mirror"];
    const script = createDockerInstallScript(state, endpoints, inlineKey);

    expect(script).toContain(
      "install -d -m 0755 /etc/docker\n" +
        "install -m 0644 /dev/stdin /etc/docker/daemon.json <<EOF\n" +
        '{"registry-mirrors":["https://dcr.relay.example.com:8443"]}\n' +
        "EOF\n",
    );
  });

  it("combines mirror and tiny log settings in one JSON object", () => {
    expect(createDockerDaemonJson(["mirror", "tinyLog"], endpoints.oci.dcr)).toBe(
      '{"registry-mirrors":["https://dcr.relay.example.com:8443"],"log-opts":{"max-size":"64m","max-file":"4","compress":"true"}}',
    );
  });

  it("can write tiny log settings without a registry mirror", () => {
    expect(createDockerDaemonJson(["tinyLog"], endpoints.oci.dcr)).toBe(
      '{"log-opts":{"max-size":"64m","max-file":"4","compress":"true"}}',
    );
  });

  it("rejects an empty package selection", () => {
    const state = createDockerFormState();
    state.packages = [];
    expect(() => createDockerInstallScript(state, endpoints, inlineKey)).toThrow(
      /packages must not be empty/,
    );
  });
});
