import { aptConfigs } from "./mirrors/apt-configs";
import { webListConfigs } from "./mirrors/web-mirror-configs";

/**
 * Client-safe HTTP route facts shared by the Worker and the Vue application.
 * Nothing in this module may import a runtime, a mirror implementation or env.
 */
export const mountSwitches = {
  speedtest: "speedtest",
  relaytest: "relaytest",
  keys: "keys",
  api: "api",
  scripts: "scripts",
  conf: "conf",
} as const;

export const apiMirrorsPath = `/${mountSwitches.api}/mirrors`;

const aptBase = `/${mountSwitches.conf}/apt`;
const scriptsBase = `/${mountSwitches.scripts}`;

/** Hono paths, relative to their mounted applications. */
export const aptHandlerRoutes = { index: "/", source: "/:file" } as const;
export const ociScriptHandlerRoute = "/oci/:type";
export const useGgetScriptHandlerRoute = "/use-gget";
export const useGgetBinaryHandlerRoute = "/use-gget/:asset";

export const coreWebRoutes = [
  { name: "home", path: "/", title: "首页" },
  { name: "about", path: "/about", title: "关于" },
  { name: "debian-guide", path: "/guide/debian", title: "Debian APT 配置" },
  { name: "ubuntu-guide", path: "/guide/ubuntu", title: "Ubuntu APT 配置" },
  { name: "docker-guide", path: "/guide/docker", title: "Docker 安装配置" },
] as const;

export const webRoutes = {
  aptIndex: { name: "apt-index", path: `${aptBase}/`, title: "APT source presets" },
  aptSource: {
    name: "apt-source",
    path: `${aptBase}/:file`,
    title: "APT source",
    language: "ini",
  },
  ociScript: {
    name: "oci-script",
    path: `${scriptsBase}${ociScriptHandlerRoute}`,
    title: "Install script",
    language: "bash",
  },
  useGgetScript: {
    name: "use-gget-script",
    path: `${scriptsBase}${useGgetScriptHandlerRoute}`,
    title: "gget 使用脚本",
  },
} as const;

export const notFoundRoutePath = "/:pathMatch(.*)*";

/** Only mounts with a real directory-listing mode become DirectoryList routes. */
export const directoryMounts = [
  ...aptConfigs.map((config) => config.name),
  ...webListConfigs.map((config) => config.name),
].sort();

export const directoryRouteName = (mount: string): string => `directory:${mount}`;
