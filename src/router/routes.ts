import type { RouteRecordRaw } from "vue-router";
import {
  coreWebRoutes,
  directoryMounts,
  directoryRouteName,
  notFoundRoutePath,
  webRoutes,
} from "@server/web-routes";
import NotFoundPage from "../views/NotFoundPage.vue";

/** Components are client concerns; every public path comes from the server catalog. */
const coreComponents = {
  home: () => import("../views/HomeView.vue"),
  about: () => import("../views/AboutView.vue"),
  "debian-guide": () => import("../modules/debian/DebianModulePage.vue"),
  "ubuntu-guide": () => import("../modules/ubuntu/UbuntuModulePage.vue"),
  "docker-guide": () => import("../modules/docker/DockerModulePage.vue"),
};

const coreRoutes: RouteRecordRaw[] = coreWebRoutes.map((route) => ({
  path: route.path,
  name: route.name,
  component: coreComponents[route.name],
  meta: { title: route.title },
}));

const contentRoutes: RouteRecordRaw[] = [
  {
    path: webRoutes.aptIndex.path,
    name: webRoutes.aptIndex.name,
    component: () => import("../views/AptIndexPage.vue"),
    meta: { title: webRoutes.aptIndex.title },
  },
  ...[webRoutes.aptSource, webRoutes.ociScript].map((route) => ({
    path: route.path,
    name: route.name,
    component: () => import("../views/CodePage.vue"),
    meta: { title: route.title, language: route.language, pathTitle: true },
  })),
  {
    path: webRoutes.useGgetScript.path,
    name: webRoutes.useGgetScript.name,
    component: () => import("../views/UseGgetPage.vue"),
    meta: { title: webRoutes.useGgetScript.title },
  },
];

const directoryRoutes: RouteRecordRaw[] = directoryMounts.map((mount) => ({
  path: `/${mount}/:pathMatch(.*)*`,
  name: directoryRouteName(mount),
  component: () => import("../views/DirectoryListPage.vue"),
  meta: { title: "Directory", pathTitle: true },
}));

export const routes: RouteRecordRaw[] = [
  ...coreRoutes,
  ...contentRoutes,
  ...directoryRoutes,
  {
    path: notFoundRoutePath,
    name: "not-found",
    component: NotFoundPage,
    meta: { title: "页面不存在" },
  },
];
