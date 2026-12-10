// The smart backup of a phone on this computer's USB, from the choice of what to
// save to the end of the copy. It lives outside the components: changing page or
// closing the window does not stop a copy in progress, and the card «Connessi ora»
// shows it when you come back. Only «Interrompi» stops it. One backup at a time.
import { computed, shallowRef, triggerRef, watch } from "vue";
import { errorText, type Device, type Job, type StorageMode } from "../api/client";
import { activeStatuses } from "./format";
import { canWrite, deviceFolder, pickFolder, readIndex, rememberFolder, savedFolder, unchangedIn, writeFile, writeIndex, type LocalIndex } from "./localFolder";
import { overview, refreshOverview } from "./overview";
import { folderProposal, localProposal, prepareUpload, propose, savePrefs, sendMissing, totals, type PhoneUpload, type Proposal } from "./phoneBackup";
import { DEFAULT_PREFS, SECTIONS, type BackupPrefs, type PhoneEntry, type PhotoLayout, type Placed, type SectionId } from "./phoneSections";
import { onIdentityChange, session } from "./session";
import { clearLastRun, lastRun, loadLastRun, saveLastRun, type LastRun } from "./lastRun";
import { followJob, type FileSource, type Item } from "./uploader";
import { closePhoneFiles, phoneSourceFactory, type UsbPhone } from "./usbPhones";

/** Where the copy goes: the server, or a folder of this computer. */
export type Destination = "server" | "folder";
export type Phase = "choose" | "sending" | "review" | "backing-up" | "finished";
export type SourceFactory = (usbSerial: string) => Promise<(p: Placed) => FileSource>;

export interface BackupTarget {
  device: Device;
  usbPhone: UsbPhone;
  initialProposal?: Proposal | null;
}

const LOCAL_PARALLEL = 2;
const INDEX_EVERY = 25; // files copied between two saves of the folder index

// --- state -----------------------------------------------------------------

const target = shallowRef<BackupTarget | null>(null);
/** Form fields of «Che backup vuoi fare?» (the dialog binds them). */
export const sections = shallowRef<SectionId[]>([...DEFAULT_PREFS.sections]);
export const mode = shallowRef<StorageMode>(DEFAULT_PREFS.mode);
export const photos = shallowRef<PhotoLayout>(DEFAULT_PREFS.photos);
export const destination = shallowRef<Destination>("server");

const savedPhotos = shallowRef<PhotoLayout>(DEFAULT_PREFS.photos);
const proposal = shallowRef<Proposal | null>(null);
const planning = shallowRef(false);
const phase = shallowRef<Phase>("choose");
const items = shallowRef<Item[]>([]);
const job = shallowRef<Job | null>(null);
const error = shallowRef("");
const busy = shallowRef(false);
/** The chosen folder of this computer, and whether the page may write there now. */
const folder = shallowRef<{ handle: FileSystemDirectoryHandle; writable: boolean } | null>(null);
/** Bumped when a backup ends: the card compares again. */
const finished = shallowRef(0);

let phoneUpload: PhoneUpload | null = null;
let stopFollowing: (() => void) | null = null;
let localAbort: AbortController | null = null;
let planSeq = 0;
let canceled = false;

// --- derived ---------------------------------------------------------------

/** The device as the overview has it now (fresher than when the dialog opened). */
const device = computed<Device | null>(() => {
  const t = target.value;
  if (!t) return null;
  return overview.devices?.find((d) => d.id === t.device.id) ?? t.device;
});

const currentPrefs = computed<BackupPrefs>(() => ({
  sections: SECTIONS.map((s) => s.id).filter((id) => sections.value.includes(id)),
  mode: mode.value,
  photos: photos.value,
}));

const selectedTotals = computed(() => (proposal.value ? totals(proposal.value, sections.value) : { files: 0, bytes: 0, toSend: 0, bytesToSend: 0 }));

/** The copy is plain (files as they are) for the server's plain storage and for a folder. */
const plainCopy = computed(() => destination.value === "folder" || mode.value === "plain");

const toCopy = computed(() => {
  const p = proposal.value;
  if (!p) return [];
  return p.placed.filter((e) => sections.value.includes(e.section) && (!p.compared || !p.unchanged.has(e.archivePath)));
});

const nothingToSend = computed(() => !proposal.value || sections.value.length === 0 || toCopy.value.length === 0);

const activeItems = computed(() => {
  const skip = destination.value === "server" && mode.value === "plain" ? proposal.value?.unchanged : undefined;
  return items.value.filter((i) => i.state !== "unchanged" && !skip?.has(i.path));
});

const counts = computed(() => {
  const c = { done: 0, unchanged: 0, error: 0, rejected: 0, conflict: 0, pending: 0 };
  for (const i of items.value) {
    if (i.state === "done" || i.state === "unchanged" || i.state === "error" || i.state === "rejected" || i.state === "conflict") c[i.state]++;
    else c.pending++;
  }
  return c;
});

const progress = computed(() => {
  let total = 0;
  let sent = 0;
  for (const i of activeItems.value) {
    total += i.file.size;
    sent += i.sent;
  }
  return { sent, total, files: activeItems.value.length, done: counts.value.done };
});

/** Read-only view of the backup, for the dialog and the card. */
export const backup = {
  target: computed(() => target.value),
  device,
  proposal: computed(() => proposal.value),
  planning: computed(() => planning.value),
  phase: computed(() => phase.value),
  items: computed(() => items.value),
  job: computed(() => job.value),
  error: computed(() => error.value),
  busy: computed(() => busy.value),
  folder: computed(() => folder.value),
  finished: computed(() => finished.value),
  selectedTotals,
  plainCopy,
  toCopy,
  nothingToSend,
  counts,
  progress,
  problemItems: computed(() => items.value.filter((i) => i.state === "error" || i.state === "rejected" || i.state === "conflict")),
  sendingNow: computed(() => items.value.find((i) => i.state === "sending")?.path ?? ""),
  layoutChangeWarning: computed(
    () => plainCopy.value && destination.value === "server" && sections.value.includes("photos") && (device.value?.plain_files ?? 0) > 0 && photos.value !== savedPhotos.value,
  ),
  /** A backup is copying or being saved: leaving the page would lose it. */
  running: computed(() => phase.value === "sending" || phase.value === "backing-up"),
};

// --- per-device choices kept in this browser --------------------------------

const destKey = (dev: Device) => `wub.phoneDest:${session.user?.id ?? ""}:${dev.id}`;
export const folderKey = (dev: Device) => `${session.user?.id ?? ""}:${dev.id}`;

export function savedDestination(dev: Device): Destination {
  return localStorage.getItem(destKey(dev)) === "folder" ? "folder" : "server";
}

// --- comparing ---------------------------------------------------------------

/**
 * What the phone has and what the chosen destination misses. A folder the page
 * may not read yet (the browser asks again after a restart) gives the listing
 * without comparison.
 */
export async function compare(dev: Device, entries: PhoneEntry[], dest: Destination, prefs: Pick<BackupPrefs, "mode" | "photos">): Promise<Proposal> {
  if (dest === "server") return propose(dev.name, entries, prefs);
  const root = await savedFolder(folderKey(dev));
  if (!root || !(await canWrite(root, false))) return localProposal(entries, prefs.photos);
  const index = await readIndex(await deviceFolder(root, dev.name));
  return folderProposal(entries, prefs.photos, (placed) => unchangedIn(index, placed));
}

async function repropose() {
  const d = device.value;
  const entries = target.value?.usbPhone.scan?.entries;
  if (!d || !entries) return;
  const seq = ++planSeq;
  planning.value = true;
  error.value = "";
  try {
    const res = await compare(d, entries, destination.value, { mode: mode.value, photos: photos.value });
    if (seq === planSeq) proposal.value = res;
  } catch (e) {
    if (seq === planSeq) error.value = errorText(e);
  } finally {
    if (seq === planSeq) planning.value = false;
  }
}

/** Call after the user changes destination, type or photo layout. */
export function choicesChanged() {
  if (phase.value === "choose" && target.value) void repropose();
}

/** Ticks every section with files still to save. */
export function selectMissing() {
  const p = proposal.value;
  if (!p) return;
  sections.value = p.sections.filter((s) => (p.compared ? s.toSend : s.files) > 0).map((s) => s.id);
}

export function toggleSection(id: SectionId, checked: boolean) {
  const set = new Set(sections.value);
  if (checked) set.add(id);
  else set.delete(id);
  sections.value = SECTIONS.map((s) => s.id).filter((s) => set.has(s));
}

// --- opening -------------------------------------------------------------------

/** Prepares the choice for a phone. While a backup runs, the running one is kept. */
export function open(t: BackupTarget): boolean {
  if (backup.running.value || phase.value === "review") return target.value?.device.id === t.device.id;
  stopFollowing?.();
  stopFollowing = null;
  phoneUpload = null;
  planSeq++;
  canceled = false;

  const prefs = t.device.backup_prefs ?? DEFAULT_PREFS;
  target.value = t;
  sections.value = [...prefs.sections];
  mode.value = prefs.mode;
  photos.value = prefs.photos;
  savedPhotos.value = prefs.photos;
  destination.value = savedDestination(t.device);
  phase.value = "choose";
  items.value = [];
  job.value = null;
  error.value = "";
  busy.value = false;
  folder.value = null;

  void loadFolder(t.device);
  const init = t.initialProposal;
  if (init && destination.value === "server" && init.compared === (prefs.mode === "plain")) {
    proposal.value = init;
    planning.value = false;
  } else {
    proposal.value = null;
    void repropose();
  }
  return true;
}

async function loadFolder(dev: Device) {
  const h = await savedFolder(folderKey(dev));
  if (h && target.value?.device.id === dev.id) folder.value = { handle: h, writable: await canWrite(h, false) };
}

/** Lets the user choose (or change) the folder of this computer. Call it from a click. */
export async function chooseFolder(): Promise<void> {
  const dev = device.value;
  if (!dev) return;
  error.value = "";
  try {
    const h = await pickFolder();
    if (!h) return;
    await rememberFolder(folderKey(dev), h);
    folder.value = { handle: h, writable: await canWrite(h, true) };
    choicesChanged();
  } catch (e) {
    error.value = errorText(e);
  }
}

/** Asks again for the folder chosen before (browsers forget the permission on restart). */
export async function allowFolder(): Promise<void> {
  const f = folder.value;
  if (!f) return;
  folder.value = { ...f, writable: await canWrite(f.handle, true) };
  choicesChanged();
}

// --- running ----------------------------------------------------------------

function onLeave(e: BeforeUnloadEvent) {
  if (backup.running.value) e.preventDefault();
}
if (typeof window !== "undefined") window.addEventListener("beforeunload", onLeave);

/** Starts the backup of the chosen sections. */
export async function start(sourceFactory: SourceFactory = phoneSourceFactory): Promise<void> {
  const dev = device.value;
  const t = target.value;
  if (!dev || !t || !proposal.value || nothingToSend.value || busy.value) return;
  error.value = "";
  busy.value = true;
  const prefs = currentPrefs.value;
  try {
    if (destination.value === "folder") {
      const f = folder.value;
      if (!f) {
        error.value = "Scegli prima la cartella di questo computer.";
        return;
      }
      if (!(await canWrite(f.handle, true))) {
        error.value = "Il browser non ha il permesso di scrivere nella cartella: consentilo e riprova.";
        return;
      }
      folder.value = { ...f, writable: true };
    }
    localStorage.setItem(destKey(dev), destination.value);
    await savePrefs(dev.id, prefs);
    savedPhotos.value = prefs.photos;
    refreshOverview().catch(() => {});
    const build = await sourceFactory(t.usbPhone.usbSerial);
    if (destination.value === "folder") {
      await runFolder(build);
      return;
    }
    phoneUpload = prepareUpload(session.user?.id ?? "", proposal.value, prefs, build, () => triggerRef(items));
    items.value = phoneUpload.items;
  } catch (e) {
    error.value = errorText(e);
    return;
  } finally {
    busy.value = false;
  }
  await runSend(false);
}

/** Sends to the server what is missing (again, after errors), then saves it. */
export async function runSend(fresh: boolean): Promise<void> {
  const dev = device.value;
  if (!phoneUpload || !dev || !proposal.value) return;
  error.value = "";
  canceled = false;
  phase.value = "sending";
  try {
    const sentAny = await sendMissing(phoneUpload, dev.name, proposal.value, currentPrefs.value, { fresh });
    triggerRef(items);
    if (canceled) {
      phase.value = counts.value.done > 0 ? "review" : "choose";
      return;
    }
    if (!sentAny) {
      phase.value = "choose";
      return;
    }
    const c = counts.value;
    if (c.error === 0 && c.rejected === 0 && c.conflict === 0) await commit();
    else phase.value = "review";
  } catch (e) {
    error.value = errorText(e);
    phase.value = counts.value.done > 0 ? "review" : "choose";
  } finally {
    await closePhoneFiles();
  }
}

/** Saves on the server the files that arrived (the missing ones become exclusions). */
export async function commit(): Promise<void> {
  if (!phoneUpload) return;
  error.value = "";
  busy.value = true;
  try {
    const j = await phoneUpload.uploader.commit();
    job.value = j;
    phase.value = "backing-up";
    stopFollowing?.();
    stopFollowing = followJob(j.id, (u) => {
      job.value = u;
      if (!activeStatuses.includes(u.status)) {
        phase.value = "finished";
        stopFollowing?.();
        stopFollowing = null;
        refreshOverview().catch(() => {});
        finished.value++;
      }
    });
  } catch (e) {
    error.value = errorText(e);
    phase.value = "review";
  } finally {
    busy.value = false;
  }
}

/** Copies into the folder of this computer what it misses. */
async function runFolder(build: (p: Placed) => FileSource, retry = false): Promise<void> {
  const dev = device.value;
  const f = folder.value;
  const p = proposal.value;
  if (!dev || !f || !p) return;
  phase.value = "sending";
  error.value = "";
  canceled = false;
  localAbort = new AbortController();
  const signal = localAbort.signal;
  let root: FileSystemDirectoryHandle;
  let index: LocalIndex;
  try {
    root = await deviceFolder(f.handle, dev.name);
    index = await readIndex(root);
  } catch (e) {
    error.value = errorText(e);
    phase.value = "choose";
    return;
  }
  const byPath = new Map(p.placed.map((x) => [x.archivePath, x]));
  if (!retry) {
    items.value = toCopy.value.map((x): Item => ({ file: build(x), path: x.archivePath, sent: 0, state: "waiting" }));
  } else {
    for (const i of items.value) if (i.state === "error") Object.assign(i, { state: "waiting", sent: 0, message: undefined });
  }
  const queue = items.value.filter((i) => i.state === "waiting");
  let sinceSave = 0;
  const save = () => writeIndex(root, index).catch(() => {});
  const worker = async () => {
    for (let it = queue.shift(); it; it = queue.shift()) {
      if (signal.aborted) return;
      const src = byPath.get(it.path)!;
      it.state = "sending";
      triggerRef(items);
      try {
        await writeFile(root, it.path, it.file, (n) => {
          it.sent = n;
          triggerRef(items);
        }, signal);
        it.state = "done";
        it.sent = it.file.size;
        index[it.path] = { size: src.size, mtime: src.mtime };
        if (++sinceSave >= INDEX_EVERY) {
          sinceSave = 0;
          await save();
        }
      } catch (e) {
        if (signal.aborted) {
          it.state = "waiting";
          it.sent = 0;
          return;
        }
        it.state = "error";
        it.message = errorText(e);
      }
      triggerRef(items);
    }
  };
  try {
    await Promise.all(Array.from({ length: LOCAL_PARALLEL }, worker));
  } finally {
    await save();
    await closePhoneFiles();
    localAbort = null;
  }
  triggerRef(items);
  if (canceled) phase.value = counts.value.done > 0 ? "review" : "choose";
  else if (counts.value.error > 0) phase.value = "review";
  else {
    phase.value = "finished";
    finished.value++;
  }
}

/** Tries again the files that failed. */
export async function retryErrors(sourceFactory: SourceFactory = phoneSourceFactory): Promise<void> {
  if (destination.value === "folder") {
    const t = target.value;
    if (!t) return;
    await runFolder(await sourceFactory(t.usbPhone.usbSerial), true);
  } else {
    await runSend(false);
  }
}

/** Ends a folder copy that had errors: what was copied stays, the rest is listed. */
export function finishWithErrors() {
  phase.value = "finished";
  finished.value++;
}

/** Stops the copy. Files already copied stay where they are. */
export function stop() {
  canceled = true;
  phoneUpload?.uploader.stop();
  localAbort?.abort();
  void closePhoneFiles();
}

/** Back to the choices (after a stop or errors). */
export function backToChoices() {
  phase.value = "choose";
  choicesChanged();
}

onIdentityChange(() => {
  stop();
  stopFollowing?.();
  stopFollowing = null;
  target.value = null;
  phase.value = "choose";
  items.value = [];
  job.value = null;
});

// The copy runs in this page: reloading or closing it stops the copy and leaves
// the phone's USB debugging hanging until the cable is plugged in again. Ask first.
function holdPage(e: BeforeUnloadEvent) {
  e.preventDefault();
  e.returnValue = ""; // older browsers need it to ask
}
if (typeof window !== "undefined") {
  watch(
    () => phase.value === "sending",
    (sending) => (sending ? window.addEventListener("beforeunload", holdPage) : window.removeEventListener("beforeunload", holdPage)),
  );
}

// --- the last copy, for the dashboard after an error or a reload -------------

if (typeof window !== "undefined") {
  watch(() => session.user?.id ?? "", (id) => loadLastRun(id), { immediate: true });
}

/** Why the copy stopped, in words for the card. */
function stopReason(): string | undefined {
  const failed = items.value.find((i) => i.state === "error" && i.message);
  const msg = failed?.message || error.value;
  if (!msg) return undefined;
  if (/non è più collegato|disconnect|transfer|USB/i.test(msg)) return "Il telefono si è scollegato durante la copia.";
  return msg;
}

function snapshot(outcome: LastRun["outcome"], reason?: string): LastRun | null {
  const dev = device.value;
  if (!dev) return null;
  const p = progress.value;
  const prev = lastRun.value;
  const now = new Date().toISOString();
  const same = prev?.deviceId === dev.id && prev.destination === destination.value;
  return {
    deviceId: dev.id,
    deviceName: dev.name,
    destination: destination.value,
    uploadId: phoneUpload?.uploader.upload?.id ?? (same ? prev.uploadId : undefined),
    startedAt: same && prev.outcome === "running" ? prev.startedAt : now,
    updatedAt: now,
    files: p.files,
    bytes: p.total,
    doneFiles: p.done,
    sentBytes: p.sent,
    errors: counts.value.error,
    current: items.value.filter((i) => i.state === "sending").slice(0, 3).map((i) => i.path),
    outcome,
    reason,
  };
}

function record(outcome: LastRun["outcome"], reason?: string) {
  const r = snapshot(outcome, reason);
  if (r) saveLastRun(r);
}

let lastSaved = 0;
// While copying: saved every few seconds, so a reload or a crash leaves a recent one.
watch(progress, () => {
  if (phase.value !== "sending") return;
  const t = Date.now();
  if (t - lastSaved < 3000) return;
  lastSaved = t;
  record("running");
});

watch(phase, (now, before) => {
  if (now === "sending") {
    lastSaved = Date.now();
    record("running");
  } else if (now === "review") {
    record(canceled ? "stopped" : "interrupted", canceled ? "Interrotto da te." : stopReason());
  } else if (now === "backing-up" || now === "finished") {
    clearLastRun();
  } else if (now === "choose" && before === "sending") {
    // Stopped before any file arrived, or the copy could not start.
    const reason = stopReason();
    if (reason && !canceled) record("interrupted", reason);
    else clearLastRun();
  }
});

if (typeof window !== "undefined") {
  // The page is going away mid-copy: keep the latest numbers (loadLastRun marks it interrupted).
  window.addEventListener("pagehide", () => {
    if (phase.value === "sending") record("running");
  });
}
