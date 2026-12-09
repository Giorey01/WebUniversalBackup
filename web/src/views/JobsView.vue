<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref } from "vue";
import { api, unwrap, errorText, type Job } from "../api/client";
import JobCard from "../components/JobCard.vue";

const jobs = ref<Job[]>([]);
const next = ref<string | undefined>();
const error = ref("");
let timer: number | undefined;

async function load(before?: string) {
  try {
    const res = await unwrap(api.GET("/v1/jobs", { params: { query: { limit: 20, before } } }));
    jobs.value = before ? [...jobs.value, ...res.jobs] : res.jobs;
    next.value = res.next_before;
  } catch (e) {
    error.value = errorText(e);
  }
}

async function cancel(j: Job) {
  await unwrap(api.POST("/v1/jobs/{id}/cancel", { params: { path: { id: j.id } } }));
  await load();
}

async function maintenance() {
  try {
    await unwrap(api.POST("/v1/jobs", { body: { kind: "repo_maintenance", params: { prune: true, read_data_percent: 5 } } }));
    await load();
  } catch (e) {
    error.value = errorText(e);
  }
}

onMounted(() => {
  load();
  // Refresh while something is running.
  timer = window.setInterval(() => {
    if (jobs.value.some((j) => ["queued", "running", "canceling"].includes(j.status))) load();
  }, 3000);
});
onBeforeUnmount(() => clearInterval(timer));
</script>

<template>
  <h1>Lavori</h1>
  <div class="row">
    <button class="secondary" @click="maintenance">Verifica i backup e libera spazio</button>
  </div>
  <p v-if="error" class="error">{{ error }}</p>
  <div v-for="j in jobs" :key="j.id">
    <JobCard :job="j" />
    <div v-if="['queued', 'running'].includes(j.status)" class="row" style="margin: -0.6rem 0 1rem">
      <button class="danger" @click="cancel(j)">Annulla</button>
    </div>
  </div>
  <button v-if="next" class="secondary" @click="load(next)">Altri</button>
</template>
