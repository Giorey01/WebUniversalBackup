<script setup lang="ts">
import { computed, shallowRef, watch } from "vue";
import { api, ApiError, unwrap } from "../api/client";
import { bytes, logTime, relativeDay } from "../lib/format";
import type { LastRun } from "../lib/lastRun";
import Icon from "./Icon.vue";

// A copy from a phone that did not finish: how far it got, why it stopped, and
// whether the files that arrived are still waiting on the server.
const { run, hint = "" } = defineProps<{ run: LastRun; hint?: string }>();
const emit = defineEmits<{ resume: []; dismiss: [] }>();

/** What the server holds of the copy: null while unknown (or for a folder copy). */
const onServer = shallowRef<{ open: boolean; files: number; bytes: number } | null>(null);

watch(
  () => run.uploadId,
  async (id) => {
    onServer.value = null;
    if (run.destination !== "server" || !id) return;
    try {
      const up = await unwrap(api.GET("/v1/uploads/{id}", { params: { path: { id } } }));
      if (up.status === "done") {
        emit("dismiss"); // saved after all (e.g. from another tab)
        return;
      }
      const files = up.files ?? [];
      onServer.value = {
        open: up.status === "open" || up.status === "committed",
        files: files.filter((f) => f.status === "complete").length,
        bytes: files.reduce((n, f) => n + (f.received ?? 0), 0),
      };
    } catch (e) {
      if (e instanceof ApiError && e.status === 404) onServer.value = { open: false, files: 0, bytes: 0 };
    }
  },
  { immediate: true },
);

const pct = computed(() => (run.bytes ? Math.min(100, Math.floor((run.sentBytes / run.bytes) * 100)) : 0));
const title = computed(() => (run.outcome === "stopped" ? "Backup interrotto da te" : "Backup interrotto"));
const where = computed(() => (run.destination === "folder" ? "nella cartella del PC" : "sul server"));
const splitPath = (path: string) => {
  const i = path.lastIndexOf("/");
  return { name: path.slice(i + 1), dir: i < 0 ? "" : path.slice(0, i) };
};
</script>

<template>
  <article class="panel stopped-card" aria-live="polite">
    <div class="top">
      <div class="id">
        <span class="tile warn-tile"><Icon name="alert" :size="24" /></span>
        <div>
          <div class="line">
            <h2 class="title-lg">{{ title }} · {{ run.deviceName }}</h2>
            <span class="badge muted">{{ relativeDay(run.updatedAt) || logTime(run.updatedAt) }}</span>
          </div>
          <p class="sub">{{ run.reason ?? "La copia si è fermata prima della fine." }}</p>
        </div>
      </div>
      <div class="actions">
        <button type="button" @click="emit('resume')"><Icon name="sync" :size="16" />Riprendi</button>
        <button type="button" class="outline" @click="emit('dismiss')">Ignora</button>
      </div>
    </div>

    <div class="stats">
      <div class="left">
        <span class="big-pct">{{ pct }}%</span>
        <span class="mono-md muted">{{ bytes(run.sentBytes) }} / {{ bytes(run.bytes) }}</span>
      </div>
      <span class="body-sm muted">{{ run.doneFiles }} di {{ run.files }} file copiati {{ where }}<template v-if="run.errors"> · {{ run.errors }} con errore</template></span>
    </div>
    <div class="bar" role="progressbar" aria-label="Arrivato prima dell'interruzione" aria-valuemin="0" aria-valuemax="100" :aria-valuenow="pct">
      <span :style="{ width: pct + '%' }" />
    </div>

    <ul v-if="run.current.length" class="was-copying" aria-label="File in copia quando si è fermato">
      <li v-for="f in run.current" :key="f">
        <span class="muted">Stava copiando</span>
        <span class="f-name" :title="f">{{ splitPath(f).name }}</span>
        <span v-if="splitPath(f).dir" class="f-dir" :title="f">{{ splitPath(f).dir }}</span>
      </li>
    </ul>

    <p v-if="run.destination === 'folder'" class="body-sm muted">
      I file copiati restano nella cartella: riprendendo, vengono copiati solo quelli che mancano.
    </p>
    <p v-else-if="onServer?.open" class="body-sm muted">
      Sul server sono al sicuro {{ onServer.files }} file ({{ bytes(onServer.bytes) }}) in attesa di essere salvati: riprendendo, non vengono
      rimandati.
    </p>
    <p v-else-if="onServer" class="body-sm warn">
      I file arrivati non sono più sul server (il caricamento è scaduto): riprendendo, verranno copiati di nuovo.
    </p>
    <p v-if="hint" class="body-sm warn" role="status">{{ hint }}</p>
  </article>
</template>

<style scoped>
.stopped-card { display: flex; flex-direction: column; gap: var(--gap-md); }
.top { display: flex; flex-wrap: wrap; align-items: center; justify-content: space-between; gap: var(--gap-md); }
.id { display: flex; align-items: center; gap: var(--gap-md); min-width: 0; }
.warn-tile { color: var(--error); }
.line { display: flex; flex-wrap: wrap; align-items: center; gap: var(--gap-sm); }
.sub { margin: 2px 0 0; font-size: 12px; line-height: 18px; color: var(--on-surface-variant); overflow-wrap: anywhere; }
.actions { display: flex; gap: var(--gap-sm); }
.stats { display: flex; flex-wrap: wrap; align-items: baseline; justify-content: space-between; gap: var(--gap-sm); }
.left { display: flex; align-items: baseline; gap: var(--gap-sm); }
.was-copying { list-style: none; margin: 0; padding: 0; display: flex; flex-direction: column; gap: 2px; font-size: 12px; line-height: 18px; }
.was-copying li { display: flex; align-items: center; gap: 6px; min-width: 0; }
.f-name { font-weight: 600; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; flex: 0 1 auto; min-width: 0; }
.f-dir { color: var(--on-surface-variant); white-space: nowrap; overflow: hidden; text-overflow: ellipsis; direction: rtl; text-align: left; flex: 1 1 0; min-width: 0; }
</style>
