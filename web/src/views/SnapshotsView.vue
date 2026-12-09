<script setup lang="ts">
import { onMounted, ref } from "vue";
import { api, unwrap, errorText, type LibraryDevice, type Snapshot } from "../api/client";
import { bytes, dateTime } from "../lib/format";

const list = ref<Snapshot[] | null>(null);
const devices = ref<LibraryDevice[] | null>(null);
const error = ref("");
const verifyMsg = ref("");

async function load() {
  try {
    const [snaps, lib] = await Promise.all([unwrap(api.GET("/v1/snapshots")), unwrap(api.GET("/v1/library"))]);
    list.value = snaps.snapshots;
    devices.value = lib.devices;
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

async function verify() {
  try {
    await unwrap(api.POST("/v1/jobs", { body: { kind: "library_verify" } }));
    verifyMsg.value = "Verifica avviata: il risultato è in Lavori.";
  } catch (e) {
    error.value = errorText(e);
  }
}

onMounted(load);
</script>

<template>
  <h1>I tuoi backup</h1>
  <p v-if="error" class="error">{{ error }}</p>

  <h2>Copie semplici</h2>
  <p v-if="devices && !devices.length" class="muted">Nessuna copia semplice.</p>
  <div v-for="d in devices ?? []" :key="d.name" class="card">
    <div class="row" style="margin-top: 0; justify-content: space-between">
      <RouterLink :to="`/copie/${encodeURIComponent(d.name)}`"><strong>{{ d.name }}</strong></RouterLink>
      <span class="muted">aggiornata {{ dateTime(d.updated_at) }}</span>
    </div>
    <p class="muted">{{ d.files }} file · {{ bytes(d.bytes) }}</p>
  </div>
  <div v-if="devices?.length" class="row">
    <button class="secondary" @click="verify">Verifica i checksum</button>
    <span v-if="verifyMsg" class="muted">{{ verifyMsg }}</span>
  </div>

  <h2>Backup cifrati</h2>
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
