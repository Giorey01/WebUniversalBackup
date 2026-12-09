<script setup lang="ts">
import { computed, onBeforeUnmount, ref, shallowRef, triggerRef } from "vue";
import { errorText, type Job } from "../api/client";
import { bytes } from "../lib/format";
import { followJob, forgetSavedUpload, itemsFor, savedUpload, Uploader, type Item } from "../lib/uploader";
import JobCard from "../components/JobCard.vue";

const device = ref(savedUpload()?.device ?? localStorage.getItem("wub.device") ?? "");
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
  const c = { done: 0, rejected: 0, error: 0 };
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
}

async function send() {
  error.value = "";
  phase.value = "sending";
  localStorage.setItem("wub.device", device.value);
  uploader = new Uploader(items.value, () => triggerRef(items));
  try {
    await uploader.open(device.value);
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
    phase.value = "backing-up";
    resuming.value = false;
    stopFollowing = followJob(j.id, (u) => (job.value = u));
  } catch (e) {
    error.value = errorText(e);
  }
}

function startOver() {
  forgetSavedUpload();
  resuming.value = false;
  items.value = [];
  job.value = null;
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
};
</script>

<template>
  <h1>Carica dal telefono</h1>

  <div v-if="resuming && phase === 'choose'" class="card">
    <strong>Hai un caricamento non finito.</strong>
    <p class="muted">
      Seleziona di nuovo gli stessi file: quelli già arrivati vengono saltati e gli altri ripartono da dove si erano fermati.
    </p>
    <button class="secondary" @click="startOver">Ricomincia da capo</button>
  </div>

  <div v-if="phase === 'choose' || phase === 'sending'" class="card">
    <label for="device">Nome del dispositivo</label>
    <input id="device" v-model="device" placeholder="per esempio: iPhone di Giulia" maxlength="64" :disabled="phase !== 'choose'" />

    <div class="row">
      <label class="button secondary">
        Scegli foto e file
        <input type="file" multiple hidden @change="choose" :disabled="phase !== 'choose'" />
      </label>
      <label class="button secondary">
        Scegli una cartella
        <input type="file" webkitdirectory hidden @change="choose" :disabled="phase !== 'choose'" />
      </label>
      <button v-if="items.length && phase === 'choose'" class="link" @click="clear">Svuota</button>
    </div>

    <p v-if="items.length" class="muted">{{ items.length }} file · {{ bytes(total) }}</p>
    <div class="row" v-if="items.length && phase === 'choose'">
      <button @click="send">Invia al server</button>
    </div>
    <template v-if="phase === 'sending'">
      <progress :value="sent" :max="total || 1" />
      <p class="muted">Inviati {{ bytes(sent) }} di {{ bytes(total) }}. Tieni aperta questa pagina.</p>
    </template>
  </div>

  <div v-if="phase === 'sent'" class="card">
    <p>
      <strong>{{ counts.done }} file arrivati.</strong>
      <span v-if="counts.rejected" class="warn"> {{ counts.rejected }} rifiutati.</span>
      <span v-if="counts.error" class="error"> {{ counts.error }} con errori.</span>
    </p>
    <p v-if="counts.rejected || counts.error" class="muted">
      Puoi riprovare a inviare quelli con errori, oppure fare il backup adesso: ciò che manca verrà elencato come escluso.
    </p>
    <div class="row">
      <button @click="backup">Fai il backup</button>
      <button v-if="counts.error" class="secondary" @click="send">Riprova gli errori</button>
    </div>
  </div>

  <p v-if="error" class="error">{{ error }}</p>

  <template v-if="job">
    <JobCard :job="job" />
    <div class="row">
      <RouterLink class="button secondary" to="/backup">Vedi i backup</RouterLink>
      <button class="secondary" @click="startOver">Carica altri file</button>
    </div>
  </template>

  <table v-if="items.length && phase !== 'backing-up'" class="card">
    <tbody>
      <tr v-for="i in items" :key="i.path">
        <td class="code">{{ i.path }}<div v-if="i.message" class="muted">{{ i.message }}</div></td>
        <td class="num">{{ bytes(i.file.size) }}</td>
        <td class="num" :class="{ ok: i.state === 'done', warn: i.state === 'rejected', error: i.state === 'error' }">
          {{ i.state === "sending" ? Math.floor((i.sent / (i.file.size || 1)) * 100) + "%" : stateText[i.state] }}
        </td>
      </tr>
    </tbody>
  </table>
</template>
