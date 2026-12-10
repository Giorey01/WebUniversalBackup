// Reads a job's result according to its kind. The server documents one shape per
// kind (api/openapi.yaml: UploadBackupResult, LibraryVerifyResult,
// RepoMaintenanceResult, DiagnosticsResult); every field is checked here because
// jobs that ran on older versions may lack some, and a field with the same name
// can mean different things in different kinds (`checked` is a count for
// library_verify and a yes/no for repo_maintenance).
import type { DeepReadonly } from "vue";
import type { components } from "../api/schema";
import type { Job } from "../api/client";
import { bytes, kindLabel } from "./format";

type S = components["schemas"];
export type JobLike = Job | DeepReadonly<Job>;
export type Exclusion = S["Exclusion"];

const num = (v: unknown): number | undefined => (typeof v === "number" && Number.isFinite(v) ? v : undefined);
const bool = (v: unknown): boolean | undefined => (typeof v === "boolean" ? v : undefined);
const str = (v: unknown): string | undefined => (typeof v === "string" ? v : undefined);

function fields(job: JobLike): Record<string, unknown> {
  const r = job.result;
  return r && typeof r === "object" ? (r as Record<string, unknown>) : {};
}

/** Whether the job only simulated (nothing saved). */
export function isDryRun(job: JobLike): boolean {
  const p = job.params as Record<string, unknown> | undefined;
  return bool(fields(job).dry_run) === true || p?.dry_run === true;
}

/** What the job left out; malformed entries are dropped. */
export function exclusionsOf(job: JobLike): Exclusion[] {
  const list = fields(job).exclusions;
  if (!Array.isArray(list)) return [];
  return list.flatMap((x) => {
    const item = str((x as Record<string, unknown> | null)?.item);
    const reason = str((x as Record<string, unknown> | null)?.reason);
    return item !== undefined ? [{ item, reason: reason ?? "" }] : [];
  });
}

/** Bytes the job handled, from its result or its progress. */
export function jobBytes(job: JobLike): number {
  const r = fields(job);
  if (job.kind === "upload_backup") {
    const b = num(r.bytes) ?? num(r.bytes_stored);
    if (b !== undefined) return b;
  }
  return job.progress?.bytes_total ?? 0;
}

function uploadSummary(r: S["UploadBackupResult"]): string | null {
  const counts: string[] = [];
  const n = num(r.files_new), c = num(r.files_changed), u = num(r.files_unmodified);
  if (n !== undefined) counts.push(`${n} nuovi`);
  if (c !== undefined) counts.push(`${c} modificati`);
  if (u !== undefined) counts.push(`${u} invariati`);
  const files = num(r.files);
  const parts: string[] = [];
  if (counts.length) parts.push(counts.join(", "));
  if (files !== undefined) {
    const size = num(r.bytes);
    parts.push(`${files} file` + (size !== undefined ? `, ${bytes(size)}` : ""));
  }
  const added = num(r.data_added);
  if (added !== undefined) parts.push(`nuovi dati salvati: ${bytes(added)}`);
  if (!parts.length && bool(r.recovered)) parts.push("backup ritrovato già completato dopo un riavvio");
  return parts.length ? parts.join(" · ") : null;
}

function verifySummary(r: S["LibraryVerifyResult"]): string | null {
  const checked = num(r.checked), ok = num(r.ok);
  if (checked !== undefined && ok !== undefined) return `${ok} file su ${checked} integri`;
  if (checked !== undefined) return `${checked} file controllati`;
  if (ok !== undefined) return `${ok} file integri`;
  return null;
}

function maintenanceSummary(r: S["RepoMaintenanceResult"]): string | null {
  const checked = bool(r.checked);
  if (checked === false) return "nessun backup cifrato da verificare";
  const parts: string[] = [];
  if (checked) {
    const pct = num(r.read_data_percent);
    parts.push("repository verificato" + (pct ? `, dati riletti: ${pct}%` : ""));
  }
  if (bool(r.pruned)) parts.push("spazio inutilizzato liberato");
  return parts.length ? parts.join(" · ") : null;
}

function eraseSummary(r: S["DeviceEraseResult"]): string | null {
  const parts: string[] = [];
  const f = num(r.plain_files);
  if (f) parts.push(`${f} file eliminati (${bytes(num(r.plain_bytes) ?? 0)})`);
  const s = num(r.snapshots);
  if (s) parts.push(`${s} backup cifrati eliminati`);
  if (bool(r.forgotten)) parts.push("dispositivo tolto dall'elenco");
  return parts.length ? parts.join(" · ") : "niente da eliminare";
}

function cloudSummary(r: Record<string, unknown>): string | null {
  const n = num(r.files_new), c = num(r.files_changed), u = num(r.files_unmodified);
  if (n === undefined && c === undefined) return null;
  const parts = [`${n ?? 0} nuovi`, `${c ?? 0} modificati`];
  if (u !== undefined) parts.push(`${u} invariati`);
  const b = num(r.bytes_added);
  return parts.join(", ") + (b ? ` · ${bytes(b)} copiati` : "");
}

function diagnosticsSummary(r: S["DiagnosticsResult"]): string | null {
  if (!Array.isArray(r.checks)) return null;
  const ok = r.checks.filter((c) => bool((c as { ok?: unknown } | null)?.ok) === true).length;
  return `${ok} controlli su ${r.checks.length} superati`;
}

/** One line on the outcome of a job, in Italian, or null when the result says nothing readable. */
export function resultSummary(job: JobLike): string | null {
  const r = fields(job);
  switch (job.kind) {
    case "upload_backup":
      return uploadSummary(r as S["UploadBackupResult"]);
    case "library_verify":
      return verifySummary(r as S["LibraryVerifyResult"]);
    case "repo_maintenance":
      return maintenanceSummary(r as S["RepoMaintenanceResult"]);
    case "diagnostics":
      return diagnosticsSummary(r as S["DiagnosticsResult"]);
    case "device_erase":
      return eraseSummary(r as S["DeviceEraseResult"]);
    case "cloud_backup":
      return cloudSummary(r);
    default:
      return null;
  }
}

/** The name of the job, e.g. "Backup" or "Simulazione di backup". */
export function jobTitle(job: JobLike): string {
  if (job.kind === "upload_backup") return isDryRun(job) ? "Simulazione di backup" : "Backup";
  return kindLabel[job.kind] ?? job.kind;
}
