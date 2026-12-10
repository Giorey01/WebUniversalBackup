// Backup of a phone into a folder of this computer (File System Access API,
// Chrome and Edge). The folder keeps the same layout as the server's plain copy:
// <chosen folder>/<device>/Foto/…, and an index (.wub-local.json) of what it holds,
// so the next backup copies only new or changed files. Nothing is ever deleted.
import type { FileSource } from "./uploader";

const INDEX = ".wub-local.json";
const CHUNK = 8 << 20;
const DB = "wub-local-folders";

/** What the folder holds: archive path → size and phone modification time (seconds). */
export type LocalIndex = Record<string, { size: number; mtime: number }>;

export const localFolderSupported = typeof window !== "undefined" && "showDirectoryPicker" in window;

// --- the chosen folder, remembered per device in IndexedDB (handles are not JSON) ---

function db(): Promise<IDBDatabase> {
  return new Promise((resolve, reject) => {
    const req = indexedDB.open(DB, 1);
    req.onupgradeneeded = () => req.result.createObjectStore("folders");
    req.onsuccess = () => resolve(req.result);
    req.onerror = () => reject(req.error);
  });
}

async function tx<T>(mode: IDBTransactionMode, run: (s: IDBObjectStore) => IDBRequest<T>): Promise<T> {
  const d = await db();
  return new Promise((resolve, reject) => {
    const req = run(d.transaction("folders", mode).objectStore("folders"));
    req.onsuccess = () => resolve(req.result);
    req.onerror = () => reject(req.error);
  });
}

/** The folder chosen last time for this device (key: user id + device id). */
export async function savedFolder(key: string): Promise<FileSystemDirectoryHandle | null> {
  try {
    return ((await tx("readonly", (s) => s.get(key))) as FileSystemDirectoryHandle | undefined) ?? null;
  } catch {
    return null;
  }
}

export async function rememberFolder(key: string, dir: FileSystemDirectoryHandle): Promise<void> {
  await tx("readwrite", (s) => s.put(dir, key));
}

/** Asks the user for a folder. Call it from a click. */
export async function pickFolder(): Promise<FileSystemDirectoryHandle | null> {
  try {
    return await (window as unknown as { showDirectoryPicker(o: object): Promise<FileSystemDirectoryHandle> }).showDirectoryPicker({
      id: "wub-phone-backup",
      mode: "readwrite",
      startIn: "documents",
    });
  } catch (e) {
    if (e instanceof DOMException && e.name === "AbortError") return null; // the user closed the picker
    throw e;
  }
}

type PermissionHandle = FileSystemDirectoryHandle & {
  queryPermission(o: { mode: "readwrite" }): Promise<PermissionState>;
  requestPermission(o: { mode: "readwrite" }): Promise<PermissionState>;
};

/** Whether the page may write there now; with ask, asks the user (needs a click). */
export async function canWrite(dir: FileSystemDirectoryHandle, ask: boolean): Promise<boolean> {
  const h = dir as PermissionHandle;
  if (typeof h.queryPermission !== "function") return true;
  if ((await h.queryPermission({ mode: "readwrite" })) === "granted") return true;
  return ask && (await h.requestPermission({ mode: "readwrite" })) === "granted";
}

// --- the device folder and its index ---

/** The device's folder inside the chosen one (created when missing). */
export function deviceFolder(root: FileSystemDirectoryHandle, device: string): Promise<FileSystemDirectoryHandle> {
  return root.getDirectoryHandle(device, { create: true });
}

export async function readIndex(dir: FileSystemDirectoryHandle): Promise<LocalIndex> {
  try {
    const f = await (await dir.getFileHandle(INDEX)).getFile();
    const v = JSON.parse(await f.text());
    return v && typeof v.files === "object" ? v.files : {};
  } catch {
    return {};
  }
}

export async function writeIndex(dir: FileSystemDirectoryHandle, files: LocalIndex): Promise<void> {
  const h = await dir.getFileHandle(INDEX, { create: true });
  const w = await h.createWritable();
  await w.write(JSON.stringify({ version: 1, files }));
  await w.close();
}

/** Archive paths the folder already has as they are on the phone. */
export function unchangedIn(index: LocalIndex, files: { archivePath: string; size: number; mtime: number }[]): Set<string> {
  const out = new Set<string>();
  for (const f of files) {
    const k = index[f.archivePath];
    if (k && k.size === f.size && k.mtime === f.mtime) out.add(f.archivePath);
  }
  return out;
}

/**
 * A name the browser accepts. Chrome refuses some names Android allows: invisible
 * format characters (the joiners inside emoji such as 🏋️‍♂️), characters Windows
 * forbids, trailing dots and spaces.
 */
export function safeName(name: string): string {
  const out = name
    .replace(/[\p{Cf}\p{Cc}]/gu, "")
    .replace(/[<>:"\\|?*]/g, "_")
    .replace(/[. ]+$/, "");
  return out || "_";
}

/** Runs get with the name as it is and, if the browser refuses it, with safeName. */
async function getOr<T>(name: string, get: (n: string) => Promise<T>): Promise<T> {
  try {
    return await get(name);
  } catch (e) {
    const fixed = safeName(name);
    if (fixed === name || !(e instanceof TypeError)) throw e;
    return get(fixed);
  }
}

async function folderOf(root: FileSystemDirectoryHandle, path: string): Promise<[FileSystemDirectoryHandle, string]> {
  const parts = path.split("/");
  const name = parts.pop()!;
  let dir = root;
  for (const p of parts) {
    const parent = dir;
    dir = await getOr(p, (n) => parent.getDirectoryHandle(n, { create: true }));
  }
  return [dir, name];
}

/**
 * Copies one file into the device folder. The browser writes to a temporary file
 * and replaces the target only on close: a stopped copy never leaves half a file.
 */
export async function writeFile(
  root: FileSystemDirectoryHandle,
  path: string,
  src: FileSource,
  onProgress: (written: number) => void,
  signal: AbortSignal,
): Promise<void> {
  const [dir, name] = await folderOf(root, path);
  const w = await (await getOr(name, (n) => dir.getFileHandle(n, { create: true }))).createWritable();
  try {
    for (let at = 0; at < src.size; at += CHUNK) {
      if (signal.aborted) throw new DOMException("stopped", "AbortError");
      const blob = await src.slice(at, Math.min(at + CHUNK, src.size));
      await w.write(blob);
      onProgress(Math.min(at + CHUNK, src.size));
    }
    await w.close();
  } catch (e) {
    await w.abort().catch(() => {});
    throw e;
  }
}
