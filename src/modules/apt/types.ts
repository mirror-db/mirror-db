import type { AptProtocol } from "@server/conf/apt/types";

export interface AptGuideRelease {
  readonly version: string;
  readonly codename: string;
  readonly suites: readonly string[];
}

export interface AptGuideDefinition {
  readonly id: "debian" | "ubuntu";
  readonly name: "Debian" | "Ubuntu";
  readonly defaultVersion: string;
  readonly releases: readonly AptGuideRelease[];
  readonly components: readonly string[];
  readonly architectures: readonly string[];
  readonly sourceFilename: `${string}.sources`;
  readonly keyringFilename: string;
  readonly suitesLegend: string;
  readonly suitesDescription: string;
  readonly emptySuitesMessage: string;
  readonly customSuiteExample?: string;
  readonly releaseLabels?: Readonly<Record<string, string>>;
}

export interface AptFormState {
  release: string;
  suites: string[];
  components: string[];
  architectures: string[];
  customSuites: string;
  customComponents: string;
  customArchitectures: string;
  protocol: AptProtocol;
}
