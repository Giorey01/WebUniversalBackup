<script setup lang="ts">
import { computed } from "vue";
import type { CategoryStat } from "../api/client";
import { bytes, categoryLabel } from "../lib/format";

// A segmented bar of the space by category, with its legend. `encrypted` adds a
// segment for encrypted backups, which have no per-file breakdown.
const { categories, encrypted = 0, inline = false } = defineProps<{ categories: CategoryStat[]; encrypted?: number; inline?: boolean }>();
const label = computed(() => parts.value.map((p) => `${p.label} ${bytes(p.bytes)}`).join(", ") || "Nessun dato");
const parts = computed(() => {
  const list = categories.filter((c) => c.bytes > 0).map((c) => ({ key: c.category as string, label: categoryLabel[c.category] ?? c.category, bytes: c.bytes }));
  if (encrypted > 0) list.push({ key: "encrypted", label: "Backup cifrati", bytes: encrypted });
  const total = list.reduce((n, p) => n + p.bytes, 0) || 1;
  return list.map((p) => ({ ...p, pct: (p.bytes / total) * 100 }));
});
</script>

<template>
  <div>
    <div class="seg" role="img" :aria-label="label">
      <span v-for="p in parts" :key="p.key" :class="'c-' + p.key" :style="{ width: p.pct + '%' }" />
    </div>
    <div class="legend" :class="{ 'row-wrap': inline }">
      <span v-for="p in parts" :key="p.key" class="legend-item"><i class="dot" :class="'c-' + p.key" />{{ p.label }} ({{ bytes(p.bytes) }})</span>
      <span v-if="!parts.length">Ancora nessun file salvato.</span>
    </div>
  </div>
</template>

<style scoped>
.seg { display: flex; height: 12px; border-radius: 9999px; overflow: hidden; background: var(--surface-container); gap: 2px; }
.seg > span { display: block; height: 100%; min-width: 3px; }
.legend {
  display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 6px var(--gap-md); margin-top: var(--gap-md);
  font-size: 12px; line-height: 18px; color: var(--on-surface-variant);
}
.legend.row-wrap { display: flex; flex-wrap: wrap; gap: var(--gap-sm) var(--gap-lg); }
.legend-item { display: inline-flex; align-items: center; gap: var(--gap-sm); }
.c-media { background: var(--cat-media); }
.c-documents { background: var(--cat-documents); }
.c-chats { background: var(--cat-chats); }
.c-other { background: var(--cat-other); }
.c-encrypted { background: var(--cat-encrypted); }
</style>
