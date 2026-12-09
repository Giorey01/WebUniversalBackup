<script setup lang="ts">
import { computed, onBeforeUnmount, shallowRef, triggerRef, useTemplateRef, watch } from "vue";
import { errorText, type Device, type Job, type StorageMode } from "../api/client";
import { activeStatuses, bytes, relativeDay } from "../lib/format";
import { refreshOverview } from "../lib/overview";
import {
  prepareUpload,
  propose,
  savePrefs,
  sendMissing,
  totals,
  type PhoneUpload,
  type Proposal,
} from "../lib/phoneBackup";
import {
  DEFAULT_PREFS,
  SECTIONS,
  type BackupPrefs,
  type PhotoLayout,
  type Placed,
  type SectionId,
} from "../lib/phoneSections";
import { session } from "../lib/session";
import { followJob, type FileSource, type Item } from "../lib/uploader";
import { closePhoneFiles, phoneSourceFactory, type UsbPhone } from "../lib/usbPhones";
import Icon from "./Icon.vue";
import JobCard from "./JobCard.vue";
import ProgressBar from "./ProgressBar.vue";

// "Che backup vuoi fare?": shown every time before starting a smart phone
// backup over WebUSB. Pre-filled with the device's saved preferences.
export interface BackupTarget {
  device: Device;
  usbPhone: UsbPhone;
  initialProposal?: Proposal | null;
}

const props = defineProps<{
  sourceFactory?: (usbSerial: string) => Promise<(p: Placed) => FileSource>;
}>();
const emit = defineEmits<{ done: [] }>();

const PREVIEW_LIMIT = 15;

const dialog = useTemplateRef<HTMLDialogElement>("dialog");
const device = shallowRef<Device | null>(null);
const usbPhone = shallowRef<UsbPhone | null>(null);
const sections = shallowRef<SectionId[]>([...DEFAULT_PREFS.sections]);
const mode = shallowRef<StorageMode>(DEFAULT_PREFS.mode);
const photos = shallowRef<PhotoLayout>(DEFAULT_PREFS.photos);
const savedPhotos = shallowRef<PhotoLayout>(DEFAULT_PREFS.photos);

const proposal = shallowRef<Proposal | null>(null);
const planning = shallowRef(false);
const simulating = shallowRef(false);
const phase = shallowRef<"choose" | "sending" | "review" | "backing-up" | "finished">("choose");
const items = shallowRef<Item[]>([]);
const job = shallowRef<Job | null>(null);
const error = shallowRef("");
const busy = shallowRef(false);

let phoneUpload: PhoneUpload | null = null;
let stopFollowing: (() => void) | null = null;
let planSeq = 0;
let canceled = false;

const currentPrefs = computed<BackupPrefs>(() => ({
  sections: SECTIONS.map((s) => s.id).filter((id) => sections.value.includes(id)),
  mode: mode.value,
  photos: photos.value,
}));

const selectedTotals = computed(() =>
  proposal.value ? totals(proposal.value, sections.value) : { files: 0, bytes: 0, toSend: 0, bytesToSend: 0 },
);

const layoutChangeWarning = computed(
  () =>
    mode.value === "plain" &&
    sections.value.includes("photos") &&
    (device.value?.plain_files ?? 0) > 0 &&
    photos.value !== savedPhotos.value,
);

const nothingToSend = computed(
  () => !proposal.value || sections.value.length === 0 || (proposal.value.compared && selectedTotals.value.toSend === 0),
);

const toCopyList = computed(() => {
  const p = proposal.value;
  if (!p) return [];
  return p.placed.filter(
    (entry) => sections.value.includes(entry.section) && (!p.compared || !p.unchanged.has(entry.archivePath)),
  );
});

const previewFiles = computed(() => toCopyList.value.slice(0, PREVIEW_LIMIT));
const previewMore = computed(() => Math.max(0, toCopyList.value.length - PREVIEW_LIMIT));

const activeItems = computed(() => {
  const skip = mode.value === "plain" ? proposal.value?.unchanged : undefined;
  return items.value.filter((i) => i.state !== "unchanged" && !skip?.has(i.path));
});
const totalBytes = computed(() => activeItems.value.reduce((n, i) => n + i.file.size, 0));
const sentBytes = computed(() => activeItems.value.reduce((n, i) => n + i.sent, 0));
const sendingNow = computed(() => items.value.filter((i) => i.state === "sending").map((i) => i.path));

const counts = computed(() => {
  const c = { done: 0, unchanged: 0, error: 0, rejected: 0, conflict: 0, pending: 0 };
  for (const i of items.value) {
    if (i.state === "done" || i.state === "unchanged" || i.state === "error" || i.state === "rejected" || i.state === "conflict") {
      c[i.state]++;
    } else {
      c.pending++;
    }
  }
  return c;
});

const problemItems = computed(() => items.value.filter((i) => i.state === "error" || i.state === "rejected" || i.state === "conflict"));

function hasSection(id: SectionId): boolean {
  return sections.value.includes(id);
}

function toggleSection(id: SectionId, checked: boolean) {
  const set = new Set(sections.value);
  if (checked) set.add(id);
  else set.delete(id);
  sections.value = SECTIONS.map((s) => s.id).filter((s) => set.has(s));
}

async function repropose() {
  const d = device.value;
  const entries = usbPhone.value?.scan?.entries;
  if (!d || !entries) return;
  const seq = ++planSeq;
  planning.value = true;
  error.value = "";
  try {
    const res = await propose(d.name, entries, { mode: mode.value, photos: photos.value });
    if (seq !== planSeq) return;
    proposal.value = res;
  } catch (e) {
    if (seq !== planSeq) return;
    error.value = errorText(e);
  } finally {
    if (seq === planSeq) planning.value = false;
  }
}

watch([mode, photos], () => {
  if (phase.value === "choose" && device.value && usbPhone.value?.scan) {
    void repropose();
  }
});

function open(target: BackupTarget) {
  stopFollowing?.();
  stopFollowing = null;
  phoneUpload = null;
  planSeq++;
  canceled = false;

  const prefs = target.device.backup_prefs ?? DEFAULT_PREFS;
  device.value = target.device;
  usbPhone.value = target.usbPhone;
  sections.value = [...prefs.sections];
  mode.value = prefs.mode;
  photos.value = prefs.photos;
  savedPhotos.value = prefs.photos;
  phase.value = "choose";
  simulating.value = false;
  items.value = [];
  job.value = null;
  error.value = "";
  busy.value = false;

  const init = target.initialProposal;
  if (init && init.compared === (prefs.mode === "plain")) {
    proposal.value = init;
    planning.value = false;
  } else {
    proposal.value = null;
    void repropose();
  }
  dialog.value?.showModal();
}

function close() {
  dialog.value?.close();
}

function handleClose() {
  if (phase.value === "sending") {
    canceled = true;
    phoneUpload?.uploader.stop();
    void closePhoneFiles();
  }
  stopFollowing?.();
  stopFollowing = null;
}

async function startBackup() {
  if (!device.value || !usbPhone.value || !proposal.value || nothingToSend.value) return;
  error.value = "";
  busy.value = true;
  const prefs = currentPrefs.value;
  try {
    await savePrefs(device.value.id, prefs);
    savedPhotos.value = prefs.photos;
    refreshOverview().catch(() => {});

    const owner = session.user?.id ?? "";
    const buildSource = await (props.sourceFactory ?? phoneSourceFactory)(usbPhone.value.usbSerial);
    phoneUpload = prepareUpload(owner, proposal.value, prefs, buildSource, () => triggerRef(items));
    items.value = phoneUpload.items;
  } catch (e) {
    error.value = errorText(e);
    busy.value = false;
    return;
  }
  busy.value = false;
  await runSend(false);
}

async function runSend(fresh: boolean) {
  if (!phoneUpload || !device.value || !proposal.value) return;
  error.value = "";
  canceled = false;
  phase.value = "sending";
  const prefs = currentPrefs.value;
  try {
    const sentAny = await sendMissing(phoneUpload, device.value.name, proposal.value, prefs, { fresh });
    triggerRef(items);
    if (canceled) {
      phase.value = counts.value.done > 0 ? "review" : "choose";
      return;
    }
    if (!sentAny) {
      phase.value = "choose";
      return;
    }
    if (counts.value.error === 0 && counts.value.rejected === 0 && counts.value.conflict === 0) {
      await commitUpload();
    } else {
      phase.value = "review";
    }
  } catch (e) {
    error.value = errorText(e);
    phase.value = counts.value.done > 0 ? "review" : "choose";
  } finally {
    await closePhoneFiles();
  }
}

function stopTransfer() {
  canceled = true;
  phoneUpload?.uploader.stop();
  void closePhoneFiles();
}

async function commitUpload() {
  if (!phoneUpload) return;
  error.value = "";
  busy.value = true;
  try {
    const j = await phoneUpload.uploader.commit();
    job.value = j;
    phase.value = "backing-up";
    stopFollowing?.();
    stopFollowing = followJob(j.id, (u) => {
      job.value = u;
      if (!activeStatuses.includes(u.status)) {
        phase.value = "finished";
        stopFollowing?.();
        stopFollowing = null;
        refreshOverview().catch(() => {});
        emit("done");
      }
    });
  } catch (e) {
    error.value = errorText(e);
    phase.value = "review";
  } finally {
    busy.value = false;
  }
}

onBeforeUnmount(() => {
  if (phase.value === "sending") {
    canceled = true;
    phoneUpload?.uploader.stop();
    void closePhoneFiles();
  }
  stopFollowing?.();
});

defineExpose({ open, close });
</script>

<template>
  <dialog ref="dialog" class="sheet backup-sheet" aria-labelledby="phone-backup-title" @close="handleClose">
    <div class="sheet-head">
      <div>
        <h2 id="phone-backup-title" class="title-lg">Che backup vuoi fare?</h2>
        <p v-if="device" class="body-sm muted">
          <b>{{ device.name }}</b>
          <template v-if="device.last_backup_at"> · ultimo backup {{ relativeDay(device.last_backup_at) }}</template>
          <template v-else> · primo backup</template>
        </p>
      </div>
      <button class="icon-btn" aria-label="Chiudi" @click="close"><Icon name="x" :size="18" /></button>
    </div>

    <!-- Step 1: Choose sections, mode, photo layout; simulate or start -->
    <template v-if="phase === 'choose'">
      <fieldset class="sections">
        <legend class="label-head">Sezioni da includere</legend>
        <label v-for="s in proposal?.sections ?? SECTIONS.map((x) => ({ id: x.id, label: x.label, files: 0, bytes: 0, toSend: 0, bytesToSend: 0 }))" :key="s.id" class="sec-row">
          <input
            type="checkbox"
            :checked="hasSection(s.id)"
            @change="toggleSection(s.id, ($event.target as HTMLInputElement).checked)"
          />
          <span class="sec-name">{{ s.label }}</span>
          <span class="sec-stat body-sm muted">
            <template v-if="planning && !proposal">Controllo…</template>
            <template v-else-if="s.files === 0">Nessun file</template>
            <template v-else-if="proposal?.compared && s.toSend === 0">{{ s.files }} file · già salvati</template>
            <template v-else-if="proposal?.compared">
              <b>{{ s.toSend }}</b> nuovi su {{ s.files }} · {{ bytes(s.bytesToSend) }}
            </template>
            <template v-else><b>{{ s.files }}</b> file · {{ bytes(s.bytes) }}</template>
          </span>
        </label>
      </fieldset>

      <p v-if="proposal && proposal.invalid.length" class="warn body-sm">
        {{ proposal.invalid.length }} file hanno un percorso troppo lungo per l'archivio e verranno esclusi.
      </p>

      <fieldset class="modes">
        <legend class="label-head">Tipo di backup</legend>
        <label>
          <input type="radio" value="plain" v-model="mode" />
          <span>
            <strong>Copia semplice</strong><br />
            <span class="muted">File apribili subito nella cartella del dispositivo. Copia solo i file nuovi o modificati; non cancella mai niente.</span>
          </span>
        </label>
        <label>
          <input type="radio" value="encrypted" v-model="mode" />
          <span>
            <strong>Cifrato</strong><br />
            <span class="muted">Backup cifrato con versioni e deduplicazione (restic). Si sfoglia e si scarica da qui.</span>
          </span>
        </label>
      </fieldset>

      <fieldset v-if="hasSection('photos')" class="modes">
        <legend class="label-head">Disposizione delle foto</legend>
        <label>
          <input type="radio" value="album" v-model="photos" />
          <span>
            <strong>Divise per album</strong><br />
            <span class="muted">Es. <span class="code">Foto/Fotocamera/…</span>, <span class="code">Foto/Screenshot/…</span>.</span>
          </span>
        </label>
        <label>
          <input type="radio" value="date" v-model="photos" />
          <span>
            <strong>Tutte insieme (anno e mese)</strong><br />
            <span class="muted">Es. <span class="code">Foto/2026/12/…</span>. Nomi uguali da album diversi ricevono un suffisso.</span>
          </span>
        </label>
      </fieldset>

      <p v-if="layoutChangeWarning" class="warn body-sm">
        Attenzione: cambiando disposizione delle foto con la copia semplice, le foto vengono ricopiate nella nuova struttura e occupano il doppio dello spazio. Con il backup cifrato invece non occupa spazio in più.
      </p>

      <div class="summary-bar body-sm">
        <span v-if="planning" class="muted">Confronto con l'archivio in corso…</span>
        <span v-else-if="!sections.length" class="warn">Seleziona almeno una sezione.</span>
        <span v-else-if="proposal?.compared && selectedTotals.toSend === 0" class="ok">
          Tutti i file delle sezioni scelte sono già nell'archivio.
        </span>
        <span v-else-if="proposal?.compared">
          Da copiare: <b>{{ selectedTotals.toSend }} file ({{ bytes(selectedTotals.bytesToSend) }})</b>
          <template v-if="selectedTotals.files > selectedTotals.toSend">
            · {{ selectedTotals.files - selectedTotals.toSend }} già presenti e saltati
          </template>
        </span>
        <span v-else-if="proposal">
          Selezionati: <b>{{ selectedTotals.files }} file ({{ bytes(selectedTotals.bytes) }})</b> · il server salva solo i blocchi nuovi.
        </span>
      </div>

      <section v-if="simulating && proposal" class="sim-box" aria-live="polite">
        <div class="row flush spread">
          <span class="badge muted">Simulazione: nulla è stato copiato o salvato</span>
          <button type="button" class="link body-sm" @click="simulating = false">Nascondi</button>
        </div>
        <p v-if="!toCopyList.length" class="body-sm ok">Nessun file da copiare: l'archivio è già aggiornato.</p>
        <template v-else>
          <p class="body-sm">
            Verrebbero copiati <b>{{ toCopyList.length }} file</b> ({{ bytes(proposal.compared ? selectedTotals.bytesToSend : selectedTotals.bytes) }})<template v-if="proposal.compared && selectedTotals.files > selectedTotals.toSend"> e saltati {{ selectedTotals.files - selectedTotals.toSend }} già presenti</template>.
          </p>
          <ul class="plain sim-list">
            <li v-for="p in previewFiles" :key="p.archivePath" class="sim-item">
              <span class="code">{{ p.archivePath }}</span>
              <span class="num muted">{{ bytes(p.size) }}</span>
            </li>
          </ul>
          <p v-if="previewMore" class="body-sm muted">… e altri {{ previewMore }} file.</p>
        </template>
      </section>

      <p v-if="error" class="error">{{ error }}</p>

      <div class="row spread">
        <div class="row flush">
          <button type="button" :disabled="planning || busy || nothingToSend" @click="startBackup">
            <Icon name="sync" :size="18" />Avvia backup
          </button>
          <button type="button" class="secondary" :disabled="planning || !proposal || !sections.length" @click="simulating = !simulating">
            {{ simulating ? "Nascondi simulazione" : "Simula" }}
          </button>
        </div>
        <button type="button" class="outline" @click="close">Annulla</button>
      </div>
    </template>

    <!-- Step 2: Reading from phone and uploading -->
    <template v-else-if="phase === 'sending'">
      <p class="body-sm">Lettura dei file dal telefono e invio al server…</p>
      <ProgressBar :value="sentBytes" :max="totalBytes || 1" label="Invio dei file" />
      <p class="body-sm muted">
        Inviati <b>{{ bytes(sentBytes) }}</b> di {{ bytes(totalBytes) }} · {{ counts.done }} di {{ activeItems.length }} file.
        Tieni collegato il telefono e questa pagina aperta.
      </p>
      <p v-if="sendingNow.length" class="code muted current-file">{{ sendingNow[0] }}</p>
      <div class="row">
        <button type="button" class="outline" @click="stopTransfer"><Icon name="stop" :size="16" />Interrompi</button>
      </div>
    </template>

    <!-- Step 3: Partial upload / errors / conflicts review -->
    <template v-else-if="phase === 'review'">
      <p>
        <b>{{ counts.done }} file arrivati.</b>
        <span v-if="counts.unchanged" class="muted"> {{ counts.unchanged }} già presenti, saltati.</span>
        <span v-if="counts.error" class="error"> {{ counts.error }} con errore.</span>
        <span v-if="counts.rejected" class="warn"> {{ counts.rejected }} rifiutati.</span>
        <span v-if="counts.conflict" class="warn"> {{ counts.conflict }} diversi dal caricamento precedente.</span>
      </p>
      <p v-if="counts.conflict" class="body-sm muted">
        C'è un caricamento non finito con versioni diverse di alcuni file. Avvia un nuovo caricamento per inviare la selezione attuale.
      </p>
      <p v-else class="body-sm muted">
        Puoi riprovare i file con errore, oppure salvare subito i file arrivati: quelli mancanti saranno elencati come esclusi.
      </p>
      <p v-if="error" class="error">{{ error }}</p>
      <ul v-if="problemItems.length" class="plain sim-list">
        <li v-for="i in problemItems.slice(0, 20)" :key="i.path">
          <span class="code">{{ i.path }}</span>
          <div v-if="i.message" class="body-sm muted">{{ i.message }}</div>
        </li>
      </ul>
      <div class="row">
        <button v-if="counts.error" type="button" :disabled="busy" @click="runSend(false)">Riprova gli errori</button>
        <button v-if="counts.conflict" type="button" :disabled="busy" @click="runSend(true)">Nuovo caricamento</button>
        <button v-if="counts.done" type="button" :class="counts.error || counts.conflict ? 'secondary' : ''" :disabled="busy" @click="commitUpload">
          Salva i file arrivati
        </button>
        <button type="button" class="outline" @click="phase = 'choose'">Torna alle scelte</button>
      </div>
    </template>

    <!-- Step 4: Server job running / finished -->
    <template v-else>
      <JobCard v-if="job" :job="job" />
      <p v-if="phase === 'backing-up'" class="body-sm muted">
        Il salvataggio continua sul server: puoi anche chiudere questa finestra e seguirlo in «Avanzamento e Log».
      </p>
      <div class="row">
        <RouterLink
          v-if="phase === 'finished' && device"
          class="button"
          :to="{ path: `/archivio/${encodeURIComponent(device.name)}`, query: { vista: mode === 'plain' ? 'chiaro' : 'cifrati' } }"
          @click="close"
        >
          Apri archivio
        </RouterLink>
        <RouterLink class="button secondary" to="/attivita" @click="close">Avanzamento e Log</RouterLink>
        <button type="button" class="outline" @click="close">Chiudi</button>
      </div>
    </template>
  </dialog>
</template>

<style scoped>
.backup-sheet {
  border: 1px solid var(--outline-variant);
  border-radius: var(--r-xl);
  padding: var(--gap-lg);
  width: min(620px, calc(100vw - 2rem));
  max-height: calc(100vh - 2rem);
  overflow-y: auto;
  background: var(--surface-lowest);
  color: var(--on-surface);
  box-shadow: var(--shadow);
}
.backup-sheet::backdrop { background: rgba(24, 29, 25, 0.35); }
.sheet-head { display: flex; align-items: flex-start; justify-content: space-between; gap: var(--gap-sm); margin-bottom: var(--gap-md); }
.sheet-head h2 { margin: 0; }
.label-head { font-size: 13px; font-weight: 600; color: var(--on-surface-variant); margin-bottom: var(--gap-xs); padding: 0; }
.sections { border: 0; padding: 0; margin: 0 0 var(--gap-md); display: flex; flex-direction: column; gap: 6px; }
.sec-row {
  display: flex; align-items: center; gap: var(--gap-sm); margin: 0; padding: 0.55rem 0.75rem;
  border: 1px solid var(--outline-variant); border-radius: var(--r-md); background: var(--surface-low);
  cursor: pointer; font-weight: 400; color: var(--on-surface);
}
.sec-row:has(input:checked) { border-color: var(--primary); background: var(--secondary-container); color: var(--on-secondary-container); }
.sec-row:has(input:checked) .muted { color: inherit; }
.sec-row input { width: auto; min-height: 0; accent-color: var(--primary); }
.sec-name { font-weight: 600; flex: 1; }
.sec-stat { text-align: right; white-space: nowrap; }
.modes { margin-bottom: var(--gap-md); }
.summary-bar {
  padding: 0.65rem 0.85rem; border-radius: var(--r-md); background: var(--surface-container);
  margin: var(--gap-sm) 0 var(--gap-md);
}
.sim-box {
  border: 1px solid var(--outline-variant); border-radius: var(--r-lg); padding: var(--gap-md);
  background: var(--surface-low); margin-bottom: var(--gap-md); display: flex; flex-direction: column; gap: var(--gap-xs);
}
.sim-list { max-height: 220px; overflow-y: auto; }
.sim-item { display: flex; align-items: baseline; justify-content: space-between; gap: var(--gap-sm); padding: 0.35rem 0; }
.current-file { white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
</style>
