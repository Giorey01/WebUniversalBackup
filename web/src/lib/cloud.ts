// Cloud accounts the server copies with rclone (GET /v1/cloud), shared by the
// cloud page and the overview. They belong to the signed-in account.
import { reactive } from "vue";
import { api, unwrap, ApiError, errorText, type CloudAccount, type CloudProvider } from "../api/client";
import { onIdentityChange, sessionEpoch } from "./session";

export const cloud = reactive({
  loaded: false,
  available: false,
  reason: "",
  providers: [] as CloudProvider[],
  accounts: [] as CloudAccount[],
  error: "",
});

onIdentityChange(() => {
  Object.assign(cloud, { loaded: false, available: false, reason: "", providers: [], accounts: [], error: "" });
});

export async function refreshCloud(): Promise<void> {
  const epoch = sessionEpoch();
  try {
    const res = await unwrap(api.GET("/v1/cloud"));
    if (epoch !== sessionEpoch()) return;
    Object.assign(cloud, {
      loaded: true,
      available: res.available,
      reason: res.unavailable_reason,
      providers: res.providers,
      accounts: res.accounts,
      error: "",
    });
  } catch (e) {
    if (epoch !== sessionEpoch()) return;
    cloud.loaded = true;
    cloud.error = e instanceof ApiError && e.status === 503 ? "" : errorText(e);
    cloud.available = false;
  }
}

/** Italian names and hints of the providers the server offers. */
export const providerInfo: Record<string, { label: string; icon: "cloud" | "image" | "folder"; hint: string }> = {
  icloud_photos: {
    label: "iCloud Foto",
    icon: "image",
    hint: "Tutte le foto e i video della libreria di iCloud.",
  },
  icloud_drive: { label: "iCloud Drive", icon: "cloud", hint: "File e cartelle di iCloud Drive." },
  google_drive: { label: "Google Drive", icon: "folder", hint: "File e cartelle di Google Drive (sola lettura)." },
  onedrive: { label: "OneDrive", icon: "cloud", hint: "File e cartelle di Microsoft OneDrive." },
  dropbox: { label: "Dropbox", icon: "folder", hint: "File e cartelle di Dropbox." },
};

export const providerLabel = (id: string) => providerInfo[id]?.label ?? id;
