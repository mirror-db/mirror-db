import {
  createAptFormState,
  createAptQuery,
  formatAptError,
  getAptRelease,
} from "../apt/options";
import type { AptFormState } from "../apt/types";
import { ubuntuAptGuide } from "./guide";

export const DefaultUbuntuVersion = ubuntuAptGuide.defaultVersion;
export { UbuntuArchitectures } from "./guide";
export type UbuntuFormState = AptFormState;

export function getUbuntuRelease(version: string) {
  return getAptRelease(ubuntuAptGuide, version);
}

export function createUbuntuFormState(
  version = DefaultUbuntuVersion,
): UbuntuFormState {
  return createAptFormState(ubuntuAptGuide, version);
}

export function formatUbuntuError(error: unknown): string {
  return formatAptError(error, ubuntuAptGuide);
}

/** Canonical query only; the server's own parser remains the validator. */
export function createUbuntuQuery(state: UbuntuFormState): URLSearchParams {
  return createAptQuery(ubuntuAptGuide, state);
}
