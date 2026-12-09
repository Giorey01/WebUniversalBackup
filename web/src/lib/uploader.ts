// Upload engine: declares files, sends them in chunks and resumes after network
// errors or a page reload, using what the server says it already has.
//
// Resuming trusts metadata, not content. A file of the open upload is taken to be
// the selected file only when path, size and modification time all match
// (modified_at compared as instants, to the millisecond). A file edited without
// changing its size or time, or a different file given the same name, size and
// time, cannot be told apart this way: the server would keep the bytes it has.
// When the server has no modification time (uploads opened by older versions of
// this app) the file is never resumed: it is reported as a conflict and the user
// can start a new upload, while the old one stays on the server until it expires.
import { api, unwrap, ApiError, type Job, type StorageMode, type Upload, type UploadFile } from "../api/client";

const CHUNK = 8 << 20; // 8 MiB: small enough to lose little on a dropped mobile connection
const PARALLEL_FILES = 3;
const MAX_RETRIES = 8;
const SAVED_PREFIX = "wub.upload:"; // + user id: the reference belongs to one account
const LEGACY_SAVED = "wub.openUpload"; // older versions: no owner, so it is dropped

export type ItemState = "waiting" | "sending" | "done" | "rejected" | "error" | "unchanged" | "conflict";

/**
 * What an item sends: a File chosen in the browser, or a file read from a phone
 * (phoneFiles.ts). slice may be asynchronous; chunks are asked for in order.
 */
export interface FileSource {
  readonly size: number;
  /** Milliseconds since 1970. */
  readonly lastModified: number;
  slice(start: number, end: number): Blob | Promise<Blob>;
}

export interface Item {
  file: FileSource;
  path: string;
  sent: number;
  state: ItemState;
  message?: string;
  serverId?: string;
}

/** Picks the path a file is stored under: its folder path when a folder was chosen. */
export function itemsFor(files: File[]): Item[] {
  const used = new Set<string>();
  return files.map((file) => {
    let path = (file.webkitRelativePath || file.name).replace(/^\/+/, "");
    // Photo pickers may give many files the same name (e.g. "image.jpg").
    if (used.has(path)) {
      const dot = path.lastIndexOf(".");
      const [base, ext] = dot > 0 ? [path.slice(0, dot), path.slice(dot)] : [path, ""];
      let n = 2;
      while (used.has(`${base} (${n})${ext}`)) n++;
      path = `${base} (${n})${ext}`;
    }
    used.add(path);
    return { file, path, sent: 0, state: "waiting" };
  });
}

/** The device name the server stores files under ("browser" when none is given). */
export function destination(device: string): string {
  return device || "browser";
}

// ---------------------------------------------------------------------------
// The local reference to the upload in progress, kept per user.

export interface SavedUpload {
  id: string;
  device: string;
  mode: StorageMode;
  /** The backup job, once the server accepted the commit (202). */
  jobId?: string;
  /** A commit was sent and its answer may have been lost. */
  committing?: boolean;
}

export function savedUpload(owner: string | undefined): SavedUpload | null {
  localStorage.removeItem(LEGACY_SAVED);
  if (!owner) return null;
  try {
    const v = JSON.parse(localStorage.getItem(SAVED_PREFIX + owner) ?? "null");
    return v && typeof v.id === "string" ? { ...v, mode: v.mode ?? "encrypted" } : null;
  } catch {
    return null;
  }
}

function saveUpload(owner: string, s: SavedUpload) {
  localStorage.setItem(SAVED_PREFIX + owner, JSON.stringify(s));
}

export function forgetSavedUpload(owner: string | undefined) {
  if (owner) localStorage.removeItem(SAVED_PREFIX + owner);
}

// ---------------------------------------------------------------------------
// Sending.

const sleep = (ms: number) => new Promise((r) => setTimeout(r, ms));

/** Sends one chunk with XMLHttpRequest, which reports upload progress (fetch does not). */
function putChunk(url: string, blob: Blob, onProgress: (n: number) => void, signal: AbortSignal): Promise<UploadFile> {
  return new Promise((resolve, reject) => {
    const xhr = new XMLHttpRequest();
    xhr.open("PUT", url);
    xhr.setRequestHeader("Content-Type", "application/octet-stream");
    xhr.upload.onprogress = (e) => onProgress(e.loaded);
    xhr.onload = () => {
      let body: any = null;
      try {
        body = JSON.parse(xhr.responseText);
      } catch {
        /* not JSON */
      }
      if (xhr.status >= 200 && xhr.status < 300) resolve(body);
      else reject(new ApiError(xhr.status, body?.error?.code ?? "http_" + xhr.status, body?.error?.message ?? xhr.statusText));
    };
    xhr.onerror = () => reject(new Error("network"));
    xhr.ontimeout = () => reject(new Error("network"));
    signal.addEventListener("abort", () => xhr.abort());
    xhr.onabort = () => reject(new DOMException("aborted", "AbortError"));
    xhr.send(blob);
  });
}

export type Identity = "same" | "different" | "unknown";

/**
 * Whether the server's file is the selected one (see the comment at the top for
 * what this metadata check cannot see).
 */
export function identityOf(item: Item, f: UploadFile): Identity {
  if (f.size !== item.file.size) return "different";
  if (!f.modified_at) return "unknown";
  const t = Date.parse(f.modified_at);
  if (Number.isNaN(t)) return "unknown";
  return t === item.file.lastModified ? "same" : "different";
}

const conflictText: Record<Exclude<Identity, "same">, string> = {
  different:
    "Nel caricamento non finito c'è un'altra versione di questo file (stesso nome, data o dimensione diverse): avvia un nuovo caricamento.",
  unknown:
    "Il caricamento non finito non dice quando è stato modificato questo file, quindi non si può riprendere senza rischiare di unire due versioni: avvia un nuovo caricamento.",
};

export class Uploader {
  upload: Upload | null = null;
  private saved: SavedUpload | null = null;
  private abort = new AbortController();

  constructor(
    private owner: string,
    public items: Item[],
    private onChange: () => void = () => {},
  ) {}

  stop() {
    this.abort.abort();
  }

  /**
   * Opens a new upload, or reuses the saved one if it is still open for the same
   * device and mode. With fresh, always opens a new one (the old one is left to
   * expire on the server).
   */
  async open(device: string, mode: StorageMode, opts: { fresh?: boolean } = {}): Promise<void> {
    const saved = savedUpload(this.owner);
    if (!opts.fresh && saved && saved.device === device && saved.mode === mode) {
      try {
        const up = await unwrap(api.GET("/v1/uploads/{id}", { params: { path: { id: saved.id } } }));
        if (up.status === "open") {
          this.upload = up;
          this.remember({ id: saved.id, device, mode });
          return;
        }
      } catch (e) {
        if (!(e instanceof ApiError && e.status === 404)) throw e; // keep the reference on other errors
      }
    }
    this.upload = await unwrap(api.POST("/v1/uploads", { body: { device_name: device, mode } }));
    this.remember({ id: this.upload.id, device, mode });
  }

  /** Continues with an upload found by recoverUpload, e.g. to commit it again. */
  adopt(upload: Upload) {
    this.upload = upload;
    this.remember({ id: upload.id, device: upload.device_name, mode: upload.mode });
  }

  /** Saves the reference, keeping what is known about the same upload's backup job. */
  private remember(s: SavedUpload) {
    const prev = savedUpload(this.owner);
    this.saved = prev?.id === s.id ? { ...prev, ...s } : s;
    saveUpload(this.owner, this.saved);
  }

  /**
   * Declares and sends every item, except the paths in skip (files plain storage
   * already has, decided once by the caller before the queue starts).
   */
  async run(skip: ReadonlySet<string> = new Set()): Promise<void> {
    if (!this.upload) throw new Error("open() first");
    const id = this.upload.id;
    const current = await unwrap(api.GET("/v1/uploads/{id}", { params: { path: { id } } }));
    const known = new Map((current.files ?? []).map((f) => [f.path, f]));

    for (const i of this.items) {
      if (skip.has(i.path)) {
        i.state = "unchanged";
        i.sent = 0;
        i.message = undefined;
      } else if (i.state === "unchanged") {
        i.state = "waiting";
      }
    }
    const queue = this.items.filter((i) => i.state !== "unchanged");
    const worker = async () => {
      for (let item = queue.shift(); item; item = queue.shift()) {
        if (this.abort.signal.aborted) return;
        try {
          await this.sendItem(id, item, known.get(item.path));
        } catch (e) {
          if ((e as Error).name === "AbortError") return;
          item.state = "error";
          item.message = e instanceof Error ? e.message : String(e);
        }
        this.onChange();
      }
    };
    await Promise.all(Array.from({ length: PARALLEL_FILES }, worker));
  }

  private async sendItem(uploadID: string, item: Item, known?: UploadFile) {
    item.message = undefined;
    let f = known;
    if (f) {
      // Check before sending a byte, and before trusting a "complete" file.
      const identity = identityOf(item, f);
      if (identity !== "same") {
        item.state = "conflict";
        item.sent = 0;
        item.message = conflictText[identity];
        return;
      }
    } else {
      f = await unwrap(
        api.POST("/v1/uploads/{id}/files", {
          params: { path: { id: uploadID } },
          body: { path: item.path, size: item.file.size, modified_at: new Date(item.file.lastModified).toISOString() },
        }),
      );
    }
    item.serverId = f.id;
    item.sent = f.received;
    if (f.status === "rejected") {
      item.state = "rejected";
      item.message = f.reject_reason;
      return;
    }
    if (f.status === "complete") {
      item.state = "done";
      return;
    }
    item.state = "sending";
    this.onChange();

    const fileID = f.id;
    let offset = f.received;
    let failures = 0;
    while (offset < item.file.size) {
      const end = Math.min(offset + CHUNK, item.file.size);
      const url = `/v1/uploads/${uploadID}/files/${fileID}?offset=${offset}`;
      // Reading the source is not retried: a phone unplugged or a file gone fails the item.
      const chunk = await item.file.slice(offset, end);
      try {
        const res = await putChunk(url, chunk, (n) => {
          item.sent = offset + n;
          this.onChange();
        }, this.abort.signal);
        offset = res.received;
        failures = 0;
      } catch (e) {
        if ((e as Error).name === "AbortError") throw e;
        if (e instanceof ApiError && e.code === "offset_mismatch") {
          // Ask the server where it is and continue from there.
          const up = await unwrap(api.GET("/v1/uploads/{id}", { params: { path: { id: uploadID } } }));
          offset = up.files?.find((x) => x.id === fileID)?.received ?? offset;
          continue;
        }
        if (e instanceof ApiError && e.status < 500 && e.status !== 408 && e.status !== 429) throw e;
        if (++failures > MAX_RETRIES) throw new Error("connessione instabile: riprova più tardi, il caricamento riprenderà da qui");
        await sleep(Math.min(30_000, 1000 * 2 ** failures));
        const up = await unwrap(api.GET("/v1/uploads/{id}", { params: { path: { id: uploadID } } }));
        offset = up.files?.find((x) => x.id === fileID)?.received ?? offset;
      }
      item.sent = offset;
    }
    item.state = "done";
  }

  /**
   * Starts the backup job. The reference to the upload is kept with the job id
   * until the server says the upload is done: if the job fails, the server opens
   * the upload again and recoverUpload offers to commit it once more, with the
   * files already received. A dry run only reports and changes nothing.
   */
  async commit(dryRun = false): Promise<Job> {
    const upload = this.upload;
    if (!upload) throw new Error("open() first");
    if (!dryRun && this.saved) {
      this.saved = { ...this.saved, committing: true, jobId: undefined };
      saveUpload(this.owner, this.saved);
    }
    const job = await unwrap(
      api.POST("/v1/uploads/{id}/commit", { params: { path: { id: upload.id } }, body: { dry_run: dryRun } }),
    );
    if (!dryRun && this.saved) {
      this.saved = { ...this.saved, committing: false, jobId: job.id };
      saveUpload(this.owner, this.saved);
    }
    return job;
  }
}

// ---------------------------------------------------------------------------
// Picking up where the last visit left off.

export type Recovery =
  /** Nothing to recover. */
  | { state: "none" }
  /**
   * The upload is open. complete counts the files the server holds whole. A
   * backup of it was started before (failedJob, when it could be read, says why
   * it ended) or its commit answer was lost: it can be committed again as is.
   */
  | { state: "open"; upload: Upload; complete: number; retry: boolean; failedJob?: Job }
  /** The backup job is queued or running. */
  | { state: "backing-up"; upload: Upload; jobId: string }
  /** The backup finished; the reference was forgotten. */
  | { state: "done"; jobId?: string };

/** Asks the server about the saved upload and updates or forgets the reference. */
export async function recoverUpload(owner: string): Promise<Recovery> {
  const saved = savedUpload(owner);
  if (!saved) return { state: "none" };
  let up: Upload;
  try {
    up = await unwrap(api.GET("/v1/uploads/{id}", { params: { path: { id: saved.id } } }));
  } catch (e) {
    if (e instanceof ApiError && e.status === 404) {
      forgetSavedUpload(owner);
      return { state: "none" };
    }
    throw e; // offline or server error: keep the reference for the next try
  }
  switch (up.status) {
    case "committed": {
      const jobId = up.job_id ?? saved.jobId;
      if (!jobId) return { state: "none" };
      saveUpload(owner, { ...saved, jobId, committing: false });
      return { state: "backing-up", upload: up, jobId };
    }
    case "done":
      forgetSavedUpload(owner);
      return { state: "done", jobId: up.job_id ?? saved.jobId };
    case "open": {
      let failedJob: Job | undefined;
      if (saved.jobId) {
        try {
          failedJob = await unwrap(api.GET("/v1/jobs/{id}", { params: { path: { id: saved.jobId } } }));
        } catch {
          /* the reason is optional */
        }
      }
      const complete = (up.files ?? []).filter((f) => f.status === "complete").length;
      return { state: "open", upload: up, complete, retry: !!saved.jobId || !!saved.committing, failedJob };
    }
    default: // aborted or expired
      forgetSavedUpload(owner);
      return { state: "none" };
  }
}

// ---------------------------------------------------------------------------
// "Check what is missing" (plain storage): a plan tied to one choice.

export interface Choice {
  device: string;
  mode: StorageMode;
  items: readonly Item[];
}

/** Identifies a choice: destination, mode and the exact selection. */
export function choiceKey(c: Choice): string {
  return JSON.stringify([destination(c.device), c.mode, c.items.map((i) => [i.path, i.file.size, i.file.lastModified])]);
}

export interface PlanSummary {
  new: number;
  changed: number;
  unchanged: number;
  bytes_to_send: number;
}

export interface Plan {
  key: string;
  unchanged: ReadonlySet<string>;
  summary: PlanSummary;
}

/**
 * Asks the server which files plain storage already has, and remembers the answer
 * for the choice it was asked for. A plan applies only while destination, mode
 * and selection stay the same; an answer is kept only if it is the latest request
 * and the choice did not change while it was on its way.
 */
export class Planner {
  private seq = 0;
  private inflight: Promise<void> | null = null;
  private plan: Plan | null = null;

  constructor(
    private current: () => Choice,
    private onChange: () => void = () => {},
  ) {}

  get checking(): boolean {
    return this.inflight !== null;
  }

  /** Returns the plan, or null when the answer no longer applies. */
  async check(): Promise<Plan | null> {
    const choice = this.current();
    const key = choiceKey(choice);
    const mine = ++this.seq;
    const request = unwrap(
      api.POST("/v1/library/{device}/plan", {
        params: { path: { device: destination(choice.device) } },
        body: {
          files: choice.items.map((i) => ({
            path: i.path,
            size: i.file.size,
            modified_at: new Date(i.file.lastModified).toISOString(),
          })),
        },
      }),
    );
    const settled = request.then(
      () => {},
      () => {},
    );
    this.inflight = settled;
    this.onChange();
    try {
      const res = await request;
      if (mine !== this.seq || choiceKey(this.current()) !== key) return null;
      this.plan = {
        key,
        unchanged: new Set(res.files.filter((f) => f.action === "unchanged").map((f) => f.path)),
        summary: res.summary,
      };
      return this.plan;
    } catch (e) {
      if (mine !== this.seq || choiceKey(this.current()) !== key) return null;
      throw e;
    } finally {
      if (this.inflight === settled) this.inflight = null;
      this.onChange();
    }
  }

  /** The plan for the current choice, or null if there is none or it is outdated. */
  valid(): Plan | null {
    const p = this.plan;
    const c = this.current();
    return p && c.mode === "plain" && p.key === choiceKey(c) ? p : null;
  }

  /**
   * The paths to skip for the current choice. Waits for a check in flight, so the
   * queue is built from one decision: the answer if it still applies, else none.
   */
  async skipSet(): Promise<ReadonlySet<string>> {
    while (this.inflight) await this.inflight;
    return this.valid()?.unchanged ?? new Set<string>();
  }
}

/** Follows a job with Server-Sent Events until it ends. */
export function followJob(id: string, onUpdate: (j: Job) => void): () => void {
  const es = new EventSource(`/v1/jobs/${id}/events`);
  es.addEventListener("job", (e) => {
    const job = JSON.parse((e as MessageEvent).data) as Job;
    onUpdate(job);
    if (!["queued", "running", "canceling"].includes(job.status)) es.close();
  });
  return () => es.close();
}
