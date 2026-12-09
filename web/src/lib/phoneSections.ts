// What a phone backup reads and where each file goes in the archive. Pure
// functions: the same phone listing always gives the same archive paths, so the
// next backup recognizes what is already there.
import type { components } from "../api/schema";

export type BackupPrefs = components["schemas"]["BackupPrefs"];
export type SectionId = BackupPrefs["sections"][number];
export type PhotoLayout = BackupPrefs["photos"];

export interface Section {
  id: SectionId;
  label: string;
  /** Folders under the phone's shared storage (/sdcard). */
  roots: string[];
}

export const SECTIONS: Section[] = [
  { id: "photos", label: "Foto e video", roots: ["DCIM", "Pictures", "Movies"] },
  {
    id: "chats",
    label: "Media di WhatsApp e Telegram",
    roots: [
      "Android/media/com.whatsapp/WhatsApp/Media",
      "Android/media/com.whatsapp.w4b/WhatsApp Business/Media",
      "WhatsApp/Media", // older phones
      "Android/media/org.telegram.messenger/Telegram",
      "Telegram",
    ],
  },
  { id: "documents", label: "Documenti", roots: ["Documents"] },
  { id: "downloads", label: "Download", roots: ["Download"] },
  { id: "audio", label: "Audio", roots: ["Music", "Recordings", "Podcasts"] },
];

export const DEFAULT_PREFS: BackupPrefs = { sections: ["photos", "chats", "documents", "downloads", "audio"], mode: "plain", photos: "album" };

/** A file on the phone, path relative to /sdcard. mtime in seconds. */
export interface PhoneEntry {
  path: string;
  size: number;
  mtime: number;
}

/**
 * Names never backed up: hidden files and folders (.thumbnails, .trashed-*,
 * .pending-*, .nomedia, WhatsApp's .Statuses…), which are caches, items in the
 * bin or files still being written.
 */
export function skipped(name: string): boolean {
  return name.startsWith(".") || name === "" || /[\u0000-\u001f\u007f]/.test(name);
}

/** The section and root a phone path belongs to (the longest matching root). */
export function sectionOf(path: string): { section: SectionId; root: string } | null {
  let best: { section: SectionId; root: string } | null = null;
  for (const s of SECTIONS) {
    for (const root of s.roots) {
      if (path.startsWith(root + "/") && (!best || root.length > best.root.length)) best = { section: s.id, root };
    }
  }
  return best;
}

const albumNames: Record<string, string> = {
  Camera: "Fotocamera",
  Screenshots: "Screenshot",
  ScreenRecorder: "Registrazioni schermo",
  "Screen recordings": "Registrazioni schermo",
};
const rootAlbums: Record<string, string> = { DCIM: "Fotocamera", Pictures: "Immagini", Movies: "Video" };
const audioRoots: Record<string, string> = { Music: "Musica", Recordings: "Registrazioni", Podcasts: "Podcast" };

/** The album of a photo: the first folder under DCIM, Pictures or Movies. */
export function albumOf(root: string, rel: string): string {
  const parts = rel.split("/");
  if (parts.length === 1) return rootAlbums[root] ?? root;
  return albumNames[parts[0]] ?? parts[0];
}

const two = (n: number) => String(n).padStart(2, "0");

/** Where one file goes, before name clashes are resolved. */
function basePath(e: PhoneEntry, layout: PhotoLayout): { path: string; album?: string } | null {
  const where = sectionOf(e.path);
  if (!where) return null;
  const rel = e.path.slice(where.root.length + 1);
  switch (where.section) {
    case "photos": {
      const album = albumOf(where.root, rel);
      if (layout === "date") {
        const d = new Date(e.mtime * 1000);
        const name = rel.slice(rel.lastIndexOf("/") + 1);
        return { path: `Foto/${d.getFullYear()}/${two(d.getMonth() + 1)}/${name}`, album };
      }
      const parts = rel.split("/");
      return { path: `Foto/${album}/${parts.length === 1 ? rel : parts.slice(1).join("/")}`, album };
    }
    case "chats": {
      const app = where.root.includes("w4b") ? "WhatsApp Business" : where.root.toLowerCase().includes("telegram") ? "Telegram" : "WhatsApp";
      return { path: `${app}/${rel}` };
    }
    case "documents":
      return { path: `Documenti/${rel}` };
    case "downloads":
      return { path: `Download/${rel}` };
    case "audio":
      return { path: `Audio/${audioRoots[where.root] ?? where.root}/${rel}` };
  }
}

function withSuffix(path: string, suffix: string): string {
  const slash = path.lastIndexOf("/");
  const dot = path.lastIndexOf(".");
  return dot > slash + 1 ? `${path.slice(0, dot)} (${suffix})${path.slice(dot)}` : `${path} (${suffix})`;
}

export interface Placed extends PhoneEntry {
  section: SectionId;
  archivePath: string;
}

/**
 * Places every file of the listing in the archive. Files that would land on the
 * same path keep both: the camera's photo keeps its name, the others get their
 * album (or a number) added, always in the same order so a later backup gives
 * the same names.
 */
export function place(entries: PhoneEntry[], layout: PhotoLayout): Placed[] {
  const sorted = [...entries].sort((a, b) => (a.path < b.path ? -1 : a.path > b.path ? 1 : 0));
  const wanted = sorted.flatMap((e) => {
    const where = sectionOf(e.path);
    const b = basePath(e, layout);
    return where && b ? [{ e, section: where.section, ...b }] : [];
  });
  const byPath = new Map<string, typeof wanted>();
  for (const w of wanted) byPath.set(w.path, [...(byPath.get(w.path) ?? []), w]);

  const used = new Set<string>(byPath.keys());
  const out: Placed[] = [];
  for (const [path, group] of byPath) {
    // The camera photo first: it keeps the plain name.
    const ordered = [...group].sort((a, b) => Number(b.album === "Fotocamera") - Number(a.album === "Fotocamera"));
    ordered.forEach((w, i) => {
      let p = path;
      if (i > 0) {
        p = withSuffix(path, w.album ?? String(i + 1));
        for (let n = 2; used.has(p); n++) p = withSuffix(path, `${w.album ?? ""}${w.album ? " " : ""}${n}`);
        used.add(p);
      }
      out.push({ ...w.e, section: w.section, archivePath: p });
    });
  }
  return out.sort((a, b) => (a.path < b.path ? -1 : a.path > b.path ? 1 : 0));
}
