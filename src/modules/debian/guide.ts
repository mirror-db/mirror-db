import { DebianComponents, DebianReleases } from "@server/conf/apt/presets/os";

import type { AptGuideDefinition } from "../apt/types";

export const DebianArchitectures = [
  "amd64",
  "arm64",
  "armel",
  "armhf",
  "i386",
  "mips64el",
  "mipsel",
  "ppc64el",
  "riscv64",
  "s390x",
] as const;

export const debianAptGuide = {
  id: "debian",
  name: "Debian",
  defaultVersion: "13",
  releases: DebianReleases,
  components: DebianComponents,
  architectures: DebianArchitectures,
  sourceFilename: "debian.sources",
  keyringFilename: "debian-archive-keyring.gpg",
  suitesLegend: "Archive suites",
  suitesDescription: "只覆盖 archive stanza；security suite 始终保持固定。",
  emptySuitesMessage: "至少保留一个 archive suite。",
  customSuiteExample: "例如：sid",
  releaseLabels: {
    "12": "oldstable",
    "13": "stable",
    "14": "testing",
  },
} satisfies AptGuideDefinition;
