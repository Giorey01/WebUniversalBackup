<script setup lang="ts">
import { computed, onMounted, useTemplateRef } from "vue";
import { errorText } from "../api/client";
import { useJobs } from "../lib/jobs";
import { overview, refreshOverview } from "../lib/overview";
import { activeStatuses, bytes } from "../lib/format";
import { savedTheme, themes } from "../lib/theme";
import ActiveJobCard from "../components/ActiveJobCard.vue";
import DeviceCard from "../components/DeviceCard.vue";
import DeviceDialog from "../components/DeviceDialog.vue";
import ConnectPhoneDialog from "../components/ConnectPhoneDialog.vue";
import LivePhones from "../components/LivePhones.vue";
import { live, liveByDevice } from "../lib/live";
import StorageBreakdown from "../components/StorageBreakdown.vue";
import Icon from "../components/Icon.vue";

const { jobs, active, speed, cancel, error } = useJobs({ limit: 10 });
const last = computed(() => jobs.value.find((j) => !activeStatuses.includes(j.status)) ?? null);
const themeLabel = themes.find((t) => t.id === savedTheme())?.label ?? "Tema";
const dialog = useTemplateRef<InstanceType<typeof DeviceDialog>>("dialog");
const connect = useTemplateRef<InstanceType<typeof ConnectPhoneDialog>>("connect");
const connected = computed(() => {
  void live.devices;
  return liveByDevice();
});

// Load again on every visit: after turning on two-factor authentication the
// overview that failed with mfa_enrollment_required now loads.
onMounted(() => refreshOverview().catch(() => {}));
const loadError = computed(() => overview.error);
const needsMFA = computed(() => loadError.value?.code === "mfa_enrollment_required");

const storage = computed(() => overview.storage);
const plainBytes = computed(() => storage.value?.categories.reduce((n, c) => n + c.bytes, 0) ?? 0);
const encrypted = computed(() => Math.max(0, (storage.value?.used_by_you ?? 0) - plainBytes.value));
const deviceCount = computed(() => {
  const n = overview.devices?.length;
  return n === undefined ? "" : `${n} ${n === 1 ? "dispositivo" : "dispositivi"}`;
});
</script>

<template>
  <header class="page-head">
    <div>
      <h1>Centro Backup Famiglia</h1>
      <p>Telefoni Android e iPhone salvati sul tuo server, in chiaro o cifrati.</p>
    </div>
    <div class="page-actions">
      <RouterLink to="/impostazioni" class="button outline"><Icon name="palette" :size="18" class="accent" />{{ themeLabel }}</RouterLink>
      <RouterLink to="/carica" class="button"><Icon name="sync" :size="20" />Avvia backup ora</RouterLink>
    </div>
  </header>

  <div class="stack">
    <p v-if="error" class="error">{{ error }}</p>
    <ActiveJobCard :job="active" :last="last" :speed="speed" @cancel="cancel" />

    <LivePhones @connect="connect?.open()" />

    <div class="dash-grid">
      <section>
        <div class="section-title">
          <h2>Dispositivi Android e iOS</h2>
          <span>{{ deviceCount }}</span>
        </div>
        <div class="device-grid">
          <div v-if="needsMFA" class="panel body-sm load-error" role="alert">
            <p>Il server richiede l'autenticazione a due fattori prima di mostrare i tuoi dispositivi.</p>
            <RouterLink to="/account" class="button small">Configura autenticazione a due fattori</RouterLink>
          </div>
          <div v-else-if="loadError" class="panel body-sm load-error" role="alert">
            <p class="error">Impossibile caricare i dispositivi: {{ errorText(loadError) }}</p>
          </div>
          <div v-else-if="!overview.devices" class="panel body-sm">Caricamento dei dispositivi…</div>
          <DeviceCard v-for="d in overview.devices ?? []" :key="d.id" :device="d" :live="connected.get(d.id)" @edit="dialog?.open($event)" />
          <div class="add-card">
            <span class="tile sm"><Icon name="plus" :size="20" /></span>
            <div class="title-md">Aggiungi un telefono</div>
            <p class="body-sm">
              Android: abbinalo al Wi-Fi di casa o collegalo con il cavo, e compare qui da solo. Oppure apri questa pagina dal browser del telefono e carica foto e cartelle.
            </p>
            <div class="row">
              <button class="button small" @click="connect?.open()">Collega un telefono</button>
              <RouterLink to="/carica" class="button ghost small">Carica dal telefono</RouterLink>
            </div>
          </div>
        </div>
      </section>

      <aside>
        <div class="section-title"><h2>Servizi Cloud</h2><span>In arrivo</span></div>
        <div class="stack">
          <article class="panel soon-card">
            <div class="dev-head">
              <span class="tile sm"><Icon name="cloud" :size="20" /></span>
              <div class="who"><div class="title-md">iCloud Foto e Drive</div><div class="body-sm">Il server scarica la libreria di iCloud</div></div>
              <span class="badge soon">In arrivo</span>
            </div>
          </article>
          <article class="panel soon-card">
            <div class="dev-head">
              <span class="tile sm rose"><Icon name="image" :size="20" /></span>
              <div class="who"><div class="title-md">Google Foto e Drive</div><div class="body-sm">Copia delle foto e dei file di Google</div></div>
              <span class="badge soon">In arrivo</span>
            </div>
          </article>
          <article class="panel">
            <div class="kv"><span class="title-md strong">Spazio di Archiviazione</span><span v-if="storage" class="mono-md">{{ bytes(storage.used_by_you) }} / {{ bytes(storage.disk_total) }}</span></div>
            <template v-if="storage">
              <p class="body-sm">I tuoi backup sul disco del server. Liberi: {{ bytes(storage.disk_free) }}.</p>
              <StorageBreakdown :categories="storage.categories" :encrypted="encrypted" />
            </template>
            <p v-else class="body-sm">Caricamento…</p>
          </article>
        </div>
      </aside>
    </div>
  </div>
  <DeviceDialog ref="dialog" />
  <ConnectPhoneDialog ref="connect" />
</template>

<style scoped>
.load-error { display: flex; flex-direction: column; align-items: flex-start; gap: var(--gap-sm); }
.load-error p { margin: 0; }
.dash-grid { display: grid; gap: var(--gap-lg); align-items: start; }
@media (min-width: 1200px) { .dash-grid { grid-template-columns: minmax(0, 1.45fr) minmax(0, 1fr); } }
.device-grid { display: grid; gap: var(--gap-md); }
@media (min-width: 720px) { .device-grid { grid-template-columns: repeat(2, minmax(0, 1fr)); } }
.add-card {
  border: 1.5px dashed var(--outline-variant); border-radius: var(--r-xl); padding: var(--gap-lg);
  display: flex; flex-direction: column; gap: var(--gap-sm); align-items: flex-start;
}
.soon-card { opacity: 0.85; }
</style>
