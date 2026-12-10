<script setup lang="ts">
import { computed, onBeforeUnmount, shallowRef, useTemplateRef, watch } from "vue";
import { api, unwrap, errorText } from "../api/client";
import { bytes, shortDate } from "../lib/format";
import { downloadUrl, hasThumb, kindIcon, sortItems, thumbUrl, type FileItem, type SortKey } from "../lib/fileItems";
import Icon from "./Icon.vue";

// The file manager's listing: a grid of thumbnails or a list, sorted, with a
// selection that can be downloaded (zip) or deleted. Opening a folder or a
// file is left to the page (emits open/preview).
const { device, items, pending = false, scope, showDir = false, total, canLoadMore = false } = defineProps<{
  device: string;
  items: readonly FileItem[];
  pending?: boolean;
  /** Changes with the folder, search or filter: clears the selection. */
  scope: string;
  /** Show each file's folder (search results). */
  showDir?: boolean;
  total?: number;
  canLoadMore?: boolean;
}>();
const emit = defineEmits<{ open: [dir: string]; preview: [item: FileItem, list: FileItem[]]; deleted: []; loadMore: [] }>();

type Layout = "grid" | "list";
const layout = shallowRef<Layout>((localStorage.getItem("wub.fm.layout") as Layout) || "grid");
const sort = shallowRef<SortKey>((localStorage.getItem("wub.fm.sort") as SortKey) || "name");
watch(layout, (v) => localStorage.setItem("wub.fm.layout", v));
watch(sort, (v) => localStorage.setItem("wub.fm.sort", v));

const sorted = computed(() => sortItems(items, sort.value));
const files = computed(() => sorted.value.filter((i) => i.kind !== "folder"));

// Long folders are drawn a page at a time as you scroll.
const PAGE = 240;
const shown = shallowRef(PAGE);
watch(() => scope, () => (shown.value = PAGE));
const visible = computed(() => sorted.value.slice(0, shown.value));
const visibleFolders = computed(() => visible.value.filter((i) => i.kind === "folder"));
const visibleFiles = computed(() => visible.value.filter((i) => i.kind !== "folder"));
const sentinel = useTemplateRef<HTMLElement>("sentinel");
let observer: IntersectionObserver | null = null;
watch(sentinel, (el) => {
  observer?.disconnect();
  if (!el || typeof IntersectionObserver === "undefined") return;
  observer = new IntersectionObserver((entries) => {
    if (!entries.some((e) => e.isIntersecting)) return;
    if (shown.value < sorted.value.length) shown.value += PAGE;
    else if (canLoadMore && !pending) emit("loadMore");
  }, { rootMargin: "600px" });
  observer.observe(el);
});
onBeforeUnmount(() => observer?.disconnect());

// Thumbnails that failed show the file's icon instead.
const broken = shallowRef<ReadonlySet<string>>(new Set());
const noThumb = (path: string) => (broken.value = new Set(broken.value).add(path));

const selected = shallowRef<ReadonlySet<string>>(new Set());
watch(() => scope, () => (selected.value = new Set()));
const selecting = computed(() => selected.value.size > 0);
const selectedBytes = computed(() => items.reduce((n, f) => (selected.value.has(f.path) && f.kind !== "folder" ? n + f.size : n), 0));
const allChecked = computed(() => items.length > 0 && items.every((f) => selected.value.has(f.path)));

function toggle(path: string) {
  const s = new Set(selected.value);
  s.has(path) ? s.delete(path) : s.add(path);
  selected.value = s;
}

function toggleAll() {
  selected.value = allChecked.value ? new Set() : new Set(items.map((f) => f.path));
}

function activate(it: FileItem, ev?: MouseEvent) {
  if (selecting.value || ev?.ctrlKey || ev?.metaKey) return toggle(it.path);
  if (it.kind === "folder") emit("open", it.path);
  else emit("preview", it, files.value);
}

const deleting = shallowRef(false);
const actionError = shallowRef("");

async function deleteSelected() {
  const n = selected.value.size;
  const folders = items.filter((i) => i.kind === "folder" && selected.value.has(i.path)).length;
  const what = folders ? `${n} elementi (comprese ${folders} cartelle con tutto il contenuto)` : `${n} file (${bytes(selectedBytes.value)})`;
  if (!n || !confirm(`Eliminare dal server ${what} con le loro versioni precedenti? Il telefono non viene toccato. Non si può annullare.`)) return;
  deleting.value = true;
  actionError.value = "";
  try {
    await unwrap(api.POST("/v1/library/{device}/delete", { params: { path: { device } }, body: { paths: [...selected.value] } }));
    selected.value = new Set();
    emit("deleted");
  } catch (e) {
    actionError.value = errorText(e);
  } finally {
    deleting.value = false;
  }
}

// A regular form post lets the browser save a large zip without holding it in memory.
function downloadSelected() {
  const form = document.createElement("form");
  form.method = "POST";
  form.action = `/v1/library/${encodeURIComponent(device)}/archive`;
  for (const p of selected.value) {
    const input = document.createElement("input");
    input.type = "hidden";
    input.name = "path";
    input.value = p;
    form.appendChild(input);
  }
  document.body.appendChild(form);
  form.submit();
  form.remove();
}

const countText = computed(() => {
  const folders = items.length - files.value.length;
  const n = total ?? files.value.length;
  const parts = [];
  if (folders) parts.push(folders === 1 ? "1 cartella" : `${folders} cartelle`);
  if (n || !folders) parts.push(n === 1 ? "1 file" : `${n} file`);
  return parts.join(" · ");
});
</script>

<template>
  <div class="fm">
    <div class="fm-bar">
      <label class="check-all">
        <input type="checkbox" :checked="allChecked" :indeterminate="selecting && !allChecked" :disabled="!items.length" @change="toggleAll" />
        <span v-if="selecting" class="body-sm"><b>{{ selected.size }}</b> selezionati<template v-if="selectedBytes"> · {{ bytes(selectedBytes) }}</template></span>
        <span v-else class="body-sm muted">{{ countText }}</span>
      </label>
      <div v-if="selecting" class="row flush">
        <button type="button" class="small" @click="downloadSelected"><Icon name="download" :size="16" />Scarica</button>
        <button type="button" class="small danger" :disabled="deleting" @click="deleteSelected"><Icon name="trash" :size="16" />Elimina</button>
        <button type="button" class="small outline" @click="selected = new Set()">Annulla</button>
      </div>
      <div v-else class="row flush">
        <label class="sr-only" for="fm-sort">Ordina per</label>
        <select id="fm-sort" v-model="sort" class="small-select">
          <option value="name">Nome</option>
          <option value="date">Più recenti</option>
          <option value="size">Più grandi</option>
        </select>
        <div class="seg" role="group" aria-label="Vista">
          <button type="button" :class="{ on: layout === 'grid' }" :aria-pressed="layout === 'grid'" title="Griglia" @click="layout = 'grid'"><Icon name="grid" :size="16" /></button>
          <button type="button" :class="{ on: layout === 'list' }" :aria-pressed="layout === 'list'" title="Elenco" @click="layout = 'list'"><Icon name="list" :size="16" /></button>
        </div>
      </div>
    </div>
    <p v-if="actionError" class="error">{{ actionError }}</p>

    <div v-if="!items.length" class="empty-note body-sm">
      <template v-if="pending">Caricamento…</template>
      <slot v-else name="empty">Questa cartella è vuota.</slot>
    </div>

    <template v-else-if="layout === 'grid'">
      <ul v-if="visibleFolders.length" class="folders" role="list">
        <li v-for="it in visibleFolders" :key="it.path" class="folder-item" :class="{ sel: selected.has(it.path) }">
          <input type="checkbox" :checked="selected.has(it.path)" :aria-label="`Seleziona ${it.name}`" @change="toggle(it.path)" />
          <button type="button" class="folder-btn" :title="it.name" @click="activate(it, $event)">
            <Icon name="folder" :size="20" />
            <span class="folder-name">{{ it.name }}</span>
          </button>
        </li>
      </ul>
      <ul v-if="visibleFiles.length" class="grid" role="list">
        <li v-for="it in visibleFiles" :key="it.path" class="tile-item" :class="{ sel: selected.has(it.path) }">
          <button type="button" class="tile-btn" :title="it.name" @click="activate(it, $event)" @keydown.space.prevent="toggle(it.path)">
            <span class="thumb" :class="it.kind">
              <img
                v-if="hasThumb(it) && !broken.has(it.path)"
                :src="thumbUrl(device, it)"
                alt=""
                loading="lazy"
                decoding="async"
                @error="noThumb(it.path)"
              />
              <Icon v-else :name="kindIcon[it.kind]" :size="32" />
              <span v-if="it.kind === 'video'" class="badge-play" aria-hidden="true">▶</span>
            </span>
            <span class="tile-name">{{ it.name }}</span>
            <span class="tile-meta">{{ bytes(it.size) }}<template v-if="showDir && it.dir"> · {{ it.dir }}</template></span>
          </button>
          <input class="tile-check" type="checkbox" :checked="selected.has(it.path)" :aria-label="`Seleziona ${it.name}`" @change="toggle(it.path)" />
        </li>
      </ul>
    </template>

    <table v-else class="list">
      <thead>
        <tr><th class="c-check" /><th>Nome</th><th class="c-date">Modificato</th><th class="c-size">Dimensione</th><th class="c-act" /></tr>
      </thead>
      <tbody>
        <tr v-for="it in visible" :key="it.path" :class="{ sel: selected.has(it.path) }">
          <td class="c-check"><input type="checkbox" :checked="selected.has(it.path)" :aria-label="`Seleziona ${it.name}`" @change="toggle(it.path)" /></td>
          <td>
            <button type="button" class="row-name" @click="activate(it, $event)">
              <span class="mini" :class="it.kind">
                <img v-if="hasThumb(it) && !broken.has(it.path)" :src="thumbUrl(device, it)" alt="" loading="lazy" decoding="async" @error="noThumb(it.path)" />
                <Icon v-else :name="kindIcon[it.kind]" :size="18" />
              </span>
              <span class="row-text">
                <span class="row-title">{{ it.name }}</span>
                <span v-if="showDir" class="body-sm muted">{{ it.dir || "cartella principale" }}</span>
              </span>
            </button>
          </td>
          <td class="c-date body-sm">{{ shortDate(it.mtime) }}</td>
          <td class="c-size mono-md">{{ it.kind === "folder" ? "—" : bytes(it.size) }}</td>
          <td class="c-act">
            <a v-if="it.kind !== 'folder'" class="icon-btn" :href="downloadUrl(device, it.path)" :aria-label="`Scarica ${it.name}`" title="Scarica"><Icon name="download" :size="16" /></a>
          </td>
        </tr>
      </tbody>
    </table>
    <div ref="sentinel" class="sentinel" aria-hidden="true" />
    <p v-if="pending && items.length" class="body-sm muted">Caricamento…</p>
  </div>
</template>

<style scoped>
.fm { display: flex; flex-direction: column; gap: var(--gap-sm); }
.fm-bar {
  display: flex; align-items: center; justify-content: space-between; gap: var(--gap-sm); flex-wrap: wrap;
  padding: 0.45rem 0.7rem; border-radius: var(--r-md); background: var(--surface-low); position: sticky; top: 0; z-index: 2;
}
.check-all { display: flex; align-items: center; gap: 0.6rem; margin: 0; font-weight: 400; }
.small-select { min-height: 0; padding: 0.3rem 0.5rem; width: auto; }
.seg { display: inline-flex; border: 1px solid var(--outline-variant); border-radius: var(--r-md); overflow: hidden; }
.seg button { min-height: 0; padding: 0.35rem 0.55rem; border: 0; border-radius: 0; background: transparent; color: var(--on-surface-variant); }
.seg button.on { background: var(--primary-container); color: var(--on-primary-container); }
button.danger { background: var(--error); color: var(--on-error, #fff); }
.empty-note { padding: var(--gap-lg); text-align: center; color: var(--on-surface-variant); }

.folders { list-style: none; margin: 0; padding: 0; display: grid; gap: var(--gap-sm); grid-template-columns: repeat(auto-fill, minmax(210px, 1fr)); }
.folder-item {
  display: flex; align-items: center; gap: 6px; padding-left: 10px; border: 1px solid var(--outline-variant); border-radius: var(--r-md);
  background: var(--surface-low);
}
.folder-item.sel { background: var(--primary-container); border-color: var(--primary); }
.folder-item input { margin: 0; }
.folder-btn {
  flex: 1; min-width: 0; display: flex; align-items: center; justify-content: flex-start; gap: 8px; min-height: 0; padding: 0.6rem 0.7rem 0.6rem 0.2rem;
  border: 0; background: none; color: var(--on-surface); font-weight: 500; text-align: left;
}
.folder-btn :deep(svg) { color: var(--primary); flex: none; }
.folder-btn:hover { transform: none; }
.folder-btn:hover .folder-name { text-decoration: underline; }
.folder-name { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.grid { list-style: none; margin: 0; padding: 0; display: grid; gap: var(--gap-sm); grid-template-columns: repeat(auto-fill, minmax(150px, 1fr)); }
.tile-item { position: relative; border-radius: var(--r-md); }
.tile-btn {
  display: flex; flex-direction: column; align-items: stretch; gap: 4px; width: 100%; min-height: 0; padding: 6px;
  border: 1px solid transparent; border-radius: var(--r-md); background: transparent; color: var(--on-surface); font-weight: 400; text-align: left;
}
.tile-btn:hover { background: var(--surface-low); border-color: var(--outline-variant); transform: none; }
.tile-item.sel .tile-btn { background: var(--primary-container); border-color: var(--primary); }
.thumb {
  position: relative; display: grid; place-items: center; aspect-ratio: 1; border-radius: var(--r-sm, 8px); overflow: hidden;
  background: var(--surface-container); color: var(--on-surface-variant);
}
.thumb.folder { background: var(--surface-low); color: var(--primary); border: 1px solid var(--outline-variant); }
.thumb img { width: 100%; height: 100%; object-fit: cover; }
.badge-play {
  position: absolute; right: 6px; bottom: 6px; width: 24px; height: 24px; display: grid; place-items: center; font-size: 10px;
  border-radius: 50%; background: rgba(0, 0, 0, 0.55); color: #fff;
}
.tile-name { font-size: 13px; line-height: 1.25; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.tile-meta { font-size: 11px; color: var(--on-surface-variant); overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.tile-check { position: absolute; top: 12px; left: 12px; width: 20px; height: 20px; margin: 0; opacity: 0; transition: opacity 0.1s; }
.tile-item:hover .tile-check, .tile-item.sel .tile-check, .tile-check:focus-visible { opacity: 1; }

.list { width: 100%; border-collapse: collapse; }
.list th { text-align: left; font-size: 12px; font-weight: 600; color: var(--on-surface-variant); padding: 6px 8px; border-bottom: 1px solid var(--outline-variant); }
.list td { padding: 4px 8px; border-bottom: 1px solid var(--outline-variant); vertical-align: middle; }
.list tr.sel td { background: var(--primary-container); }
.c-check { width: 32px; }
.c-date { width: 130px; white-space: nowrap; }
.c-size { width: 110px; text-align: right; white-space: nowrap; }
.list th.c-size { text-align: right; }
.c-act { width: 44px; }
.row-name {
  display: flex; align-items: center; justify-content: flex-start; gap: var(--gap-sm); width: 100%; min-height: 0; padding: 2px 0; border: 0; background: none;
  color: var(--on-surface); font-weight: 400; text-align: left;
}
.row-name:hover { transform: none; }
.row-name:hover .row-title { text-decoration: underline; }
.mini { flex: none; width: 36px; height: 36px; display: grid; place-items: center; border-radius: 6px; overflow: hidden; background: var(--surface-container); color: var(--on-surface-variant); }
.mini.folder { background: var(--primary-container); color: var(--on-primary-container); }
.mini img { width: 100%; height: 100%; object-fit: cover; }
.row-text { display: flex; flex-direction: column; min-width: 0; }
.row-title { overflow-wrap: anywhere; }
.sentinel { height: 1px; }
@media (max-width: 640px) {
  .grid { grid-template-columns: repeat(auto-fill, minmax(104px, 1fr)); }
  .c-date { display: none; }
}
</style>
