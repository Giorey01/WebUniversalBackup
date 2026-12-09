<script setup lang="ts">
import { shallowRef, watch } from "vue";
import { api, unwrap, errorText, type Snapshot } from "../api/client";
import { bytes, dateTime } from "../lib/format";
import Icon from "./Icon.vue";

// The encrypted backups of one device, with browse and delete.
const { device } = defineProps<{ device: string }>();
const emit = defineEmits<{ changed: [] }>();

const snapshots = shallowRef<Snapshot[]>([]);
const error = shallowRef("");

async function load() {
  try {
    const res = await unwrap(api.GET("/v1/snapshots"));
    snapshots.value = res.snapshots.filter((s) => s.device === device);
    error.value = "";
  } catch (e) {
    error.value = errorText(e);
  }
}

watch(() => device, load, { immediate: true });

async function remove(s: Snapshot) {
  if (!confirm(`Eliminare il backup cifrato del ${dateTime(s.time)}? Non si può annullare.`)) return;
  try {
    await unwrap(api.DELETE("/v1/snapshots/{id}", { params: { path: { id: s.id } } }));
    await load();
    emit("changed");
  } catch (e) {
    error.value = errorText(e);
  }
}
</script>

<template>
  <p v-if="error" class="error">{{ error }}</p>
  <div class="table-wrap">
    <table class="data">
      <thead><tr><th>Data</th><th>File</th><th class="right">Dimensione</th><th>Id</th><th class="right">Azioni</th></tr></thead>
      <tbody>
        <tr v-for="s in snapshots" :key="s.id">
          <td><span class="snap-date"><Icon name="lock" :size="18" class="accent" />{{ dateTime(s.time) }}</span></td>
          <td class="mono-md">{{ s.files }}</td>
          <td class="right mono-md">{{ bytes(s.bytes) }}</td>
          <td class="mono-md">{{ s.short_id }}</td>
          <td class="right">
            <span class="row flush end">
              <RouterLink class="button ghost small" :to="`/backup/${s.id}`">Sfoglia</RouterLink>
              <button class="danger small" @click="remove(s)">Elimina</button>
            </span>
          </td>
        </tr>
        <tr v-if="!snapshots.length"><td colspan="5" class="empty">Nessun backup cifrato per questo dispositivo.</td></tr>
      </tbody>
    </table>
  </div>
</template>

<style scoped>
.snap-date { display: flex; align-items: center; gap: var(--gap-sm); font-weight: 600; }
</style>
