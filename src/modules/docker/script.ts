import { renderAptSources } from "@server/conf/apt/render";
import { shell } from "@server/pkgs/shell";

import type { MdbEndpointCatalog } from "@/config/endpoint-catalog";

export const DockerPackages = [
  "docker-ce",
  "docker-ce-cli",
  "containerd.io",
  "docker-buildx-plugin",
  "docker-compose-plugin",
] as const;

export interface DockerFormState {
  options: string[];
  packages: string[];
}

export function createDockerFormState(): DockerFormState {
  return {
    options: [],
    packages: [...DockerPackages],
  };
}

export function createDockerDaemonJson(
  options: readonly string[],
  dockerMirror: string,
): string | null {
  const config: Record<string, unknown> = {};
  if (options.includes("mirror")) {
    config["registry-mirrors"] = [dockerMirror];
  }
  if (options.includes("tinyLog")) {
    config["log-opts"] = {
      "max-size": "64m",
      "max-file": "4",
      compress: "true",
    };
  }
  return Object.keys(config).length ? JSON.stringify(config) : null;
}

export function createDockerInstallScript(
  state: DockerFormState,
  endpoints: MdbEndpointCatalog,
  inlineKey: string,
): string {
  if (!state.packages.length) throw new Error("packages must not be empty");
  if (!inlineKey.trim()) throw new Error("Docker APT key must not be empty");

  const source = renderAptSources([
    {
      uris: `${endpoints.files.dockerCe}/linux/$(. /etc/os-release && echo "\${ID}")/`,
      suites: ['$(. /etc/os-release && echo "$VERSION_CODENAME")'],
      components: ["stable"],
      architectures: ["$(dpkg --print-architecture)"],
      signedBy: { sources: inlineKey.trim() },
    },
  ]);
  const daemonJson = createDockerDaemonJson(state.options, endpoints.oci.dcr);
  const daemon = () => {
    if (daemonJson === null) return null;
    return shell.block([
      "install -d -m 0755 /etc/docker",
      shell.heredoc("install -m 0644 /dev/stdin /etc/docker/daemon.json", daemonJson),
    ])();
  };

  return shell.render(
    shell.script([
      shell.heredoc("install -m 0644 /dev/stdin /etc/apt/sources.list.d/docker.sources", source),
      daemon,
      shell.line(["apt update && apt install -y", ...state.packages]),
    ]),
  );
}
