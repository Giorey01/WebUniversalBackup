// Upload engine: declares files, sends them in chunks and resumes after network
// errors or a page reload, using what the server says it already has.
import { api, unwrap, ApiError, type Upload, type UploadFile, type Job, type StorageMode } from "../api/client";

const CHUNK = 8 << 20; // 8 MiB: small enough to lose little on a dropped mobile connection
const PARALLEL_FILES = 3;
const MAX_RETRIES = 8;
const SAVED = "wub.openUpload";

export type ItemState = "waiting" | "sending" | "done" | "rejected" | "error" | "unchanged";

export interface Item {
  file: File;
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

export function savedUpload(): { id: string; device: string; mode?: StorageMode } | null {
  try {
    return JSON.parse(localStorage.getItem(SAVED) ?? "null");
  } catch {
    return null;
  }
}

export function forgetSavedUpload() {
  localStorage.removeItem(SAVED);
}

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

export class Uploader {
  upload: Upload | null = null;
  private abort = new AbortController();

  constructor(
    public items: Item[],
    private onChange: () => void,
  ) {}

  stop() {
    this.abort.abort();
  }

  /** Opens a new upload, or reuses the saved one if it is still open. */
  async open(device: string, mode: StorageMode): Promise<void> {
    const saved = savedUpload();
    if (saved && saved.device === device && (saved.mode ?? "encrypted") === mode) {
      try {
        const up = await unwrap(api.GET("/v1/uploads/{id}", { params: { path: { id: saved.id } } }));
        if (up.status === "open") {
          this.upload = up;
          return;
        }
      } catch {
        /* expired or gone: open a new one */
      }
      forgetSavedUpload();
    }
    this.upload = await unwrap(api.POST("/v1/uploads", { body: { device_name: device, mode } }));
    localStorage.setItem(SAVED, JSON.stringify({ id: this.upload.id, device, mode }));
  }

  /** Declares and sends every item; files the server already has are skipped. */
  async run(): Promise<void> {
    if (!this.upload) throw new Error("open() first");
    const id = this.upload.id;
    const current = await unwrap(api.GET("/v1/uploads/{id}", { params: { path: { id } } }));
    const known = new Map((current.files ?? []).map((f) => [f.path, f]));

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
    let f = known;
    if (f && f.size !== item.file.size) {
      throw new Error("un file diverso con lo stesso percorso è già stato caricato");
    }
    if (!f) {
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

    let offset = f.received;
    let failures = 0;
    while (offset < item.file.size) {
      const end = Math.min(offset + CHUNK, item.file.size);
      const url = `/v1/uploads/${uploadID}/files/${f.id}?offset=${offset}`;
      try {
        const res = await putChunk(url, item.file.slice(offset, end), (n) => {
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
          offset = up.files?.find((x) => x.id === f!.id)?.received ?? offset;
          continue;
        }
        if (e instanceof ApiError && e.status < 500 && e.status !== 408 && e.status !== 429) throw e;
        if (++failures > MAX_RETRIES) throw new Error("connessione instabile: riprova più tardi, il caricamento riprenderà da qui");
        await sleep(Math.min(30_000, 1000 * 2 ** failures));
        const up = await unwrap(api.GET("/v1/uploads/{id}", { params: { path: { id: uploadID } } }));
        offset = up.files?.find((x) => x.id === f!.id)?.received ?? offset;
      }
      item.sent = offset;
    }
    item.state = "done";
  }

  /** Starts the backup job; a dry run only reports and keeps the upload open. */
  async commit(dryRun = false): Promise<Job> {
    const job = await unwrap(
      api.POST("/v1/uploads/{id}/commit", { params: { path: { id: this.upload!.id } }, body: { dry_run: dryRun } }),
    );
    if (!dryRun) forgetSavedUpload();
    return job;
  }
}

/**
 * Asks the server which items plain storage already has (same size and time),
 * without sending them, and marks those as unchanged. Returns the summary.
 */
export async function planPlain(device: string, items: Item[]) {
  const res = await unwrap(
    api.POST("/v1/library/{device}/plan", {
      params: { path: { device } },
      body: {
        files: items.map((i) => ({
          path: i.path,
          size: i.file.size,
          modified_at: new Date(i.file.lastModified).toISOString(),
        })),
      },
    }),
  );
  const action = new Map(res.files.map((f) => [f.path, f.action]));
  for (const i of items) {
    if (action.get(i.path) === "unchanged") i.state = "unchanged";
    else if (i.state === "unchanged") i.state = "waiting";
  }
  return res.summary;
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
