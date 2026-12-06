import { createRouter, createWebHistory } from "vue-router";
import { routes } from "./routes";

const router = createRouter({
  history: createWebHistory(import.meta.env.BASE_URL),
  routes,
});

router.afterEach((to) => {
  document.title = `${to.meta.pathTitle ? to.path : to.meta.title ?? "页面"} | MirrorDB`;
});

export default router;
