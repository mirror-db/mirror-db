import { UbuntuComponents, UbuntuReleases } from "@server/conf/apt/presets/os";

import type { AptGuideDefinition } from "../apt/types";

export const UbuntuArchitectures = [
  "amd64",
  "arm64",
  "armhf",
  "i386",
  "ppc64el",
  "riscv64",
  "s390x",
] as const;

export const ubuntuAptGuide = {
  id: "ubuntu",
  name: "Ubuntu",
  defaultVersion: "26.04",
  releases: UbuntuReleases,
  components: UbuntuComponents,
  architectures: UbuntuArchitectures,
  sourceFilename: "ubuntu.sources",
  keyringFilename: "ubuntu-archive-keyring.gpg",
  suitesLegend: "Suites",
  suitesDescription: "security 与 archive 位于同一个 stanza。",
  emptySuitesMessage: "至少保留一个 suite。",
  releaseLabels: {
    "22.04": "LTS",
    "24.04": "LTS",
    "26.04": "LTS",
    "26.10": "interim",
  },
} satisfies AptGuideDefinition;
