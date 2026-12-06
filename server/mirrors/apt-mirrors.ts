import type { Mirror } from "@server/types";

import { createAptMirror } from "./apt-mirror";
import { aptConfigs } from "./apt-configs";

/** All APT mirrors, instantiated from the client-safe config table. */
export const aptMirrors: Mirror[] = aptConfigs.map(createAptMirror);
