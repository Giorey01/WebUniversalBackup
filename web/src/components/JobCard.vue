<script setup lang="ts">
import { computed } from "vue";
import type { Job } from "../api/client";
import { bytes, dateTime, kindLabel, statusLabel } from "../lib/format";
import Icon from "./Icon.vue";
import ProgressBar from "./ProgressBar.vue";

const props = defineProps<{ job: Job }>();
const result = computed(() => (props.job.result ?? {}) as Record<string, any>);
const exclusions = computed(() => (result.value.exclusions ?? []) as { item: string; reason: string }[]);
const tone = computed(() =>
  props.job.status === "succeeded" ? "ok"
  : props.job.status === "succeeded_with_exclusions" ? "warn"
  : ["failed", "canceled", "interrupted"].includes(props.job.status) ? "error" : "muted",
);
const p = computed(() => props.job.progress ?? {});
</script>

<template>
  <div class="card">
    <div class="item">
      <span class="avatar"><Icon name="sync" :class="{ pulse: job.status === 'running' }" /></span>
      <div class="item-body">
        <div class="item-title">{{ kindLabel[job.kind] ?? job.kind }}</div>
        <div class="muted mono">{{ dateTime(job.created_at) }}</div>
      </div>
      <span class="badge" :class="tone">{{ statusLabel[job.status] ?? job.status }}</span>
    </div>
    <template v-if="job.status === 'running'">
      <ProgressBar v-if="p.total" :value="p.done ?? 0" :max="p.total" />
      <p class="muted">
        {{ p.phase }}<span v-if="p.total"> · {{ p.done }} / {{ p.total }} {{ p.unit === "files" ? "file" : p.unit }}</span>
        <span v-if="p.bytes_total"> · {{ bytes(p.bytes_done ?? 0) }} di {{ bytes(p.bytes_total) }}</span>
      </p>
    </template>
    <p v-if="result.dry_run"><span class="badge muted">Simulazione: nulla è stato salvato</span></p>
    <p v-if="result.files_new !== undefined" class="muted">
      {{ result.files_new }} nuovi · {{ result.files_changed }} modificati · {{ result.files_unmodified }} invariati
    </p>
    <p v-if="result.checked !== undefined" class="muted">{{ result.ok }} file su {{ result.checked }} integri</p>
    <p v-if="result.files !== undefined" class="muted">
      {{ result.files }} file, {{ bytes(result.bytes ?? 0) }} · nuovi dati salvati: {{ bytes(result.data_added ?? 0) }}
    </p>
    <p v-if="job.error" class="error">{{ job.error }}</p>
    <details v-if="exclusions.length" open class="exclusions">
      <summary class="warn">{{ exclusions.length }} elementi non inclusi nel backup</summary>
      <ul class="plain">
        <li v-for="x in exclusions" :key="x.item">
          <span class="code">{{ x.item }}</span><br /><span class="muted">{{ x.reason }}</span>
        </li>
      </ul>
    </details>
  </div>
</template>
