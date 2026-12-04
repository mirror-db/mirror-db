import {
  DebianComponents,
  DebianReleases,
} from "@server/conf/apt/presets/os";
import type { AptProtocol } from "@server/conf/apt/types";

export const DefaultDebianVersion = "13";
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

export interface DebianFormState {
  release: string;
  suites: string[];
  components: string[];
  architectures: string[];
  customSuites: string;
  customComponents: string;
  customArchitectures: string;
  protocol: AptProtocol;
}

export function getDebianRelease(version: string) {
  const release = DebianReleases.find((item) => item.version === version);
  if (!release) throw new Error(`Unknown Debian release: ${version}`);
  return release;
}

export function createDebianFormState(
  version = DefaultDebianVersion,
): DebianFormState {
  const release = getDebianRelease(version);
  return {
    release: release.version,
    suites: [...release.suites],
    components: [...DebianComponents],
    architectures: [],
    customSuites: "",
    customComponents: "",
    customArchitectures: "",
    protocol: "https",
  };
}

const customTokens = (value: string) =>
  value
    .split(",")
    .map((token) => token.trim())
    .filter(Boolean);

const mergedTokens = (selected: string[], custom: string) => [
  ...new Set([...selected, ...customTokens(custom)]),
];

const sameValues = (a: string[], b: string[]) =>
  a.length === b.length && a.every((value, index) => value === b[index]);

export function formatDebianError(error: unknown): string {
  if (!(error instanceof Error)) {
    return "生成配置时发生未知错误。";
  }
  if (error.message === "suites must not be empty") {
    return "至少保留一个 archive suite。";
  }
  const invalid = error.message.match(
    /^invalid (suites|components|architectures) value: (.+)$/,
  );
  if (invalid) {
    const fields = {
      suites: "Suites",
      components: "Components",
      architectures: "Architectures",
    } as const;
    return `${fields[invalid[1] as keyof typeof fields]} 包含无效值：${invalid[2]}`;
  }
  return "生成配置时发生错误，请检查选项后重试。";
}

/** Canonical query only; the server's own parser remains the validator. */
export function createDebianQuery(state: DebianFormState): URLSearchParams {
  const query = new URLSearchParams();
  const release = getDebianRelease(state.release);
  const suites = mergedTokens(state.suites, state.customSuites);
  const components = mergedTokens(state.components, state.customComponents);
  const architectures = mergedTokens(
    state.architectures,
    state.customArchitectures,
  );

  if (!sameValues(suites, release.suites)) {
    query.set("suites", suites.join(","));
  }
  if (!sameValues(components, DebianComponents)) {
    query.set("components", components.join(","));
  }
  if (architectures.length) {
    query.set("architectures", architectures.join(","));
  }
  if (state.protocol !== "https") query.set("protocol", state.protocol);

  return query;
}
