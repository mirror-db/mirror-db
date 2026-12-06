import { createWebListMirror, createPassthroughMirror } from "./web-mirror";
import { passthroughConfigs, webListConfigs } from "./web-mirror-configs";

/** All non-APT path-routed mirrors. */
export const webMirrors = [
  ...webListConfigs.map(createWebListMirror),
  ...passthroughConfigs.map(createPassthroughMirror),
];
