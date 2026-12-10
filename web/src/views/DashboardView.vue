<script setup lang="ts">
import { computed, onMounted, shallowRef, useTemplateRef } from "vue";
import { useRouter } from "vue-router";
import { errorText } from "../api/client";
import { useJobs } from "../lib/jobs";
import { overview, refreshOverview } from "../lib/overview";
import { activeStatuses, bytes, relativeDay } from "../lib/format";
import { savedTheme, themes } from "../lib/theme";
import ActiveJobCard from "../components/ActiveJobCard.vue";
import DeviceCard from "../components/DeviceCard.vue";
import DeviceDialog from "../components/DeviceDialog.vue";
import EraseDeviceDialog from "../components/EraseDeviceDialog.vue";
import ConnectPhoneDialog from "../components/ConnectPhoneDialog.vue";
import LivePhones from "../components/LivePhones.vue";
import { live, liveByDevice } from "../lib/live";
import { cancelRun, phoneFiles, phoneRun, phoneSpeed } from "../lib/phoneRun";
import type { JobLike } from "../lib/jobResult";
import StorageBreakdown from "../components/StorageBreakdown.vue";
import PathLine from "../components/PathLine.vue";
import { cloud, providerInfo, providerLabel, refreshCloud } from "../lib/cloud";
import Icon from "../components/Icon.vue";
import InterruptedRunCard from "../components/InterruptedRunCard.vue";
import { clearLastRun, lastRun } from "../lib/lastRun";

const { jobs, active, speed, cancel, error } = useJobs({ limit: 10 });
const last = computed(() => jobs.value.find((j) => !activeStatuses.includes(j.status)) ?? null);

// A phone copying from this browser shows here too, so «Nessun backup in corso»
// is never shown while it runs.
const shown = computed<JobLike | null>(() => active.value ?? phoneRun.value);
const shownFiles = computed(() => (active.value ? undefined : phoneFiles.value));
const onCancel = (j: JobLike) => cancelRun(j, cancel);

// A phone copy that stopped (error, cable, reload): how far it got, until it is
// resumed or dismissed. Hidden while that copy runs again.
const stopped = computed(() => (lastRun.value && lastRun.value.outcome !== "running" && !phoneRun.value ? lastRun.value : null));
const resumeHint = shallowRef("");
function resume() {
  const r = stopped.value;
  if (!r) return;
  resumeHint.value = livePhones.value?.resume(r.deviceId)
    ? ""
    : `Collega ${r.deviceName} con il cavo a questo computer e sbloccalo: quando compare in «Connessi ora», premi di nuovo Riprendi.`;
}
function dismiss() {
  resumeHint.value = "";
  clearLastRun();
}
const themeLabel = themes.find((t) => t.id === savedTheme())?.label ?? "Tema";
const dialog = useTemplateRef<InstanceType<typeof DeviceDialog>>("dialog");
const eraseDialog = useTemplateRef<InstanceType<typeof EraseDeviceDialog>>("eraseDialog");
const connect = useTemplateRef<InstanceType<typeof ConnectPhoneDialog>>("connect");
const livePhones = useTemplateRef<InstanceType<typeof LivePhones>>("livePhones");
const router = useRouter();

// With a phone on this computer's USB, the main button backs it up; otherwise it
// opens the upload of files chosen by hand.
function backupNow() {
  if (!livePhones.value?.startFirst()) router.push("/carica");
}
const connected = computed(() => {
  void live.devices;
  return liveByDevice();
});

// Load again on every visit: after turning on two-factor authentication the
// overview that failed with mfa_enrollment_required now loads.
onMounted(() => {
  refreshOverview().catch(() => {});
  void refreshCloud();
});
const loadError = computed(() => overview.error);
const needsMFA = computed(() => loadError.value?.code === "mfa_enrollment_required");

const storage = computed(() => overview.storage);
const plainBytes = computed(() => storage.value?.categories.reduce((n, c) => n + c.bytes, 0) ?? 0);
const encrypted = computed(() => storage.value?.encrypted_bytes ?? Math.max(0, (storage.value?.used_by_you ?? 0) - plainBytes.value));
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
      <button type="button" class="button" @click="backupNow"><Icon name="sync" :size="20" />Avvia backup ora</button>
    </div>
  </header>

  <div class="stack">
    <p v-if="error" class="error">{{ error }}</p>
    <ActiveJobCard :job="shown" :files="shownFiles" :last="last" :speed="active ? speed : phoneSpeed" @cancel="onCancel" />
    <InterruptedRunCard v-if="stopped" :run="stopped" :hint="resumeHint" @resume="resume" @dismiss="dismiss" />

    <LivePhones ref="livePhones" @connect="connect?.open()" />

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
          <DeviceCard v-for="d in overview.devices ?? []" :key="d.id" :device="d" :live="connected.get(d.id)" @edit="dialog?.open($event)" @erase="eraseDialog?.open($event)" />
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
        <div class="section-title"><h2>Servizi Cloud</h2><RouterLink to="/cloud" class="link-strong">Gestisci</RouterLink></div>
        <div class="stack">
          <article v-for="a in cloud.accounts" :key="a.id" class="panel">
            <div class="dev-head">
              <span class="tile sm"><Icon :name="providerInfo[a.provider]?.icon ?? 'cloud'" :size="20" /></span>
              <div class="who">
                <div class="title-md">{{ a.name }}</div>
                <div class="body-sm">{{ providerLabel(a.provider) }} · {{ a.last_backup_at ? `ultimo backup ${relativeDay(a.last_backup_at)}` : "nessun backup ancora" }}</div>
              </div>
              <RouterLink :to="`/archivio/${encodeURIComponent(a.name)}`" class="button ghost small">Archivio</RouterLink>
            </div>
          </article>
          <RouterLink v-if="!cloud.accounts.length" to="/cloud?collega=icloud_photos" class="panel cloud-cta">
            <span class="tile sm"><Icon name="cloud" :size="20" /></span>
            <span class="who">
              <span class="title-md">iCloud Foto e Drive</span><br />
              <span class="body-sm">Il server copia la libreria di iCloud nell'archivio</span>
            </span>
            <span class="badge">Collega</span>
          </RouterLink>
          <RouterLink v-if="!cloud.accounts.length" to="/cloud?collega=google_drive" class="panel cloud-cta">
            <span class="tile sm rose"><Icon name="folder" :size="20" /></span>
            <span class="who">
              <span class="title-md">Google Drive, OneDrive, Dropbox</span><br />
              <span class="body-sm">Copia dei file dei servizi cloud</span>
            </span>
            <span class="badge">Collega</span>
          </RouterLink>
          <article class="panel">
            <div class="kv"><span class="title-md strong">I tuoi backup</span><span v-if="storage" class="mono-md">{{ bytes(storage.used_by_you) }}</span></div>
            <template v-if="storage">
              <p class="body-sm">
                Copia semplice {{ bytes(storage.plain_bytes) }}<template v-if="storage.encrypted_bytes"> · cifrati {{ bytes(storage.encrypted_bytes) }}</template>
                · {{ bytes(storage.disk_free) }} liberi sul disco del server.
              </p>
              <StorageBreakdown :categories="storage.categories" :encrypted="encrypted" />
              <PathLine v-if="storage.folder" class="where" label="Cartella sul server" :path="storage.folder" />
            </template>
            <p v-else class="body-sm">Caricamento…</p>
          </article>
        </div>
      </aside>
    </div>
  </div>
  <DeviceDialog ref="dialog" />
  <EraseDeviceDialog ref="eraseDialog" />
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
.where { margin-top: var(--gap-sm); }
.cloud-cta { display: flex; align-items: center; gap: var(--gap-sm); color: inherit; text-decoration: none; }
.cloud-cta:hover { border-color: var(--primary); }
.cloud-cta .who { flex: 1; }
</style>
