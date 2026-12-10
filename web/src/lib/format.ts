/** A transfer speed, always in MB/s so it reads the same at every size. */
export function speedText(bytesPerSecond: number): string {
  const mb = bytesPerSecond / (1024 * 1024);
  return `${mb >= 10 ? mb.toFixed(0) : mb.toFixed(1)} MB/s`;
}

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
  device_erase: "Eliminazione backup",
  cloud_backup: "Backup cloud",
};

const sameDay = (a: Date, b: Date) => a.toDateString() === b.toDateString();

/** "Oggi, 11:20", "Ieri, 22:15" or "9 dic 2026, 22:15". */
export function relativeDay(iso: string | undefined): string {
  if (!iso) return "";
  const d = new Date(iso);
  const now = new Date();
  const time = d.toLocaleTimeString("it-IT", { hour: "2-digit", minute: "2-digit" });
  if (sameDay(d, now)) return `Oggi, ${time}`;
  const y = new Date(now);
  y.setDate(now.getDate() - 1);
  if (sameDay(d, y)) return `Ieri, ${time}`;
  return d.toLocaleString("it-IT", { day: "numeric", month: "short", year: "numeric", hour: "2-digit", minute: "2-digit" });
}

/** "13:02:41" today, "9 dic 13:02" otherwise. */
export function logTime(iso: string): string {
  const d = new Date(iso);
  if (sameDay(d, new Date())) return d.toLocaleTimeString("it-IT");
  return d.toLocaleString("it-IT", { day: "numeric", month: "short", hour: "2-digit", minute: "2-digit" });
}

export function shortDate(iso: string): string {
  return new Date(iso).toLocaleDateString("it-IT", { day: "2-digit", month: "short", year: "numeric" });
}

export function duration(seconds: number): string {
  if (!isFinite(seconds) || seconds <= 0) return "";
  if (seconds < 60) return `~${Math.ceil(seconds)} s rimanenti`;
  const m = Math.floor(seconds / 60);
  if (m < 60) return `~${m} min ${Math.round(seconds % 60)} s rimanenti`;
  return `~${Math.floor(m / 60)} h ${m % 60} min rimanenti`;
}

export const categoryLabel: Record<string, string> = {
  media: "Foto e video",
  chats: "Chat",
  documents: "Documenti",
  other: "Altro",
};

export const categoryIcon: Record<string, "image" | "chat" | "doc" | "box"> = {
  media: "image",
  chats: "chat",
  documents: "doc",
  other: "box",
};

export const platformLabel: Record<string, string> = {
  android: "Android",
  ios: "iOS",
  ipados: "iPadOS",
  browser: "Browser",
  unknown: "",
};

export const phaseLabel: Record<string, string> = {
  receiving: "Copia dei file dal telefono",
  "opening repository": "Apertura dell'archivio cifrato",
  "backing up": "Salvataggio cifrato dei file",
  storing: "Copia dei file nella cartella del dispositivo",
  comparing: "Confronto con la copia esistente",
  verifying: "Controllo dei checksum",
  pruning: "Pulizia dei dati non più usati",
  checking: "Verifica dell'archivio",
  done: "Conclusione",
  copying: "Copia dal cloud",
  recording: "Registrazione dei file copiati",
  deleting_plain: "Eliminazione della copia semplice",
  deleting_encrypted: "Eliminazione dei backup cifrati",
  forgetting_device: "Rimozione del dispositivo",
};

export const activeStatuses = ["queued", "running", "canceling"];
