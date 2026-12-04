import { aptPresetRegistry } from "@server/conf/apt/presets";
import { renderAptSource } from "@server/conf/apt/sources";
import type { AptKeyLoader } from "@server/conf/apt/types";
import { shell } from "@server/pkgs/shell";

import { createAptQuery, getAptRelease } from "./options";
import type { AptFormState, AptGuideDefinition } from "./types";

const browserInlineKey: AptKeyLoader = async (name) => {
  throw new Error(`Inline APT key is unavailable in the browser: ${name}`);
};

export function createAptInstallScript(source: string, filename: string): string {
  return shell.render(
    shell.heredoc(
      `install -m 0644 /dev/stdin /etc/apt/sources.list.d/${filename}`,
      source,
      { expand: false },
    ),
  );
}

/** Render entirely in this process. Installed distribution keyrings need no fetch. */
export async function renderAptConfiguration(
  definition: AptGuideDefinition,
  state: AptFormState,
  origin: string,
) {
  const release = getAptRelease(definition, state.release);
  const entry = aptPresetRegistry.get(`${definition.id}-${release.version}`);
  if (!entry) throw new Error(`Unregistered ${definition.name} preset: ${release.version}`);

  const source = await renderAptSource(entry, {
    origin,
    query: createAptQuery(definition, state),
    inlineKey: browserInlineKey,
  });
  return {
    source,
    filename: definition.sourceFilename,
    script: createAptInstallScript(source, definition.sourceFilename),
  };
}
