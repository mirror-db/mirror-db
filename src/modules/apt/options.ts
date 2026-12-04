import type { AptFormState, AptGuideDefinition } from "./types";

export function getAptRelease(definition: AptGuideDefinition, version: string) {
  const release = definition.releases.find((item) => item.version === version);
  if (!release) throw new Error(`Unknown ${definition.name} release: ${version}`);
  return release;
}

export function createAptFormState(
  definition: AptGuideDefinition,
  version = definition.defaultVersion,
): AptFormState {
  const release = getAptRelease(definition, version);
  return {
    release: release.version,
    suites: [...release.suites],
    components: [...definition.components],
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

const sameValues = (a: readonly string[], b: readonly string[]) =>
  a.length === b.length && a.every((value, index) => value === b[index]);

export function formatAptError(error: unknown, definition: AptGuideDefinition): string {
  if (!(error instanceof Error)) {
    return "生成配置时发生未知错误。";
  }
  if (error.message === "suites must not be empty") {
    return definition.emptySuitesMessage;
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
export function createAptQuery(
  definition: AptGuideDefinition,
  state: AptFormState,
): URLSearchParams {
  const query = new URLSearchParams();
  const release = getAptRelease(definition, state.release);
  const suites = mergedTokens(state.suites, state.customSuites);
  const components = mergedTokens(state.components, state.customComponents);
  const architectures = mergedTokens(
    state.architectures,
    state.customArchitectures,
  );

  if (!sameValues(suites, release.suites)) {
    query.set("suites", suites.join(","));
  }
  if (!sameValues(components, definition.components)) {
    query.set("components", components.join(","));
  }
  if (architectures.length) {
    query.set("architectures", architectures.join(","));
  }
  if (state.protocol !== "https") query.set("protocol", state.protocol);

  return query;
}
