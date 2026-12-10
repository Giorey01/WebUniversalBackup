<script setup lang="ts">
import { shallowRef } from "vue";

// A path shown in full, with a button that copies it.
const { label, path } = defineProps<{ label: string; path: string }>();
const copied = shallowRef(false);

async function copy() {
  try {
    await navigator.clipboard.writeText(path);
    copied.value = true;
    setTimeout(() => (copied.value = false), 1500);
  } catch {
    /* clipboard refused: the path is still selectable */
  }
}
</script>

<template>
  <div class="path-line">
    <span class="label-md">{{ label }}</span>
    <code class="path" :title="path">{{ path }}</code>
    <button type="button" class="link body-sm" :aria-label="`Copia ${label}`" @click="copy">{{ copied ? "Copiato" : "Copia" }}</button>
  </div>
</template>

<style scoped>
.path-line { display: grid; grid-template-columns: auto 1fr auto; align-items: baseline; gap: var(--gap-sm); min-width: 0; }
.path { overflow-wrap: anywhere; font-size: 12px; padding: 2px 6px; border-radius: var(--r-sm, 6px); background: var(--surface-container); user-select: all; }
</style>
