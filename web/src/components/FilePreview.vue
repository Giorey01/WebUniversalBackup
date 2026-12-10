<script setup lang="ts">
import { computed, shallowRef, useTemplateRef, watch } from "vue";
import { api, unwrap, errorText, type LibraryFileInfo as Info } from "../api/client";
import { bytes, dateTime } from "../lib/format";
import { downloadUrl, kindIcon, phoneOrigin, thumbUrl, viewUrl, type FileItem } from "../lib/fileItems";
import Icon from "./Icon.vue";
import PathLine from "./PathLine.vue";

// Full-screen preview of the files of a folder: arrows (or ← →) move between
// them, «i» shows what is known of the file, earlier versions included.
const { device = "", serverFolder = "", fromPhone = false } = defineProps<{
  /** The files' device, unless each file names its own (item.device). */
  device?: string;
  /** The device's folder on the server, to show each file's path. */
  serverFolder?: string;
  /** A phone backup: show where the file was on the phone. */
  fromPhone?: boolean | ((device: string) => boolean);
}>();
const emit = defineEmits<{ deleted: [path: string, device: string] }>();

const dialog = useTemplateRef<HTMLDialogElement>("dialog");
const list = shallowRef<FileItem[]>([]);
const index = shallowRef(0);
const item = computed<FileItem | null>(() => list.value[index.value] ?? null);
const dev = computed(() => item.value?.device ?? device);
const showInfo = shallowRef(localStorage.getItem("wub.fm.info") === "1");
watch(showInfo, (v) => localStorage.setItem("wub.fm.info", v ? "1" : "0"));

const info = shallowRef<Info | null>(null);
const infoError = shallowRef("");
const version = shallowRef<string | undefined>(); // an earlier version being shown
const failed = shallowRef(false); // the browser could not play or show it
const text = shallowRef<string | null>(null);

/** What to show: the server's view of the content once known, the name's guess before. */
const kind = computed(() => {
  const k = info.value?.media.kind;
  if (info.value && !info.value.media.viewable) return "other";
  if (k === "image" || k === "video" || k === "audio" || k === "pdf" || k === "text") return k;
  return item.value?.kind === "folder" ? "other" : (item.value?.kind ?? "other");
});
const src = computed(() => (item.value ? viewUrl(dev.value, item.value, version.value) : ""));

let loadSeq = 0;
watch([item, version], async ([it, ver]) => {
  failed.value = false;
  text.value = null;
  if (!it) return;
  const seq = ++loadSeq;
  if (!ver) {
    info.value = null;
    infoError.value = "";
    try {
      const res = await unwrap(api.GET("/v1/library/{device}/info", { params: { path: { device: it.device ?? device }, query: { path: "/" + it.path } } }));
      if (seq === loadSeq) info.value = res;
    } catch (e) {
      if (seq === loadSeq) infoError.value = errorText(e);
    }
  }
  if (seq === loadSeq && kind.value === "text") loadText(seq);
  preloadNext();
});

async function loadText(seq: number) {
  try {
    const res = await fetch(src.value, { headers: { Range: "bytes=0-262143" }, credentials: "same-origin" });
    if (!res.ok) throw new Error(String(res.status));
    const body = await res.text();
    if (seq === loadSeq) text.value = body + (res.status === 206 && (info.value?.size ?? 0) > 262144 ? "\n\n… (scarica il file per leggerlo tutto)" : "");
  } catch {
    if (seq === loadSeq) failed.value = true;
  }
}

/** The next photo is fetched in the background, so moving on is instant. */
function preloadNext() {
  const next = list.value[index.value + 1];
  if (next?.kind === "image") new Image().src = viewUrl(next.device ?? device, next);
}

function open(it: FileItem, files: FileItem[]) {
  list.value = files;
  index.value = Math.max(0, files.findIndex((f) => f.path === it.path));
  version.value = undefined;
  if (!dialog.value?.open) dialog.value?.showModal();
}

// The close event comes after the fact: the viewer may be open again already.
function onClose() {
  if (!dialog.value?.open) list.value = [];
}

function move(step: number) {
  const i = index.value + step;
  if (i < 0 || i >= list.value.length) return;
  version.value = undefined;
  index.value = i;
}

function onKey(e: KeyboardEvent) {
  if ((e.target as HTMLElement)?.closest("input, textarea, select, video, audio")) return;
  if (e.key === "ArrowRight") move(1);
  else if (e.key === "ArrowLeft") move(-1);
  else if (e.key === "i") showInfo.value = !showInfo.value;
  else return;
  e.preventDefault();
}

const deleting = shallowRef(false);
async function remove() {
  const it = item.value;
  if (!it || !confirm(`Eliminare dal server «${it.name}» e le sue versioni precedenti? Il telefono non viene toccato. Non si può annullare.`)) return;
  deleting.value = true;
  try {
    await unwrap(api.POST("/v1/library/{device}/delete", { params: { path: { device: it.device ?? device } }, body: { paths: [it.path] } }));
    emit("deleted", it.path, it.device ?? device);
    const rest = list.value.filter((f) => f.path !== it.path);
    list.value = rest;
    if (!rest.length) dialog.value?.close();
    else index.value = Math.min(index.value, rest.length - 1);
  } catch (e) {
    infoError.value = errorText(e);
  } finally {
    deleting.value = false;
  }
}

const origin = computed(() => {
  const phone = typeof fromPhone === "function" ? fromPhone(dev.value) : fromPhone;
  return phone && item.value ? phoneOrigin(item.value.path) : null;
});
const serverPath = computed(() => (serverFolder && item.value ? `${serverFolder}/${dev.value}/${item.value.path}` : ""));
const place = computed(() => {
  const m = info.value?.media;
  if (m?.lat == null || m?.lon == null) return null;
  return {
    text: `${m.lat.toFixed(5)}, ${m.lon.toFixed(5)}`,
    url: `https://www.openstreetmap.org/?mlat=${m.lat}&mlon=${m.lon}#map=16/${m.lat}/${m.lon}`,
  };
});
const duration = (s: number) => {
  const m = Math.floor(s / 60);
  const h = Math.floor(m / 60);
  const ss = String(Math.round(s % 60)).padStart(2, "0");
  return h ? `${h}:${String(m % 60).padStart(2, "0")}:${ss}` : `${m}:${ss}`;
};
const resolution = computed(() => {
  const { width = 0, height = 0 } = info.value?.media ?? {};
  if (!width || !height) return "";
  const mp = (width * height) / 1e6;
  return `${width} × ${height}` + (mp >= 1 ? ` (${mp.toFixed(1)} MP)` : "");
});
const shownVersion = computed(() => info.value?.versions.find((v) => v.version === version.value) ?? null);

defineExpose({ open });
</script>

<template>
  <dialog ref="dialog" class="viewer" aria-label="Anteprima" @keydown="onKey" @close="onClose">
    <template v-if="item">
      <header class="v-head">
        <div class="v-title">
          <div class="title-md">{{ item.name }}</div>
          <div class="body-sm">
            {{ index + 1 }} di {{ list.length }}<template v-if="item.device"> · {{ item.device }}</template><template v-if="item.dir"> · {{ item.dir }}</template>
            <template v-if="shownVersion"> · <b>versione del {{ dateTime(shownVersion.archived_at) }}</b></template>
          </div>
        </div>
        <div class="row flush">
          <button v-if="version" type="button" class="small outline" @click="version = undefined">Torna alla versione attuale</button>
          <a class="icon-btn" :href="downloadUrl(dev, item.path, version)" title="Scarica" aria-label="Scarica"><Icon name="download" :size="20" /></a>
          <button type="button" class="icon-btn" :class="{ on: showInfo }" title="Informazioni (i)" aria-label="Informazioni" :aria-pressed="showInfo" @click="showInfo = !showInfo"><Icon name="info" :size="20" /></button>
          <button type="button" class="icon-btn" title="Elimina dal server" aria-label="Elimina dal server" :disabled="deleting || !!version" @click="remove"><Icon name="trash" :size="20" /></button>
          <button type="button" class="icon-btn" title="Chiudi (Esc)" aria-label="Chiudi" @click="dialog?.close()"><Icon name="x" :size="22" /></button>
        </div>
      </header>

      <div class="v-body" :class="{ 'with-info': showInfo }">
        <div class="stage">
          <button v-if="index > 0" type="button" class="nav prev" aria-label="Precedente" @click="move(-1)"><Icon name="chevronLeft" :size="28" /></button>
          <template v-if="!failed">
            <img v-if="kind === 'image'" :key="src" :src="src" :alt="item.name" class="media" @error="failed = true" />
            <video v-else-if="kind === 'video'" :key="src" :src="src" class="media" controls autoplay playsinline :poster="thumbUrl(dev, item, 'l', version)" @error="failed = true" />
            <div v-else-if="kind === 'audio'" class="audio-box">
              <Icon name="music" :size="64" />
              <audio :key="src" :src="src" controls autoplay @error="failed = true" />
            </div>
            <iframe v-else-if="kind === 'pdf'" :key="src" :src="src" class="doc" :title="item.name" />
            <pre v-else-if="kind === 'text'" class="text">{{ text ?? "Caricamento…" }}</pre>
          </template>
          <div v-if="failed || kind === 'other'" class="no-preview">
            <Icon :name="kindIcon[item.kind]" :size="64" />
            <p class="title-md">{{ failed ? "Il browser non riesce a mostrare questo file" : "Anteprima non disponibile per questo tipo di file" }}</p>
            <p class="body-sm">{{ bytes(info?.size ?? item.size) }}</p>
            <a class="button" :href="downloadUrl(dev, item.path, version)"><Icon name="download" :size="18" />Scarica</a>
          </div>
          <button v-if="index < list.length - 1" type="button" class="nav next" aria-label="Successivo" @click="move(1)"><Icon name="chevron" :size="28" /></button>
        </div>

        <aside v-if="showInfo" class="info" aria-label="Informazioni sul file">
          <h3 class="title-md">Informazioni</h3>
          <p v-if="infoError" class="error body-sm">{{ infoError }}</p>
          <dl v-if="info" class="kvs">
            <dt>Dimensione</dt><dd>{{ bytes(info.size) }}</dd>
            <template v-if="info.media.taken_at"><dt>Scattata il</dt><dd>{{ dateTime(info.media.taken_at) }}</dd></template>
            <dt>Modificato il</dt><dd>{{ dateTime(info.modified_at) }}</dd>
            <template v-if="info.backed_up_at"><dt>Salvato sul server</dt><dd>{{ dateTime(info.backed_up_at) }}</dd></template>
            <template v-if="info.media.camera"><dt>Fotocamera</dt><dd>{{ info.media.camera }}</dd></template>
            <template v-if="resolution"><dt>Risoluzione</dt><dd>{{ resolution }}</dd></template>
            <template v-if="info.media.duration"><dt>Durata</dt><dd>{{ duration(info.media.duration) }}</dd></template>
            <template v-if="place"><dt>Luogo</dt><dd><a :href="place.url" target="_blank" rel="noopener noreferrer"><Icon name="mapPin" :size="14" /> {{ place.text }}</a></dd></template>
            <template v-if="info.media.mime"><dt>Tipo</dt><dd>{{ info.media.mime }}</dd></template>
          </dl>
          <p v-else-if="!infoError" class="body-sm muted">Caricamento…</p>

          <h4 class="label-md">Dove si trova</h4>
          <dl class="kvs">
            <dt>Nell'archivio</dt><dd><code>{{ dev }}/{{ item.path }}</code></dd>
            <template v-if="origin"><dt>Sul telefono</dt><dd><code>{{ origin.folder }}/</code><template v-if="!origin.sure"> <span class="muted">(probabile)</span></template></dd></template>
          </dl>
          <PathLine v-if="serverPath" label="Sul server" :path="serverPath" />

          <template v-if="info?.sha256">
            <h4 class="label-md">Integrità</h4>
            <p class="body-sm">SHA-256 registrato al salvataggio, controllato dalla verifica dei checksum:</p>
            <code class="sha">{{ info.sha256 }}</code>
          </template>

          <h4 class="label-md">Versioni precedenti</h4>
          <p v-if="!info?.versions.length" class="body-sm muted">Nessuna: il file non è mai cambiato da quando è sul server.</p>
          <ul v-else class="versions">
            <li v-for="v in info.versions" :key="v.version" :class="{ on: v.version === version }">
              <div>
                <div class="body-sm"><b>Sostituita il {{ dateTime(v.archived_at) }}</b></div>
                <div class="body-sm muted">{{ bytes(v.size) }} · modificata il {{ dateTime(v.modified_at) }}</div>
              </div>
              <div class="row flush">
                <button v-if="info.media.viewable" type="button" class="link body-sm" @click="version = v.version">Vedi</button>
                <a class="link body-sm" :href="downloadUrl(dev, item.path, v.version)">Scarica</a>
              </div>
            </li>
          </ul>
        </aside>
      </div>
    </template>
  </dialog>
</template>

<style scoped>
.viewer {
  width: 100vw; height: 100vh; max-width: none; max-height: none; margin: 0; padding: 0; border: 0;
  background: #101311; color: #f2f4f2; display: none; flex-direction: column;
}
.viewer[open] { display: flex; }
.viewer::backdrop { background: rgba(0, 0, 0, 0.8); }
.v-head { display: flex; align-items: center; justify-content: space-between; gap: var(--gap-sm); padding: 0.6rem 1rem; background: rgba(255, 255, 255, 0.04); }
.v-title { min-width: 0; }
.v-title .title-md { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.v-title .body-sm { color: #b9c1bb; }
.viewer .icon-btn { color: #f2f4f2; }
.viewer .icon-btn.on { background: rgba(255, 255, 255, 0.16); }
.v-body { flex: 1; min-height: 0; display: grid; grid-template-columns: 1fr; }
.v-body.with-info { grid-template-columns: 1fr minmax(280px, 360px); }
.stage { position: relative; min-height: 0; display: grid; place-items: center; padding: 0.5rem 3.5rem; overflow: hidden; }
.media { max-width: 100%; max-height: calc(100vh - 80px); object-fit: contain; }
.doc { width: 100%; height: calc(100vh - 90px); border: 0; background: #fff; border-radius: 6px; }
.text {
  width: min(900px, 100%); height: calc(100vh - 100px); overflow: auto; margin: 0; padding: 1rem; border-radius: 6px;
  background: #1b201d; color: #e8ece9; font-size: 13px; line-height: 1.5; white-space: pre-wrap; overflow-wrap: anywhere;
}
.audio-box, .no-preview { display: flex; flex-direction: column; align-items: center; gap: var(--gap-md); text-align: center; color: #d5dbd6; }
.audio-box audio { width: min(480px, 80vw); }
.nav {
  position: absolute; top: 50%; transform: translateY(-50%); z-index: 1; width: 44px; height: 44px; min-height: 0; padding: 0;
  display: grid; place-items: center; border: 0; border-radius: 50%; background: rgba(255, 255, 255, 0.1); color: #fff;
}
.nav:hover { background: rgba(255, 255, 255, 0.22); transform: translateY(-50%); }
.prev { left: 0.5rem; }
.next { right: 0.5rem; }
.info {
  overflow-y: auto; padding: 1rem; background: var(--surface-lowest); color: var(--on-surface);
  display: flex; flex-direction: column; gap: 0.5rem; border-left: 1px solid var(--outline-variant);
}
.info h3, .info h4 { margin: 0.4rem 0 0; }
.kvs { display: grid; grid-template-columns: auto 1fr; gap: 4px 12px; margin: 0; font-size: 13px; }
.kvs dt { color: var(--on-surface-variant); }
.kvs dd { margin: 0; overflow-wrap: anywhere; }
.kvs code, .sha { font-size: 12px; overflow-wrap: anywhere; }
.sha { display: block; padding: 4px 6px; border-radius: 6px; background: var(--surface-container); }
.versions { list-style: none; margin: 0; padding: 0; display: flex; flex-direction: column; gap: 6px; }
.versions li { display: flex; justify-content: space-between; gap: var(--gap-sm); padding: 6px 8px; border-radius: 8px; background: var(--surface-low); }
.versions li.on { outline: 2px solid var(--primary); }
@media (max-width: 800px) {
  .v-body.with-info { grid-template-columns: 1fr; grid-template-rows: 1fr auto; }
  .info { max-height: 45vh; border-left: 0; }
  .stage { padding: 0.5rem; }
}
</style>
