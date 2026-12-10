// Files and folders as the file manager shows them, from a folder listing
// (GET …/tree) or a search (GET …/files).
import type { Entry, LibraryFile } from "../api/client";

export type ItemKind = "folder" | "image" | "video" | "audio" | "pdf" | "text" | "other";

export interface FileItem {
  /** Path in the device folder, without the leading slash. */
  path: string;
  name: string;
  /** Folder that holds it, "" for the top. */
  dir: string;
  kind: ItemKind;
  size: number;
  /** Modification time (ISO). */
  mtime: string;
  backedUpAt?: string;
  versions?: number;
  /** The device it belongs to, when a list mixes devices (gallery). */
  device?: string;
}

const ext = (name: string) => {
  const i = name.lastIndexOf(".");
  return i > 0 ? name.slice(i + 1).toLowerCase() : "";
};

const kinds: Record<string, ItemKind> = {};
for (const e of ["jpg", "jpeg", "png", "gif", "webp", "heic", "heif", "avif", "bmp", "dng"]) kinds[e] = "image";
for (const e of ["mp4", "mov", "m4v", "3gp", "mkv", "webm", "avi"]) kinds[e] = "video";
for (const e of ["mp3", "m4a", "aac", "ogg", "opus", "wav", "flac", "amr"]) kinds[e] = "audio";
kinds.pdf = "pdf";
for (const e of ["txt", "md", "csv", "log", "json", "conf", "ini", "vcf"]) kinds[e] = "text";

/** What a file probably is, from its name (the server decides what it shows). */
export function kindOf(name: string): ItemKind {
  return kinds[ext(name)] ?? "other";
}

/** Thumbnails exist for photos and videos only. */
export const hasThumb = (it: FileItem) => it.kind === "image" || it.kind === "video";

export const kindIcon: Record<ItemKind, "folder" | "image" | "video" | "music" | "file" | "doc"> = {
  folder: "folder",
  image: "image",
  video: "video",
  audio: "music",
  pdf: "doc",
  text: "doc",
  other: "file",
};

function split(path: string): { name: string; dir: string } {
  const i = path.lastIndexOf("/");
  return { name: path.slice(i + 1), dir: i < 0 ? "" : path.slice(0, i) };
}

export function fromEntry(e: Entry): FileItem {
  const path = e.path.replace(/^\/+/, "");
  const { name, dir } = split(path);
  return { path, name: e.name || name, dir, kind: e.type === "dir" ? "folder" : kindOf(name), size: e.size, mtime: e.mtime };
}

export function fromLibraryFile(f: LibraryFile): FileItem {
  const { name, dir } = split(f.path);
  return { path: f.path, name, dir, kind: kindOf(name), size: f.size, mtime: f.modified_at, backedUpAt: f.backed_up_at, versions: f.versions };
}

export type SortKey = "name" | "date" | "size";

const collator = new Intl.Collator("it", { numeric: true, sensitivity: "base" });

/** Folders first, then by the chosen key (dates and sizes: largest/newest first). */
export function sortItems(items: readonly FileItem[], key: SortKey): FileItem[] {
  return [...items].sort((a, b) => {
    if ((a.kind === "folder") !== (b.kind === "folder")) return a.kind === "folder" ? -1 : 1;
    if (key === "date") return b.mtime.localeCompare(a.mtime) || collator.compare(a.name, b.name);
    if (key === "size") return b.size - a.size || collator.compare(a.name, b.name);
    return collator.compare(a.name, b.name);
  });
}

const enc = encodeURIComponent;

/** Address of a file's thumbnail; `v` lets the browser keep it until the file changes. */
export function thumbUrl(device: string, it: Pick<FileItem, "path" | "mtime">, size: "s" | "l" = "s", version?: string): string {
  return `/v1/library/${enc(device)}/thumb?path=${enc("/" + it.path)}&size=${size}&v=${enc(it.mtime)}` + (version ? `&version=${enc(version)}` : "");
}

/** Address to show a file in the browser. */
export function viewUrl(device: string, it: Pick<FileItem, "path" | "mtime">, version?: string): string {
  return `/v1/library/${enc(device)}/view?path=${enc("/" + it.path)}&v=${enc(it.mtime)}` + (version ? `&version=${enc(version)}` : "");
}

/** Address to download a file (or an earlier version of it). */
export function downloadUrl(device: string, path: string, version?: string): string {
  return version
    ? `/v1/library/${enc(device)}/view?path=${enc("/" + path)}&version=${enc(version)}&download=1`
    : `/v1/library/${enc(device)}/download?path=${enc("/" + path)}`;
}

/**
 * Where a file of a phone backup came from on the phone, from the archive's
 * layout (lib/phoneSections). `sure` is false for photos, whose album name
 * could come from more than one phone folder.
 */
export function phoneOrigin(path: string): { folder: string; sure: boolean } | null {
  const parts = path.split("/");
  const top = parts[0];
  const rest = parts.slice(1, -1).join("/");
  const join = (...p: string[]) => p.filter(Boolean).join("/");
  switch (top) {
    case "Foto": {
      const album = parts[1];
      if (/^\d{4}$/.test(album ?? "")) return { folder: "DCIM, Pictures o Movies", sure: false };
      const known: Record<string, string> = {
        Fotocamera: "DCIM/Camera",
        Screenshot: "Pictures/Screenshots",
        "Registrazioni schermo": "Movies/ScreenRecorder",
        Immagini: "Pictures",
        Video: "Movies",
      };
      return { folder: known[album] ?? `DCIM/${album} o Pictures/${album}`, sure: false };
    }
    case "WhatsApp":
      return { folder: join("Android/media/com.whatsapp/WhatsApp/Media", rest), sure: true };
    case "WhatsApp Business":
      return { folder: join("Android/media/com.whatsapp.w4b/WhatsApp Business/Media", rest), sure: true };
    case "Telegram":
      return { folder: join("Android/media/org.telegram.messenger/Telegram", rest), sure: true };
    case "Documenti":
      return { folder: join("Documents", rest), sure: true };
    case "Download":
      return { folder: join("Download", rest), sure: true };
    case "Audio": {
      const roots: Record<string, string> = { Musica: "Music", Registrazioni: "Recordings", Podcast: "Podcasts" };
      const r = roots[parts[1]];
      return r ? { folder: join(r, parts.slice(2, -1).join("/")), sure: true } : null;
    }
  }
  return null;
}
