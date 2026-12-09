<script setup lang="ts">
import { computed } from "vue";

// Pill progress bar. The width is set through a :style binding (CSSOM), which the CSP allows.
const props = defineProps<{ value: number; max: number; label?: string }>();
const pct = computed(() => Math.min(100, Math.max(0, Math.round((props.value / (props.max || 1)) * 100))));
</script>

<template>
  <div class="progress-row">
    <div class="progress" role="progressbar" :aria-label="label ?? 'Avanzamento'" aria-valuemin="0" aria-valuemax="100" :aria-valuenow="pct">
      <div class="progress-fill" :style="{ width: pct + '%' }" />
    </div>
    <span class="progress-pct">{{ pct }}%</span>
  </div>
</template>
