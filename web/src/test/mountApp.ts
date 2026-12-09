// Mounts the whole app (shell, router, views) on the fake API.
import { flushPromises, mount } from "@vue/test-utils";
import { vi } from "vitest";
import App from "../App.vue";
import { router } from "../router";
import { fake } from "./fakeApi";

export const user = (id: string, extra: Record<string, unknown> = {}) => ({
  id, email: `${id}@example.com`, is_admin: false, disabled: false, totp_enabled: true,
  created_at: "2026-01-01T00:00:00Z", ...extra,
});

/** Empty answers for what the shell and the dashboard load. */
export function baseRoutes() {
  fake.on("GET", "/v1/jobs", () => ({ status: 200, body: { jobs: [] } }));
  fake.on("GET", "/v1/devices", () => ({ status: 200, body: { devices: [] } }));
  fake.on("GET", "/v1/storage", () => ({ status: 200, body: { disk_total: 0, disk_free: 0, used_by_you: 0, categories: [], devices: [] } }));
}

export async function mountApp(path: string) {
  await router.push(path);
  await router.isReady();
  const wrapper = mount(App, { global: { plugins: [router] }, attachTo: document.body });
  await settle();
  return wrapper;
}

/** Lets requests, lazy route imports and re-renders finish. */
export async function settle() {
  for (let i = 0; i < 5; i++) {
    await flushPromises();
    await vi.dynamicImportSettled();
  }
}
