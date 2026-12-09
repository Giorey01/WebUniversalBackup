<script setup lang="ts">
import { computed, onMounted } from "vue";
import { useRoute, useRouter } from "vue-router";
import { overview, refreshOverview } from "../lib/overview";
import { useLibraryFiles } from "../lib/useLibraryFiles";
import { bytes, shortDate } from "../lib/format";
import Icon from "../components/Icon.vue";

const route = useRoute();
const router = useRouter();
const enc = encodeURIComponent;

// Formats every browser can show; HEIC, RAW and videos get a tile instead.
const viewable = /\.(jpe?g|png|gif|webp|avif|bmp)$/i;
const video = /\.(mp4|mov|m4v|3gp|mkv|avi|webm)$/i;

const withMedia = computed(() => (overview.devices ?? []).filter((d) => d.categories.some((c) => c.category === "media" && c.files > 0)));
const name = computed(() => (route.query.dispositivo as string) || withMedia.value[0]?.name);
const noMedia = computed(() => overview.devices !== null && withMedia.value.length === 0);

const { files, total, pending, error, loadMore } = useLibraryFiles(() => ({ device: name.value, category: "media" }), { pageSize: 60 });

const tiles = computed(() =>
  files.value.map((f) => {
    const label = f.path.split("/").pop() ?? f.path;
    return {
      path: f.path,
      label,
      url: `/v1/library/${enc(name.value!)}/download?path=${enc("/" + f.path)}`,
      title: `${f.path} · ${bytes(f.size)} · ${shortDate(f.backed_up_at)}`,
      image: viewable.test(f.path),
      icon: video.test(f.path) ? ("video" as const) : ("image" as const),
    };
  }),
);

onMounted(() => refreshOverview().catch(() => {}));
</script>

<template>
  <header class="page-head">
    <div>
      <h1>Media e Foto</h1>
      <p>Le foto e i video delle copie semplici, dal backup più recente.</p>
    </div>
    <div class="page-actions">
      <RouterLink v-if="name" :to="{ path: `/archivio/${enc(name)}`, query: { cat: 'media' } }" class="button outline"><Icon name="folderOpen" :size="18" />Apri nell'archivio</RouterLink>
    </div>
  </header>

  <div class="stack">
    <p v-if="error" class="error">{{ error }}</p>
    <div v-if="withMedia.length > 1" class="tabs" role="group" aria-label="Dispositivi">
      <button v-for="d in withMedia" :key="d.id" :class="{ on: d.name === name }" :aria-pressed="d.name === name" @click="router.replace({ query: { dispositivo: d.name } })">{{ d.name }}</button>
    </div>

    <div v-if="noMedia" class="panel empty">
      <span class="tile"><Icon name="image" :size="26" /></span>
      <p class="title-md strong">Nessuna foto ancora</p>
      <p>Le foto salvate come copia semplice compaiono qui. Quelle nei backup cifrati si sfogliano dall'archivio.</p>
      <RouterLink to="/carica" class="button">Carica foto</RouterLink>
    </div>

    <section v-else class="panel">
      <div class="panel-head">
        <div><h2>{{ name }}</h2><p>{{ total }} foto e video</p></div>
      </div>
      <div class="media-grid">
        <a v-for="t in tiles" :key="t.path" class="media-item" :href="t.url" :title="t.title">
          <template v-if="t.image">
            <img class="media-img" :src="t.url" :alt="t.label" loading="lazy" decoding="async" />
            <span class="media-cap">{{ t.label }}</span>
          </template>
          <span v-else class="media-ph"><Icon :name="t.icon" :size="28" />{{ t.label }}</span>
        </a>
      </div>
      <div class="row spread">
        <span class="body-sm">{{ files.length }} di {{ total }}</span>
        <button v-if="files.length < total" class="outline" :disabled="pending" @click="loadMore">Mostra altri</button>
      </div>
    </section>
  </div>
</template>

<style scoped>
.media-grid { display: grid; gap: var(--gap-sm); grid-template-columns: repeat(auto-fill, minmax(150px, 1fr)); }
.media-item {
  position: relative; display: block; aspect-ratio: 1; border-radius: var(--r-lg); overflow: hidden;
  background: var(--surface-container); border: 1px solid var(--outline-variant); color: var(--on-surface-variant); text-decoration: none;
}
.media-img { width: 100%; height: 100%; object-fit: cover; display: block; }
.media-ph {
  position: absolute; inset: 0; display: grid; place-items: center; align-content: center; gap: 6px; padding: var(--gap-sm);
  text-align: center; font-size: 11px; line-height: 14px; overflow-wrap: anywhere;
}
.media-cap {
  position: absolute; left: 0; right: 0; bottom: 0; padding: 18px 8px 6px; font-size: 11px; line-height: 14px; color: #fff;
  background: linear-gradient(transparent, rgba(0, 0, 0, 0.55)); white-space: nowrap; overflow: hidden; text-overflow: ellipsis;
}
</style>
