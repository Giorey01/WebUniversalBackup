// Devices and storage, shared by the sidebar, the dashboard and the archive.
import { reactive } from "vue";
import { api, unwrap, type Device, type StorageInfo } from "../api/client";

export const overview = reactive({
  devices: null as Device[] | null,
  storage: null as StorageInfo | null,
});

let pending: Promise<void> | null = null;

export function refreshOverview(): Promise<void> {
  pending ??= (async () => {
    try {
      const [d, s] = await Promise.all([unwrap(api.GET("/v1/devices")), unwrap(api.GET("/v1/storage"))]);
      overview.devices = d.devices;
      overview.storage = s;
    } finally {
      pending = null;
    }
  })();
  return pending;
}

/** Space a device's backups take: its plain copy plus its latest encrypted backup. */
export function deviceBytes(d: Device): number {
  return d.plain_bytes + d.snapshot_bytes;
}
