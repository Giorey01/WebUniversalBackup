<script setup lang="ts">
import { computed, ref, watch } from "vue";
import { useRoute, useRouter } from "vue-router";
import { api, unwrap, errorText, type Entry } from "../api/client";
import { bytes, dateTime } from "../lib/format";

const route = useRoute();
const router = useRouter();
const id = computed(() => route.params.id as string);
const path = computed(() => (route.query.path as string) || "/");
const entries = ref<Entry[]>([]);
const error = ref("");
const loading = ref(false);

const crumbs = computed(() => {
  const parts = path.value.split("/").filter(Boolean);
  return [{ name: "Backup", path: "/" }, ...parts.map((p, i) => ({ name: p, path: "/" + parts.slice(0, i + 1).join("/") }))];
});

function downloadURL(p: string) {
  return `/v1/snapshots/${id.value}/download?path=${encodeURIComponent(p)}`;
}

async function load() {
  loading.value = true;
  error.value = "";
  try {
    const res = await unwrap(
      api.GET("/v1/snapshots/{id}/tree", { params: { path: { id: id.value }, query: { path: path.value } } }),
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

watch([id, path], load, { immediate: true });
</script>

<template>
  <h1>Sfoglia il backup</h1>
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
