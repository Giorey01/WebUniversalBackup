// Backup of a phone's folders: what the phone has, what the archive is missing,
// and the upload of exactly that. Works on a listing (phoneSections.PhoneEntry)
// and a way to read each file, so it does not depend on how the phone is reached.
import { api, unwrap, ApiError } from "../api/client";
import { bytes } from "./format";
import { SECTIONS, place, type BackupPrefs, type PhoneEntry, type PhotoLayout, type Placed, type SectionId } from "./phoneSections";
import { Uploader, type FileSource, type Item } from "./uploader";

const PLAN_BATCH = 50_000;
const encoder = new TextEncoder();

/** Whether the server accepts the path (see ValidateUploadPath). */
export function validArchivePath(p: string): boolean {
  return encoder.encode(p).length <= 1024 && p.split("/").every((part) => part !== "" && encoder.encode(part).length <= 255);
}

export interface SectionSummary {
  id: SectionId;
  label: string;
  files: number;
  bytes: number;
  /** Files the archive does not have yet (all of them when not compared). */
  toSend: number;
  bytesToSend: number;
}

export interface Proposal {
  placed: Placed[];
  sections: SectionSummary[];
  /** Archive paths plain storage already has, as they are. */
  unchanged: ReadonlySet<string>;
  /** Compared with plain storage; false for encrypted backups, which send everything. */
  compared: boolean;
  /** Files whose names the archive cannot hold (too long). */
  invalid: PhoneEntry[];
}

/** Totals of the chosen sections. */
export function totals(p: Proposal, sections: readonly SectionId[]) {
  const t = { files: 0, bytes: 0, toSend: 0, bytesToSend: 0 };
  for (const s of p.sections) {
    if (!sections.includes(s.id)) continue;
    t.files += s.files;
    t.bytes += s.bytes;
    t.toSend += s.toSend;
    t.bytesToSend += s.bytesToSend;
  }
  return t;
}

/** Places the listing in the archive; files whose names the archive cannot hold are set apart. */
function placeAll(entries: PhoneEntry[], layout: PhotoLayout): { placed: Placed[]; invalid: Placed[] } {
  const all = place(entries, layout);
  return { placed: all.filter((p) => validArchivePath(p.archivePath)), invalid: all.filter((p) => !validArchivePath(p.archivePath)) };
}

/** Summarizes entries into sections without comparing them with any backup. */
export function localProposal(entries: PhoneEntry[], layout: PhotoLayout): Proposal {
  const { placed, invalid } = placeAll(entries, layout);
  return buildProposal(placed, invalid, new Set(), false);
}

/** Compares entries with a folder of this computer (see localFolder.ts). */
export function folderProposal(entries: PhoneEntry[], layout: PhotoLayout, unchanged: (placed: Placed[]) => ReadonlySet<string>): Proposal {
  const { placed, invalid } = placeAll(entries, layout);
  return buildProposal(placed, invalid, unchanged(placed), true);
}

function buildProposal(placed: Placed[], invalid: PhoneEntry[], unchanged: ReadonlySet<string>, compared: boolean): Proposal {
  const sections = SECTIONS.map((s): SectionSummary => ({ id: s.id, label: s.label, files: 0, bytes: 0, toSend: 0, bytesToSend: 0 }));
  const byId = new Map(sections.map((s) => [s.id, s]));
  for (const p of placed) {
    const s = byId.get(p.section)!;
    s.files++;
    s.bytes += p.size;
    if (!unchanged.has(p.archivePath)) {
      s.toSend++;
      s.bytesToSend += p.size;
    }
  }
  return { placed, sections, unchanged, compared, invalid };
}

const shortSection: Record<SectionId, [string, string]> = {
  photos: ["foto/video", "foto/video"],
  chats: ["media chat", "media chat"],
  documents: ["documento", "documenti"],
  downloads: ["download", "download"],
  audio: ["audio", "audio"],
};

const ALL_SECTIONS = SECTIONS.map((s) => s.id);

/**
 * One-line Italian summary for the "Connessi ora" card. It covers every section
 * the phone has, not only those of the last backup: a backup of the audio alone
 * must not make the card say that everything is saved.
 */
export function proposalSummary(proposal: Proposal, sections: readonly SectionId[] = ALL_SECTIONS): string {
  const t = totals(proposal, sections);
  if (t.files === 0) return "Nessun file trovato nelle cartelle del telefono";
  if (proposal.compared && t.toSend === 0) return "Tutto già salvato";
  const parts: string[] = [];
  for (const s of proposal.sections) {
    if (!sections.includes(s.id)) continue;
    const count = proposal.compared ? s.toSend : s.files;
    if (count === 0) continue;
    const [one, many] = shortSection[s.id];
    parts.push(`${count} ${count === 1 ? one : many}`);
  }
  const size = bytes(proposal.compared ? t.bytesToSend : t.bytes);
  return proposal.compared ? `Da salvare: ${parts.join(", ")} · ${size}` : `${parts.join(", ")} · ${size}`;
}

/** Sections whose files are all saved already (labels), for "Già salvati: Audio". */
export function savedSections(proposal: Proposal): string[] {
  if (!proposal.compared) return [];
  return proposal.sections.filter((s) => s.files > 0 && s.toSend === 0).map((s) => s.label);
}

/** Sections with files still to save. */
export function missingSections(proposal: Proposal): SectionId[] {
  return proposal.sections.filter((s) => (proposal.compared ? s.toSend : s.files) > 0).map((s) => s.id);
}

/**
 * Places the listing in the archive with the chosen photo layout and, for plain
 * storage, asks the server which files it already has. All sections are
 * summarized, so the user can tick and untick them without asking again.
 */
export async function propose(device: string, entries: PhoneEntry[], prefs: Pick<BackupPrefs, "mode" | "photos">): Promise<Proposal> {
  const { placed, invalid } = placeAll(entries, prefs.photos);
  const unchanged = new Set<string>();
  const compared = prefs.mode === "plain";
  if (compared) {
    for (let i = 0; i < placed.length; i += PLAN_BATCH) {
      const batch = placed.slice(i, i + PLAN_BATCH);
      try {
        const res = await unwrap(
          api.POST("/v1/library/{device}/plan", {
            params: { path: { device } },
            body: { files: batch.map((p) => ({ path: p.archivePath, size: p.size, modified_at: new Date(p.mtime * 1000).toISOString() })) },
          }),
        );
        for (const f of res.files) if (f.action === "unchanged") unchanged.add(f.path);
      } catch (e) {
        if (!(e instanceof ApiError && e.status === 404)) throw e; // 404: nothing stored yet
      }
    }
  }
  return buildProposal(placed, invalid, unchanged, compared);
}

/** Records the choices on the device: the next backup starts from them. */
export async function savePrefs(deviceId: string, prefs: BackupPrefs): Promise<void> {
  await unwrap(api.PATCH("/v1/devices/{id}", { params: { path: { id: deviceId } }, body: { backup_prefs: prefs } }));
}

export interface PhoneUpload {
  uploader: Uploader;
  items: Item[];
}

/**
 * Prepares the upload of the chosen sections. Files plain storage already has
 * are marked unchanged and not read from the phone. Encrypted backups send every
 * chosen file: the server keeps only the data it does not have.
 */
export function prepareUpload(
  owner: string,
  proposal: Proposal,
  prefs: BackupPrefs,
  source: (p: Placed) => FileSource,
  onChange: () => void,
): PhoneUpload {
  const items: Item[] = proposal.placed
    .filter((p) => prefs.sections.includes(p.section))
    .map((p) => ({ file: source(p), path: p.archivePath, sent: 0, state: "waiting" }));
  return { uploader: new Uploader(owner, items, onChange), items };
}

/**
 * Sends what is missing. Returns false when there was nothing to send. Items that
 * failed keep the state "error"; the caller offers to retry them (call again) or
 * to commit what arrived (the job lists what is missing as exclusions).
 */
export async function sendMissing(
  up: PhoneUpload,
  device: string,
  proposal: Proposal,
  prefs: BackupPrefs,
  opts: { fresh?: boolean } = {},
): Promise<boolean> {
  const skip = prefs.mode === "plain" ? proposal.unchanged : new Set<string>();
  if (up.items.every((i) => skip.has(i.path))) return false;
  if (opts.fresh) {
    for (const i of up.items) Object.assign(i, { state: "waiting", sent: 0, message: undefined, serverId: undefined });
    await up.uploader.open(device, prefs.mode, { fresh: true });
  } else if (!up.uploader.upload) {
    await up.uploader.open(device, prefs.mode);
  }
  await up.uploader.run(skip);
  return true;
}
