// Who is signed in. Every change of identity (sign-in, sign-out, another account)
// starts a new epoch: data loaded for one account is dropped, and answers to
// requests made under an older epoch are ignored, so they cannot fill the view
// of the next account.
import { reactive, readonly } from "vue";
import { api, errorText, ApiError, type User } from "../api/client";

const state = reactive<{ user: User | null; loaded: boolean; mfaRequired: boolean }>({
  user: null,
  loaded: false,
  mfaRequired: false,
});

/** The signed-in user (read-only: change it with setUser). */
export const session = readonly(state);

let epoch = 0;
const resets = new Set<() => void>();

/** A number that changes whenever the signed-in identity changes. */
export function sessionEpoch(): number {
  return epoch;
}

/** Registers fn to drop per-account state when the identity changes. */
export function onIdentityChange(fn: () => void): () => void {
  resets.add(fn);
  return () => resets.delete(fn);
}

/** Records who is signed in; a different account first clears the previous one's data. */
export function setUser(user: User | null): void {
  if ((state.user?.id ?? null) !== (user?.id ?? null)) {
    epoch++;
    state.mfaRequired = false;
    for (const fn of resets) fn();
  }
  state.user = user;
  if (user?.totp_enabled) state.mfaRequired = false;
}

/** Loads the signed-in user, if any. */
export async function loadSession(): Promise<void> {
  const { data, response } = await api.GET("/v1/me");
  setUser(response.ok && data ? data : null);
  state.loaded = true;
}

/**
 * Ends the session on the server. Signed out only when the server confirms (204)
 * or says the session was already over (401); otherwise the user stays signed in
 * and gets the reason, so they can try again. Returns null or the error text.
 */
export async function signOut(): Promise<string | null> {
  let response: Response;
  let error: unknown;
  try {
    ({ response, error } = await api.POST("/v1/auth/logout"));
  } catch {
    return "Uscita non riuscita: il server non risponde. Controlla la connessione e riprova.";
  }
  if (response.status === 204 || response.status === 401) {
    setUser(null);
    return null;
  }
  const body = error as { error?: { code?: string; message?: string } } | undefined;
  const why = errorText(new ApiError(response.status, body?.error?.code ?? "http_" + response.status,
    body?.error?.message ?? `errore ${response.status}`));
  return `Uscita non riuscita: ${why} Riprova.`;
}

window.addEventListener("wub:signed-out", () => setUser(null));
window.addEventListener("wub:mfa-required", () => {
  if (state.user && !state.user.totp_enabled) state.mfaRequired = true;
});
