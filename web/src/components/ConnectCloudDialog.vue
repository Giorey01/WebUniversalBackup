<script setup lang="ts">
import { computed, shallowRef, useTemplateRef } from "vue";
import { api, unwrap, errorText as baseErrorText, ApiError, type CloudAccount, type CloudProvider, type CloudQuestion } from "../api/client";
import { cloud, providerInfo, providerLabel, refreshCloud } from "../lib/cloud";
import Icon from "./Icon.vue";

// «Collega un servizio cloud»: the provider's fields (Apple ID and password for
// iCloud), then rclone's questions one at a time (the two-factor code, or the
// token of OAuth services), until the account is connected.
const emit = defineEmits<{ connected: [account: CloudAccount] }>();

const dialog = useTemplateRef<HTMLDialogElement>("dialog");
const provider = shallowRef<CloudProvider | null>(null);
const name = shallowRef("");
const fields = shallowRef<Record<string, string>>({});
const account = shallowRef<CloudAccount | null>(null);
const question = shallowRef<CloudQuestion | null>(null);
const answer = shallowRef("");
const stepError = shallowRef("");
/** Where to sign in from this browser, when the admin set up the service's app. */
const loginUrl = shallowRef("");
const pasteInstead = shallowRef(false);
const error = shallowRef("");
const busy = shallowRef(false);

/** rclone's refusal, in Italian where we know it (Apple's wrong-password reply). */
function errorText(e: unknown): string {
  if (e instanceof ApiError && e.code === "cloud_connect_failed") {
    const detail = e.message.replace(/^The service refused the connection:\s*/, "");
    if (/check the account information/i.test(detail)) return "Apple non ha accettato l'Apple ID o la password. Controllali e riprova.";
    return `Il servizio ha rifiutato il collegamento: ${detail}`;
  }
  return baseErrorText(e);
}

const isApple = computed(() => provider.value?.id.startsWith("icloud") ?? false);
const done = computed(() => account.value?.status === "ready");
const qLabel = computed(() => {
  const q = question.value;
  if (!q) return "";
  if (q.name === "config_2fa") return "Codice di verifica";
  if (q.name === "config_token") return "Token di accesso";
  return q.name.replace(/^config_/, "").replace(/_/g, " ");
});
/** The command to run on a computer with a browser, from the token question. */
const authorize = computed(() => question.value?.help.match(/rclone authorize .*/)?.[0].trim() ?? "");
const copied = shallowRef(false);
async function copyAuthorize() {
  await navigator.clipboard?.writeText(authorize.value).catch(() => {});
  copied.value = true;
  setTimeout(() => (copied.value = false), 2000);
}
const stepErrorText = computed(() => {
  const e = stepError.value;
  if (question.value?.name === "config_token" && /decode/i.test(e))
    return "Il testo incollato non è un token valido: copia tutto ciò che rclone authorize stampa alla fine, dalla { alla }.";
  if (question.value?.name === "config_2fa" && e) return "Codice non accettato: controlla le cifre o aspetta un nuovo codice.";
  return e;
});
const isBool = computed(() => question.value?.type === "bool");
const choices = computed(() => (question.value && question.value.examples.length && !isBool.value ? question.value.examples : []));

/** Opens the window; with a provider id, skips the choice of the service. */
function open(providerId?: string) {
  provider.value = cloud.providers.find((p) => p.id === providerId) ?? null;
  name.value = provider.value ? providerLabel(provider.value.id) : "";
  fields.value = {};
  account.value = null;
  question.value = null;
  answer.value = "";
  stepError.value = "";
  error.value = "";
  loginUrl.value = "";
  pasteInstead.value = false;
  dialog.value?.showModal();
}

function choose(p: CloudProvider) {
  provider.value = p;
  name.value = providerLabel(p.id);
  fields.value = {};
}

function setField(key: string, value: string) {
  fields.value = { ...fields.value, [key]: value };
}

function showStep(res: { account: CloudAccount; question?: CloudQuestion; error?: string; login_url?: string }) {
  account.value = res.account;
  loginUrl.value = res.login_url ?? "";
  stepError.value = res.error ?? "";
  // An error without a new question: the same question again.
  if (res.error && !res.question && res.account.status !== "ready") return;
  question.value = res.question ?? null;
  answer.value = res.question?.name === "config_2fa" || res.question?.password ? "" : (res.question?.default ?? "");
  if (res.account.status === "ready") {
    void refreshCloud();
    emit("connected", res.account);
  }
}

async function start() {
  const p = provider.value;
  if (!p || busy.value) return;
  busy.value = true;
  error.value = "";
  try {
    showStep(await unwrap(api.POST("/v1/cloud/accounts", { body: { name: name.value.trim(), provider: p.id, fields: fields.value } })));
  } catch (e) {
    error.value = errorText(e);
  } finally {
    busy.value = false;
  }
}

async function send(value = answer.value) {
  const a = account.value;
  if (!a || busy.value) return;
  busy.value = true;
  error.value = "";
  try {
    showStep(await unwrap(api.POST("/v1/cloud/accounts/{id}/answer", { params: { path: { id: a.id } }, body: { answer: value } })));
  } catch (e) {
    error.value = errorText(e);
  } finally {
    busy.value = false;
  }
}

/** Closing halfway drops the account that is not connected yet. */
async function close() {
  const a = account.value;
  dialog.value?.close();
  if (a && a.status !== "ready") {
    await unwrap(api.DELETE("/v1/cloud/accounts/{id}", { params: { path: { id: a.id } } })).catch(() => {});
    void refreshCloud();
  }
}

defineExpose({ open });
</script>

<template>
  <dialog ref="dialog" class="sheet cloud-sheet" aria-labelledby="cloud-title" @cancel.prevent="close">
    <div class="sheet-head">
      <h2 id="cloud-title" class="title-lg">{{ provider ? `Collega ${providerLabel(provider.id)}` : "Collega un servizio cloud" }}</h2>
      <button class="icon-btn" aria-label="Chiudi" @click="close"><Icon name="x" :size="18" /></button>
    </div>

    <!-- 1. Which service -->
    <div v-if="!provider" class="prov-grid">
      <button v-for="p in cloud.providers" :key="p.id" type="button" class="prov" @click="choose(p)">
        <span class="tile sm"><Icon :name="providerInfo[p.id]?.icon ?? 'cloud'" :size="20" /></span>
        <span><strong>{{ providerLabel(p.id) }}</strong><br /><span class="muted body-sm">{{ providerInfo[p.id]?.hint }}</span></span>
      </button>
    </div>

    <!-- 2. Name and credentials -->
    <!-- autocomplete off: the browser must not fill this server's own login into another service's fields -->
    <form v-else-if="!account" autocomplete="off" @submit.prevent="start">
      <div v-if="isApple" class="note body-sm">
        <p><b>Prima di iniziare</b>, sull'iPhone:</p>
        <ul>
          <li>Impostazioni › il tuo nome › iCloud: attiva <b>«Accedi ai dati di iCloud sul web»</b>;</li>
          <li><b>Protezione avanzata dei dati</b> deve essere disattivata (con la protezione attiva Apple non permette l'accesso).</li>
        </ul>
        <p>Usa la password normale dell'Apple ID. Dopo ti arriverà un codice di verifica sui tuoi dispositivi Apple.</p>
      </div>
      <div v-else-if="provider.browser_login" class="note body-sm">
        <p>
          Dopo «Collega» si apre la pagina di accesso di {{ providerLabel(provider.id) }}: entra con il tuo account e consenti
          l'accesso in <b>sola lettura</b>. Poi torni qui da solo.
        </p>
        <p v-if="provider.id === 'google_drive'" class="muted">
          Google può avvisare che l'app «non è verificata»: è l'app di questo server. Scegli «Avanzate» e poi «Vai a …» per continuare.
        </p>
      </div>
      <div v-else-if="provider.oauth" class="note body-sm">
        <p>
          {{ providerLabel(provider.id) }} chiede l'accesso tramite il browser. Ti servirà un computer con
          <a href="https://rclone.org/downloads/" target="_blank" rel="noopener">rclone</a> installato: ti mostreremo il comando da
          lanciare e incollerai qui il risultato.
        </p>
      </div>
      <label for="cloud-name">Nome nell'archivio</label>
      <input id="cloud-name" v-model="name" maxlength="64" required placeholder="per esempio: iCloud Foto di Giulia" />
      <p class="body-sm muted">I file arrivano nell'archivio come un dispositivo con questo nome.</p>
      <template v-for="f in provider.fields" :key="f.name">
        <label :for="`cloud-${f.name}`">{{ f.name === "apple_id" ? "Apple ID (email)" : f.name === "password" ? "Password dell'Apple ID" : f.label }}</label>
        <input
          :id="`cloud-${f.name}`"
          :type="f.secret ? 'password' : f.name === 'apple_id' ? 'email' : 'text'"
          :autocomplete="f.secret ? 'new-password' : 'off'"
          data-1p-ignore
          data-lpignore="true"
          :name="`cloud-${provider.id}-${f.name}`"
          required
          :value="fields[f.name] ?? ''"
          @input="setField(f.name, ($event.target as HTMLInputElement).value)"
        />
      </template>
      <p v-if="isApple" class="body-sm muted">La password serve una volta sola per collegare l'account; il server conserva solo l'accesso cifrato con la sua chiave.</p>
      <p v-if="error" class="error">{{ error }}</p>
      <div class="row">
        <button type="submit" :disabled="busy || !name.trim()">{{ busy ? "Collegamento…" : "Collega" }}</button>
        <button type="button" class="outline" @click="provider = null">Indietro</button>
      </div>
    </form>

    <!-- 3. rclone's questions -->
    <form v-else-if="question" @submit.prevent="send()">
      <template v-if="question.name === 'config_2fa'">
        <p class="body-sm">Apple ha inviato un <b>codice di verifica a 6 cifre</b> ai tuoi dispositivi (iPhone, iPad, Mac). Scrivilo qui.</p>
      </template>
      <div v-else-if="question.name === 'config_token' && loginUrl && !pasteInstead" class="login">
        <p class="body-sm">Accedi con il tuo account e consenti l'accesso in sola lettura: poi tornerai su questa app.</p>
        <a class="button" :href="loginUrl"><Icon name="cloud" :size="18" />Accedi con {{ providerLabel(account?.provider ?? "") }}</a>
        <button type="button" class="link body-sm" @click="pasteInstead = true">Ho già un token di rclone authorize</button>
      </div>
      <template v-else-if="question.name === 'config_token' && authorize">
        <ol class="body-sm steps">
          <li>Su un computer con un browser installa <a href="https://rclone.org/downloads/" target="_blank" rel="noopener">rclone</a> (stessa versione del server, se puoi).</li>
          <li>Apri il terminale e lancia:</li>
        </ol>
        <div class="cmd"><code>{{ authorize }}</code><button type="button" class="outline small" @click="copyAuthorize">{{ copied ? "Copiato" : "Copia" }}</button></div>
        <ol class="body-sm steps" start="3">
          <li>Si apre il browser: accedi e consenti l'accesso.</li>
          <li>Incolla qui sotto tutto il testo che rclone stampa alla fine (inizia con <span class="code">{</span>).</li>
        </ol>
      </template>
      <template v-else-if="question.name === 'config_shared_client_id'">
        <p class="body-sm">
          Google sta ritirando l'accesso condiviso di rclone a Google Drive nel corso del 2026. Per ora puoi usarlo (<b>Sì</b>);
          per un collegamento che duri, crea un tuo «client ID» seguendo
          <a href="https://rclone.org/drive/#making-your-own-client-id" target="_blank" rel="noopener">questa guida</a> e rispondi <b>No</b>.
        </p>
      </template>
      <pre v-else class="help">{{ question.help }}</pre>

      <p v-if="stepError" class="error body-sm">{{ stepErrorText }}</p>

      <div v-if="question.name === 'config_token' && loginUrl && !pasteInstead" class="row">
        <button type="button" class="outline" @click="close">Annulla</button>
      </div>
      <div v-else-if="isBool" class="row">
        <button type="button" :disabled="busy" @click="send('true')">Sì</button>
        <button type="button" class="secondary" :disabled="busy" @click="send('false')">No</button>
      </div>
      <template v-else>
        <label for="cloud-answer">{{ qLabel }}</label>
        <select v-if="choices.length && question.exclusive" id="cloud-answer" v-model="answer">
          <option v-for="c in choices" :key="c.value" :value="c.value">{{ c.help || c.value }}</option>
        </select>
        <textarea v-else-if="question.name === 'config_token'" id="cloud-answer" v-model="answer" rows="4" spellcheck="false" required />
        <input
          v-else
          id="cloud-answer"
          v-model="answer"
          :type="question.password ? 'password' : 'text'"
          :inputmode="question.name === 'config_2fa' ? 'numeric' : undefined"
          :autocomplete="question.name === 'config_2fa' ? 'one-time-code' : 'off'"
          :required="question.required"
        />
        <div class="row">
          <button type="submit" :disabled="busy">{{ busy ? "Verifica…" : "Continua" }}</button>
          <button type="button" class="outline" @click="close">Annulla</button>
        </div>
      </template>
      <p v-if="error" class="error">{{ error }}</p>
    </form>

    <!-- 4. Connected -->
    <div v-else-if="done" class="done">
      <span class="tile"><Icon name="checkCircle" :size="24" /></span>
      <div>
        <div class="title-md">{{ account.name }} è collegato</div>
        <p class="body-sm muted">Avvia il primo backup dalla pagina Servizi Cloud: i file arriveranno nell'archivio, senza toccare nulla sul cloud.</p>
      </div>
      <div class="row"><button type="button" @click="close">Fatto</button></div>
    </div>
  </dialog>
</template>

<style scoped>
.cloud-sheet {
  border: 1px solid var(--outline-variant); border-radius: var(--r-xl); padding: var(--gap-lg);
  width: min(560px, calc(100vw - 2rem)); max-height: calc(100vh - 2rem); overflow-y: auto;
  background: var(--surface-lowest); color: var(--on-surface); box-shadow: var(--shadow);
}
.cloud-sheet::backdrop { background: rgba(24, 29, 25, 0.35); }
.sheet-head { display: flex; align-items: flex-start; justify-content: space-between; gap: var(--gap-sm); margin-bottom: var(--gap-md); }
.sheet-head h2 { margin: 0; }
.prov-grid { display: grid; gap: var(--gap-sm); }
.prov {
  display: flex; align-items: center; justify-content: flex-start; gap: var(--gap-md); text-align: left; padding: 0.75rem 0.9rem; min-height: 0;
  border: 1px solid var(--outline-variant); border-radius: var(--r-md); background: var(--surface-low); color: var(--on-surface); font-weight: 400;
}
.prov:hover { border-color: var(--primary); }
.note { padding: 0.6rem 0.85rem; border-radius: var(--r-md); background: var(--surface-container); margin-bottom: var(--gap-md); }
.note p, .note ul { margin: 0.2rem 0; }
.note ul { padding-left: 1.2rem; }
.help {
  white-space: pre-wrap; overflow-wrap: anywhere; font-size: 12px; line-height: 1.45; padding: 0.6rem 0.8rem;
  border-radius: var(--r-md); background: var(--surface-container); max-height: 220px; overflow-y: auto;
}
textarea { width: 100%; box-sizing: border-box; font-family: var(--font-mono, monospace); font-size: 12px; }
.steps { margin: 0.25rem 0; padding-left: 1.3rem; }
.cmd { display: flex; align-items: center; gap: var(--gap-sm); padding: 0.5rem 0.7rem; border-radius: var(--r-md); background: var(--surface-container); margin: 0.25rem 0 0.5rem; }
.cmd code { flex: 1; min-width: 0; overflow-wrap: anywhere; font-size: 12px; }
.done { display: grid; grid-template-columns: auto 1fr; gap: var(--gap-md); align-items: start; }
.done .row { grid-column: 1 / -1; }
.done p { margin: 2px 0 0; }
.login { display: flex; flex-direction: column; align-items: flex-start; gap: var(--gap-sm); }
</style>
