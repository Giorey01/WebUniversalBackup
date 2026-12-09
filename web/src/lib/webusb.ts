// Talks to Android phones plugged into this computer, from the browser (WebUSB,
// Chrome and Edge), with the adb protocol. Loaded on demand by usbPhones.ts.
// The browser keeps its own adb key in IndexedDB: the phone asks once to allow
// this browser ("Consentire il debug USB?").
import { Adb, AdbDaemonTransport, LinuxFileType, type AdbSync } from "@yume-chan/adb";
import { AdbDaemonWebUsbDevice, AdbDaemonWebUsbDeviceManager } from "@yume-chan/adb-daemon-webusb";
import AdbWebCredentialStore from "@yume-chan/adb-credential-web";
import type { Sighting } from "../api/client";
import { INFO_COMMAND, parseInfo } from "./androidInfo";
import { skipped, type PhoneEntry } from "./phoneSections";
import { StreamFile } from "./streamFile";

export type UsbState = "connecting" | "unauthorized" | "ready" | "busy" | "error";

export interface Hooks {
  update(usbSerial: string, patch: { state: UsbState; label?: string; message?: string; info?: Sighting }): void;
  remove(usbSerial: string): void;
}

const INFO_EVERY_MS = 20_000;
const store = new AdbWebCredentialStore("WebUniversalBackup");
const open = new Map<string, { adb?: Adb; closed: boolean }>();
const sleep = (ms: number) => new Promise((r) => setTimeout(r, ms));

function manager(): AdbDaemonWebUsbDeviceManager {
  const m = AdbDaemonWebUsbDeviceManager.BROWSER;
  if (!m) throw new Error("Questo browser non supporta WebUSB: usa Chrome o Edge su computer.");
  return m;
}

/** Connects to a phone, waits for the user to allow this browser, then reads its info until unplugged. */
export async function connect(device: AdbDaemonWebUsbDevice, hooks: Hooks): Promise<void> {
  const id = device.serial;
  if (open.has(id)) return;
  const entry: { adb?: Adb; closed: boolean } = { closed: false };
  open.set(id, entry);
  hooks.update(id, { state: "connecting", label: device.name });
  try {
    const connection = await device.connect();
    hooks.update(id, { state: "unauthorized" }); // until the phone accepts this browser's key
    const transport = await AdbDaemonTransport.authenticate({ serial: id, connection, credentialStore: store });
    const adb = new Adb(transport);
    entry.adb = adb;
    transport.disconnected.then(() => {
      entry.closed = true;
      open.delete(id);
      hooks.remove(id);
    });
    while (!entry.closed) {
      const info = parseInfo(await adb.subprocess.noneProtocol.spawnWaitText(INFO_COMMAND));
      if (entry.closed) break;
      hooks.update(id, { state: "ready", info: { ...info, serial: info.serial || id, connection: "usb" } });
      await sleep(INFO_EVERY_MS);
    }
  } catch (e) {
    open.delete(id);
    if (entry.closed) return;
    if (e instanceof AdbDaemonWebUsbDevice.DeviceBusyError) {
      hooks.update(id, {
        state: "busy",
        message: "Il telefono è già usato da un altro programma su questo computer (adb o l'agente WUB): chiudilo, oppure lascia che sia l'agente a mostrarlo.",
      });
    } else {
      hooks.update(id, { state: "error", message: e instanceof Error ? e.message : String(e) });
    }
  }
}

/** Phones this site may already use (allowed before), without asking. */
export function permitted(): Promise<AdbDaemonWebUsbDevice[]> {
  return manager().getDevices();
}

/** Asks the user to pick a phone. Call it from a click. */
export function request(): Promise<AdbDaemonWebUsbDevice | undefined> {
  return manager().requestDevice();
}

/** Calls onAdd for allowed phones plugged in later, onRemove for unplugged ones. */
export async function track(onAdd: (d: AdbDaemonWebUsbDevice) => void, onRemove: (usbSerial: string) => void): Promise<() => void> {
  const observer = await manager().trackDevices();
  observer.onDeviceAdd((list) => list.forEach(onAdd));
  observer.onDeviceRemove((list) =>
    list.forEach((d) => {
      const entry = open.get(d.serial);
      if (entry) entry.closed = true;
      open.delete(d.serial);
      onRemove(d.serial);
    }),
  );
  return () => observer.stop();
}

export async function closeAll(): Promise<void> {
  const all = [...open.values()];
  open.clear();
  await Promise.all(all.map(async (e) => {
    e.closed = true;
    await e.adb?.close().catch(() => {});
  }));
}

// ---------------------------------------------------------------------------
// Files on the phone's shared storage.

const SDCARD = "/sdcard/";

function adbFor(usbSerial: string): Adb {
  const adb = open.get(usbSerial)?.adb;
  if (!adb) throw new Error("Il telefono non è più collegato a questo computer.");
  return adb;
}

/** Whether the browser is talking to this phone right now. */
export function connected(usbSerial: string): boolean {
  return !!open.get(usbSerial)?.adb;
}

/** Lists the files under roots (relative to /sdcard), skipping hidden names. Missing roots are ignored. */
export async function listFiles(usbSerial: string, roots: string[], onProgress?: (files: number) => void): Promise<PhoneEntry[]> {
  const sync = await adbFor(usbSerial).sync();
  try {
    const out: PhoneEntry[] = [];
    const queue = [...roots];
    for (let dir = queue.shift(); dir !== undefined; dir = queue.shift()) {
      let entries;
      try {
        entries = await sync.readdir(SDCARD + dir);
      } catch {
        continue; // not on this phone, or not readable
      }
      for (const en of entries) {
        if (en.name === "." || en.name === ".." || skipped(en.name)) continue;
        const p = `${dir}/${en.name}`;
        if (en.type === LinuxFileType.Directory) queue.push(p);
        else if (en.type === LinuxFileType.File) out.push({ path: p, size: Number(en.size), mtime: Number(en.mtime) });
      }
      onProgress?.(out.length);
    }
    return out;
  } finally {
    await sync.dispose().catch(() => {});
  }
}

/** A file on the phone, read through adb's sync protocol (from its start only). */
export function phoneFile(usbSerial: string, path: string, size: number, lastModified: number): StreamFile {
  return new StreamFile(async () => {
    const sync: AdbSync = await adbFor(usbSerial).sync();
    const reader = sync.read(SDCARD + path).getReader();
    return {
      read: () => reader.read(),
      close: async () => {
        await reader.cancel().catch(() => {});
        await sync.dispose().catch(() => {});
      },
    };
  }, size, lastModified);
}

export { closeStreamFiles as closeFiles } from "./streamFile";
