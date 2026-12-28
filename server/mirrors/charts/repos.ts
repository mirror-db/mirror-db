/**
 * Helm chart repository definitions. Each entry is mirrored at
 * `mirs.uk/charts/<name>/` — `helm repo add <name> https://mirs.uk/charts/<name>`.
 */

export interface HelmRepo {
  /** Repo name — also the path segment under `/charts/`. */
  name: string;
  /** Upstream Helm repo base URL (the dir containing `index.yaml`). */
  url: string;
  description?: string;
  homepage?: string;
  /** Example chart names, for the web UI / docs. */
  example_charts?: string[];
}

export const HelmReposList: HelmRepo[] = [
  {
    name: "keel",
    url: "https://charts.keel.sh",
    example_charts: ["keel"],
  },
  {
    name: "cert-manager",
    url: "https://charts.jetstack.io",
    example_charts: ["cert-manager"],
  },
  {
    name: "gitlab",
    url: "https://charts.gitlab.io",
    example_charts: ["gitlab-agent", "gitlab-runner"],
  },
  {
    name: "nvdp",
    url: "https://nvidia.github.io/k8s-device-plugin",
    example_charts: ["nvidia-device-plugin"],
  },
  {
    name: "nfd",
    url: "https://kubernetes-sigs.github.io/node-feature-discovery/charts",
    example_charts: ["node-feature-discovery"],
  },
  {
    name: "linolabx",
    url: "https://linolabx.github.io/charts",
    example_charts: ["network-exposer"],
  },
  {
    name: "openebs",
    url: "https://openebs.github.io/openebs",
    example_charts: ["openebs"],
  },
  {
    name: "rook",
    url: "https://charts.rook.io/release",
    example_charts: ["rook-ceph", "rook-ceph-cluster"],
  },
  {
    name: "ceph-csi-operator",
    url: "https://ceph.github.io/ceph-csi-operator",
    example_charts: ["ceph-csi-drivers", "ceph-csi-operator"],
  },
  {
    name: "mysql-operator",
    url: "https://mysql.github.io/mysql-operator",
    example_charts: ["mysql-operator", "mysql-innodbcluster"],
  },
  {
    name: "hami",
    url: "https://project-hami.github.io/HAMi",
    example_charts: ["hami"],
  },
  {
    name: "acmehub",
    url: "https://geektr-cloud.github.io/acme-hub",
    example_charts: ["acmehub-syncer"],
  },
  {
    name: "ngc",
    url: "https://helm.ngc.nvidia.com/nvidia",
    example_charts: ["gpu-operator", "gpu-feature-discovery", "dcgm-exporter"],
  },
  {
    name: "cilium",
    url: "https://helm.cilium.io",
    example_charts: ["cilium"],
  },
  {
    name: "argo",
    url: "https://argoproj.github.io/argo-helm",
    example_charts: ["argo-cd", "argo-workflows", "argo-rollouts", "argo-events"],
  },
  {
    name: "metallb",
    url: "https://metallb.github.io/metallb",
    example_charts: ["metallb"],
  },
  {
    name: "frr-k8s",
    url: "https://metallb.github.io/frr-k8s",
    example_charts: ["frr-k8s"],
  },
  {
    name: "truenas-csi",
    url: "https://raw.githubusercontent.com/truenas/truenas-csi/master/charts",
    example_charts: ["truenas-csi"],
  },
  {
    name: "metrics-server",
    url: "https://kubernetes-sigs.github.io/metrics-server",
    example_charts: ["metrics-server"],
  },
  {
    name: "external-dns",
    url: "https://kubernetes-sigs.github.io/external-dns",
    example_charts: ["external-dns"],
  },
];
