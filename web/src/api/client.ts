// Typed API client. Types come from api/openapi.yaml (npm run gen:api), so the web
// app breaks at build time when the contract changes.
import createClient from "openapi-fetch";
import type { components, paths } from "./schema";

export type User = components["schemas"]["User"];
export type Job = components["schemas"]["Job"];
export type LiveDevice = components["schemas"]["LiveDevice"];
export type Sighting = components["schemas"]["Sighting"];
export type Pairing = components["schemas"]["Pairing"];
export type Upload = components["schemas"]["Upload"];
export type UploadFile = components["schemas"]["UploadFile"];
export type Snapshot = components["schemas"]["Snapshot"];
export type Entry = components["schemas"]["Entry"];
export type LibraryDevice = components["schemas"]["LibraryDevice"];
export type Device = components["schemas"]["Device"];
export type LibraryFile = components["schemas"]["LibraryFile"];
export type CategoryStat = components["schemas"]["CategoryStat"];
export type StorageInfo = paths["/v1/storage"]["get"]["responses"]["200"]["content"]["application/json"];
export type StorageMode = "encrypted" | "plain";
export type Session = components["schemas"]["Session"];
export type APIToken = components["schemas"]["APIToken"];
export type CloudAccount = components["schemas"]["CloudAccount"];
export type CloudProvider = components["schemas"]["CloudProvider"];
export type CloudStep = components["schemas"]["CloudStep"];
export type CloudQuestion = NonNullable<CloudStep["question"]>;
export type LibraryFileInfo = components["schemas"]["LibraryFileInfo"];
export type Gallery = components["schemas"]["Gallery"];
export type GalleryMonth = Gallery["months"][number];
export type CloudApp = components["schemas"]["CloudApp"];

// The browser sends the session cookie; the server checks the Origin header.
export const api = createClient<paths>({ baseUrl: "", credentials: "same-origin" });

/** An error answered by the API, with its stable code. */
export class ApiError extends Error {
  constructor(
    public status: number,
    public code: string,
    message: string,
  ) {
    super(message);
  }
}

// Italian text for the codes a user can meet; others show the API's English message.
const messages: Record<string, string> = {
  invalid_credentials: "Email o password errate.",
  name_taken: "Un dispositivo o un account cloud ha già questo nome: scegline un altro.",
  not_connected: "Completa prima il collegamento dell'account.",
  not_connecting: "Questo account è già collegato.",
  invalid_folder: "La cartella non è valida.",
  cloud_unavailable: "I backup dal cloud non sono disponibili su questo server.",
  nothing_to_erase: "Scegli cosa eliminare.",
  erase_all_to_forget: "Per togliere il dispositivo dall'elenco elimina sia la copia semplice sia i backup cifrati.",
  too_many_attempts: "Troppi tentativi falliti. Riprova tra qualche minuto.",
  account_disabled: "Questo account è disattivato. Chiedi all'amministratore.",
  mfa_required: "Inserisci il codice dell'app di autenticazione.",
  invalid_mfa_code: "Codice errato o già usato.",
  weak_password: "La password deve avere almeno 12 caratteri.",
  already_set_up: "Il server ha già un amministratore: accedi.",
  last_admin: "Il server deve avere almeno un amministratore attivo.",
  method_not_allowed: "Operazione non disponibile.",
  invalid_device_name: "Il nome del dispositivo non può contenere \"/\" o \"\\\" né iniziare con un punto.",
  invalid_mode: "Modalità di salvataggio non valida.",
  invalid_platform: "Sistema non valido.",
  invalid_backup_prefs: "Preferenze di backup non valide.",
  invalid_selection: "Seleziona almeno un file.",
  email_taken: "Esiste già un utente con questa email.",
  self_lockout: "Non puoi farlo sul tuo stesso account.",
  insufficient_storage: "Il server ha quasi finito lo spazio. Riprova più tardi.",
  mfa_enrollment_required: "Questo server richiede l'autenticazione a due fattori: attivala nella pagina Account.",
  bad_origin: "Richiesta rifiutata perché non arriva da questa pagina del server: ricarica la pagina e riprova.",
  forbidden: "Solo gli amministratori possono farlo.",
  unauthorized: "Sessione scaduta: accedi di nuovo.",
};

export function errorText(e: unknown): string {
  if (e instanceof ApiError) return messages[e.code] ?? e.message;
  if (e instanceof Error) return e.message;
  return String(e);
}

type Result<T> = { data?: T; error?: unknown; response: Response };

/** Returns the data of an API call or throws ApiError. */
export async function unwrap<T>(call: Promise<Result<T>>): Promise<T> {
  const { data, error, response } = await call;
  if (!response.ok) {
    const body = error as { error?: { code?: string; message?: string } } | undefined;
    const code = body?.error?.code ?? "http_" + response.status;
    const err = new ApiError(response.status, code, body?.error?.message ?? response.statusText);
    if (response.status === 401 && code !== "mfa_required" && code !== "invalid_mfa_code" && code !== "invalid_credentials") {
      window.dispatchEvent(new CustomEvent("wub:signed-out"));
    }
    if (response.status === 403 && code === "mfa_enrollment_required") {
      window.dispatchEvent(new CustomEvent("wub:mfa-required"));
    }
    throw err;
  }
  return data as T;
}
