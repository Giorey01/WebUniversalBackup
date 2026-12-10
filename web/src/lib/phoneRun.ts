// A phone copying from this browser has no server job until its files arrive:
// the pages that show the running backup show it as one, with the files being
// copied right now.
import { computed } from "vue";
import type { JobLike } from "./jobResult";
import { backup, stop } from "./phoneBackupSession";

export const PHONE_RUN = "phone-in-browser";

/** A file on its way, with how much of it is copied. */
export interface FileInFlight {
  path: string;
  sent?: number;
  size?: number;
}

export const phoneRun = computed<JobLike | null>(() => {
  if (backup.phase.value !== "sending") return null;
  const p = backup.progress.value;
  const now = new Date().toISOString();
  return {
    id: PHONE_RUN,
    kind: "upload_backup",
    status: "running",
    params: { device: backup.device.value?.name ?? "" },
    progress: { phase: "receiving", bytes_done: p.sent, bytes_total: p.total, done: p.done, total: p.files, unit: "files" },
    created_at: now,
    updated_at: now,
  };
});

/** The files the browser is copying now. */
export const phoneFiles = computed<FileInFlight[]>(() =>
  backup.items.value.filter((i) => i.state === "sending").map((i) => ({ path: i.path, sent: i.sent, size: i.file.size })),
);

/** Cancels a job card's backup: the phone's copy, or the server's job. */
export function cancelRun(j: JobLike, cancelJob: (j: JobLike) => unknown) {
  if (j.id === PHONE_RUN) stop();
  else cancelJob(j);
}
