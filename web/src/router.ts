import { createRouter, createWebHistory } from "vue-router";
import { loadSession, session } from "./lib/session";

export const router = createRouter({
  history: createWebHistory(),
  routes: [
    { path: "/", redirect: "/carica" },
    { path: "/accedi", component: () => import("./views/LoginView.vue"), meta: { public: true } },
    { path: "/carica", component: () => import("./views/UploadView.vue") },
    { path: "/backup", component: () => import("./views/SnapshotsView.vue") },
    { path: "/backup/:id", component: () => import("./views/BrowseView.vue") },
    { path: "/copie/:device", component: () => import("./views/BrowseView.vue") },
    { path: "/lavori", component: () => import("./views/JobsView.vue") },
    { path: "/account", component: () => import("./views/AccountView.vue") },
    { path: "/utenti", component: () => import("./views/UsersView.vue"), meta: { admin: true } },
    { path: "/:rest(.*)*", redirect: "/" },
  ],
});

router.beforeEach(async (to) => {
  if (!session.loaded) await loadSession();
  if (to.meta.public) return session.user ? "/" : true;
  if (!session.user) return { path: "/accedi", query: { next: to.fullPath } };
  if (to.meta.admin && !session.user.is_admin) return "/";
  return true;
});

window.addEventListener("wub:signed-out", () => {
  if (router.currentRoute.value.path !== "/accedi") router.push("/accedi");
});
