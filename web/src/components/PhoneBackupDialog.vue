<script setup lang="ts">
import { computed, nextTick, shallowRef, useTemplateRef, watch } from "vue";
import { bytes, relativeDay } from "../lib/format";
import { localFolderSupported } from "../lib/localFolder";
import {
  allowFolder,
  backToChoices,
  backup,
  chooseFolder,
  choicesChanged,
  commit,
  destination,
  finishWithErrors,
  mode,
  open as openBackup,
  photos,
  retryErrors,
  runSend,
  sections,
  selectMissing,
  start,
  stop,
  toggleSection,
  type BackupTarget,
  type SourceFactory,
} from "../lib/phoneBackupSession";
import { SECTIONS, type SectionId } from "../lib/phoneSections";
import Icon from "./Icon.vue";
import JobCard from "./JobCard.vue";
import ProgressBar from "./ProgressBar.vue";

// «Che backup vuoi fare?»: what to save, where (server or a folder of this
// computer) and how. The backup itself lives in phoneBackupSession: closing this
// window or changing page does not stop it.
export type { BackupTarget };

const props = defineProps<{ sourceFactory?: SourceFactory }>();
const emit = defineEmits<{ done: [] }>();

const PREVIEW_LIMIT = 15;
const dialog = useTemplateRef<HTMLDialogElement>("dialog");
const simulating = shallowRef(false);

const {
  device, proposal, planning, phase, job, error, busy, folder, selectedTotals, toCopy, nothingToSend,
  counts, progress, problemItems, sendingNow, layoutChangeWarning,
} = backup;

const toFolder = computed(() => destination.value === "folder");
const missing = computed(() => {
  const p = proposal.value;
  return p ? p.sections.filter((s) => (p.compared ? s.toSend : s.files) > 0).map((s) => s.id) : [];
});
const missingUnticked = computed(() => missing.value.some((id) => !sections.value.includes(id)));
const rows = computed(() => proposal.value?.sections ?? SECTIONS.map((x) => ({ id: x.id, label: x.label, files: 0, bytes: 0, toSend: 0, bytesToSend: 0 })));
const folderName = computed(() => folder.value?.handle.name ?? "");
const startLabel = computed(() => (toFolder.value ? "Copia sul PC" : "Avvia backup"));
const canStart = computed(() => !planning.value && !busy.value && !nothingToSend.value && (!toFolder.value || !!folder.value));

// Compare again when the user changes a choice (not when open() fills them in).
const onChoice = () => void nextTick(choicesChanged);
watch(backup.finished, () => emit("done"));

function hasSection(id: SectionId) {
  return sections.value.includes(id);
}

/** Opens the window for a phone; while a backup runs, shows that one. */
function open(target: BackupTarget) {
  simulating.value = false;
  openBackup(target);
  if (!dialog.value?.open) dialog.value?.showModal();
}

/** Shows the window again on the backup in progress. */
function show() {
  if (!dialog.value?.open) dialog.value?.showModal();
}

function close() {
  dialog.value?.close();
}

defineExpose({ open, show, close });
</script>

<template>
  <dialog ref="dialog" class="sheet backup-sheet" aria-labelledby="phone-backup-title">
    <div class="sheet-head">
      <div>
        <h2 id="phone-backup-title" class="title-lg">{{ phase === "choose" ? "Che backup vuoi fare?" : "Backup del telefono" }}</h2>
        <p v-if="device" class="body-sm muted">
          <b>{{ device.name }}</b>
          <template v-if="device.last_backup_at"> · ultimo backup sul server {{ relativeDay(device.last_backup_at) }}</template>
          <template v-else> · nessun backup sul server</template>
        </p>
      </div>
      <button class="icon-btn" aria-label="Chiudi" @click="close"><Icon name="x" :size="18" /></button>
    </div>

    <!-- Choose: where, what, how -->
    <template v-if="phase === 'choose'">
      <fieldset class="dest">
        <legend class="label-head">Dove salvare</legend>
        <label class="dest-opt">
          <input v-model="destination" type="radio" value="server" @change="onChoice" />
          <Icon name="server" :size="20" />
          <span><strong>Sul server</strong><br /><span class="muted body-sm">Nell'archivio di WebUniversalBackup, da tutti i dispositivi.</span></span>
        </label>
        <label class="dest-opt" :class="{ off: !localFolderSupported }">
          <input v-model="destination" type="radio" value="folder" @change="onChoice" :disabled="!localFolderSupported" />
          <Icon name="laptop" :size="20" />
          <span>
            <strong>Su questo PC</strong><br />
            <span class="muted body-sm">
              {{ localFolderSupported ? "In una cartella che scegli tu, file apribili subito." : "Serve Chrome o Edge su computer." }}
            </span>
          </span>
        </label>
      </fieldset>

      <div v-if="toFolder" class="folder-box body-sm">
        <template v-if="folder">
          <Icon name="folder" :size="18" />
          <span class="folder-name">
            <b>{{ folderName }}</b> / {{ device?.name }}
            <span v-if="!folder.writable" class="warn"> · serve il tuo permesso</span>
          </span>
          <button v-if="!folder.writable" type="button" class="button small" @click="allowFolder">Consenti</button>
          <button type="button" class="link body-sm" @click="chooseFolder">Cambia</button>
        </template>
        <template v-else>
          <span>Scegli la cartella del PC dove copiare il telefono.</span>
          <button type="button" class="button small" @click="chooseFolder"><Icon name="folder" :size="16" />Scegli cartella</button>
        </template>
      </div>

      <fieldset class="sections">
        <legend class="label-head row flush spread">
          <span>Cosa salvare</span>
          <button v-if="missingUnticked" type="button" class="link body-sm" @click="selectMissing">Seleziona tutto ciò che manca</button>
        </legend>
        <label v-for="s in rows" :key="s.id" class="sec-row" :class="{ empty: s.files === 0 }">
          <input type="checkbox" :checked="hasSection(s.id)" :disabled="s.files === 0" @change="toggleSection(s.id, ($event.target as HTMLInputElement).checked)" />
          <span class="sec-name">{{ s.label }}</span>
          <span class="sec-stat body-sm">
            <template v-if="planning && !proposal">Controllo…</template>
            <template v-else-if="s.files === 0"><span class="muted">Nessun file</span></template>
            <template v-else-if="proposal?.compared && s.toSend === 0"><span class="badge ok-badge"><Icon name="check" :size="12" />già salvati</span> <span class="muted">{{ s.files }} file</span></template>
            <template v-else-if="proposal?.compared"><b>{{ s.toSend }}</b> da salvare<span class="muted"> su {{ s.files }} · {{ bytes(s.bytesToSend) }}</span></template>
            <template v-else><b>{{ s.files }}</b> file<span class="muted"> · {{ bytes(s.bytes) }}</span></template>
          </span>
        </label>
      </fieldset>

      <p v-if="proposal && proposal.invalid.length" class="warn body-sm">
        {{ proposal.invalid.length }} file hanno un percorso troppo lungo per l'archivio e verranno esclusi.
      </p>

      <details class="more">
        <summary class="label-head">Opzioni</summary>
        <fieldset v-if="!toFolder" class="modes">
          <legend class="label-head">Tipo di backup sul server</legend>
          <label>
            <input v-model="mode" type="radio" value="plain" @change="onChoice" />
            <span><strong>Copia semplice</strong><br /><span class="muted">File apribili subito. Copia solo i file nuovi o modificati.</span></span>
          </label>
          <label>
            <input v-model="mode" type="radio" value="encrypted" @change="onChoice" />
            <span><strong>Cifrato</strong><br /><span class="muted">Con versioni e deduplicazione (restic). Si sfoglia e si scarica da qui.</span></span>
          </label>
        </fieldset>
        <fieldset v-if="hasSection('photos')" class="modes">
          <legend class="label-head">Disposizione delle foto</legend>
          <label>
            <input v-model="photos" type="radio" value="album" @change="onChoice" />
            <span><strong>Divise per album</strong><br /><span class="muted">Es. <span class="code">Foto/Fotocamera/…</span>, <span class="code">Foto/Screenshot/…</span>.</span></span>
          </label>
          <label>
            <input v-model="photos" type="radio" value="date" @change="onChoice" />
            <span><strong>Tutte insieme (anno e mese)</strong><br /><span class="muted">Es. <span class="code">Foto/2026/12/…</span>.</span></span>
          </label>
        </fieldset>
      </details>

      <p v-if="layoutChangeWarning" class="warn body-sm">
        Cambiando disposizione delle foto con la copia semplice, le foto vengono ricopiate nella nuova struttura e occupano il doppio dello spazio.
      </p>

      <div class="summary-bar body-sm" aria-live="polite">
        <span v-if="planning">{{ toFolder ? "Confronto con la cartella…" : "Confronto con l'archivio…" }}</span>
        <span v-else-if="!sections.length" class="warn">Seleziona almeno una sezione.</span>
        <span v-else-if="toFolder && !folder" class="warn">Scegli la cartella del PC.</span>
        <span v-else-if="proposal?.compared && selectedTotals.toSend === 0" class="ok">
          Le sezioni scelte sono già tutte salvate.<template v-if="missingUnticked"> Mancano ancora file in altre sezioni.</template>
        </span>
        <span v-else-if="proposal?.compared">
          Da copiare: <b>{{ selectedTotals.toSend }} file ({{ bytes(selectedTotals.bytesToSend) }})</b>
          <template v-if="selectedTotals.files > selectedTotals.toSend"> · {{ selectedTotals.files - selectedTotals.toSend }} già presenti e saltati</template>
        </span>
        <span v-else-if="proposal">
          Selezionati: <b>{{ selectedTotals.files }} file ({{ bytes(selectedTotals.bytes) }})</b>
          <template v-if="toFolder"> · consenti l'accesso alla cartella per saltare quelli già copiati</template>
          <template v-else> · il server salva solo i blocchi nuovi</template>
        </span>
      </div>

      <section v-if="simulating && proposal" class="sim-box" aria-live="polite">
        <div class="row flush spread">
          <span class="badge muted">Simulazione: nulla è stato copiato</span>
          <button type="button" class="link body-sm" @click="simulating = false">Nascondi</button>
        </div>
        <p v-if="!toCopy.length" class="body-sm ok">Nessun file da copiare.</p>
        <template v-else>
          <p class="body-sm">Verrebbero copiati <b>{{ toCopy.length }} file</b>, per esempio:</p>
          <ul class="plain sim-list">
            <li v-for="p in toCopy.slice(0, PREVIEW_LIMIT)" :key="p.archivePath" class="sim-item">
              <span class="code">{{ p.archivePath }}</span><span class="num muted">{{ bytes(p.size) }}</span>
            </li>
          </ul>
          <p v-if="toCopy.length > PREVIEW_LIMIT" class="body-sm muted">… e altri {{ toCopy.length - PREVIEW_LIMIT }} file.</p>
        </template>
      </section>

      <p v-if="error" class="error">{{ error }}</p>

      <div class="row spread">
        <div class="row flush">
          <button type="button" :disabled="!canStart" @click="start(props.sourceFactory)">
            <Icon :name="toFolder ? 'download' : 'sync'" :size="18" />{{ startLabel }}
          </button>
          <button type="button" class="secondary" :disabled="planning || !proposal || !sections.length" @click="simulating = !simulating">
            {{ simulating ? "Nascondi simulazione" : "Simula" }}
          </button>
        </div>
        <button type="button" class="outline" @click="close">Annulla</button>
      </div>
    </template>

    <!-- Copying -->
    <template v-else-if="phase === 'sending'">
      <p class="body-sm">{{ toFolder ? `Copia dal telefono nella cartella «${folderName}»…` : "Lettura dei file dal telefono e invio al server…" }}</p>
      <ProgressBar :value="progress.sent" :max="progress.total || 1" :label="toFolder ? 'Copia dei file' : 'Invio dei file'" />
      <p class="body-sm muted">
        <b>{{ bytes(progress.sent) }}</b> di {{ bytes(progress.total) }} · {{ progress.done }} di {{ progress.files }} file.
        Tieni collegato il telefono e questa scheda aperta: puoi chiudere questa finestra o cambiare pagina.
      </p>
      <p v-if="sendingNow" class="code muted current-file">{{ sendingNow }}</p>
      <div class="row spread">
        <button type="button" class="outline" @click="stop"><Icon name="stop" :size="16" />Interrompi</button>
        <button type="button" class="secondary" @click="close">Continua in background</button>
      </div>
    </template>

    <!-- Stopped or with errors -->
    <template v-else-if="phase === 'review'">
      <p>
        <b>{{ counts.done }} file copiati.</b>
        <span v-if="counts.unchanged" class="muted"> {{ counts.unchanged }} già presenti.</span>
        <span v-if="counts.error" class="error"> {{ counts.error }} con errore.</span>
        <span v-if="counts.rejected" class="warn"> {{ counts.rejected }} rifiutati.</span>
        <span v-if="counts.conflict" class="warn"> {{ counts.conflict }} diversi dal caricamento precedente.</span>
        <span v-if="counts.pending" class="muted"> {{ counts.pending }} non ancora copiati.</span>
      </p>
      <p v-if="counts.conflict" class="body-sm muted">C'è un caricamento non finito con versioni diverse di alcuni file: avviane uno nuovo.</p>
      <p v-else-if="toFolder" class="body-sm muted">I file copiati restano nella cartella. Puoi riprovare quelli con errore o chiudere: al prossimo backup verranno proposti di nuovo.</p>
      <p v-else class="body-sm muted">Puoi riprovare i file con errore, oppure salvare subito quelli arrivati: i mancanti saranno elencati come esclusi.</p>
      <p v-if="error" class="error">{{ error }}</p>
      <ul v-if="problemItems.length" class="plain sim-list">
        <li v-for="i in problemItems.slice(0, 20)" :key="i.path">
          <span class="code">{{ i.path }}</span>
          <div v-if="i.message" class="body-sm muted">{{ i.message }}</div>
        </li>
      </ul>
      <div class="row">
        <button v-if="counts.error" type="button" :disabled="busy" @click="retryErrors(props.sourceFactory)">Riprova gli errori</button>
        <button v-if="counts.conflict" type="button" :disabled="busy" @click="runSend(true)">Nuovo caricamento</button>
        <button v-if="!toFolder && counts.done" type="button" :class="counts.error || counts.conflict ? 'secondary' : ''" :disabled="busy" @click="commit">Salva i file arrivati</button>
        <button v-if="toFolder" type="button" class="secondary" @click="finishWithErrors">Termina</button>
        <button type="button" class="outline" @click="backToChoices">Torna alle scelte</button>
      </div>
    </template>

    <!-- Saving on the server / done -->
    <template v-else>
      <template v-if="toFolder">
        <div class="done-box">
          <span class="tile sm"><Icon name="checkCircle" :size="20" /></span>
          <div>
            <div class="title-md">{{ counts.error ? "Copia completata con esclusioni" : "Copia completata" }}</div>
            <p class="body-sm muted">
              {{ counts.done }} file copiati in <b>{{ folderName }}/{{ device?.name }}</b> ({{ bytes(progress.sent) }}).
              <template v-if="counts.error"> {{ counts.error }} non copiati: verranno riproposti al prossimo backup.</template>
            </p>
          </div>
        </div>
      </template>
      <JobCard v-else-if="job" :job="job" />
      <p v-if="phase === 'backing-up'" class="body-sm muted">
        Il salvataggio continua sul server: puoi chiudere questa finestra e seguirlo in «Avanzamento e Log».
      </p>
      <div class="row">
        <RouterLink
          v-if="phase === 'finished' && device && !toFolder"
          class="button"
          :to="{ path: `/archivio/${encodeURIComponent(device.name)}`, query: { vista: mode === 'plain' ? 'chiaro' : 'cifrati' } }"
          @click="close"
        >
          Apri archivio
        </RouterLink>
        <RouterLink v-if="!toFolder" class="button secondary" to="/attivita" @click="close">Avanzamento e Log</RouterLink>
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
  width: min(640px, calc(100vw - 2rem));
  max-height: calc(100vh - 2rem);
  overflow-y: auto;
  background: var(--surface-lowest);
  color: var(--on-surface);
  box-shadow: var(--shadow);
}
.backup-sheet::backdrop { background: rgba(24, 29, 25, 0.35); }
.sheet-head { display: flex; align-items: flex-start; justify-content: space-between; gap: var(--gap-sm); margin-bottom: var(--gap-md); }
.sheet-head h2 { margin: 0; }
.label-head { font-size: 13px; font-weight: 600; color: var(--on-surface-variant); margin-bottom: var(--gap-xs); padding: 0; width: 100%; }
.dest { border: 0; padding: 0; margin: 0 0 var(--gap-sm); display: grid; grid-template-columns: 1fr 1fr; gap: var(--gap-sm); }
.dest legend { grid-column: 1 / -1; }
.dest-opt {
  display: flex; align-items: flex-start; gap: var(--gap-sm); margin: 0; padding: 0.7rem 0.8rem;
  border: 1.5px solid var(--outline-variant); border-radius: var(--r-md); cursor: pointer; font-weight: 400;
}
.dest-opt:has(input:checked) { border-color: var(--primary); background: var(--secondary-container); color: var(--on-secondary-container); }
.dest-opt:has(input:checked) .muted { color: inherit; }
.dest-opt.off { opacity: 0.55; cursor: not-allowed; }
.dest-opt input { width: auto; min-height: 0; margin-top: 3px; accent-color: var(--primary); }
@media (max-width: 560px) { .dest { grid-template-columns: 1fr; } }
.folder-box {
  display: flex; align-items: center; gap: var(--gap-sm); flex-wrap: wrap; margin-bottom: var(--gap-md);
  padding: 0.55rem 0.75rem; border-radius: var(--r-md); background: var(--surface-container);
}
.folder-name { flex: 1; min-width: 0; overflow-wrap: anywhere; }
.sections { border: 0; padding: 0; margin: 0 0 var(--gap-md); display: flex; flex-direction: column; gap: 6px; }
.sec-row {
  display: flex; align-items: center; gap: var(--gap-sm); margin: 0; padding: 0.55rem 0.75rem;
  border: 1px solid var(--outline-variant); border-radius: var(--r-md); background: var(--surface-low);
  cursor: pointer; font-weight: 400; color: var(--on-surface);
}
.sec-row.empty { opacity: 0.6; cursor: default; }
.sec-row:has(input:checked) { border-color: var(--primary); background: var(--secondary-container); color: var(--on-secondary-container); }
.sec-row:has(input:checked) .muted { color: inherit; opacity: 0.8; }
.sec-row input { width: auto; min-height: 0; accent-color: var(--primary); }
.sec-name { font-weight: 600; flex: 1; }
.sec-stat { text-align: right; white-space: nowrap; }
.sec-stat .muted { font-size: inherit; line-height: inherit; }
.ok-badge { display: inline-flex; align-items: center; gap: 3px; }
.more { margin-bottom: var(--gap-sm); }
.more summary { cursor: pointer; }
.modes { margin: var(--gap-sm) 0; }
.summary-bar { padding: 0.65rem 0.85rem; border-radius: var(--r-md); background: var(--surface-container); margin: var(--gap-sm) 0 var(--gap-md); }
.sim-box {
  border: 1px solid var(--outline-variant); border-radius: var(--r-lg); padding: var(--gap-md);
  background: var(--surface-low); margin-bottom: var(--gap-md); display: flex; flex-direction: column; gap: var(--gap-xs);
}
.sim-list { max-height: 220px; overflow-y: auto; }
.sim-item { display: flex; align-items: baseline; justify-content: space-between; gap: var(--gap-sm); padding: 0.35rem 0; }
.current-file { white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
.done-box { display: flex; gap: var(--gap-md); align-items: flex-start; margin-bottom: var(--gap-md); }
.done-box p { margin: 2px 0 0; }
</style>
