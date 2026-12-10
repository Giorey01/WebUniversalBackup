<script setup lang="ts">
import { computed, onMounted, shallowRef, watch } from "vue";
import { useRoute, useRouter } from "vue-router";
import { errorText } from "../api/client";
import { overview, refreshOverview, deviceBytes } from "../lib/overview";
import { useLibraryFiles } from "../lib/useLibraryFiles";
import { bytes, categoryIcon, categoryLabel } from "../lib/format";
import StorageBreakdown from "../components/StorageBreakdown.vue";
import FileTable from "../components/FileTable.vue";
import SnapshotTable from "../components/SnapshotTable.vue";
import Icon from "../components/Icon.vue";
import DeviceWhere from "../components/DeviceWhere.vue";
import { refreshCloud } from "../lib/cloud";

// The page owns the address (device, view, category, search); the tables own
// their rows, selection and actions.
const route = useRoute();
const router = useRouter();
const enc = encodeURIComponent;
const overviewError = shallowRef("");

const name = computed(() => route.params.device as string | undefined);
const device = computed(() => overview.devices?.find((d) => d.name === name.value) ?? null);
const view = computed(() => {
  const v = route.query.vista;
  if (v === "cifrati" || v === "chiaro") return v;
  return device.value && !device.value.plain_files && device.value.snapshots ? "cifrati" : "chiaro";
});
const category = computed(() => (route.query.cat as string) || "");

// The search box applies 250 ms after the last keystroke, and is kept in the address.
const query = shallowRef((route.query.q as string) || "");
const appliedQuery = shallowRef(query.value);
watch(query, (q, _old, onCleanup) => {
  const timer = window.setTimeout(() => {
    appliedQuery.value = q;
    router.replace({ query: { ...route.query, q: q || undefined } });
  }, 250);
  onCleanup(() => clearTimeout(timer));
});

const { files, total, pending, error, loadMore, reload } = useLibraryFiles(() => ({
  device: view.value === "chiaro" ? name.value : undefined,
  category: category.value,
  query: appliedQuery.value,
}));
const scope = computed(() => `${name.value}|${category.value}|${appliedQuery.value}`);

const categoryCards = computed(() =>
  (["media", "chats", "documents", "other"] as const).map((c) => ({
    id: c,
    label: categoryLabel[c],
    icon: categoryIcon[c],
    size: bytes(device.value?.categories.find((x) => x.category === c)?.bytes ?? 0),
  })),
);
const crumb = computed(() => (category.value ? categoryLabel[category.value] : "Tutti i file"));
const savedText = computed(() => (device.value ? `${bytes(deviceBytes(device.value))} salvati · ${device.value.plain_files} file` : ""));
const emptyText = computed(() =>
  appliedQuery.value || category.value ? "Nessun file corrisponde." : "Questo dispositivo non ha ancora una copia semplice.",
);
const noDevices = computed(() => overview.devices?.length === 0);
const bothKinds = computed(() => !!device.value?.plain_files && !!device.value?.snapshots);

// Pick a device when none is in the address.
watch(
  () => [overview.devices, name.value] as const,
  ([devs, n]) => {
    if (n || !devs?.length) return;
    const first = devs.find((d) => d.plain_files || d.snapshots) ?? devs[0];
    router.replace(`/archivio/${enc(first.name)}`);
  },
  { immediate: true },
);

onMounted(() => {
  refreshOverview().catch((e) => (overviewError.value = errorText(e)));
  void refreshCloud();
});

function setQuery(q: Record<string, string | undefined>) {
  router.replace({ query: { ...route.query, ...q } });
}

const onSnapshotsChanged = () => refreshOverview().catch(() => {});
const onFilesDeleted = () => {
  void reload();
  refreshOverview().catch(() => {});
};
</script>

<template>
  <header class="page-head">
    <div>
      <h1>Archivio e Gestione File</h1>
      <p>Sfoglia lo spazio salvato di ogni telefono, cerca, scarica o elimina singoli file o una selezione.</p>
    </div>
    <div class="page-actions">
      <RouterLink to="/carica" class="button"><Icon name="upload" :size="20" />Nuovo backup</RouterLink>
    </div>
  </header>

  <div v-if="noDevices" class="panel empty">
    <span class="tile"><Icon name="folderOpen" :size="26" /></span>
    <p class="title-md strong">Nessun backup ancora</p>
    <p>Quando carichi i file di un telefono, il suo archivio compare qui.</p>
    <RouterLink to="/carica" class="button">Avvia il primo backup</RouterLink>
  </div>

  <div v-else class="stack">
    <p v-if="overviewError || error" class="error">{{ overviewError || error }}</p>
    <section class="panel">
      <div class="toolbar">
        <nav class="tabs" aria-label="Dispositivi">
          <RouterLink v-for="d in overview.devices ?? []" :key="d.id" :to="`/archivio/${enc(d.name)}`" :class="{ on: d.name === name }">{{ d.name }}</RouterLink>
        </nav>
        <span class="mono-md">{{ savedText }}</span>
      </div>
      <StorageBreakdown v-if="device" :categories="device.categories" :encrypted="device.snapshot_bytes" inline />
      <DeviceWhere v-if="device" :device="device" />
      <div v-if="bothKinds" class="row">
        <div class="tabs" role="group" aria-label="Tipo di backup">
          <button :class="{ on: view === 'chiaro' }" :aria-pressed="view === 'chiaro'" @click="setQuery({ vista: 'chiaro' })">Copia semplice</button>
          <button :class="{ on: view === 'cifrati' }" :aria-pressed="view === 'cifrati'" @click="setQuery({ vista: 'cifrati' })">Backup cifrati ({{ device?.snapshots }})</button>
        </div>
      </div>
    </section>

    <template v-if="view === 'chiaro'">
      <div class="cat-grid">
        <button class="cat-card" :class="{ on: !category }" :aria-pressed="!category" @click="setQuery({ cat: undefined })">
          <span class="tile"><Icon name="folder" :size="20" /></span>
          <span><span class="title-md">Tutti i file</span><br /><span class="mono-md muted">{{ device?.plain_files ?? 0 }} file</span></span>
        </button>
        <button v-for="c in categoryCards" :key="c.id" class="cat-card" :class="{ on: category === c.id }" :aria-pressed="category === c.id" @click="setQuery({ cat: c.id })">
          <span class="tile"><Icon :name="c.icon" :size="20" /></span>
          <span><span class="title-md">{{ c.label }}</span><br /><span class="mono-md muted">{{ c.size }}</span></span>
        </button>
      </div>

      <section v-if="name" class="panel">
        <div class="toolbar">
          <div class="crumb-mono"><span>Archivio</span><span>/</span><span>{{ name }}</span><span>/</span><b>{{ crumb }}</b></div>
          <div class="row flush">
            <RouterLink class="link-strong" :to="`/copie/${enc(name)}`">Vista a cartelle</RouterLink>
            <label class="search">
              <span class="sr-only">Cerca file o cartella</span>
              <Icon name="search" :size="18" />
              <input v-model="query" type="search" placeholder="Cerca file o cartella…" />
            </label>
          </div>
        </div>
        <FileTable :device="name" :files="files" :total="total" :pending="pending" :scope="scope" @load-more="loadMore" @deleted="onFilesDeleted">
          <template #empty>{{ emptyText }}</template>
        </FileTable>
      </section>
    </template>

    <section v-else-if="name" class="panel">
      <div class="panel-head">
        <div><h2>Backup cifrati</h2><p>Ogni backup è una versione completa: sfogliala e scarica ciò che ti serve.</p></div>
      </div>
      <SnapshotTable :device="name" @changed="onSnapshotsChanged" />
    </section>
  </div>
</template>
