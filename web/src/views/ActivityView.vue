<script setup lang="ts">
import { computed, shallowRef } from "vue";
import { api, unwrap, errorText, type Job } from "../api/client";
import { useJobs } from "../lib/jobs";
import { overview } from "../lib/overview";
import { activeStatuses, bytes, kindLabel, logTime, statusLabel } from "../lib/format";
import ActiveJobCard from "../components/ActiveJobCard.vue";
import Icon from "../components/Icon.vue";

type Tone = "ok" | "warn" | "error" | "live" | "muted";
type Filter = "all" | "done" | "running" | "warn";

const { jobs, hasOlder, active, speed, cancel, refresh, loadOlder, error } = useJobs({ limit: 50 });
const filter = shallowRef<Filter>("all");
const msg = shallowRef("");
const opError = shallowRef("");

const filters: { id: Filter; label: string }[] = [
  { id: "all", label: "Tutti" },
  { id: "done", label: "Completati" },
  { id: "running", label: "In corso" },
  { id: "warn", label: "Avvisi" },
];

function toneOf(j: Job): Tone {
  if (j.status === "succeeded") return "ok";
  if (j.status === "succeeded_with_exclusions") return "warn";
  if (["failed", "canceled", "interrupted"].includes(j.status)) return "error";
  return activeStatuses.includes(j.status) ? "live" : "muted";
}

function describe(j: Job, r: Record<string, any>, dry: boolean): string {
  const what = j.kind === "upload_backup" ? (dry ? "Simulazione di backup" : "Backup") : kindLabel[j.kind] ?? j.kind;
  if (r.files_new !== undefined) return `${what}: ${r.files_new} nuovi, ${r.files_changed} modificati, ${r.files_unmodified} invariati`;
  if (r.checked !== undefined) return `${what}: ${r.ok} file su ${r.checked} integri`;
  if (r.files !== undefined) return `${what} cifrato: ${r.files} file`;
  return activeStatuses.includes(j.status) ? `${what} in corso` : what;
}

// One row per job, with everything the table shows already derived.
const rows = computed(() =>
  jobs.value.map((j) => {
    const r = (j.result ?? {}) as Record<string, any>;
    const p = (j.params ?? {}) as Record<string, any>;
    const dry = !!p.dry_run;
    const size: number = r.bytes ?? r.bytes_total ?? j.progress?.bytes_total ?? 0;
    return {
      id: j.id,
      time: logTime(j.created_at),
      source: (p.device as string | undefined) ?? "Server",
      fromDevice: !!p.device,
      text: describe(j, r, dry),
      dry,
      error: j.error,
      exclusions: (r.exclusions ?? []) as { item: string; reason: string }[],
      size,
      sizeText: size ? bytes(size) : "—",
      tone: toneOf(j),
      status: statusLabel[j.status] ?? j.status,
    };
  }),
);

const shown = computed(() =>
  rows.value.filter((r) =>
    filter.value === "done" ? r.tone === "ok"
    : filter.value === "running" ? r.tone === "live"
    : filter.value === "warn" ? r.tone === "warn" || r.tone === "error"
    : true,
  ),
);

const summary = computed(() => {
  const c = { ok: 0, warn: 0, error: 0, processed: 0 };
  for (const r of rows.value) {
    if (r.tone === "ok") c.ok++;
    if (r.tone === "warn") c.warn++;
    if (r.tone === "error") c.error++;
    if (!r.dry) c.processed += r.size;
  }
  return c;
});

const emptyText = computed(() => (filter.value === "all" ? "Nessuna attività ancora." : "Nessuna attività con questo filtro."));
const hasPlain = computed(() => (overview.devices ?? []).some((d) => d.plain_files > 0));
const hasEncrypted = computed(() => (overview.devices ?? []).some((d) => d.snapshots > 0));

async function start(kind: "library_verify" | "repo_maintenance", params?: Record<string, unknown>) {
  await unwrap(api.POST("/v1/jobs", { body: { kind, params } }));
}

async function run(action: () => Promise<string>) {
  opError.value = msg.value = "";
  try {
    msg.value = await action();
    await refresh();
  } catch (e) {
    opError.value = errorText(e);
  }
}

const verifyAll = () =>
  run(async () => {
    if (hasPlain.value) await start("library_verify");
    if (hasEncrypted.value) await start("repo_maintenance", { prune: false, read_data_percent: 5 });
    return hasPlain.value || hasEncrypted.value ? "Verifica avviata." : "Non c'è ancora niente da verificare.";
  });

const freeSpace = () =>
  run(async () => {
    await start("repo_maintenance", { prune: true, read_data_percent: 5 });
    return "Pulizia avviata: libera lo spazio dei backup cifrati eliminati.";
  });
</script>

<template>
  <header class="page-head">
    <div>
      <h1>Avanzamento Backup e Log Attività</h1>
      <p>Il trasferimento in corso e il registro di tutti i lavori del server.</p>
    </div>
    <div class="page-actions">
      <button v-if="hasEncrypted" class="secondary" @click="freeSpace"><Icon name="box" :size="18" />Libera spazio</button>
      <button @click="verifyAll"><Icon name="shield" :size="20" />Verifica tutto</button>
    </div>
  </header>

  <div class="stack">
    <p v-if="msg" class="ok">{{ msg }}</p>
    <p v-if="opError || error" class="error">{{ opError || error }}</p>
    <ActiveJobCard :job="active" :speed="speed" detailed @cancel="cancel" />

    <section>
      <div class="section-title"><h2>Riepilogo</h2><span>ultimi {{ rows.length }} lavori</span></div>
      <div class="cat-grid">
        <div class="stat-card"><div class="top"><span class="title-md">Completati</span><Icon name="checkCircle" :size="18" class="accent" /></div><span class="metric">{{ summary.ok }}</span></div>
        <div class="stat-card"><div class="top"><span class="title-md">Con esclusioni</span><Icon name="alert" :size="18" class="warn" /></div><span class="metric">{{ summary.warn }}</span></div>
        <div class="stat-card"><div class="top"><span class="title-md">Non riusciti</span><Icon name="x" :size="18" class="error" /></div><span class="metric">{{ summary.error }}</span></div>
        <div class="stat-card"><div class="top"><span class="title-md">Dati elaborati</span><Icon name="upload" :size="18" class="accent" /></div><span class="metric">{{ bytes(summary.processed) }}</span></div>
      </div>
    </section>

    <section class="panel">
      <div class="panel-head">
        <div>
          <h2>Registro Attività in Tempo Reale</h2>
          <p>Backup, simulazioni, verifiche e pulizie, dal più recente.</p>
        </div>
        <div class="tabs" role="group" aria-label="Filtra il registro">
          <button v-for="f in filters" :key="f.id" :class="{ on: filter === f.id }" :aria-pressed="filter === f.id" @click="filter = f.id">{{ f.label }}</button>
        </div>
      </div>
      <div class="table-wrap">
        <table class="data">
          <thead>
            <tr><th>Ora</th><th>Origine</th><th>Attività</th><th class="right">Dimensione</th><th class="right">Stato</th></tr>
          </thead>
          <tbody>
            <tr v-for="r in shown" :key="r.id" :class="{ live: r.tone === 'live' }">
              <td class="mono-md">{{ r.time }}</td>
              <td><span class="badge" :class="{ muted: !r.fromDevice }">{{ r.source }}</span></td>
              <td>
                {{ r.text }}
                <span v-if="r.dry" class="badge muted">nulla salvato</span>
                <p v-if="r.error" class="error body-sm">{{ r.error }}</p>
                <details v-if="r.exclusions.length" class="exclusions">
                  <summary>{{ r.exclusions.length }} elementi non inclusi</summary>
                  <ul class="plain">
                    <li v-for="x in r.exclusions" :key="x.item"><span class="code">{{ x.item }}</span><br /><span class="muted">{{ x.reason }}</span></li>
                  </ul>
                </details>
              </td>
              <td class="right mono-md">{{ r.sizeText }}</td>
              <td class="right"><span class="badge" :class="r.tone">{{ r.status }}</span></td>
            </tr>
            <tr v-if="!shown.length"><td colspan="5" class="empty">{{ emptyText }}</td></tr>
          </tbody>
        </table>
      </div>
      <div v-if="hasOlder" class="row"><button class="outline" @click="loadOlder">Mostra attività più vecchie</button></div>
    </section>
  </div>
</template>
