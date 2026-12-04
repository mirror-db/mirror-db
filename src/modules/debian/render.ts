import { aptPresetRegistry } from "@server/conf/apt/presets";
import { renderAptSource } from "@server/conf/apt/sources";
import type { AptKeyLoader } from "@server/conf/apt/types";

import {
  createDebianQuery,
  getDebianRelease,
  type DebianFormState,
} from "./options";

const browserInlineKey: AptKeyLoader = async (name) => {
  throw new Error(`Inline APT key is unavailable in the browser: ${name}`);
};

export const debianSourceFilename = (codename: string) =>
  `debian-${codename}.sources`;

export function createDebianInstallScript(
  source: string,
  codename: string,
): string {
  const filename = debianSourceFilename(codename);
  return `install -m 0644 /dev/stdin /etc/apt/sources.list.d/${filename} <<'EOF'\n${source}EOF\n`;
}

/** Render entirely in this process. Debian's installed keyring needs no fetch. */
export async function renderDebianConfiguration(
  state: DebianFormState,
  origin: string,
) {
  const release = getDebianRelease(state.release);
  const entry = aptPresetRegistry.get(`debian-${release.version}`);
  if (!entry) throw new Error(`Unregistered Debian preset: ${release.version}`);

  const source = await renderAptSource(entry, {
    origin,
    query: createDebianQuery(state),
    inlineKey: browserInlineKey,
  });
  return {
    source,
    filename: debianSourceFilename(release.codename),
    script: createDebianInstallScript(source, release.codename),
  };
}
