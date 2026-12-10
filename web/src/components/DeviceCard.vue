<script setup lang="ts">
import { computed } from "vue";
import type { Device, LiveDevice } from "../api/client";
import { bytes, platformLabel, relativeDay } from "../lib/format";
import { deviceBytes } from "../lib/overview";
import Icon from "./Icon.vue";

const { device, live = undefined } = defineProps<{ device: Device; live?: LiveDevice }>();
defineEmits<{ edit: [device: Device]; erase: [device: Device] }>();

const icon = computed(() =>
  ({ android: "android", ios: "phone", ipados: "tablet", browser: "globe" } as const)[device.platform as "android"] ?? "phone",
);
const sub = computed(() =>
  [device.os_version, device.model?.toLowerCase() === device.name.toLowerCase() ? "" : device.model].filter(Boolean).join(" · "),
);
const enc = encodeURIComponent;
</script>

<template>
  <article class="panel device-card">
    <div class="card-head">
      <span class="tile sm neutral"><Icon :name="icon" :size="20" /></span>
      <div class="card-who">
        <div class="title-md card-name">{{ device.name }}</div>
        <div class="body-sm">{{ sub || "Modello non indicato" }}</div>
        <span v-if="live" class="badge live" :title="live.connection === 'usb' ? 'Collegato con il cavo' : 'Sul Wi-Fi di casa'"><span class="dot" />Connesso</span>
        <span v-else-if="platformLabel[device.platform]" class="badge">{{ platformLabel[device.platform] }}</span>
      </div>
      <button class="icon-btn" :aria-label="`Modifica ${device.name}`" title="Modifica modello e sistema" @click="$emit('edit', device)">
        <Icon name="edit" :size="16" />
      </button>
      <button class="icon-btn" :aria-label="`Elimina backup di ${device.name}`" title="Elimina backup" @click="$emit('erase', device)">
        <Icon name="trash" :size="16" />
      </button>
    </div>
    <div>
      <div class="kv"><span>Spazio salvato</span><span class="mono-md">{{ bytes(deviceBytes(device)) }}</span></div>
      <div class="kv"><span>Ultimo backup</span><b>{{ device.last_backup_at ? relativeDay(device.last_backup_at) : "Mai" }}</b></div>
      <div class="kv">
        <span>Contenuto</span>
        <b>
          <template v-if="device.plain_files">{{ device.plain_files }} file in chiaro</template>
          <template v-if="device.plain_files && device.snapshots"> · </template>
          <template v-if="device.snapshots">{{ device.snapshots }} cifrati</template>
          <template v-if="!device.plain_files && !device.snapshots">Nessun file</template>
        </b>
      </div>
    </div>
    <div class="card-foot">
      <RouterLink class="link-strong" :to="`/archivio/${enc(device.name)}`">Sfoglia archivio</RouterLink>
      <RouterLink class="button ghost small" :to="{ path: '/carica', query: { device: device.name } }">Avvia backup</RouterLink>
    </div>
  </article>
</template>

<style scoped>
.device-card { display: flex; flex-direction: column; gap: var(--gap-md); }
.card-head { display: flex; align-items: flex-start; gap: var(--gap-sm); }
.card-who { flex: 1; min-width: 0; display: flex; flex-direction: column; align-items: flex-start; gap: 2px; }
.card-who .badge { margin-top: 4px; }
.card-name { overflow-wrap: anywhere; }
.card-foot {
  display: flex; align-items: center; justify-content: space-between; gap: var(--gap-sm);
  border-top: 1px solid var(--outline-variant); padding-top: var(--gap-md); margin-top: auto;
}
</style>
