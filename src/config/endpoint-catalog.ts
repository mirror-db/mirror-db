export interface MdbEndpointLocation {
  origin: string;
  protocol: string;
  host: string;
}

export const MdbOciHosts = [
  "dcr",
  "ghcr",
  "gcr",
  "k8s",
  "quay",
  "mcr",
  "nvcr",
  "ocr",
  "lscr",
] as const;

/** Build every public endpoint from the origin the browser actually reached. */
export function createMdbEndpoints({ origin, protocol, host }: MdbEndpointLocation) {
  const path = (name: string) => `${origin}/${name}`;
  const oci = Object.fromEntries(
    MdbOciHosts.map((name) => [name, `${protocol}//${name}.${host}`]),
  ) as Record<(typeof MdbOciHosts)[number], string>;

  return {
    server: origin,
    api: path("api"),
    keys: path("keys"),
    scripts: path("scripts"),
    conf: {
      root: path("conf"),
      apt: path("conf/apt"),
    },
    speedtest: path("speedtest"),
    relaytest: path("relaytest"),
    npm: path("npm"),
    pypi: path("pypi"),
    charts: path("charts"),
    oci,
    apt: {
      debian: path("debian"),
      debianPorts: path("debian-ports"),
      debianSecurity: path("debian-security"),
      ubuntu: path("ubuntu"),
      ubuntuPorts: path("ubuntu-ports"),
      mise: path("mise"),
      syncthingPkgs: path("syncthing-pkgs"),
      hashicorp: path("hashicorp"),
      opentofu: path("opentofu"),
      githubCli: path("github-cli"),
      gitlabRunnerDeb: path("gitlab-runner-deb"),
    },
    files: {
      anaconda: path("anaconda"),
      cuda: path("cuda"),
      debianCd: path("debian-cd"),
      debianCloud: path("debian-cloud"),
      debianSnapshot: path("debian-snapshot"),
      dockerCe: path("docker-ce"),
      ghProxy: path("gh-proxy"),
      goReleases: path("go-releases"),
      kubeReleases: path("kube-releases"),
      kubernetes: path("kubernetes"),
      libnvidiaContainer: path("libnvidia-container"),
      microsoft: path("microsoft"),
      nodejs: path("nodejs"),
      pigsty: path("pigsty"),
      ubuntuCd: path("ubuntu-cd"),
      ubuntuCloud: path("ubuntu-cloud"),
      ubuntuReleases: path("ubuntu-releases"),
    },
  };
}
