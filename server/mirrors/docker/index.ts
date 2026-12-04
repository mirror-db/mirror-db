import type { Mirror } from "@server/types";

import { DockerHubRegistry } from "../oci-registries";
import { handle } from "./docker";

/** Docker Hub mirror, served at the `dcr` subdomain. */
export default {
  name: DockerHubRegistry.host,
  host: DockerHubRegistry.host,
  policyTags: ["oci"],
  fetch: handle,
} satisfies Mirror;
