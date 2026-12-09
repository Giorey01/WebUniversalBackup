// An in-memory stand-in for the HTTP API, reached through fetch (openapi-fetch),
// XMLHttpRequest (chunk uploads) and EventSource (job events). Tests add or
// replace handlers per route; uploads and jobs behave like the Go server.
type Json = any;
export interface Req {
  method: string;
  path: string;
  query: URLSearchParams;
  body: Json;
  raw: string;
}
export interface Res {
  status: number;
  body?: Json;
}
type Handler = (req: Req, params: Record<string, string>) => Res | Promise<Res>;

interface Route {
  method: string;
  pattern: RegExp;
  names: string[];
  handler: Handler;
}

export interface FakeFile {
  id: string;
  path: string;
  size: number;
  received: number;
  modified_at?: string;
  status: "pending" | "complete" | "rejected";
  content: string;
}
export interface FakeUpload {
  id: string;
  status: "open" | "committed" | "done" | "aborted" | "expired";
  device_name: string;
  mode: "plain" | "encrypted";
  job_id?: string;
  files: FakeFile[];
}
export interface FakeJob {
  id: string;
  kind: string;
  status: string;
  params: Json;
  progress: Json;
  result?: Json;
  error?: string;
  created_at: string;
  updated_at: string;
}

const now = "2026-12-09T10:00:00Z";
const err = (status: number, code: string, message = code): Res => ({ status, body: { error: { code, message } } });

export class FakeApi {
  routes: Route[] = [];
  calls: { method: string; path: string; body: Json }[] = [];
  uploads = new Map<string, FakeUpload>();
  jobs = new Map<string, FakeJob>();
  private n = 0;

  constructor() {
    this.uploadRoutes();
  }

  on(method: string, path: string, handler: Handler) {
    const names: string[] = [];
    const pattern = new RegExp(
      "^" + path.replace(/[.*+?^$()|[\]\\]/g, "\\$&").replace(/\{(\w+)\}/g, (_, n) => (names.push(n), "([^/]+)")) + "$",
    );
    this.routes.unshift({ method, pattern, names, handler }); // later handlers win
  }

  async handle(method: string, url: string, raw: string): Promise<Res> {
    const u = new URL(url, "http://wub.test");
    let body: Json = undefined;
    try {
      body = raw ? JSON.parse(raw) : undefined;
    } catch {
      body = undefined;
    }
    this.calls.push({ method, path: u.pathname + u.search, body: body ?? raw });
    for (const r of this.routes) {
      const m = r.method === method && r.pattern.exec(u.pathname);
      if (!m) continue;
      const params = Object.fromEntries(r.names.map((n, i) => [n, decodeURIComponent(m[i + 1])]));
      return r.handler({ method, path: u.pathname, query: u.searchParams, body, raw }, params);
    }
    return err(404, "not_found", `no fake for ${method} ${u.pathname}`);
  }

  id(prefix: string) {
    return `${prefix}${++this.n}`;
  }

  /** Requests whose path starts with prefix (and method, if given). */
  callsTo(prefix: string, method?: string) {
    return this.calls.filter((c) => c.path.startsWith(prefix) && (!method || c.method === method));
  }

  addUpload(u: Partial<FakeUpload> & { files?: FakeFile[] }): FakeUpload {
    const up: FakeUpload = { id: this.id("up"), status: "open", device_name: "A", mode: "plain", files: [], ...u };
    this.uploads.set(up.id, up);
    return up;
  }

  /** Ends a backup job like the server: failure reopens the upload, success closes it. */
  finishJob(id: string, ok: boolean, error = "the disk is full") {
    const j = this.jobs.get(id)!;
    const up = [...this.uploads.values()].find((u) => u.job_id === id);
    if (ok) {
      j.status = "succeeded";
      j.result = { mode: up?.mode, device: up?.device_name, files_new: up?.files.length ?? 0, files_changed: 0, files_unmodified: 0 };
      if (up) up.status = "done";
    } else {
      j.status = "failed";
      j.error = error;
      if (up) {
        up.status = "open";
        up.job_id = undefined;
      }
    }
    for (const es of FakeEventSource.open) if (es.url === `/v1/jobs/${id}/events`) es.emit("job", j);
  }

  private uploadJSON(u: FakeUpload, withFiles = true) {
    const { files, ...rest } = u;
    const out: Json = { ...rest, created_at: now, expires_at: "2026-12-16T10:00:00Z" };
    if (withFiles) out.files = files.map(({ content: _c, ...f }) => f);
    return out;
  }

  private uploadRoutes() {
    this.on("POST", "/v1/uploads", (req) => {
      const up = this.addUpload({ device_name: req.body.device_name, mode: req.body.mode });
      return { status: 201, body: this.uploadJSON(up, false) };
    });
    this.on("GET", "/v1/uploads/{id}", (_r, p) => {
      const up = this.uploads.get(p.id);
      return up ? { status: 200, body: this.uploadJSON(up) } : err(404, "not_found");
    });
    this.on("POST", "/v1/uploads/{id}/files", (req, p) => {
      const up = this.uploads.get(p.id);
      if (!up) return err(404, "not_found");
      if (up.status !== "open") return err(409, "upload_closed");
      if (up.files.some((f) => f.path === req.body.path)) return err(409, "path_conflict");
      const f: FakeFile = {
        id: this.id("f"), path: req.body.path, size: req.body.size, received: 0,
        modified_at: req.body.modified_at, status: req.body.size === 0 ? "complete" : "pending", content: "",
      };
      up.files.push(f);
      const { content: _c, ...out } = f;
      return { status: 201, body: out };
    });
    this.on("PUT", "/v1/uploads/{id}/files/{fid}", (req, p) => {
      const up = this.uploads.get(p.id);
      const f = up?.files.find((x) => x.id === p.fid);
      if (!up || !f) return err(404, "not_found");
      if (up.status !== "open") return err(409, "upload_closed");
      if (Number(req.query.get("offset")) !== f.received) return err(409, "offset_mismatch");
      f.content += req.raw;
      f.received += req.raw.length;
      if (f.received >= f.size) f.status = "complete";
      const { content: _c, ...out } = f;
      return { status: 200, body: out };
    });
    this.on("POST", "/v1/uploads/{id}/commit", (req, p) => {
      const up = this.uploads.get(p.id);
      if (!up) return err(404, "not_found");
      const dry = !!req.body?.dry_run;
      if (up.status === "committed" || up.status === "done") {
        if (dry) return err(409, "upload_closed");
        return { status: 202, body: this.jobs.get(up.job_id!) };
      }
      if (up.status !== "open") return err(409, "upload_closed");
      const job: FakeJob = {
        id: this.id("job"), kind: "upload_backup", status: "queued",
        params: { upload_id: up.id, dry_run: dry, device: up.device_name }, progress: {}, created_at: now, updated_at: now,
      };
      this.jobs.set(job.id, job);
      if (!dry) {
        up.status = "committed";
        up.job_id = job.id;
      }
      return { status: 202, body: job };
    });
    this.on("GET", "/v1/jobs/{id}", (_r, p) => {
      const j = this.jobs.get(p.id);
      return j ? { status: 200, body: j } : err(404, "not_found");
    });
  }
}

export let fake = new FakeApi();
export function resetFake() {
  fake = new FakeApi();
  FakeEventSource.open = [];
}

/** A deferred value, to make a response arrive when the test says so. */
export function deferred<T = void>() {
  let resolve!: (v: T) => void;
  const promise = new Promise<T>((r) => (resolve = r));
  return { promise, resolve };
}

// fetch: openapi-fetch builds a Request and passes it here.
export async function fakeFetch(input: RequestInfo | URL, init?: RequestInit): Promise<Response> {
  const req = input instanceof Request ? input : new Request(input, init);
  const raw = req.body ? await req.text() : "";
  const res = await fake.handle(req.method, req.url, raw);
  const body = res.body === undefined || res.status === 204 ? null : JSON.stringify(res.body);
  return new Response(body, { status: res.status, headers: body ? { "Content-Type": "application/json" } : {} });
}

export class FakeXHR {
  status = 0;
  statusText = "";
  responseText = "";
  upload: { onprogress: ((e: { loaded: number }) => void) | null } = { onprogress: null };
  onload: (() => void) | null = null;
  onerror: (() => void) | null = null;
  ontimeout: (() => void) | null = null;
  onabort: (() => void) | null = null;
  private method = "GET";
  private url = "";
  open(method: string, url: string) {
    this.method = method;
    this.url = url;
  }
  setRequestHeader() {}
  abort() {
    this.onabort?.();
  }
  async send(body: Blob) {
    const raw = body ? await body.text() : "";
    const res = await fake.handle(this.method, this.url, raw);
    this.status = res.status;
    this.responseText = res.body === undefined ? "" : JSON.stringify(res.body);
    this.upload.onprogress?.({ loaded: raw.length });
    this.onload?.();
  }
}

export class FakeEventSource {
  static open: FakeEventSource[] = [];
  private listeners = new Map<string, ((e: MessageEvent) => void)[]>();
  closed = false;
  constructor(public url: string) {
    FakeEventSource.open.push(this);
  }
  addEventListener(type: string, fn: (e: MessageEvent) => void) {
    this.listeners.set(type, [...(this.listeners.get(type) ?? []), fn]);
  }
  emit(type: string, data: unknown) {
    if (this.closed) return;
    for (const fn of this.listeners.get(type) ?? []) fn(new MessageEvent(type, { data: JSON.stringify(data) }));
  }
  close() {
    this.closed = true;
  }
}
