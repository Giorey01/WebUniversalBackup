<script setup lang="ts">
import { computed, onMounted, shallowRef, useTemplateRef, watch } from "vue";
import { useRoute, useRouter } from "vue-router";
import { errorText } from "../api/client";
import { overview, refreshOverview, deviceBytes } from "../lib/overview";
import { useLibraryFiles } from "../lib/useLibraryFiles";
import { bytes, categoryIcon, categoryLabel } from "../lib/format";
import StorageBreakdown from "../components/StorageBreakdown.vue";
import FileBrowser from "../components/FileBrowser.vue";
import FilePreview from "../components/FilePreview.vue";
import { fromLibraryFile, type FileItem } from "../lib/fileItems";
import { useFolder } from "../lib/useFolder";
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

// Browsing folders, unless a search or a category lists matching files from everywhere.
const folder = computed(() => ((route.query.cartella as string) || "").replace(/^\/+|\/+$/g, ""));
const flat = computed(() => !!category.value || !!appliedQuery.value);
const { files, total, pending, error, loadMore, reload } = useLibraryFiles(() => ({
  device: view.value === "chiaro" && flat.value ? name.value : undefined,
  category: category.value,
  query: appliedQuery.value,
}));
const dir = useFolder(() => (view.value === "chiaro" && !flat.value && name.value ? { device: name.value, path: folder.value } : null));
const items = computed<readonly FileItem[]>(() => (flat.value ? files.value.map(fromLibraryFile) : dir.items.value));
const listPending = computed(() => (flat.value ? pending.value : dir.pending.value));
const listError = computed(() => (flat.value ? error.value : dir.error.value));
const scope = computed(() => `${name.value}|${category.value}|${appliedQuery.value}|${folder.value}`);
const crumbs = computed(() => {
  const parts = folder.value ? folder.value.split("/") : [];
  return parts.map((p, i) => ({ name: p, path: parts.slice(0, i + 1).join("/") }));
});
const parent = computed(() => folder.value.split("/").slice(0, -1).join("/"));
const isPhone = computed(() => !!device.value && (device.value.platform === "android" || !!device.value.backup_prefs));
const preview = useTemplateRef<InstanceType<typeof FilePreview>>("preview");

function openFolder(path: string) {
  router.push({ query: { ...route.query, cartella: path || undefined, cat: undefined, q: undefined } });
  query.value = "";
}

const categoryCards = computed(() =>
  (["media", "chats", "documents", "other"] as const).map((c) => ({
    id: c,
    label: categoryLabel[c],
    icon: categoryIcon[c],
    size: bytes(device.value?.categories.find((x) => x.category === c)?.bytes ?? 0),
  })),
);
const crumb = computed(() => (category.value ? categoryLabel[category.value] : appliedQuery.value ? `Ricerca «${appliedQuery.value}»` : "Tutti i file"));
const savedText = computed(() => (device.value ? `${bytes(deviceBytes(device.value))} salvati · ${device.value.plain_files} file` : ""));
const emptyText = computed(() =>
  flat.value ? "Nessun file corrisponde." : folder.value ? "Questa cartella è vuota." : "Questo dispositivo non ha ancora una copia semplice.",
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
  void (flat.value ? reload() : dir.reload());
  refreshOverview().catch(() => {});
};
</script>

<template>
  <header class="page-head">
    <div>
      <h1>Archivio e Gestione File</h1>
      <p>Sfoglia le cartelle dei tuoi backup, guarda foto e video, cerca, scarica o elimina. Il telefono non viene mai toccato.</p>
    </div>
    <div class="page-actions">
      <RouterLink :to="{ path: '/cloud', query: { collega: '' } }" class="button outline"><Icon name="cloud" :size="20" />Aggiungi dal cloud</RouterLink>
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
        <button class="cat-card" :class="{ on: !category }" :aria-pressed="!category" @click="setQuery({ cat: undefined, cartella: undefined })">
          <span class="tile"><Icon name="folder" :size="20" /></span>
          <span><span class="title-md">Tutti i file</span><br /><span class="mono-md muted">{{ device?.plain_files ?? 0 }} file</span></span>
        </button>
        <button v-for="c in categoryCards" :key="c.id" class="cat-card" :class="{ on: category === c.id }" :aria-pressed="category === c.id" @click="setQuery({ cat: c.id, cartella: undefined })">
          <span class="tile"><Icon :name="c.icon" :size="20" /></span>
          <span><span class="title-md">{{ c.label }}</span><br /><span class="mono-md muted">{{ c.size }}</span></span>
        </button>
      </div>

      <section v-if="name" class="panel">
        <div class="toolbar">
          <nav class="crumbs" aria-label="Percorso">
            <button v-if="folder && !flat" type="button" class="icon-btn" title="Cartella superiore" aria-label="Cartella superiore" @click="openFolder(parent)"><Icon name="up" :size="18" /></button>
            <button type="button" class="crumb" @click="openFolder('')">{{ name }}</button>
            <template v-if="flat">
              <span aria-hidden="true">/</span><b>{{ crumb }}</b>
            </template>
            <template v-for="(c, i) in crumbs" v-else :key="c.path">
              <span aria-hidden="true">/</span>
              <b v-if="i === crumbs.length - 1" aria-current="page">{{ c.name }}</b>
              <button v-else type="button" class="crumb" @click="openFolder(c.path)">{{ c.name }}</button>
            </template>
          </nav>
          <label class="search">
            <span class="sr-only">Cerca in tutto il dispositivo</span>
            <Icon name="search" :size="18" />
            <input v-model="query" type="search" placeholder="Cerca in tutto il dispositivo…" />
          </label>
        </div>
        <p v-if="listError" class="error">{{ listError }}</p>
        <FileBrowser
          :device="name"
          :items="items"
          :pending="listPending"
          :scope="scope"
          :show-dir="flat"
          :total="flat ? total : undefined"
          :can-load-more="flat && files.length < total"
          @open="openFolder"
          @preview="(it, list) => preview?.open(it, list)"
          @deleted="onFilesDeleted"
          @load-more="loadMore"
        >
          <template #empty>{{ emptyText }}</template>
        </FileBrowser>
        <FilePreview ref="preview" :device="name" :server-folder="overview.storage?.folder ?? ''" :from-phone="isPhone" @deleted="onFilesDeleted" />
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

<style scoped>
.crumbs { display: flex; align-items: center; gap: 6px; flex-wrap: wrap; min-width: 0; font-family: var(--font-mono, monospace); font-size: 14px; }
.crumbs b { overflow-wrap: anywhere; }
.crumb { min-height: 0; padding: 2px 4px; border: 0; background: none; color: var(--primary); font: inherit; font-weight: 500; text-decoration: underline; text-underline-offset: 3px; }
.crumb:hover { transform: none; }
</style>
