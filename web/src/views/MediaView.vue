<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, useTemplateRef, watch } from "vue";
import { useRoute, useRouter } from "vue-router";
import { overview, refreshOverview } from "../lib/overview";
import { useGallery, type GalleryItem } from "../lib/useGallery";
import { thumbUrl } from "../lib/fileItems";
import Icon from "../components/Icon.vue";
import FilePreview from "../components/FilePreview.vue";

// Every photo and video of the user's phones and clouds, month by month, by
// the date they were taken.
const route = useRoute();
const router = useRouter();
const enc = encodeURIComponent;

const withMedia = computed(() => (overview.devices ?? []).filter((d) => d.categories.some((c) => c.category === "media" && c.files > 0)));
const device = computed(() => (route.query.dispositivo as string) || undefined);
const g = useGallery(device);
const phones = computed(() => new Set((overview.devices ?? []).filter((d) => d.platform === "android" || d.backup_prefs).map((d) => d.name)));
const showDevice = computed(() => !device.value && withMedia.value.length > 1);

const monthName = (key: string) => {
  const [y, m] = key.split("-").map(Number);
  const s = new Date(y, m - 1, 1).toLocaleDateString("it-IT", { month: "long", year: "numeric" });
  return s.charAt(0).toUpperCase() + s.slice(1);
};
const monthKey = (iso: string) => {
  const d = new Date(iso);
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, "0")}`;
};

/** The loaded items, month by month; `start` is the index of the month's first. */
const groups = computed(() => {
  const out: { key: string; start: number; items: GalleryItem[] }[] = [];
  g.items.value.forEach((it, i) => {
    const key = monthKey(it.date);
    const last = out[out.length - 1];
    if (last?.key === key) last.items.push(it);
    else out.push({ key, start: i, items: [it] });
  });
  return out;
});
const counts = computed(() => new Map(g.months.value.map((m) => [m.month, m.count])));

/** The scrubber: years, each with its months. */
const years = computed(() => {
  const out: { year: string; months: { key: string; label: string; offset: number; count: number }[] }[] = [];
  for (const m of g.months.value) {
    const year = m.month.slice(0, 4);
    const label = new Date(Number(year), Number(m.month.slice(5)) - 1, 1).toLocaleDateString("it-IT", { month: "short" });
    if (out[out.length - 1]?.year !== year) out.push({ year, months: [] });
    out[out.length - 1].months.push({ key: m.month, label, offset: m.offset, count: m.count });
  }
  return out;
});

async function jump(offset: number) {
  if (g.items.value.length <= offset) await g.loadMore(offset);
  await nextTick();
  // Months off screen have estimated heights until drawn: jump, then settle.
  for (let i = 0; i < 6; i++) {
    const el = document.querySelector(`[data-i="${offset}"]`);
    if (!el) return;
    const top = el.getBoundingClientRect().top;
    if (i > 0 && Math.abs(top - 48) < 4) return;
    el.scrollIntoView({ block: "start" });
    await new Promise((r) => requestAnimationFrame(r));
  }
}

const sentinel = useTemplateRef<HTMLElement>("sentinel");
let observer: IntersectionObserver | null = null;
watch(sentinel, (el) => {
  observer?.disconnect();
  if (!el || typeof IntersectionObserver === "undefined") return;
  observer = new IntersectionObserver((e) => e.some((x) => x.isIntersecting) && g.loadMore(), { rootMargin: "1200px" });
  observer.observe(el);
});
onBeforeUnmount(() => observer?.disconnect());

const preview = useTemplateRef<InstanceType<typeof FilePreview>>("preview");
const open = (it: GalleryItem) => preview.value?.open(it, g.items.value as GalleryItem[]);
const onDeleted = (path: string, dev: string) => {
  g.removed(dev, path);
  refreshOverview().catch(() => {});
};

const label = (it: GalleryItem) =>
  `${it.name} · ${new Date(it.date).toLocaleString("it-IT", { dateStyle: "medium", timeStyle: "short" })}${it.dateSource === "file" ? " (data del file)" : ""}${showDevice.value ? ` · ${it.device}` : ""}`;

onMounted(() => refreshOverview().catch(() => {}));
</script>

<template>
  <header class="page-head">
    <div>
      <h1>Media e Foto</h1>
      <p>Tutte le foto e i video dei tuoi telefoni e cloud, mese per mese, per data di scatto.</p>
    </div>
    <div class="page-actions">
      <RouterLink v-if="device" :to="{ path: `/archivio/${enc(device)}`, query: { cat: 'media' } }" class="button outline"><Icon name="folderOpen" :size="18" />Apri nell'archivio</RouterLink>
    </div>
  </header>

  <div class="stack">
    <p v-if="g.error.value" class="error">{{ g.error.value }}</p>
    <div v-if="withMedia.length > 1" class="tabs" role="group" aria-label="Dispositivi">
      <button :class="{ on: !device }" :aria-pressed="!device" @click="router.replace({ query: {} })">Tutti</button>
      <button v-for="d in withMedia" :key="d.id" :class="{ on: d.name === device }" :aria-pressed="d.name === device" @click="router.replace({ query: { dispositivo: d.name } })">{{ d.name }}</button>
    </div>

    <div v-if="g.loaded.value && !g.total.value" class="panel empty">
      <span class="tile"><Icon name="image" :size="26" /></span>
      <p class="title-md strong">Nessuna foto ancora</p>
      <p>Le foto e i video salvati come copia semplice, dai telefoni o dai cloud, compaiono qui. Quelli nei backup cifrati si sfogliano dall'archivio.</p>
      <RouterLink to="/carica" class="button">Fai un backup</RouterLink>
    </div>

    <div v-else class="gallery">
      <section class="panel timeline">
        <div class="panel-head">
          <div>
            <h2>{{ device ?? "Tutti i dispositivi" }}</h2>
            <p>{{ g.total.value }} foto e video</p>
          </div>
        </div>
        <p v-if="g.reading.value" class="note body-sm" role="status">
          <span class="spinner" aria-hidden="true" />
          Sto leggendo la data di scatto di {{ g.reading.value }} file: l'ordine si sistema da solo.
        </p>
        <p v-if="!g.loaded.value" class="body-sm muted">Caricamento…</p>

        <section v-for="m in groups" :key="m.key" class="month" :aria-label="monthName(m.key)">
          <h3 class="month-title">{{ monthName(m.key) }} <span class="muted body-sm">{{ counts.get(m.key) ?? m.items.length }}</span></h3>
          <ul class="tiles" role="list">
            <li v-for="(it, j) in m.items" :key="it.device + '/' + it.path" :data-i="m.start + j">
              <button type="button" class="tile-btn" :title="label(it)" :aria-label="label(it)" @click="open(it)">
                <img :src="thumbUrl(it.device, it)" alt="" loading="lazy" decoding="async" @error="($event.target as HTMLImageElement).classList.add('broken')" />
                <Icon :name="it.kind === 'video' ? 'video' : 'image'" :size="28" class="fallback" />
                <span v-if="it.kind === 'video'" class="badge-play" aria-hidden="true">▶</span>
                <span v-if="showDevice" class="dev-tag">{{ it.device }}</span>
              </button>
            </li>
          </ul>
        </section>
        <div ref="sentinel" class="sentinel" aria-hidden="true" />
        <p v-if="g.pending.value && g.loaded.value" class="body-sm muted">Caricamento…</p>
      </section>

      <nav v-if="years.length" class="scrubber" aria-label="Vai al mese">
        <div v-for="y in years" :key="y.year" class="year">
          <b>{{ y.year }}</b>
          <button v-for="m in y.months" :key="m.key" type="button" :title="`${monthName(m.key)}: ${m.count}`" @click="jump(m.offset)">{{ m.label }}</button>
        </div>
      </nav>
    </div>
  </div>

  <FilePreview ref="preview" :server-folder="overview.storage?.folder ?? ''" :from-phone="(d) => phones.has(d)" @deleted="onDeleted" />
</template>

<style scoped>
.gallery { display: grid; grid-template-columns: 1fr auto; gap: var(--gap-md); align-items: start; }
.timeline { min-width: 0; }
.note { display: flex; align-items: center; gap: 8px; padding: 0.5rem 0.75rem; border-radius: var(--r-md); background: var(--surface-low); }
.spinner { width: 14px; height: 14px; border-radius: 50%; border: 2px solid var(--outline-variant); border-top-color: var(--primary); animation: spin 0.9s linear infinite; }
@keyframes spin { to { transform: rotate(360deg); } }
.month { content-visibility: auto; contain-intrinsic-size: auto 600px; margin-top: var(--gap-md); }
.month-title { position: sticky; top: 0; z-index: 1; margin: 0 0 var(--gap-sm); padding: 6px 0; background: var(--surface-lowest, #fff); font-size: 16px; }
.tiles { list-style: none; margin: 0; padding: 0; display: grid; gap: 4px; grid-template-columns: repeat(auto-fill, minmax(128px, 1fr)); }
.tiles li { scroll-margin-top: 48px; }
.tile-btn {
  position: relative; display: grid; place-items: center; width: 100%; aspect-ratio: 1; min-height: 0; padding: 0; overflow: hidden;
  border: 0; border-radius: 4px; background: var(--surface-container); color: var(--on-surface-variant);
}
.tile-btn:hover { transform: none; filter: brightness(0.92); }
.tile-btn img { position: absolute; inset: 0; width: 100%; height: 100%; object-fit: cover; z-index: 1; }
.tile-btn img.broken { display: none; }
.badge-play {
  position: absolute; right: 6px; bottom: 6px; z-index: 2; width: 22px; height: 22px; display: grid; place-items: center; font-size: 9px;
  border-radius: 50%; background: rgba(0, 0, 0, 0.55); color: #fff;
}
.dev-tag {
  position: absolute; left: 4px; top: 4px; z-index: 2; max-width: calc(100% - 8px); padding: 1px 6px; border-radius: 6px; font-size: 10px;
  background: rgba(0, 0, 0, 0.5); color: #fff; white-space: nowrap; overflow: hidden; text-overflow: ellipsis;
}
.sentinel { height: 1px; }
.scrubber {
  position: sticky; top: var(--gap-md); max-height: calc(100vh - 2 * var(--gap-md)); overflow-y: auto; width: 92px;
  display: flex; flex-direction: column; gap: var(--gap-sm); padding: var(--gap-sm); border-radius: var(--r-lg); background: var(--surface-low);
}
.year { display: flex; flex-direction: column; gap: 2px; font-size: 12px; }
.year b { font-size: 13px; }
.year button { justify-content: flex-start; min-height: 0; padding: 2px 6px; border: 0; background: none; color: var(--on-surface-variant); font-size: 12px; font-weight: 400; text-align: left; }
.year button:hover { background: var(--surface-container); color: var(--on-surface); transform: none; }
@media (max-width: 800px) {
  .gallery { grid-template-columns: 1fr; }
  .scrubber { display: none; }
  .tiles { grid-template-columns: repeat(auto-fill, minmax(96px, 1fr)); }
}
</style>
