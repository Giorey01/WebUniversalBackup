<script setup lang="ts">
import { computed, ref, watch } from "vue";
import { useRoute, useRouter } from "vue-router";
import { api, unwrap, errorText, type Entry } from "../api/client";
import { bytes, dateTime } from "../lib/format";

const route = useRoute();
const router = useRouter();
// The same view browses an encrypted snapshot (/backup/:id) or a plain device folder (/copie/:device).
const id = computed(() => route.params.id as string | undefined);
const device = computed(() => route.params.device as string | undefined);
const path = computed(() => (route.query.path as string) || "/");
const entries = ref<Entry[]>([]);
const error = ref("");
const loading = ref(false);

const crumbs = computed(() => {
  const parts = path.value.split("/").filter(Boolean);
  return [{ name: device.value ?? "Backup", path: "/" }, ...parts.map((p, i) => ({ name: p, path: "/" + parts.slice(0, i + 1).join("/") }))];
});

function downloadURL(p: string) {
  const base = device.value
    ? `/v1/library/${encodeURIComponent(device.value)}`
    : `/v1/snapshots/${encodeURIComponent(id.value!)}`;
  return `${base}/download?path=${encodeURIComponent(p)}`;
}

async function load() {
  loading.value = true;
  error.value = "";
  try {
    const res = device.value
      ? await unwrap(
          api.GET("/v1/library/{device}/tree", { params: { path: { device: device.value }, query: { path: path.value } } }),
        )
      : await unwrap(
          api.GET("/v1/snapshots/{id}/tree", { params: { path: { id: id.value! }, query: { path: path.value } } }),
        );
    entries.value = res.entries;
  } catch (e) {
    error.value = errorText(e);
  } finally {
    loading.value = false;
  }
}

function open(e: Entry) {
  if (e.type === "dir") router.push({ query: { path: e.path } });
}

watch([id, device, path], load, { immediate: true });
</script>

<template>
  <h1>{{ device ? "Copia semplice" : "Sfoglia il backup" }}</h1>
  <p class="muted">
    <template v-for="(c, i) in crumbs" :key="c.path">
      <span v-if="i"> / </span>
      <RouterLink :to="{ query: { path: c.path } }">{{ c.name }}</RouterLink>
    </template>
  </p>
  <div class="row">
    <a class="button secondary" :href="downloadURL(path)" download>
      Scarica {{ path === "/" ? "tutto" : "questa cartella" }} (zip)
    </a>
  </div>
  <p v-if="error" class="error">{{ error }}</p>
  <p v-if="loading" class="muted">Caricamento…</p>
  <table v-else class="card">
    <tbody>
      <tr v-for="e in entries" :key="e.path">
        <td>
          <button v-if="e.type === 'dir'" class="link" @click="open(e)">📁 {{ e.name }}</button>
          <span v-else>{{ e.name }}</span>
          <div class="muted">{{ dateTime(e.mtime) }}</div>
        </td>
        <td class="num">{{ e.type === "dir" ? "" : bytes(e.size) }}</td>
        <td class="num">
          <a :href="downloadURL(e.path)" download>{{ e.type === "dir" ? "zip" : "scarica" }}</a>
        </td>
      </tr>
      <tr v-if="!entries.length"><td class="muted">Cartella vuota.</td></tr>
    </tbody>
  </table>
</template>
