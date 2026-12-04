import {
  createAptInstallScript,
  renderAptConfiguration,
} from "../apt/render";
import { ubuntuAptGuide } from "./guide";
import type { UbuntuFormState } from "./options";

export const ubuntuSourceFilename = () => ubuntuAptGuide.sourceFilename;

export function createUbuntuInstallScript(source: string): string {
  return createAptInstallScript(source, ubuntuSourceFilename());
}

/** Render entirely in this process. Ubuntu's installed keyring needs no fetch. */
export async function renderUbuntuConfiguration(
  state: UbuntuFormState,
  origin: string,
) {
  return renderAptConfiguration(ubuntuAptGuide, state, origin);
}
