<script setup lang="ts">
import { computed } from "vue";
import type { JobLike } from "../lib/jobResult";
import { bytes, duration, kindLabel, phaseLabel, relativeDay, speedText, statusLabel } from "../lib/format";
import type { FileInFlight } from "../lib/phoneRun";
import Icon from "./Icon.vue";

const { job, last = null, speed, detailed = false, files } = defineProps<{
  job: JobLike | null;
  last?: JobLike | null;
  speed: number;
  detailed?: boolean;
  /** The files being copied now, when the copy runs in this browser. */
  files?: readonly FileInFlight[];
}>();
defineEmits<{ cancel: [job: JobLike] }>();

const p = computed(() => job?.progress ?? {});
const params = computed(() => (job?.params ?? {}) as Record<string, any>);
const dry = computed(() => !!params.value.dry_run);
const pct = computed(() => {
  const v = p.value;
  if (v.bytes_total) return Math.min(100, Math.floor(((v.bytes_done ?? 0) / v.bytes_total) * 100));
  if (v.total) return Math.min(100, Math.floor(((v.done ?? 0) / v.total) * 100));
  return 0;
});
/** What is being copied right now: from the browser, or as the server reports it. */
const inFlight = computed<FileInFlight[]>(() => {
  const list = files ?? (p.value.current ?? []).map((path) => ({ path }));
  return list.slice(0, 3).map((f) => ({ ...f }));
});
const splitPath = (path: string) => {
  const i = path.lastIndexOf("/");
  return { name: path.slice(i + 1), dir: i < 0 ? "" : path.slice(0, i) };
};
const title = computed(() => {
  const j = job!;
  const what = j.kind === "upload_backup" ? (dry.value ? "Simulazione in corso" : "Backup in corso") : kindLabel[j.kind] ?? j.kind;
  return params.value.device ? `${what} · ${params.value.device}` : what;
});
const eta = computed(() => {
  const v = p.value;
  if (!speed || !v.bytes_total) return "";
  return duration((v.bytes_total - (v.bytes_done ?? 0)) / speed);
});

// Steps of a backup, from the phase the server reports.
const steps = computed(() => {
  if (job?.kind !== "upload_backup") return [];
  const phase = p.value.phase ?? "";
  const at = phase === "receiving" ? 0 : job.status === "queued" ? 1 : phase === "done" ? 3 : ["storing", "backing up"].includes(phase) ? 2 : 1;
  const names = ["1. File ricevuti", "2. Preparazione", dry.value ? "3. Confronto" : "3. Salvataggio", "4. Conclusione"];
  return names.map((label, i) => ({
    label,
    state: i < at ? "done" : i === at ? "current" : "todo",
    detail: i < at ? "Completato" : i === at ? (job!.status === "queued" ? "In coda" : `In corso · ${pct.value}%`) : "In attesa",
  }));
});

const lastLine = computed(() => {
  const j = last;
  if (!j) return "Non è ancora stato fatto nessun backup.";
  const dev = (j.params as Record<string, any>)?.device;
  return `Ultimo lavoro: ${kindLabel[j.kind] ?? j.kind}${dev ? " · " + dev : ""} · ${relativeDay(j.updated_at)} · ${statusLabel[j.status] ?? j.status}`;
});
</script>

<template>
  <article class="panel hero-card" aria-live="polite">
    <template v-if="job">
      <div class="hero-top">
        <div class="hero-id">
          <span class="tile"><Icon name="sync" :size="26" class="spin" /></span>
          <div>
            <div class="line">
              <h2 class="title-lg">{{ title }}</h2>
              <span class="badge live" role="status"><span class="dot" />{{ statusLabel[job.status] ?? job.status }}</span>
              <span v-if="dry" class="badge muted">Simulazione: non salva niente</span>
            </div>
            <p class="hero-sub">
              {{ phaseLabel[p.phase ?? ""] ?? p.phase ?? "In attesa di partire" }}<template v-if="p.message"> · <span class="mono">{{ p.message }}</span></template>
            </p>
          </div>
        </div>
        <button v-if="job.status !== 'canceling'" class="secondary small" @click="$emit('cancel', job)"><Icon name="stop" :size="16" />Annulla</button>
      </div>
      <div class="hero-stats">
        <div class="stats-left">
          <span class="big-pct">{{ pct }}%</span>
          <span v-if="p.bytes_total" class="mono-md muted">{{ bytes(p.bytes_done ?? 0) }} / {{ bytes(p.bytes_total) }}</span>
        </div>
        <div class="stats-right">
          <span v-if="speed" class="mono-md accent" title="Velocità di copia">{{ speedText(speed) }}</span>
          <span v-if="eta">{{ eta }}</span>
        </div>
      </div>
      <div class="bar" role="progressbar" aria-label="Avanzamento" aria-valuemin="0" aria-valuemax="100" :aria-valuenow="pct">
        <span :style="{ width: pct + '%' }" />
      </div>
      <ul v-if="inFlight.length" class="in-flight" aria-label="File in corso">
        <li v-for="f in inFlight" :key="f.path">
          <Icon name="sync" :size="14" class="spin" />
          <span class="f-name" :title="f.path">{{ splitPath(f.path).name }}</span>
          <span v-if="splitPath(f.path).dir" class="f-dir" :title="f.path">{{ splitPath(f.path).dir }}</span>
          <span v-if="f.size" class="f-size mono">{{ bytes(f.sent ?? 0) }} / {{ bytes(f.size) }}</span>
        </li>
      </ul>
      <div v-if="detailed && p.total" class="kv mono-md"><span>{{ bytes(p.bytes_done ?? 0) }} trasferiti su {{ bytes(p.bytes_total ?? 0) }}</span><span>{{ p.done ?? 0 }} / {{ p.total }} file</span></div>
      <div v-if="steps.length" class="steps">
        <div v-for="s in steps" :key="s.label" class="step" :class="s.state">
          <Icon :name="s.state === 'done' ? 'checkCircle' : s.state === 'current' ? 'sync' : 'clock'" :size="18" class="step-icon" :class="{ spin: s.state === 'current' }" />
          <span><b>{{ s.label }}</b><small v-if="detailed" class="step-detail">{{ s.detail }}</small></span>
        </div>
      </div>
    </template>
    <div v-else class="hero-top">
      <div class="hero-id">
        <span class="tile"><Icon name="checkCircle" :size="26" /></span>
        <div>
          <div class="line">
            <h2 class="title-lg">Nessun backup in corso</h2>
            <span class="badge ok"><span class="dot" />Server pronto</span>
          </div>
          <p class="hero-sub">{{ lastLine }}</p>
        </div>
      </div>
      <RouterLink to="/carica" class="button secondary small"><Icon name="upload" :size="16" />Carica dal telefono</RouterLink>
    </div>
  </article>
</template>

<style scoped>
.hero-card { display: flex; flex-direction: column; gap: var(--gap-md); }
.hero-top { display: flex; flex-wrap: wrap; align-items: center; justify-content: space-between; gap: var(--gap-md); }
.hero-id { display: flex; align-items: center; gap: var(--gap-md); min-width: 0; }
.line { display: flex; flex-wrap: wrap; align-items: center; gap: var(--gap-sm); }
.hero-sub { margin: 2px 0 0; font-size: 12px; line-height: 18px; color: var(--on-surface-variant); overflow-wrap: anywhere; }
.hero-stats { display: flex; flex-wrap: wrap; align-items: flex-end; justify-content: space-between; gap: var(--gap-sm); }
.stats-left { display: flex; align-items: baseline; gap: var(--gap-sm); }
.stats-right { display: flex; align-items: baseline; gap: var(--gap-md); font-size: 12px; color: var(--on-surface-variant); }
.in-flight { list-style: none; margin: 0; padding: 0; display: flex; flex-direction: column; gap: 2px; font-size: 12px; line-height: 18px; }
.in-flight li { display: flex; align-items: center; gap: 6px; min-width: 0; color: var(--on-surface-variant); }
.in-flight :deep(svg) { flex: none; color: var(--primary); }
.f-name { color: var(--on-surface); font-weight: 600; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; flex: 0 1 auto; min-width: 0; }
.f-dir { white-space: nowrap; overflow: hidden; text-overflow: ellipsis; direction: rtl; text-align: left; flex: 1 1 0; min-width: 0; }
.f-size { flex: none; margin-left: auto; }
.steps { display: grid; gap: var(--gap-sm); grid-template-columns: repeat(2, minmax(0, 1fr)); }
@media (min-width: 900px) { .steps { grid-template-columns: repeat(4, minmax(0, 1fr)); } }
.step {
  display: flex; align-items: center; gap: var(--gap-sm); padding: 0.6rem 0.75rem; border-radius: var(--r-md);
  background: var(--surface-low); font-size: 12px; line-height: 18px; color: var(--on-surface); border: 1px solid transparent;
}
.step.current { background: var(--secondary-container); border-color: var(--primary-container); color: var(--on-secondary-container); }
.step.todo { color: var(--on-surface-variant); }
.step-icon { flex: none; color: var(--primary); }
.step.todo .step-icon { color: var(--on-surface-variant); }
.step-detail { display: block; font-family: var(--font-mono); font-size: 11px; line-height: 16px; color: var(--on-surface-variant); }
.spin { animation: spin 2.4s linear infinite; }
@keyframes spin { to { transform: rotate(360deg); } }
</style>
