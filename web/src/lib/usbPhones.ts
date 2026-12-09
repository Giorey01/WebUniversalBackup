// Android phones on this computer's USB, seen by the browser (WebUSB), reported to
// the server like any other detector. The adb code is loaded only when used.
import { reactive } from "vue";
import { api, unwrap, type Sighting } from "../api/client";
import { onIdentityChange } from "./session";
import type { Hooks, UsbState } from "./webusb";

export interface UsbPhone {
  usbSerial: string;
  label: string;
  state: UsbState;
  message?: string;
  info?: Sighting;
}

export const usb = reactive({
  supported: typeof navigator !== "undefined" && "usb" in navigator && window.isSecureContext,
  phones: [] as UsbPhone[],
  error: "",
});

const REPORT_MS = 5000;
let mod: typeof import("./webusb") | null = null;
let started = false;
let stopTracking: (() => void) | null = null;
let timer: number | undefined;
let reported = false;

async function load() {
  mod ??= await import("./webusb");
  return mod;
}

const hooks: Hooks = {
  update(usbSerial, patch) {
    const i = usb.phones.findIndex((p) => p.usbSerial === usbSerial);
    const prev = i >= 0 ? usb.phones[i] : { usbSerial, label: "Telefono Android", state: patch.state };
    const next: UsbPhone = { ...prev, ...patch, label: patch.label ?? prev.label };
    if (patch.state !== "busy" && patch.state !== "error") next.message = undefined;
    if (i >= 0) usb.phones.splice(i, 1, next);
    else usb.phones.push(next);
    if (patch.info) report();
  },
  remove(usbSerial) {
    usb.phones = usb.phones.filter((p) => p.usbSerial !== usbSerial);
    report();
  },
};

/** What this browser sees: ready phones with their info, phones waiting for the user's OK. */
function sightings(): Sighting[] {
  return usb.phones.flatMap((p): Sighting[] => {
    if (p.info) return [p.info];
    if (p.state === "unauthorized") return [{ serial: p.usbSerial, platform: "android", connection: "usb", state: "unauthorized" }];
    return [];
  });
}

async function report() {
  const list = sightings();
  if (!list.length && !reported) return; // nothing now, nothing before
  try {
    await unwrap(api.POST("/v1/live/sightings", { body: { source: "browser", reporter: "Questo browser", sightings: list } }));
    reported = list.length > 0;
  } catch {
    /* the next round tries again */
  }
}

/** Connects to phones allowed before, now and when plugged in. Never prompts. */
export async function startUsb() {
  if (!usb.supported || started) return;
  started = true;
  try {
    const m = await load();
    for (const d of await m.permitted()) void m.connect(d, hooks);
    stopTracking = await m.track((d) => void m.connect(d, hooks), (s) => hooks.remove(s));
    timer = window.setInterval(report, REPORT_MS);
  } catch (e) {
    usb.error = e instanceof Error ? e.message : String(e);
  }
}

/** Lets the user pick a phone (from a click), then connects to it. */
export async function pickUsbPhone(): Promise<void> {
  const m = await load();
  const d = await m.request();
  if (d) {
    await startUsb();
    void m.connect(d, hooks);
  }
}

/** Loads the adb code ahead of a click, so the browser still sees the click as the user's. */
export function preloadUsb() {
  if (usb.supported) void load();
}

export async function stopUsb() {
  if (!started) return;
  started = false;
  stopTracking?.();
  stopTracking = null;
  window.clearInterval(timer);
  usb.phones = [];
  if (reported) await report(); // clear what the server shows
  await mod?.closeAll();
}

onIdentityChange(() => {
  reported = false; // a new account starts with nothing reported
  void stopUsb();
});
