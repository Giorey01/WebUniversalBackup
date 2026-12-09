<script setup lang="ts">
import { computed, reactive, shallowRef, useTemplateRef, watch } from "vue";
import { errorText, type Device, type LiveDevice } from "../api/client";
import { bytes, relativeDay } from "../lib/format";
import { live, linkPhone } from "../lib/live";
import { overview } from "../lib/overview";
import { localProposal, proposalSummary, propose, type Proposal } from "../lib/phoneBackup";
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

interface ProposalState {
  key: string;
  loading: boolean;
  proposal?: Proposal;
  error?: string;
}
const proposals = reactive<Record<string, ProposalState>>({});
const proposalSeq = new Map<string, number>();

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

function prefsFor(dev: Device | undefined) {
  return dev?.backup_prefs ?? DEFAULT_PREFS;
}

function proposalKey(dev: Device, scanAt: number): string {
  const p = prefsFor(dev);
  return `${dev.id}|${dev.name}|${dev.last_backup_at ?? ""}|${dev.plain_files}|${p.mode}|${p.photos}|${scanAt}`;
}

async function computeProposal(serial: string, dev: Device, usbPhone: UsbPhone, key: string) {
  const scan = usbPhone.scan;
  if (!scan) return;
  const seq = (proposalSeq.get(serial) ?? 0) + 1;
  proposalSeq.set(serial, seq);
  proposals[serial] = { key, loading: true, proposal: proposals[serial]?.proposal };
  try {
    const p = await propose(dev.name, scan.entries, prefsFor(dev));
    if (proposalSeq.get(serial) !== seq) return;
    proposals[serial] = { key, loading: false, proposal: p };
  } catch (e) {
    if (proposalSeq.get(serial) !== seq) return;
    proposals[serial] = { key, loading: false, error: errorText(e) };
  }
}

// Keep each browser-USB phone's proposal in sync with its latest scan and device state.
watch(
  () =>
    phones.value.map((d) => {
      const u = usbFor(d);
      const dev = deviceFor(d);
      return { serial: d.serial, dev, u, scanAt: u?.scan?.at, key: dev && u?.scan ? proposalKey(dev, u.scan.at) : "" };
    }),
  (list) => {
    const active = new Set<string>();
    for (const item of list) {
      if (!item.dev || !item.u?.scan) continue;
      active.add(item.serial);
      if (proposals[item.serial]?.key !== item.key) {
        void computeProposal(item.serial, item.dev, item.u, item.key);
      }
    }
    for (const s of Object.keys(proposals)) {
      if (!active.has(s)) delete proposals[s];
    }
  },
  { immediate: true },
);

function refreshProposals() {
  for (const d of phones.value) {
    const u = usbFor(d);
    const dev = deviceFor(d);
    if (dev && u?.scan) {
      void computeProposal(d.serial, dev, u, proposalKey(dev, u.scan.at));
    }
  }
}

function unlinkedSummary(u: UsbPhone): string {
  if (!u.scan) return "";
  return proposalSummary(localProposal(u.scan.entries, DEFAULT_PREFS.photos), DEFAULT_PREFS.sections);
}

function openSmartBackup(dev: Device, u: UsbPhone, serial: string) {
  backupDialog.value?.open({ device: dev, usbPhone: u, initialProposal: proposals[serial]?.proposal ?? null });
}

async function link(d: LiveDevice) {
  error.value = "";
  try {
    await linkPhone(d.serial, choice.value[d.serial] || undefined);
  } catch (e) {
    error.value = errorText(e);
  }
}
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

        <p v-if="d.state === 'unauthorized'" class="warn body-sm">
          Sblocca il telefono e tocca <b>Consenti</b> sulla richiesta di debug USB. Spunta "Consenti sempre da questo computer".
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

        <!-- Smart scan / backup proposal for phones connected via this browser's USB -->
        <div v-if="usbFor(d)" class="proposal body-sm">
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
                  <b>{{ proposalSummary(proposals[d.serial]!.proposal!, prefsFor(deviceFor(d)).sections) }}</b>
                </div>
                <div class="proposal-sub muted">
                  <span>{{ deviceFor(d)!.last_backup_at ? `Ultimo backup: ${relativeDay(deviceFor(d)!.last_backup_at)}` : "Nessun backup ancora" }}</span>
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
            <button
              v-if="usbFor(d)"
              type="button"
              class="button small"
              :disabled="!usbFor(d)!.scan"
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
.proposal-sub { display: flex; align-items: baseline; justify-content: space-between; gap: var(--gap-sm); flex-wrap: wrap; }
.live-foot { display: flex; align-items: center; justify-content: space-between; gap: var(--gap-sm); margin-top: auto; padding-top: var(--gap-sm); border-top: 1px solid var(--outline-variant); }
.live-foot select { flex: 1; min-width: 0; margin: 0; }
.badge.live { display: inline-flex; align-items: center; gap: 4px; }
.sr-only { position: absolute; width: 1px; height: 1px; overflow: hidden; clip: rect(0 0 0 0); }
</style>
