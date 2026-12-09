<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, shallowRef, triggerRef } from "vue";
import { useRoute } from "vue-router";
import { overview, refreshOverview } from "../lib/overview";
import { session } from "../lib/session";
import { api, unwrap, errorText, type Job, type StorageMode } from "../api/client";
import { bytes } from "../lib/format";
import {
  destination, followJob, forgetSavedUpload, itemsFor, Planner, recoverUpload, savedUpload, Uploader,
  type Item, type Recovery,
} from "../lib/uploader";
import JobCard from "../components/JobCard.vue";
import Icon from "../components/Icon.vue";
import ProgressBar from "../components/ProgressBar.vue";

const route = useRoute();
// The route is signed-in only; preferences and the saved upload belong to this user.
const owner = session.user?.id ?? "";
const pref = (name: string) => `wub.${name}:${owner}`;
const saved = savedUpload(owner);

const device = shallowRef(saved?.device ?? (route.query.device as string | undefined) ?? localStorage.getItem(pref("device")) ?? "");
const mode = shallowRef<StorageMode>(saved?.mode ?? (localStorage.getItem(pref("mode")) as StorageMode | null) ?? "plain");
const preview = shallowRef<Job | null>(null);
const items = shallowRef<Item[]>([]);
const phase = shallowRef<"choose" | "sending" | "sent" | "backing-up" | "finished">("choose");
const error = shallowRef("");
const job = shallowRef<Job | null>(null);
const recovery = shallowRef<Recovery>({ state: "none" });
const resuming = shallowRef(saved !== null);
let uploader: Uploader | null = null;
let stopFollowing: (() => void) | null = null;

onMounted(() => refreshOverview().catch(() => {}));

// The plan answers for one destination, mode and selection; changing any of them
// makes it outdated (planner.valid() returns null) without touching the items.
const planVersion = shallowRef(0);
const planner = new Planner(
  () => ({ device: device.value, mode: mode.value, items: items.value }),
  () => planVersion.value++,
);
const plan = computed(() => {
  void planVersion.value;
  return planner.valid();
});
const checking = computed(() => {
  void planVersion.value;
  return planner.checking;
});
const checked = computed(() => {
  const s = plan.value?.summary;
  return s
    ? `${s.new} nuovi, ${s.changed} modificati (la versione precedente viene conservata), ` +
        `${s.unchanged} già presenti e saltati. Da inviare: ${bytes(s.bytes_to_send)}.`
    : "";
});

/** The state shown for an item: before sending, "unchanged" comes only from a plan that still applies. */
function shownState(i: Item) {
  if (phase.value === "choose" && (i.state === "waiting" || i.state === "unchanged")) {
    return plan.value?.unchanged.has(i.path) ? "unchanged" : "waiting";
  }
  return i.state;
}

const total = computed(() => items.value.reduce((n, i) => n + i.file.size, 0));
const sent = computed(() => items.value.reduce((n, i) => n + i.sent, 0));
const counts = computed(() => {
  const c = { done: 0, rejected: 0, error: 0, unchanged: 0, conflict: 0 };
  for (const i of items.value) {
    const st = shownState(i);
    if (st in c) c[st as keyof typeof c]++;
  }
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
}

// Like rsync -n: asks which files the server already has, without sending anything.
async function check() {
  error.value = "";
  try {
    await planner.check();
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

/** Sends the selection. With fresh, to a new upload (after a conflict with the saved one). */
async function send(fresh = false) {
  error.value = "";
  phase.value = "sending";
  localStorage.setItem(pref("device"), device.value);
  localStorage.setItem(pref("mode"), mode.value);
  try {
    // Inputs are disabled from here on, so this is the decision for this queue:
    // the plan of the current choice (waiting for one in flight), or none.
    const skip = mode.value === "plain" ? await planner.skipSet() : new Set<string>();
    if (fresh) {
      for (const i of items.value) Object.assign(i, { state: "waiting", sent: 0, message: undefined, serverId: undefined });
    }
    uploader = new Uploader(owner, items.value, () => triggerRef(items));
    await uploader.open(device.value, mode.value, { fresh });
    recovery.value = { state: "none" };
    resuming.value = false;
    await uploader.run(skip);
    triggerRef(items);
    phase.value = "sent";
  } catch (e) {
    error.value = errorText(e);
    phase.value = "choose";
  }
}

function follow(j: Job) {
  job.value = j;
  preview.value = null;
  phase.value = "backing-up";
  stopFollowing?.();
  stopFollowing = followJob(j.id, (u) => {
    job.value = u;
    if (!["queued", "running", "canceling"].includes(u.status)) {
      refreshOverview().catch(() => {});
      reconcile();
    }
  });
}

/** Brings the page in line with what the server says about the saved upload. */
async function reconcile() {
  try {
    const r = await recoverUpload(owner);
    recovery.value = r;
    switch (r.state) {
      case "backing-up": {
        uploader = new Uploader(owner, []);
        uploader.adopt(r.upload);
        const j = await unwrap(api.GET("/v1/jobs/{id}", { params: { path: { id: r.jobId } } }));
        if (job.value?.id !== j.id || phase.value !== "backing-up") follow(j);
        break;
      }
      case "done":
        resuming.value = false;
        if (!job.value && r.jobId) job.value = await unwrap(api.GET("/v1/jobs/{id}", { params: { path: { id: r.jobId } } }));
        phase.value = "finished";
        break;
      case "open":
        uploader = new Uploader(owner, items.value, () => triggerRef(items));
        uploader.adopt(r.upload);
        device.value = r.upload.device_name;
        mode.value = r.upload.mode;
        resuming.value = true;
        if (phase.value === "backing-up") phase.value = "choose";
        break;
      case "none":
        resuming.value = false;
        if (phase.value === "backing-up") phase.value = "finished";
    }
  } catch (e) {
    error.value = errorText(e);
  }
}

onMounted(() => {
  if (saved) reconcile();
});

async function backup() {
  if (!uploader) return;
  error.value = "";
  try {
    follow(await uploader.commit());
  } catch (e) {
    error.value = errorText(e);
    await reconcile(); // the server may have accepted it and the answer got lost
  }
}

const retryText = computed(() => {
  const r = recovery.value;
  if (r.state !== "open" || !r.retry) return "";
  const why = r.failedJob?.error ? ` (${r.failedJob.error})` : "";
  return `Il backup non è stato completato${why}. ${r.complete} file sono già sul server: puoi riprovare senza inviarli di nuovo.`;
});

function startOver() {
  forgetSavedUpload(owner);
  stopFollowing?.();
  resuming.value = false;
  recovery.value = { state: "none" };
  items.value = [];
  job.value = null;
  preview.value = null;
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
  conflict: "versione diversa",
};
</script>

<template>
  <header class="page-head">
    <div>
      <h1>Avvia un backup</h1>
      <p>Apri questa pagina dal telefono, scegli foto e cartelle e inviale al server.</p>
    </div>
  </header>

  <div v-if="retryText && phase === 'choose'" class="card" role="status">
    <strong>{{ retryText }}</strong>
    <div class="row">
      <button @click="backup">Riprova il backup</button>
      <button class="secondary" @click="startOver">Ricomincia da capo</button>
    </div>
  </div>

  <div v-else-if="resuming && phase === 'choose'" class="card">
    <strong>Hai un caricamento non finito.</strong>
    <p class="muted">
      Seleziona di nuovo gli stessi file: quelli già arrivati vengono saltati e gli altri ripartono da dove si erano fermati.
    </p>
    <button class="secondary" @click="startOver">Ricomincia da capo</button>
  </div>

  <div v-if="phase === 'choose' || phase === 'sending'" class="card">
    <label for="device">Nome del dispositivo</label>
    <input id="device" v-model="device" list="known-devices" placeholder="per esempio: iPhone di Giulia" maxlength="64" :disabled="phase !== 'choose'" />
    <datalist id="known-devices"><option v-for="d in overview.devices ?? []" :key="d.id" :value="d.name" /></datalist>

    <fieldset class="modes" :disabled="phase !== 'choose'">
      <label><input type="radio" value="plain" v-model="mode" />
        <span><strong>Copia semplice</strong><br /><span class="muted">I file restano come sono, in una cartella per dispositivo: li apri subito. Non si cancella mai niente; se un file cambia, la versione vecchia viene conservata.</span></span>
      </label>
      <label><input type="radio" value="encrypted" v-model="mode" />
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
      <button v-if="mode === 'plain' && !checked" class="secondary" :disabled="checking" @click="check">
        {{ checking ? "Controllo in corso…" : "Controlla cosa manca" }}
      </button>
      <button @click="send()" :disabled="counts.unchanged === items.length">Invia al server</button>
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
      <span v-if="counts.conflict" class="warn"> {{ counts.conflict }} diversi da quelli del caricamento non finito, non inviati.</span>
    </p>
    <p v-if="counts.conflict" class="muted">
      Il caricamento non finito contiene altre versioni di alcuni file. Il server lo conserva finché non scade; per inviare questi file
      avvia un nuovo caricamento, che invierà di nuovo tutta la selezione.
    </p>
    <p v-if="counts.rejected || counts.error" class="muted">
      Puoi riprovare a inviare quelli con errori, oppure fare il backup adesso: ciò che manca verrà elencato come escluso.
    </p>
    <div class="row">
      <button @click="backup">Fai il backup</button>
      <button class="secondary" @click="simulate">Simula (non salva niente)</button>
      <button v-if="counts.error" class="secondary" @click="send()">Riprova gli errori</button>
      <button v-if="counts.conflict" class="secondary" @click="send(true)">Avvia un nuovo caricamento</button>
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
      <RouterLink class="button secondary" :to="{ path: `/archivio/${encodeURIComponent(destination(device))}`, query: { vista: mode === 'plain' ? 'chiaro' : 'cifrati' } }">Vedi i file</RouterLink>
      <button class="secondary" @click="startOver">Carica altri file</button>
    </div>
  </template>

  <table v-if="items.length && phase !== 'backing-up' && phase !== 'finished'" class="card">
    <tbody>
      <tr v-for="i in items" :key="i.path">
        <td class="code">{{ i.path }}<div v-if="i.message" class="muted">{{ i.message }}</div></td>
        <td class="num">{{ bytes(i.file.size) }}</td>
        <td class="num" :class="{ ok: shownState(i) === 'done', muted: shownState(i) === 'unchanged', warn: shownState(i) === 'rejected' || shownState(i) === 'conflict', error: shownState(i) === 'error' }">
          {{ shownState(i) === "sending" ? Math.floor((i.sent / (i.file.size || 1)) * 100) + "%" : stateText[shownState(i)] }}
        </td>
      </tr>
    </tbody>
  </table>
</template>
