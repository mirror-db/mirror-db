import {
  createAptFormState,
  createAptQuery,
  formatAptError,
  getAptRelease,
} from "../apt/options";
import type { AptFormState } from "../apt/types";
import { debianAptGuide } from "./guide";

export const DefaultDebianVersion = debianAptGuide.defaultVersion;
export { DebianArchitectures } from "./guide";
export type DebianFormState = AptFormState;

export function getDebianRelease(version: string) {
  return getAptRelease(debianAptGuide, version);
}

export function createDebianFormState(
  version = DefaultDebianVersion,
): DebianFormState {
  return createAptFormState(debianAptGuide, version);
}

export function formatDebianError(error: unknown): string {
  return formatAptError(error, debianAptGuide);
}

/** Canonical query only; the server's own parser remains the validator. */
export function createDebianQuery(state: DebianFormState): URLSearchParams {
  return createAptQuery(debianAptGuide, state);
}
