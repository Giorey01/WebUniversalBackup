<script setup lang="ts">
import { computed, shallowRef, watch } from "vue";
import type { Device } from "../api/client";
import { overview } from "../lib/overview";
import { cloud, providerLabel } from "../lib/cloud";
import { savedFolder } from "../lib/localFolder";
import { folderKey } from "../lib/phoneBackupSession";
import PathLine from "./PathLine.vue";

// «Dove si trova»: where a device's backups are on the server, on this PC, and
// which phone folders go where in the archive.
const { device } = defineProps<{ device: Device }>();

const serverPath = computed(() => (overview.storage?.folder ? `${overview.storage.folder}/${device.name}` : ""));
const account = computed(() => cloud.accounts.find((a) => a.name === device.name) ?? null);
const byDate = computed(() => device.backup_prefs?.photos === "date");
const isPhone = computed(() => !account.value && (device.platform === "android" || !!device.backup_prefs));

// The folder chosen on this PC for «Su questo PC», if any (only its name is known).
const localName = shallowRef("");
watch(
  () => device.id,
  async () => {
    localName.value = "";
    const h = await savedFolder(folderKey(device));
    localName.value = h ? `${h.name}/${device.name}` : "";
  },
  { immediate: true },
);

const rows = computed(() => [
  {
    phone: "DCIM, Pictures, Movies",
    archive: byDate.value ? "Foto/‹anno›/‹mese›/" : "Foto/‹album›/ (Fotocamera, Screenshot, WhatsApp Images…)",
  },
  { phone: "Android/media/com.whatsapp, Telegram", archive: "WhatsApp/, WhatsApp Business/, Telegram/" },
  { phone: "Documents", archive: "Documenti/" },
  { phone: "Download", archive: "Download/" },
  { phone: "Music, Recordings, Podcasts", archive: "Audio/Musica/, Audio/Registrazioni/, Audio/Podcast/" },
]);
</script>

<template>
  <details class="where-box">
    <summary class="title-md">Dove si trova questo backup</summary>
    <div class="where-body">
      <PathLine v-if="serverPath" label="Sul server" :path="serverPath" />
      <p v-if="device.snapshots" class="body-sm">
        I backup cifrati ({{ device.snapshots }}) sono nel repository restic del tuo account: si aprono solo da qui, in «Backup cifrati».
      </p>
      <PathLine v-if="localName" label="Su questo PC" :path="localName" />
      <p v-if="account" class="body-sm">
        Copia dell'account {{ providerLabel(account.provider) }} «{{ account.name }}»<template v-if="account.folder">, cartella {{ account.folder }}</template>:
        le cartelle dell'archivio sono quelle del cloud.
      </p>
      <template v-else-if="isPhone">
        <p class="body-sm">Dal telefono all'archivio (i nomi delle cartelle sono quelli che vedi qui sotto e sul server):</p>
        <table class="map body-sm">
          <thead><tr><th>Sul telefono (/sdcard)</th><th>Nell'archivio</th></tr></thead>
          <tbody>
            <tr v-for="r in rows" :key="r.phone"><td><code>{{ r.phone }}</code></td><td><code>{{ r.archive }}</code></td></tr>
          </tbody>
        </table>
        <p class="body-sm muted">
          Le foto sono {{ byDate ? "divise per anno e mese di scatto" : "divise per album" }}: si cambia in «Avvia backup › Opzioni».
          I file caricati a mano da «Carica» tengono le cartelle scelte al caricamento.
        </p>
      </template>
    </div>
  </details>
</template>

<style scoped>
.where-box { margin-top: var(--gap-sm); }
.where-box summary { cursor: pointer; }
.where-body { display: flex; flex-direction: column; gap: var(--gap-sm); margin-top: var(--gap-sm); }
.where-body p { margin: 0; }
.map { width: 100%; border-collapse: collapse; }
.map th, .map td { text-align: left; padding: 4px 8px 4px 0; vertical-align: top; border-bottom: 1px solid var(--outline-variant); }
.map code { font-size: 12px; overflow-wrap: anywhere; }
</style>
