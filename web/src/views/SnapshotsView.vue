<script setup lang="ts">
import { onMounted, ref } from "vue";
import { api, unwrap, errorText, type LibraryDevice, type Snapshot } from "../api/client";
import { bytes, dateTime } from "../lib/format";
import Icon from "../components/Icon.vue";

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
  <div class="grid-cards">
    <div v-for="d in devices ?? []" :key="d.name" class="card interactive">
      <div class="item">
        <span class="avatar"><Icon name="phone" /></span>
        <div class="item-body">
          <div class="item-title">
            <RouterLink :to="`/copie/${encodeURIComponent(d.name)}`">{{ d.name }}</RouterLink>
          </div>
          <div class="muted">aggiornata {{ dateTime(d.updated_at) }}</div>
        </div>
        <Icon name="chevron" :size="18" />
      </div>
      <p class="muted"><span class="metric">{{ d.files }}</span> file · <span class="mono">{{ bytes(d.bytes) }}</span></p>
    </div>
  </div>
  <div v-if="devices?.length" class="row section-actions">
    <button class="secondary" @click="verify">Verifica i checksum</button>
    <span v-if="verifyMsg" class="muted">{{ verifyMsg }}</span>
  </div>

  <h2>Backup cifrati</h2>
  <p v-if="list && !list.length" class="muted">
    Nessun backup ancora. <RouterLink to="/carica">Carica qualcosa</RouterLink>.
  </p>
  <div class="grid-cards">
    <div v-for="s in list ?? []" :key="s.id" class="card">
      <div class="item">
        <span class="avatar encrypted"><Icon name="lock" /></span>
        <div class="item-body">
          <div class="item-title">
            <RouterLink :to="`/backup/${s.id}`">{{ s.device }}</RouterLink>
          </div>
          <div class="muted mono">{{ dateTime(s.time) }}</div>
        </div>
        <span class="badge">Cifrato</span>
      </div>
      <p class="muted">{{ s.files }} file · <span class="mono">{{ bytes(s.bytes) }}</span> · id <span class="mono">{{ s.short_id }}</span></p>
      <div class="row">
        <RouterLink class="button secondary" :to="`/backup/${s.id}`">Sfoglia</RouterLink>
        <button class="danger" @click="remove(s)">Elimina</button>
      </div>
    </div>
  </div>
</template>
