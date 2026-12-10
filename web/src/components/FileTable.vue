<script setup lang="ts">
import { computed, shallowRef, watch } from "vue";
import { api, unwrap, errorText, type LibraryFile } from "../api/client";
import { bytes, categoryIcon, categoryLabel, shortDate } from "../lib/format";
import Icon from "./Icon.vue";

// A device's plain files with selection and downloads. The selection is cleared
// whenever `scope` (device, category, search) changes.
const { device, files, total, pending = false, scope } = defineProps<{
  device: string;
  files: readonly LibraryFile[];
  total: number;
  pending?: boolean;
  scope: string;
}>();
const emit = defineEmits<{ loadMore: []; deleted: [] }>();

const selected = shallowRef<ReadonlySet<string>>(new Set());
watch(() => scope, () => (selected.value = new Set()));

const enc = encodeURIComponent;
const rows = computed(() =>
  files.map((f) => {
    const parts = f.path.split("/");
    return {
      path: f.path,
      name: parts.pop() ?? f.path,
      dir: parts.join("/") || "cartella principale",
      icon: categoryIcon[f.category],
      category: categoryLabel[f.category],
      date: shortDate(f.backed_up_at),
      size: bytes(f.size),
      versions: f.versions,
      url: `/v1/library/${enc(device)}/download?path=${enc("/" + f.path)}`,
      checked: selected.value.has(f.path),
    };
  }),
);
const allChecked = computed(() => files.length > 0 && files.every((f) => selected.value.has(f.path)));
const selectedBytes = computed(() => files.reduce((n, f) => (selected.value.has(f.path) ? n + f.size : n), 0));
const selectionText = computed(() =>
  selected.value.size ? `${selected.value.size} selezionati · ${bytes(selectedBytes.value)}` : "Seleziona i file da scaricare o eliminare",
);

function toggleAll() {
  const s = new Set(selected.value);
  for (const f of files) allChecked.value ? s.delete(f.path) : s.add(f.path);
  selected.value = s;
}

function toggle(path: string) {
  const s = new Set(selected.value);
  s.has(path) ? s.delete(path) : s.add(path);
  selected.value = s;
}

const deleting = shallowRef(false);
const deleteError = shallowRef("");

/** Deletes the selected files from the server's plain copy, after a confirmation. */
async function deleteSelected() {
  const n = selected.value.size;
  if (!n || !confirm(`Eliminare dal server ${n} file (${bytes(selectedBytes.value)}) con le loro versioni precedenti? Non si può annullare.`)) return;
  deleting.value = true;
  deleteError.value = "";
  try {
    await unwrap(api.POST("/v1/library/{device}/delete", { params: { path: { device } }, body: { paths: [...selected.value] } }));
    selected.value = new Set();
    emit("deleted");
  } catch (e) {
    deleteError.value = errorText(e);
  } finally {
    deleting.value = false;
  }
}

// A regular form post lets the browser save a large zip without holding it in memory.
function downloadSelected() {
  const form = document.createElement("form");
  form.method = "POST";
  form.action = `/v1/library/${enc(device)}/archive`;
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
</script>

<template>
  <div class="selection-bar">
    <span class="body-sm">{{ selectionText }}</span>
    <span class="row flush">
      <button class="small danger" :disabled="!selected.size || deleting" @click="deleteSelected"><Icon name="trash" :size="16" />Elimina</button>
      <button class="small" :disabled="!selected.size" @click="downloadSelected"><Icon name="download" :size="16" />Scarica selezionati</button>
    </span>
  </div>
  <p v-if="deleteError" class="error body-sm">{{ deleteError }}</p>
  <div class="table-wrap">
    <table class="data">
      <thead>
        <tr>
          <th><input type="checkbox" :checked="allChecked" aria-label="Seleziona tutti i file mostrati" @change="toggleAll" /></th>
          <th>Nome file</th>
          <th>Categoria</th>
          <th>Data backup</th>
          <th class="right">Dimensione</th>
          <th class="right">Azioni</th>
        </tr>
      </thead>
      <tbody>
        <tr v-for="r in rows" :key="r.path">
          <td><input type="checkbox" :checked="r.checked" :aria-label="`Seleziona ${r.name}`" @change="toggle(r.path)" /></td>
          <td>
            <span class="file-name"><Icon :name="r.icon" :size="18" class="file-icon" />{{ r.name }}</span>
            <span class="file-dir">{{ r.dir }}<template v-if="r.versions"> · {{ r.versions }} versioni precedenti</template></span>
          </td>
          <td><span class="badge">{{ r.category }}</span></td>
          <td class="mono-md">{{ r.date }}</td>
          <td class="right mono-md">{{ r.size }}</td>
          <td class="right"><a class="button ghost small" :href="r.url">Scarica</a></td>
        </tr>
        <tr v-if="!rows.length && !pending">
          <td colspan="6" class="empty"><slot name="empty">Nessun file.</slot></td>
        </tr>
      </tbody>
    </table>
  </div>
  <div class="row spread">
    <span class="body-sm">{{ files.length }} di {{ total }} file mostrati</span>
    <button v-if="files.length < total" class="outline" :disabled="pending" @click="emit('loadMore')">Mostra altri</button>
  </div>
</template>

<style scoped>
.selection-bar {
  display: flex; flex-wrap: wrap; align-items: center; justify-content: space-between; gap: var(--gap-sm);
  margin-bottom: var(--gap-sm); padding: var(--gap-sm) var(--gap-md); border-radius: var(--r-md); background: var(--surface-low);
}
.file-name { display: flex; align-items: center; gap: var(--gap-sm); font-weight: 600; color: var(--on-surface); }
.file-icon { color: var(--primary); flex: none; }
.file-dir { font-size: 12px; line-height: 16px; color: var(--on-surface-variant); overflow-wrap: anywhere; }
</style>
