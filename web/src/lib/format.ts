export function bytes(n: number): string {
  if (n < 1024) return `${n} B`;
  const units = ["KB", "MB", "GB", "TB"];
  let v = n / 1024;
  let i = 0;
  while (v >= 1024 && i < units.length - 1) {
    v /= 1024;
    i++;
  }
  return `${v.toFixed(v < 10 ? 1 : 0)} ${units[i]}`;
}

export function dateTime(iso: string | undefined): string {
  if (!iso) return "";
  return new Date(iso).toLocaleString("it-IT", { dateStyle: "medium", timeStyle: "short" });
}

export const statusLabel: Record<string, string> = {
  queued: "In coda",
  running: "In corso",
  canceling: "Annullamento…",
  succeeded: "Completato",
  succeeded_with_exclusions: "Completato con esclusioni",
  failed: "Fallito",
  canceled: "Annullato",
  interrupted: "Interrotto",
};

export const kindLabel: Record<string, string> = {
  upload_backup: "Backup dal browser",
  repo_maintenance: "Manutenzione",
  diagnostics: "Diagnostica",
  library_verify: "Verifica delle copie",
};
