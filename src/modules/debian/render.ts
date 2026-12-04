import {
  createAptInstallScript,
  renderAptConfiguration,
} from "../apt/render";
import { debianAptGuide } from "./guide";
import type { DebianFormState } from "./options";

export const debianSourceFilename = () => debianAptGuide.sourceFilename;

export function createDebianInstallScript(source: string): string {
  return createAptInstallScript(source, debianSourceFilename());
}

/** Render entirely in this process. Debian's installed keyring needs no fetch. */
export async function renderDebianConfiguration(
  state: DebianFormState,
  origin: string,
) {
  return renderAptConfiguration(debianAptGuide, state, origin);
}
