<script setup lang="ts">
import { computed, onBeforeUnmount, shallowRef, useTemplateRef, watch } from "vue";
import { errorText, type Device, type LiveDevice } from "../api/client";
import { bytes, relativeDay } from "../lib/format";
import { live, linkPhone } from "../lib/live";
import { overview } from "../lib/overview";
import { localProposal, proposalSummary, savedSections } from "../lib/phoneBackup";
import { backToChoices, backup } from "../lib/phoneBackupSession";
import { keepProposals, proposals, refreshProposal } from "../lib/phoneProposals";
import { DEFAULT_PREFS } from "../lib/phoneSections";
import { scanPhone, usb, usbPhoneBySerial, type UsbPhone } from "../lib/usbPhones";
import Icon from "./Icon.vue";
import PhoneBackupDialog from "./PhoneBackupDialog.vue";

// "Connessi ora": phones seen this moment, one card per phone (the best report
// when several detectors see it), like iTunes when a phone is plugged in.
const emit = defineEmits<{ connect: [] }>();
const backupDialog = useTemplateRef<InstanceType<typeof PhoneBackupDialog>>("backupDialog");
const error = shallowRef("");
const choice = shallowRef<Record<string, string>>({});

const rank = (d: LiveDevice) =>
  (d.state === "ready" ? 0 : 1) * 100 + (d.connection === "usb" ? 0 : 10) + (d.source === "browser" ? 0 : 1);

const phones = computed(() => {
  const by = new Map<string, LiveDevice>();
  for (const d of live.devices) {
    const prev = by.get(d.serial);
    if (!prev || rank(d) < rank(prev)) by.set(d.serial, d);
  }
  return [...by.values()];
});
// Phones the browser sees but cannot report yet (busy or failing): show why.
const usbProblems = computed(() => usb.phones.filter((p) => p.state === "busy" || p.state === "error" || p.state === "connecting"));
const devicesById = computed(() => new Map((overview.devices ?? []).map((d) => [d.id, d])));
const unlinkedDevices = computed(() => (overview.devices ?? []).filter((d) => !d.serial));

const sourceText = (d: LiveDevice) =>
  d.source === "server" ? "Wi-Fi di casa" : d.source === "browser" ? "Questo browser (USB)" : `PC ${d.reporter}`;
const title = (d: LiveDevice) => d.name || d.model || "Telefono Android";
const used = (d: LiveDevice) =>
  d.storage_total && d.storage_free !== undefined ? Math.round(((d.storage_total - d.storage_free) / d.storage_total) * 100) : null;

function usbFor(d: LiveDevice): UsbPhone | undefined {
  return d.state === "ready" ? usbPhoneBySerial(d.serial) : undefined;
}

function deviceFor(d: LiveDevice): Device | undefined {
  return d.device_id ? devicesById.value.get(d.device_id) : undefined;
}

/** The backup running (or waiting for a decision) for this phone, if any. */
function runFor(d: LiveDevice) {
  const t = backup.target.value;
  const phase = backup.phase.value;
  if (!t || t.device.id !== d.device_id || phase === "choose" || phase === "finished") return null;
  return { phase, ...backup.progress.value, pct: backup.progress.value.total ? Math.round((backup.progress.value.sent / backup.progress.value.total) * 100) : 0 };
}

const runText = (r: NonNullable<ReturnType<typeof runFor>>) =>
  r.phase === "sending"
    ? `Backup in corso · ${r.pct}% · ${r.done} di ${r.files} file`
    : r.phase === "backing-up"
      ? "Salvataggio sul server…"
      : "Backup interrotto: decidi come continuare";

// Keep each browser-USB phone's proposal in sync with its latest scan and device state.
watch(
  () => phones.value.map((d) => ({ serial: d.serial, dev: deviceFor(d), u: usbFor(d), at: usbFor(d)?.scan?.at })),
  (list) => {
    const active = new Set<string>();
    for (const { serial, dev, u } of list) {
      if (!dev || !u?.scan) continue;
      active.add(serial);
      void refreshProposal(serial, dev, u);
    }
    keepProposals(active);
  },
  { immediate: true },
);

function refreshProposals() {
  for (const d of phones.value) {
    const u = usbFor(d);
    const dev = deviceFor(d);
    if (dev && u?.scan) void refreshProposal(d.serial, dev, u, true);
  }
}

function unlinkedSummary(u: UsbPhone): string {
  if (!u.scan) return "";
  return proposalSummary(localProposal(u.scan.entries, DEFAULT_PREFS.photos));
}

function openSmartBackup(dev: Device, u: UsbPhone, serial: string) {
  const p = proposals[serial];
  backupDialog.value?.open({ device: dev, usbPhone: u, initialProposal: p?.destination === "server" ? p.proposal : null });
}

/** Opens the backup of the first phone ready for it; false when there is none (for the page header). */
function startFirst(): boolean {
  for (const d of phones.value) {
    const u = usbFor(d);
    const dev = deviceFor(d);
    if (dev && u?.scan) {
      openSmartBackup(dev, u, d.serial);
      return true;
    }
  }
  return false;
}

async function link(d: LiveDevice) {
  error.value = "";
  try {
    await linkPhone(d.serial, choice.value[d.serial] || undefined);
  } catch (e) {
    error.value = errorText(e);
  }
}

/**
 * Opens the backup of the phone of a device, after a copy that stopped: false
 * when that phone is not on this computer's USB (or not read yet). A stopped
 * copy still on screen goes back to the choices, so it starts over from a fresh
 * comparison: what already arrived is not sent again.
 */
function resume(deviceId: string): boolean {
  for (const d of phones.value) {
    const u = usbFor(d);
    const dev = deviceFor(d);
    if (dev?.id !== deviceId || !u?.scan) continue;
    if (backup.phase.value === "review" && backup.target.value?.device.id === deviceId) backToChoices();
    openSmartBackup(dev, u, d.serial);
    return true;
  }
  return false;
}

defineExpose({ startFirst, resume });

// A phone that stays «waiting for permission» with no prompt on screen is
// usually a USB debugging session left hanging (the page was reloaded during a
// copy): after a while, say so.
const waitingSince = new Map<string, number>();
const now = shallowRef(Date.now());
const ticker = setInterval(() => (now.value = Date.now()), 2000);
onBeforeUnmount(() => clearInterval(ticker));
function stuck(serial: string): boolean {
  if (!waitingSince.has(serial)) waitingSince.set(serial, Date.now());
  return now.value - waitingSince.get(serial)! > 10_000;
}
watch(
  () => phones.value.filter((d) => d.state === "unauthorized").map((d) => d.serial),
  (waiting) => {
    for (const k of [...waitingSince.keys()]) if (!waiting.includes(k)) waitingSince.delete(k);
  },
);
</script>

<template>
  <section class="live">
    <div class="section-title">
      <h2>Connessi ora</h2>
      <button class="button ghost small" @click="emit('connect')"><Icon name="plus" :size="16" />Collega un telefono</button>
    </div>
    <p v-if="error" class="error">{{ error }}</p>
    <div v-if="!phones.length && !usbProblems.length" class="panel body-sm live-empty">
      <span class="tile sm neutral"><Icon name="phone" :size="20" /></span>
      <span>
        Nessun telefono collegato in questo momento.
        <template v-if="live.wifi.available">I telefoni Android abbinati compaiono da soli quando sono sul Wi-Fi di casa con il debug wireless attivo.</template>
        Collegane uno con il cavo o abbinalo al Wi-Fi.
      </span>
    </div>
    <div class="live-grid">
      <article v-for="d in phones" :key="d.serial" class="panel live-card">
        <div class="live-head">
          <span class="tile sm"><Icon name="android" :size="20" /></span>
          <div class="live-who">
            <div class="title-md">{{ title(d) }}</div>
            <div class="body-sm">{{ [d.model !== title(d) ? d.model : "", d.os_version].filter(Boolean).join(" · ") }}</div>
          </div>
          <span class="badge live"><span class="dot" /><Icon :name="d.connection === 'usb' ? 'usb' : 'wifi'" :size="14" />{{ d.connection === "usb" ? "Cavo" : "Wi-Fi" }}</span>
        </div>

        <p v-if="d.state === 'unauthorized' && stuck(d.serial)" class="warn body-sm">
          Il telefono non risponde: di solito il debug USB è rimasto agganciato a una copia interrotta (per esempio ricaricando la
          pagina). <b>Scollega e ricollega il cavo</b>: non serve consentire di nuovo, questo computer è già autorizzato.
        </p>
        <p v-else-if="d.state === 'unauthorized'" class="warn body-sm">
          Sblocca il telefono e tocca <b>Consenti</b> sulla richiesta di debug USB. Spunta "Consenti sempre da questo computer".
          <span class="muted">Se sul telefono non compare nessuna richiesta, scollega e ricollega il cavo.</span>
        </p>
        <p v-else-if="d.state === 'locked'" class="warn body-sm">Sblocca il telefono per leggerne i dati.</p>
        <template v-else>
          <div v-if="d.battery !== undefined" class="kv">
            <span>Batteria</span><b>{{ d.battery }}%<template v-if="d.charging"> · in carica</template></b>
          </div>
          <template v-if="d.storage_total">
            <div class="kv"><span>Memoria</span><span class="mono-md">{{ bytes(d.storage_total - (d.storage_free ?? 0)) }} di {{ bytes(d.storage_total) }}</span></div>
            <div class="bar thin"><span :style="{ width: (used(d) ?? 0) + '%' }" /></div>
          </template>
        </template>
        <div class="kv body-sm"><span>Rilevato da</span><span>{{ sourceText(d) }}</span></div>

        <button v-if="runFor(d)" type="button" class="run body-sm" @click="backupDialog?.show()">
          <span class="run-text"><Icon name="sync" :size="16" />{{ runText(runFor(d)!) }}</span>
          <span v-if="runFor(d)!.phase === 'sending'" class="bar thin"><span :style="{ width: runFor(d)!.pct + '%' }" /></span>
        </button>
        <!-- Smart scan / backup proposal for phones connected via this browser's USB -->
        <div v-else-if="usbFor(d)" class="proposal body-sm">
          <template v-if="usbFor(d)!.scanning !== undefined">
            <span class="muted">Scansione delle cartelle… ({{ usbFor(d)!.scanning }} file trovati)</span>
          </template>
          <template v-else-if="usbFor(d)!.scanError">
            <span class="warn">Scansione non riuscita: {{ usbFor(d)!.scanError }}</span>
            <button type="button" class="link body-sm" @click="scanPhone(usbFor(d)!.usbSerial)">Riprova</button>
          </template>
          <template v-else-if="usbFor(d)!.scan">
            <template v-if="deviceFor(d)">
              <span v-if="proposals[d.serial]?.loading" class="muted">Confronto con l'archivio…</span>
              <template v-else-if="proposals[d.serial]?.error">
                <span class="warn">{{ proposals[d.serial]!.error }}</span>
                <button type="button" class="link body-sm" @click="refreshProposals">Riprova</button>
              </template>
              <template v-else-if="proposals[d.serial]?.proposal">
                <div class="proposal-main">
                  <b>{{ proposalSummary(proposals[d.serial]!.proposal!) }}</b>
                  <span v-if="proposals[d.serial]!.destination === 'folder'" class="muted">
                    · {{ proposals[d.serial]!.proposal!.compared ? "confronto con la cartella del PC" : "backup su questo PC" }}
                  </span>
                </div>
                <div v-if="savedSections(proposals[d.serial]!.proposal!).length && proposalSummary(proposals[d.serial]!.proposal!) !== 'Tutto già salvato'" class="muted">
                  Già salvati: {{ savedSections(proposals[d.serial]!.proposal!).join(", ") }}
                </div>
                <div class="proposal-sub muted">
                  <span>{{ deviceFor(d)!.last_backup_at ? `Ultimo backup sul server: ${relativeDay(deviceFor(d)!.last_backup_at)}` : "Nessun backup sul server" }}</span>
                  <button type="button" class="link body-sm" @click="scanPhone(usbFor(d)!.usbSerial)">Riscansiona</button>
                </div>
              </template>
            </template>
            <span v-else class="muted">{{ unlinkedSummary(usbFor(d)!) }} · collega per avviare il backup</span>
          </template>
        </div>

        <div class="live-foot">
          <template v-if="deviceFor(d)">
            <RouterLink class="link-strong" :to="`/archivio/${encodeURIComponent(deviceFor(d)!.name)}`">Archivio</RouterLink>
            <button v-if="runFor(d)" type="button" class="button small" @click="backupDialog?.show()">Mostra backup</button>
            <button
              v-else-if="usbFor(d)"
              type="button"
              class="button small"
              :disabled="d.state !== 'ready' || !usbFor(d)!.scan || backup.running.value"
              :title="backup.running.value ? 'C\'è già un backup in corso' : undefined"
              @click="openSmartBackup(deviceFor(d)!, usbFor(d)!, d.serial)"
            >
              Avvia backup
            </button>
            <RouterLink v-else class="button small" :to="{ path: '/carica', query: { device: deviceFor(d)!.name } }">Avvia backup</RouterLink>
          </template>
          <template v-else-if="d.state === 'ready'">
            <label class="sr-only" :for="`link-${d.serial}`">Dispositivo</label>
            <select :id="`link-${d.serial}`" v-model="choice[d.serial]">
              <option value="">Nuovo dispositivo</option>
              <option v-for="x in unlinkedDevices" :key="x.id" :value="x.id">{{ x.name }}</option>
            </select>
            <button class="small" @click="link(d)">Collega</button>
          </template>
        </div>
      </article>
      <article v-for="p in usbProblems" :key="p.usbSerial" class="panel live-card">
        <div class="live-head">
          <span class="tile sm neutral"><Icon name="usb" :size="20" /></span>
          <div class="live-who"><div class="title-md">{{ p.label }}</div><div class="body-sm">USB di questo computer</div></div>
        </div>
        <p class="body-sm" :class="p.state === 'connecting' ? 'muted' : 'warn'">{{ p.state === "connecting" ? "Connessione…" : p.message }}</p>
      </article>
    </div>
    <PhoneBackupDialog ref="backupDialog" @done="refreshProposals" />
  </section>
</template>

<style scoped>
.live { margin-bottom: var(--gap-lg); }
.live-empty { display: flex; align-items: center; gap: var(--gap-md); }
.live-grid { display: grid; grid-template-columns: repeat(auto-fill, minmax(260px, 1fr)); gap: var(--gap-md); }
.live-card { display: flex; flex-direction: column; gap: var(--gap-sm); }
.live-head { display: flex; align-items: flex-start; gap: var(--gap-sm); }
.live-who { flex: 1; min-width: 0; overflow-wrap: anywhere; }
.proposal {
  padding: 0.55rem 0.7rem;
  border-radius: var(--r-md);
  background: var(--surface-low);
  border: 1px solid var(--outline-variant);
  display: flex;
  flex-direction: column;
  gap: 2px;
}
.proposal-main { overflow-wrap: anywhere; }
.run {
  display: flex; flex-direction: column; align-items: stretch; gap: 6px; text-align: left; width: 100%;
  padding: 0.6rem 0.75rem; border-radius: var(--r-md); border: 1px solid var(--primary);
  background: var(--secondary-container); color: var(--on-secondary-container); font-weight: 500; min-height: 0;
}
.run-text { display: flex; align-items: center; gap: 6px; }
.run .link-strong { align-self: flex-end; }
.proposal-sub { display: flex; align-items: baseline; justify-content: space-between; gap: var(--gap-sm); flex-wrap: wrap; }
.live-foot { display: flex; align-items: center; justify-content: space-between; gap: var(--gap-sm); margin-top: auto; padding-top: var(--gap-sm); border-top: 1px solid var(--outline-variant); }
.live-foot select { flex: 1; min-width: 0; margin: 0; }
.badge.live { display: inline-flex; align-items: center; gap: 4px; }
.sr-only { position: absolute; width: 1px; height: 1px; overflow: hidden; clip: rect(0 0 0 0); }
</style>
