<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, shallowRef, triggerRef } from "vue";
import { useRoute } from "vue-router";
import { overview, refreshOverview } from "../lib/overview";
import { errorText, type Job, type StorageMode } from "../api/client";
import { bytes } from "../lib/format";
import { followJob, forgetSavedUpload, itemsFor, planPlain, savedUpload, Uploader, type Item } from "../lib/uploader";
import JobCard from "../components/JobCard.vue";
import Icon from "../components/Icon.vue";
import ProgressBar from "../components/ProgressBar.vue";

const route = useRoute();
const device = ref(savedUpload()?.device ?? (route.query.device as string) ?? localStorage.getItem("wub.device") ?? "");
onMounted(() => refreshOverview().catch(() => {}));
const mode = ref<StorageMode>(savedUpload()?.mode ?? (localStorage.getItem("wub.mode") as StorageMode) ?? "plain");
const checked = ref("");
const preview = ref<Job | null>(null);
const items = shallowRef<Item[]>([]);
const phase = ref<"choose" | "sending" | "sent" | "backing-up">("choose");
const error = ref("");
const job = ref<Job | null>(null);
const resuming = ref(savedUpload() !== null);
let uploader: Uploader | null = null;
let stopFollowing: (() => void) | null = null;

const total = computed(() => items.value.reduce((n, i) => n + i.file.size, 0));
const sent = computed(() => items.value.reduce((n, i) => n + i.sent, 0));
const counts = computed(() => {
  const c = { done: 0, rejected: 0, error: 0, unchanged: 0 };
  for (const i of items.value) if (i.state in c) c[i.state as keyof typeof c]++;
  return c;
});

function choose(e: Event) {
  const input = e.target as HTMLInputElement;
  items.value = [...items.value, ...itemsFor([...(input.files ?? [])])];
  input.value = "";
}

function clear() {
  items.value = [];
  error.value = "";
  checked.value = "";
}

// Like rsync -n: asks which files the server already has, without sending anything.
async function check() {
  error.value = "";
  try {
    const s = await planPlain(device.value || "browser", items.value);
    triggerRef(items);
    checked.value =
      `${s.new} nuovi, ${s.changed} modificati (la versione precedente viene conservata), ` +
      `${s.unchanged} già presenti e saltati. Da inviare: ${bytes(s.bytes_to_send)}.`;
  } catch (e) {
    error.value = errorText(e);
  }
}

async function simulate() {
  if (!uploader) return;
  error.value = "";
  preview.value = null;
  try {
    const j = await uploader.commit(true);
    preview.value = j;
    stopFollowing?.();
    stopFollowing = followJob(j.id, (u) => (preview.value = u));
  } catch (e) {
    error.value = errorText(e);
  }
}

async function send() {
  error.value = "";
  phase.value = "sending";
  localStorage.setItem("wub.device", device.value);
  localStorage.setItem("wub.mode", mode.value);
  uploader = new Uploader(items.value, () => triggerRef(items));
  try {
    await uploader.open(device.value, mode.value);
    await uploader.run();
    phase.value = "sent";
  } catch (e) {
    error.value = errorText(e);
    phase.value = "choose";
  }
}

async function backup() {
  if (!uploader) return;
  error.value = "";
  try {
    const j = await uploader.commit();
    job.value = j;
    preview.value = null;
    stopFollowing?.();
    phase.value = "backing-up";
    resuming.value = false;
    stopFollowing = followJob(j.id, (u) => {
      job.value = u;
      if (!["queued", "running", "canceling"].includes(u.status)) refreshOverview().catch(() => {});
    });
  } catch (e) {
    error.value = errorText(e);
  }
}

function startOver() {
  forgetSavedUpload();
  resuming.value = false;
  items.value = [];
  job.value = null;
  preview.value = null;
  checked.value = "";
  phase.value = "choose";
}

onBeforeUnmount(() => {
  uploader?.stop();
  stopFollowing?.();
});

const stateText: Record<string, string> = {
  waiting: "in attesa",
  sending: "invio…",
  done: "inviato",
  rejected: "rifiutato",
  error: "errore",
  unchanged: "già presente",
};
</script>

<template>
  <header class="page-head">
    <div>
      <h1>Avvia un backup</h1>
      <p>Apri questa pagina dal telefono, scegli foto e cartelle e inviale al server.</p>
    </div>
  </header>

  <div v-if="resuming && phase === 'choose'" class="card">
    <strong>Hai un caricamento non finito.</strong>
    <p class="muted">
      Seleziona di nuovo gli stessi file: quelli già arrivati vengono saltati e gli altri ripartono da dove si erano fermati.
    </p>
    <button class="secondary" @click="startOver">Ricomincia da capo</button>
  </div>

  <div v-if="phase === 'choose' || phase === 'sending'" class="card">
    <label for="device">Nome del dispositivo</label>
    <input id="device" v-model="device" list="known-devices" placeholder="per esempio: iPhone di Giulia" maxlength="64" :disabled="phase !== 'choose'" @input="checked = ''" />
    <datalist id="known-devices"><option v-for="d in overview.devices ?? []" :key="d.id" :value="d.name" /></datalist>

    <fieldset class="modes" :disabled="phase !== 'choose'">
      <label><input type="radio" value="plain" v-model="mode" @change="checked = ''" />
        <span><strong>Copia semplice</strong><br /><span class="muted">I file restano come sono, in una cartella per dispositivo: li apri subito. Non si cancella mai niente; se un file cambia, la versione vecchia viene conservata.</span></span>
      </label>
      <label><input type="radio" value="encrypted" v-model="mode" @change="checked = ''" />
        <span><strong>Cifrato</strong><br /><span class="muted">Backup cifrati con versioni e deduplicazione (restic). Si sfogliano e si scaricano da qui.</span></span>
      </label>
    </fieldset>

    <div class="row">
      <label class="button secondary file-button">
        <Icon name="upload" :size="18" />Scegli foto e file
        <input type="file" multiple hidden @change="choose" :disabled="phase !== 'choose'" />
      </label>
      <label class="button secondary file-button">
        <Icon name="folder" :size="18" />Scegli una cartella
        <input type="file" webkitdirectory hidden @change="choose" :disabled="phase !== 'choose'" />
      </label>
      <button v-if="items.length && phase === 'choose'" class="link" @click="clear">Svuota</button>
    </div>

    <p v-if="items.length" class="muted">{{ items.length }} file · {{ bytes(total) }}</p>
    <p v-if="checked" class="ok">{{ checked }}</p>
    <div class="row" v-if="items.length && phase === 'choose'">
      <button v-if="mode === 'plain' && !checked" class="secondary" @click="check">Controlla cosa manca</button>
      <button @click="send" :disabled="counts.unchanged === items.length">Invia al server</button>
    </div>
    <template v-if="phase === 'sending'">
      <ProgressBar :value="sent" :max="total || 1" label="Invio dei file" />
      <p class="muted">Inviati {{ bytes(sent) }} di {{ bytes(total) }}. Tieni aperta questa pagina.</p>
    </template>
  </div>

  <div v-if="phase === 'sent'" class="card">
    <p>
      <strong>{{ counts.done }} file arrivati.</strong>
      <span v-if="counts.unchanged" class="muted"> {{ counts.unchanged }} già presenti, saltati.</span>
      <span v-if="counts.rejected" class="warn"> {{ counts.rejected }} rifiutati.</span>
      <span v-if="counts.error" class="error"> {{ counts.error }} con errori.</span>
    </p>
    <p v-if="counts.rejected || counts.error" class="muted">
      Puoi riprovare a inviare quelli con errori, oppure fare il backup adesso: ciò che manca verrà elencato come escluso.
    </p>
    <div class="row">
      <button @click="backup">Fai il backup</button>
      <button class="secondary" @click="simulate">Simula (non salva niente)</button>
      <button v-if="counts.error" class="secondary" @click="send">Riprova gli errori</button>
    </div>
  </div>

  <template v-if="preview && phase === 'sent'">
    <p class="muted">Simulazione: ecco cosa farebbe il backup. Nulla è stato salvato.</p>
    <JobCard :job="preview" />
  </template>

  <p v-if="error" class="error">{{ error }}</p>

  <template v-if="job">
    <JobCard :job="job" />
    <div class="row">
      <RouterLink class="button secondary" :to="{ path: `/archivio/${encodeURIComponent(device || 'browser')}`, query: { vista: mode === 'plain' ? 'chiaro' : 'cifrati' } }">Vedi i file</RouterLink>
      <button class="secondary" @click="startOver">Carica altri file</button>
    </div>
  </template>

  <table v-if="items.length && phase !== 'backing-up'" class="card">
    <tbody>
      <tr v-for="i in items" :key="i.path">
        <td class="code">{{ i.path }}<div v-if="i.message" class="muted">{{ i.message }}</div></td>
        <td class="num">{{ bytes(i.file.size) }}</td>
        <td class="num" :class="{ ok: i.state === 'done', muted: i.state === 'unchanged', warn: i.state === 'rejected', error: i.state === 'error' }">
          {{ i.state === "sending" ? Math.floor((i.sent / (i.file.size || 1)) * 100) + "%" : stateText[i.state] }}
        </td>
      </tr>
    </tbody>
  </table>
</template>
