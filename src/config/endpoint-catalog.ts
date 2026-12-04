import { OciRegistries } from "@server/mirrors/oci-registries";

export interface MdbEndpointLocation {
  origin: string;
  protocol: string;
  host: string;
}

export const MdbOciHosts = OciRegistries.map(({ host }) => host);

/** Build every public endpoint from the origin the browser actually reached. */
export function createMdbEndpoints({ origin, protocol, host }: MdbEndpointLocation) {
  const subpath = (name: string) => `${origin}/${name}`;
  const subhost = (name: string) => `${protocol}//${name}.${host}`;
  const oci = Object.fromEntries(
    MdbOciHosts.map((name) => [name, subhost(name)]),
  ) as Record<(typeof OciRegistries)[number]["host"], string>;

  return {
    server: origin,
    api: subpath("api"),
    keys: subpath("keys"),
    scripts: subpath("scripts"),
    conf: {
      root: subpath("conf"),
      apt: subpath("conf/apt"),
    },
    speedtest: subpath("speedtest"),
    relaytest: subpath("relaytest"),
    npm: subpath("npm"),
    pypi: subpath("pypi"),
    charts: subpath("charts"),
    oci,
    apt: {
      debian: subpath("debian"),
      debianPorts: subpath("debian-ports"),
      debianSecurity: subpath("debian-security"),
      ubuntu: subpath("ubuntu"),
      ubuntuPorts: subpath("ubuntu-ports"),
      mise: subpath("mise"),
      syncthingPkgs: subpath("syncthing-pkgs"),
      hashicorp: subpath("hashicorp"),
      opentofu: subpath("opentofu"),
      githubCli: subpath("github-cli"),
      gitlabRunnerDeb: subpath("gitlab-runner-deb"),
    },
    files: {
      anaconda: subpath("anaconda"),
      cuda: subpath("cuda"),
      debianCd: subpath("debian-cd"),
      debianCloud: subpath("debian-cloud"),
      debianSnapshot: subpath("debian-snapshot"),
      dockerCe: subpath("docker-ce"),
      ghProxy: subpath("gh-proxy"),
      goReleases: subpath("go-releases"),
      kubeReleases: subpath("kube-releases"),
      kubernetes: subpath("kubernetes"),
      libnvidiaContainer: subpath("libnvidia-container"),
      microsoft: subpath("microsoft"),
      nodejs: subpath("nodejs"),
      pigsty: subpath("pigsty"),
      ubuntuCd: subpath("ubuntu-cd"),
      ubuntuCloud: subpath("ubuntu-cloud"),
      ubuntuReleases: subpath("ubuntu-releases"),
    },
  };
}

export type MdbEndpointCatalog = ReturnType<typeof createMdbEndpoints>;
