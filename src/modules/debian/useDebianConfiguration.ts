import { useAptConfiguration } from "../apt/useAptConfiguration";
import { debianAptGuide } from "./guide";

export function useDebianConfiguration(origin: string) {
  return useAptConfiguration(debianAptGuide, origin);
}
