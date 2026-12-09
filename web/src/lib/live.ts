// Phones detected right now, from GET /v1/live: the server on the Wi-Fi, the
// desktop agent of a PC, this browser through WebUSB. Polled every few seconds
// while someone is signed in; the data belongs to one account (see session.ts).
import { reactive } from "vue";
import { api, unwrap, errorText, type LiveDevice } from "../api/client";
import type { paths } from "../api/schema";
import { onIdentityChange, sessionEpoch } from "./session";
import { overview, refreshOverview } from "./overview";

type LiveResponse = paths["/v1/live"]["get"]["responses"]["200"]["content"]["application/json"];

export const live = reactive({
  loaded: false,
  devices: [] as LiveDevice[],
  reporters: [] as LiveResponse["reporters"],
  wifi: { available: false } as LiveResponse["wifi"],
  error: "",
});

const POLL_MS = 3000;
let timer: number | undefined;
let running = false;

onIdentityChange(() => {
  live.loaded = false;
  live.devices = [];
  live.reporters = [];
  live.wifi = { available: false };
  live.error = "";
});

export async function refreshLive(): Promise<void> {
  const epoch = sessionEpoch();
  try {
    const res = await unwrap(api.GET("/v1/live"));
    if (epoch !== sessionEpoch()) return;
    live.devices = res.devices;
    live.reporters = res.reporters;
    live.wifi = res.wifi;
    live.error = "";
    live.loaded = true;
    // A phone seen for the first time got a new device: show it in the overview.
    const known = new Set((overview.devices ?? []).map((d) => d.id));
    if (overview.devices && res.devices.some((d) => d.device_id && !known.has(d.device_id))) refreshOverview().catch(() => {});
  } catch (e) {
    if (epoch === sessionEpoch()) live.error = errorText(e);
  }
}

/** Starts polling (idempotent); stops with stopLive. Slower when the tab is hidden. */
export function startLive() {
  if (running) return;
  running = true;
  const tick = async () => {
    await refreshLive();
    if (running) timer = window.setTimeout(tick, document.hidden ? POLL_MS * 5 : POLL_MS);
  };
  tick();
}

export function stopLive() {
  running = false;
  window.clearTimeout(timer);
}

/** Live phones by device id, for the "Connesso" badge on device cards. */
export function liveByDevice(): Map<string, LiveDevice> {
  const m = new Map<string, LiveDevice>();
  for (const d of live.devices) if (d.device_id && !m.has(d.device_id)) m.set(d.device_id, d);
  return m;
}

/** Ties a detected phone to one of the user's devices, or to a new one (deviceId omitted). */
export async function linkPhone(serial: string, deviceId?: string) {
  const res = await unwrap(api.POST("/v1/live/link", { body: { serial, device_id: deviceId } }));
  await Promise.all([refreshLive(), refreshOverview().catch(() => {})]);
  return res;
}
