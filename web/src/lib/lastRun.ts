// The last copy from a phone, kept in this browser so that after an error, an
// unplugged cable or a reload the dashboard still says how far it got and why it
// stopped. Written by phoneBackupSession, read by the dashboard. One per account.
import { readonly, shallowRef } from "vue";

export type RunOutcome = "running" | "stopped" | "interrupted";

export interface LastRun {
  deviceId: string;
  deviceName: string;
  destination: "server" | "folder";
  /** The server upload holding the files that arrived (server copies). */
  uploadId?: string;
  startedAt: string;
  updatedAt: string;
  /** Files and bytes to copy, and how many of them were copied. */
  files: number;
  bytes: number;
  doneFiles: number;
  sentBytes: number;
  errors: number;
  /** The files being copied when it stopped. */
  current: readonly string[];
  outcome: RunOutcome;
  reason?: string;
}

/** Said of a copy found «running» when the page loads: the page went away mid-copy. */
export const RELOADED = "La pagina è stata ricaricata o chiusa mentre copiava.";

const state = shallowRef<LastRun | null>(null);
let owner = "";
const key = (o: string) => `wub.lastRun:${o}`;

function write(r: LastRun | null) {
  state.value = r;
  if (!owner) return;
  try {
    if (r) localStorage.setItem(key(owner), JSON.stringify(r));
    else localStorage.removeItem(key(owner));
  } catch {
    /* storage full or blocked: the card just shows less */
  }
}

/** Loads the account's last copy. One still «running» stopped with the page. */
export function loadLastRun(o: string) {
  owner = o;
  let r: LastRun | null = null;
  try {
    const raw = o ? localStorage.getItem(key(o)) : null;
    r = raw ? (JSON.parse(raw) as LastRun) : null;
  } catch {
    r = null;
  }
  if (r?.outcome === "running") write({ ...r, outcome: "interrupted", reason: RELOADED });
  else state.value = r;
}

/** Records the copy as it is now. */
export function saveLastRun(r: LastRun) {
  write(r);
}

/** Forgets it: the copy ended well, or the user dismissed it. */
export function clearLastRun() {
  write(null);
}

export const lastRun = readonly(state);
