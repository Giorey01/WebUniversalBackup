import { reactive } from "vue";
import { api, type User } from "../api/client";

export const session = reactive<{ user: User | null; loaded: boolean }>({ user: null, loaded: false });

/** Loads the signed-in user, if any. */
export async function loadSession(): Promise<void> {
  const { data, response } = await api.GET("/v1/me");
  session.user = response.ok && data ? data : null;
  session.loaded = true;
}

window.addEventListener("wub:signed-out", () => {
  session.user = null;
});
