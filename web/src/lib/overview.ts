// Devices and storage, shared by the sidebar, the dashboard and the archive. They
// belong to the signed-in account: a change of identity clears them, and an answer
// that arrives after the change is dropped.
import { reactive } from "vue";
import { api, unwrap, ApiError, errorText, type Device, type StorageInfo } from "../api/client";
import { onIdentityChange, sessionEpoch } from "./session";

export const overview = reactive({
  devices: null as Device[] | null,
  storage: null as StorageInfo | null,
  /** Why the last refresh failed; loading is over when this is set. */
  error: null as ApiError | null,
});

let pending: { epoch: number; promise: Promise<void> } | null = null;

onIdentityChange(() => {
  overview.devices = null;
  overview.storage = null;
  overview.error = null;
  pending = null;
});

export function refreshOverview(): Promise<void> {
  const epoch = sessionEpoch();
  if (pending?.epoch === epoch) return pending.promise;
  const entry = { epoch, promise: Promise.resolve() };
  entry.promise = (async () => {
    try {
      const [d, s] = await Promise.all([unwrap(api.GET("/v1/devices")), unwrap(api.GET("/v1/storage"))]);
      if (epoch !== sessionEpoch()) return; // another account signed in meanwhile
      overview.devices = d.devices;
      overview.storage = s;
      overview.error = null;
    } catch (e) {
      if (epoch !== sessionEpoch()) return;
      overview.error = e instanceof ApiError ? e : new ApiError(0, "network", errorText(e));
      throw e;
    } finally {
      if (pending === entry) pending = null;
    }
  })();
  pending = entry;
  return entry.promise;
}

/** Space a device's backups take: its plain copy plus its latest encrypted backup. */
export function deviceBytes(d: Device): number {
  return d.plain_bytes + d.snapshot_bytes;
}
