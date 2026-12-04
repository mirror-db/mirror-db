import { createRouter, createWebHistory } from "vue-router";
import HomeView from "../views/HomeView.vue";

const router = createRouter({
  history: createWebHistory(import.meta.env.BASE_URL),
  routes: [
    {
      path: "/",
      name: "home",
      component: HomeView,
      meta: { title: "首页" },
    },
    {
      path: "/about",
      name: "about",
      component: () => import("../views/AboutView.vue"),
      meta: { title: "关于" },
    },
    {
      path: "/guide/debian",
      name: "debian-guide",
      component: () => import("../modules/debian/DebianModulePage.vue"),
      meta: { title: "Debian APT 配置" },
    },
    {
      path: "/guide/ubuntu",
      name: "ubuntu-guide",
      component: () => import("../modules/ubuntu/UbuntuModulePage.vue"),
      meta: { title: "Ubuntu APT 配置" },
    },
    {
      path: "/guide/docker",
      name: "docker-guide",
      component: () => import("../modules/docker/DockerModulePage.vue"),
      meta: { title: "Docker 安装配置" },
    },
  ],
});

router.afterEach((to) => {
  document.title = `${to.meta.title ?? "页面"} | mirror-db`;
});

export default router;
