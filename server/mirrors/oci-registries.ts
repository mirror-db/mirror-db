/** Public OCI mirror definitions, shared by server routing and the web endpoint catalog. */
export const DockerHubRegistry = {
  host: "dcr",
  upstream: "registry-1.docker.io",
} as const;

export const OciRegistries = [
  DockerHubRegistry,
  { host: "ghcr", upstream: "ghcr.io" },
  { host: "gcr", upstream: "gcr.io" },
  { host: "k8s", upstream: "registry.k8s.io" },
  { host: "quay", upstream: "quay.io" },
  { host: "mcr", upstream: "mcr.microsoft.com" },
  { host: "nvcr", upstream: "nvcr.io" },
  { host: "ocr", upstream: "container-registry.oracle.com" },
  { host: "lscr", upstream: "lscr.io" },
] as const;
