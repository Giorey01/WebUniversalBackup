<script setup lang="ts">
import { onMounted, ref } from "vue";
import { api, unwrap, errorText, type Snapshot } from "../api/client";
import { bytes, dateTime } from "../lib/format";

const list = ref<Snapshot[] | null>(null);
const error = ref("");

async function load() {
  try {
    list.value = (await unwrap(api.GET("/v1/snapshots"))).snapshots;
  } catch (e) {
    error.value = errorText(e);
  }
}

async function remove(s: Snapshot) {
  if (!confirm(`Eliminare il backup del ${dateTime(s.time)} da "${s.device}"? Non si può annullare.`)) return;
  try {
    await unwrap(api.DELETE("/v1/snapshots/{id}", { params: { path: { id: s.id } } }));
    await load();
  } catch (e) {
    error.value = errorText(e);
  }
}

onMounted(load);
</script>

<template>
  <h1>I tuoi backup</h1>
  <p v-if="error" class="error">{{ error }}</p>
  <p v-if="list && !list.length" class="muted">
    Nessun backup ancora. <RouterLink to="/carica">Carica qualcosa</RouterLink>.
  </p>
  <div v-for="s in list ?? []" :key="s.id" class="card">
    <div class="row" style="margin-top: 0; justify-content: space-between">
      <RouterLink :to="`/backup/${s.id}`"><strong>{{ s.device }}</strong></RouterLink>
      <span class="muted">{{ dateTime(s.time) }}</span>
    </div>
    <p class="muted">{{ s.files }} file · {{ bytes(s.bytes) }} · id {{ s.short_id }}</p>
    <div class="row">
      <RouterLink class="button secondary" :to="`/backup/${s.id}`">Sfoglia</RouterLink>
      <button class="danger" @click="remove(s)">Elimina</button>
    </div>
  </div>
</template>
